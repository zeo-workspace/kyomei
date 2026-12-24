package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

const resetOrg = "00000000-0000-4000-8000-0000000000aa"

// FakeResetServer stands in for the reset endpoint pair: it lists status and
// answers each use with answer, or err.
type FakeResetServer struct {
	status  quota.ResetStatus
	readErr error
	answer  quota.ResetAnswer
	err     error
	onUse   func()
	tokens  []string
	uses    []quota.ResetRequest
}

func (s *FakeResetServer) Resets(_ context.Context, accessToken string) (quota.ResetStatus, error) {
	s.tokens = append(s.tokens, accessToken)

	return s.status, s.readErr
}

func (s *FakeResetServer) UseReset(_ context.Context, _ string, r quota.ResetRequest) (quota.ResetAnswer, error) {
	s.uses = append(s.uses, r)
	if s.onUse != nil {
		s.onUse()
	}

	return s.answer, s.err
}

func bankedGrant(id string, left int) quota.ResetGrant {
	return quota.ResetGrant{ID: id, Label: "Synthetic", Left: left, Total: left, UsableNow: true, Clears: []string{quota.FiveHour, "seven_day"}}
}

type resetRig struct {
	*fixture
	server *FakeResetServer
	usage  *FakeUsageEndpoint
	events *bytes.Buffer
	asked  []ResetPlan
}

func newResetRig(t *testing.T, expiresIn time.Duration) *resetRig {
	t.Helper()
	rig := &resetRig{
		fixture: newFixture(t), usage: &FakeUsageEndpoint{percent: 3}, events: &bytes.Buffer{},
		server: &FakeResetServer{
			status: quota.ResetStatus{AtLimit: true, Grants: []quota.ResetGrant{bankedGrant("weekly-1", 1)}},
			answer: quota.ResetAnswer{Outcome: quota.OutcomeReset, Cleared: []string{quota.FiveHour}},
		},
	}
	k := rig.keyring
	k.Resets, k.ResetStore = rig.server, &quota.ResetStore{Path: filepath.Join(rig.root, "state", "resets.json")}
	k.Quota, k.QuotaStore = rig.usage, &quota.Store{Path: filepath.Join(rig.root, "state", "quota.json")}
	k.Events = observability.NewEmitter(rig.events, slog.LevelDebug)
	rig.store(t, vault.Account{AccountUUID: "acct-1", Alias: "work", OAuth: fullOAuth("a", testNow.Add(expiresIn)), Identity: resetIdentity("acct-1", resetOrg)})

	return rig
}

func resetIdentity(account, organization string) json.RawMessage {
	raw, _ := json.Marshal(map[string]string{"accountUuid": account, "organizationUuid": organization})

	return raw
}

func (r *resetRig) store(t *testing.T, account vault.Account) {
	t.Helper()
	if err := r.keyring.Store.Update(context.Background(), func(st *vault.State) error { st.Upsert(account); return nil }); err != nil {
		t.Fatal(err)
	}
}

func (r *resetRig) use(ref, grant string) (ResetSpent, error) {
	return r.keyring.SpendReset(context.Background(), ref, grant, func(p ResetPlan) error {
		r.asked = append(r.asked, p)

		return nil
	})
}

func (r *resetRig) pending(t *testing.T) *quota.PendingReset {
	t.Helper()
	listed, err := r.keyring.ListResets(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}

	return listed[0].Pending
}

func TestSpendResetUsesTheOneUsableGrantAndReadsTheUsageAgain(t *testing.T) {
	r := newResetRig(t, 8*time.Hour)
	r.server.status.Grants = append(r.server.status.Grants, quota.ResetGrant{ID: "held-1", Left: 1})
	recorded := false
	r.server.onUse = func() {
		raw, _ := os.ReadFile(r.keyring.ResetStore.Path)
		recorded = strings.Contains(string(raw), r.server.uses[0].RequestID)
	}

	spent, err := r.use("work", "")
	if err != nil {
		t.Fatal(err)
	}
	if !recorded {
		t.Error("the request left before it was on disk")
	}
	if len(r.server.uses) != 1 || r.server.uses[0].GrantID != "weekly-1" || r.server.uses[0].OrganizationUUID != resetOrg || r.server.uses[0].RequestID == "" {
		t.Fatalf("uses = %+v", r.server.uses)
	}
	if spent.Outcome != quota.OutcomeReset || !spent.Definite || spent.Resent || spent.Account != 1 || spent.GrantID != "weekly-1" {
		t.Errorf("spent = %+v", spent)
	}
	if len(r.asked) != 1 || r.asked[0].Account.Alias != "work" || r.asked[0].Grant.ID != "weekly-1" || r.asked[0].Pending != nil {
		t.Errorf("asked = %+v", r.asked)
	}
	if r.usage.calls() != 1 || spent.Usage == nil || !spent.Usage.Read {
		t.Errorf("usage read %d time(s), %+v: the swap would still see the full window", r.usage.calls(), spent.Usage)
	}
	if p := r.pending(t); p != nil {
		t.Errorf("a settled request stays pending: %+v", p)
	}
	logged := r.events.String()
	for _, want := range []string{`"event":"limit-reset"`, `"account":1`, `"outcome":"reset"`, `"grant":"weekly-1"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("the log has no %s: %s", want, logged)
		}
	}
	for _, secret := range []string{resetOrg, "acct-1", r.server.uses[0].RequestID, "sk-ant-"} {
		if strings.Contains(logged, secret) {
			t.Errorf("the log carries %.8s…", secret)
		}
	}
}

func TestSpendResetSendsNothingItShouldNot(t *testing.T) {
	declined := errors.New("declined")
	usable, held := bankedGrant("weekly-1", 1), quota.ResetGrant{ID: "held-1", Left: 1, RequiresLimit: true}
	for name, c := range map[string]struct {
		change  func(*testing.T, *resetRig)
		ref     string
		grant   string
		confirm error
		want    error
		says    string
	}{
		"not marked usable": {change: func(_ *testing.T, r *resetRig) { r.server.status = quota.ResetStatus{Grants: []quota.ResetGrant{held}} }, grant: "held-1", want: ErrResetRefused, says: "held-1"},
		"none usable":       {change: func(_ *testing.T, r *resetRig) { r.server.status = quota.ResetStatus{Grants: []quota.ResetGrant{held}} }, want: ErrResetRefused, says: "held-1"},
		"none banked":       {change: func(_ *testing.T, r *resetRig) { r.server.status = quota.ResetStatus{} }, want: ErrNoResets},
		"not listed":        {grant: "gone-1", says: "gone-1"},
		"two and none named": {change: func(_ *testing.T, r *resetRig) {
			r.server.status.Grants = []quota.ResetGrant{usable, bankedGrant("weekly-2", 1)}
		}, says: "weekly-2"},
		"list unread": {change: func(_ *testing.T, r *resetRig) { r.server.readErr = &quota.StatusError{Status: 401} }, says: "http-401"},
		"declined":    {confirm: declined, want: declined},
		"no organization": {change: func(t *testing.T, r *resetRig) {
			r.store(t, vault.Account{AccountUUID: "acct-1", OAuth: fullOAuth("a", testNow.Add(time.Hour)), Identity: json.RawMessage(`{"accountUuid":"acct-1"}`)})
		}, says: "organization"},
		"setup token": {change: func(t *testing.T, r *resetRig) {
			r.store(t, vault.Account{Alias: "ci", LongLived: true, OAuth: fullOAuth("b", testNow.Add(time.Hour))})
		}, ref: "ci", want: ErrResetRefused, says: "setup token"},
		"damaged record": {change: func(t *testing.T, r *resetRig) {
			if err := os.MkdirAll(filepath.Dir(r.keyring.ResetStore.Path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.keyring.ResetStore.Path, []byte(`{`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, says: "resets.json"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newResetRig(t, 8*time.Hour)
			if c.change != nil {
				c.change(t, r)
			}
			ref := c.ref
			if ref == "" {
				ref = "1"
			}
			_, err := r.keyring.SpendReset(context.Background(), ref, c.grant, func(ResetPlan) error { return c.confirm })
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("err = %v, want %v naming %q", err, c.want, c.says)
			}
			if len(r.server.uses) != 0 {
				t.Errorf("%d request(s) left", len(r.server.uses))
			}
		})
	}
}

func TestSpendResetNeedsAConfirmation(t *testing.T) {
	r := newResetRig(t, 8*time.Hour)
	if _, err := r.keyring.SpendReset(context.Background(), "1", "", nil); err == nil || len(r.server.uses) != 0 {
		t.Errorf("err = %v, %d request(s): nobody was asked", err, len(r.server.uses))
	}
}

// The answer is lost and the grants listed next time are others: the same ids
// go out again, and nothing else does until the server answers.
func TestALostAnswerIsAskedForAgainWithTheSameIds(t *testing.T) {
	r := newResetRig(t, 8*time.Hour)
	r.server.err = quota.ErrUnreachable

	spent, err := r.use("1", "")
	if err != nil {
		t.Fatal(err)
	}
	if spent.Outcome != quota.OutcomeUnknown || spent.Definite || spent.Reason != "unreachable" || len(r.server.uses) != 1 {
		t.Fatalf("spent = %+v after %d request(s)", spent, len(r.server.uses))
	}
	if p := r.pending(t); p == nil || p.GrantID != "weekly-1" || !p.SentAt.Equal(testNow) {
		t.Fatalf("pending = %+v", p)
	}
	if r.usage.calls() != 0 {
		t.Error("an unknown outcome was followed by a usage read as if it were a success")
	}

	r.server.status.Grants = []quota.ResetGrant{bankedGrant("weekly-2", 1)}
	if _, err := r.use("1", "weekly-2"); !errors.Is(err, ErrResetRefused) || !strings.Contains(err.Error(), "weekly-1") {
		t.Errorf("another grant while one is open: %v", err)
	}
	// Refused over HTTP, the second request says nothing about the first.
	for _, failure := range []error{&quota.StatusError{Status: 401}, &quota.StatusError{Status: 404}, &quota.RateLimitedError{}, quota.ErrMalformedResponse} {
		r.server.err = failure
		if spent, err := r.use("1", ""); err != nil || spent.Definite || !spent.Resent {
			t.Errorf("%v: spent = %+v, %v", failure, spent, err)
		}
	}

	r.server.err, r.server.answer = nil, quota.ResetAnswer{Outcome: quota.OutcomeAlreadyUsed}
	spent, err = r.use("1", "weekly-1")
	if err != nil || !spent.Definite || !spent.Resent || spent.Outcome != quota.OutcomeAlreadyUsed {
		t.Fatalf("spent = %+v, %v", spent, err)
	}
	for _, sent := range r.server.uses {
		if sent != r.server.uses[0] {
			t.Errorf("a re-send changed: %+v, first %+v", sent, r.server.uses[0])
		}
	}
	if last := r.asked[len(r.asked)-1]; last.Pending == nil || last.Listed {
		t.Errorf("the operator was not told this is a re-send of a grant no longer listed: %+v", last)
	}
	if p := r.pending(t); p != nil || r.usage.calls() != 1 {
		t.Errorf("pending = %+v, %d usage read(s) after the definite answer", p, r.usage.calls())
	}

	r.server.answer = quota.ResetAnswer{Outcome: quota.OutcomeReset}
	if spent, err := r.use("1", ""); err != nil || spent.GrantID != "weekly-2" || r.server.uses[len(r.server.uses)-1].RequestID == r.server.uses[0].RequestID {
		t.Errorf("the next use = %+v, %v: it is a request of its own", spent, err)
	}
}

func TestWhatSettlesAFirstRequest(t *testing.T) {
	for name, c := range map[string]struct {
		answer   quota.ResetAnswer
		err      error
		outcome  quota.ResetOutcome
		reason   string
		definite bool
	}{
		"cooldown":     {answer: quota.ResetAnswer{Outcome: quota.OutcomeCooldown}, outcome: quota.OutcomeCooldown, definite: true},
		"unconfirmed":  {answer: quota.ResetAnswer{Outcome: quota.OutcomeUnknown, Reason: "reset_unconfirmed"}, outcome: quota.OutcomeUnknown, reason: "reset_unconfirmed"},
		"401":          {err: &quota.StatusError{Status: 401}, outcome: quota.OutcomeRefused, reason: "http-401", definite: true},
		"422":          {err: &quota.StatusError{Status: 422}, outcome: quota.OutcomeRefused, reason: "http-422", definite: true},
		"409":          {err: &quota.StatusError{Status: 409}, outcome: quota.OutcomeUnknown, reason: "http-409"},
		"429":          {err: &quota.RateLimitedError{}, outcome: quota.OutcomeUnknown, reason: "http-429"},
		"500":          {err: &quota.StatusError{Status: 500}, outcome: quota.OutcomeUnknown, reason: "http-500"},
		"bad response": {err: fmt.Errorf("%w (3 bytes)", quota.ErrMalformedResponse), outcome: quota.OutcomeUnknown, reason: "bad-response"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newResetRig(t, 8*time.Hour)
			r.server.answer, r.server.err = c.answer, c.err
			spent, err := r.use("1", "")
			if err != nil || spent.Outcome != c.outcome || spent.Reason != c.reason || spent.Definite != c.definite {
				t.Errorf("spent = %+v, %v", spent, err)
			}
			if len(r.server.uses) != 1 {
				t.Errorf("%d requests: a use is never retried by itself", len(r.server.uses))
			}
			if open := r.pending(t) != nil; open == c.definite {
				t.Errorf("pending %v after a definite=%v answer", open, c.definite)
			}
		})
	}
}

// A grant of several resets whose count went down since the request: sending it
// again could use another one, and its count already answers.
func TestACountThatWentDownSettlesTheRequestWithoutSendingIt(t *testing.T) {
	r := newResetRig(t, 8*time.Hour)
	r.server.status.Grants = []quota.ResetGrant{bankedGrant("many-1", 3)}
	r.server.err = quota.ErrUnreachable
	if _, err := r.use("1", ""); err != nil {
		t.Fatal(err)
	}
	r.server.err = nil
	r.server.status.Grants = []quota.ResetGrant{bankedGrant("many-1", 2)}

	spent, err := r.use("1", "")
	if err != nil || spent.Outcome != quota.OutcomeAlreadyUsed || !spent.Definite || spent.Sent {
		t.Fatalf("spent = %+v, %v", spent, err)
	}
	if len(r.server.uses) != 1 || len(r.asked) != 1 {
		t.Errorf("%d request(s), asked %d time(s); want the first only", len(r.server.uses), len(r.asked))
	}
	if r.pending(t) != nil || r.usage.calls() != 1 {
		t.Errorf("pending %v, %d usage read(s)", r.pending(t), r.usage.calls())
	}
}

func TestSpendResetRenewsATokenAboutToExpireThroughTheRenewer(t *testing.T) {
	r := newResetRig(t, 2*time.Minute)
	if _, err := r.use("1", ""); err != nil {
		t.Fatal(err)
	}
	if r.renewer.calls.Load() != 1 || r.server.tokens[0] != token("sk-ant-oat01-", "l") {
		t.Errorf("%d renewal(s); the list was read with another token than the renewed one", r.renewer.calls.Load())
	}
}

func TestListResetsAnswersForEveryAccountAndSaysWhyOneWasNotRead(t *testing.T) {
	r := newResetRig(t, 8*time.Hour)
	r.store(t, vault.Account{Alias: "ci", LongLived: true, OAuth: fullOAuth("b", testNow.Add(time.Hour))})
	r.store(t, vault.Account{Alias: "left", ExportedAt: &testNow, OAuth: fullOAuth("c", testNow.Add(time.Hour))})
	r.store(t, vault.Account{Alias: "out", Quarantined: true, OAuth: fullOAuth("d", testNow.Add(time.Hour))})
	r.store(t, vault.Account{Alias: "waits", OAuth: fullOAuth("e", testNow.Add(time.Hour))})
	if err := r.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(5, quota.Reading{}, &quota.RateLimitedError{}, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	listed, err := r.keyring.ListResets(context.Background(), "")
	if err != nil || len(listed) != 5 {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	if len(listed[0].Status.Grants) != 1 || listed[0].Skipped != "" {
		t.Errorf("account 1 = %+v", listed[0])
	}
	for i, want := range []string{"", "long-lived", "exported", "quarantined", "backing-off"} {
		if listed[i].Skipped != want {
			t.Errorf("account %d skipped %q, want %q", i+1, listed[i].Skipped, want)
		}
	}
	if len(r.server.tokens) != 1 {
		t.Errorf("%d read(s), want the one readable account's", len(r.server.tokens))
	}

	r.server.readErr = &quota.StatusError{Status: 403}
	if listed, err = r.keyring.ListResets(context.Background(), "work"); err != nil || len(listed) != 1 || listed[0].Error != "http-403" {
		t.Errorf("a failed read = %+v, %v", listed, err)
	}
	if _, err := r.keyring.ListResets(context.Background(), "nobody"); !errors.Is(err, vault.ErrNoSuchAccount) {
		t.Errorf("an unknown account: %v", err)
	}
	if _, err := r.use("out", ""); !errors.Is(err, refresh.ErrQuarantined) {
		t.Errorf("a quarantined account: %v, want ErrQuarantined", err)
	}
}

// A use cannot be undone, so only the command typed by hand may lead to one:
// not the timer, not a policy, not kyomeid.
func TestOnlyTheResetsCommandLeadsToAUse(t *testing.T) {
	callers := map[string][]string{"SpendReset(": nil, "UseReset(": nil}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for call := range callers {
			if strings.Contains(string(raw), "."+call) {
				callers[call] = append(callers[call], filepath.ToSlash(path))
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for call, want := range map[string]string{"SpendReset(": "../../cmd/kyomei/resets_cmd.go", "UseReset(": "../../internal/coordinator/resets.go"} {
		if got := callers[call]; len(got) != 1 || got[0] != want {
			t.Errorf("%s is called from %v, want only %s", call, got, want)
		}
	}
}
