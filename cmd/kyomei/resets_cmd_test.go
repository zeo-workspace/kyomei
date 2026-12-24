package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

const cliResetOrg = "00000000-0000-4000-8000-0000000000bb"

// FakeResetEndpoint stands in for the reset endpoint pair: it lists by access
// token and answers every use the same way.
type FakeResetEndpoint struct {
	lists  map[string]quota.ResetStatus
	err    error
	answer quota.ResetAnswer
	useErr error
	uses   []quota.ResetRequest
}

func (e *FakeResetEndpoint) Resets(_ context.Context, accessToken string) (quota.ResetStatus, error) {
	return e.lists[accessToken], e.err
}

func (e *FakeResetEndpoint) UseReset(_ context.Context, _ string, r quota.ResetRequest) (quota.ResetAnswer, error) {
	e.uses = append(e.uses, r)

	return e.answer, e.useErr
}

// FakeUsage answers every usage read with an empty window.
type FakeUsage struct{ reads int }

func (u *FakeUsage) Read(context.Context, string) (quota.Reading, error) {
	u.reads++

	return quota.Reading{Windows: []quota.Window{{Name: quota.FiveHour}}, ReadAt: time.Now()}, nil
}

// FakeTerminal is a terminal somebody types typed on.
type FakeTerminal struct {
	io.Reader
	shown bytes.Buffer
}

func (f *FakeTerminal) Write(p []byte) (int, error) { return f.shown.Write(p) }
func (f *FakeTerminal) Close() error                { return nil }

type resetsCLI struct {
	host     *cliHost
	endpoint *FakeResetEndpoint
	usage    *FakeUsage
	terminal *FakeTerminal
}

// newResetsCLI seeds account 1 (a@, one usable reset, one held) and account 2
// (home, none), and no terminal.
func newResetsCLI(t *testing.T) *resetsCLI {
	t.Helper()
	c := &resetsCLI{host: newCLIHost(t, false), usage: &FakeUsage{}}
	t.Setenv("XDG_STATE_HOME", filepath.Join(c.host.root, "state"))
	c.host.seedTwo(t)
	if err := c.host.store.Update(context.Background(), func(st *vault.State) error {
		for i := range st.Accounts {
			raw, err := json.Marshal(map[string]string{"accountUuid": st.Accounts[i].AccountUUID, "organizationUuid": cliResetOrg})
			if err != nil {
				return err
			}
			st.Accounts[i].Identity = raw
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	left := 0
	c.endpoint = &FakeResetEndpoint{
		lists: map[string]quota.ResetStatus{cliToken("sk-ant-oat01-", "a"): {
			CooldownUntil: time.Now().Add(time.Hour), Next: "weekly-1",
			Grants: []quota.ResetGrant{
				{ID: "weekly-1", Label: "Synthetic weekly", Left: 1, Total: 1, UsableNow: true, Clears: []string{"five_hour", "seven_day_overage_included"}, PercentUsed: map[string]float64{"five_hour": 100, "seven_day_overage_included": 61}},
				{ID: "later-1", Left: 1, Total: 1, Clears: []string{"seven_day"}},
				{ID: "spent-1", Left: 0, Total: 1},
			},
		}},
		answer: quota.ResetAnswer{Outcome: quota.OutcomeReset, Cleared: []string{"five_hour"}, Left: &left},
	}

	return c
}

func (c *resetsCLI) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	d := deps{
		secrets: testSecrets, quota: c.usage, resets: c.endpoint,
		sessions: func() []platform.ClaudeSession { return nil },
		terminal: func() (io.ReadWriteCloser, error) {
			if c.terminal == nil {
				return nil, errors.New("no such device")
			}

			return c.terminal, nil
		},
	}
	code := runWith(context.Background(), append([]string{"resets"}, args...), &stdout, &stderr, d)

	return code, stdout.String(), stderr.String()
}

func (c *resetsCLI) typing(line string) { c.terminal = &FakeTerminal{Reader: strings.NewReader(line)} }

func TestResetsListsWhatEachAccountHasBanked(t *testing.T) {
	c := newResetsCLI(t)
	code, stdout, stderr := c.run()
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("stdout = %q, want the two resets still held", stdout)
	}
	for _, want := range []string{"1\t", "a@example.invalid", "weekly-1", "Synthetic weekly", "1 left", "5h, Fable", "usable now", "Anthropic's next"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("%q has no %q", lines[0], want)
		}
	}
	if !strings.Contains(lines[1], "cooling down until") {
		t.Errorf("%q does not say why it cannot be used", lines[1])
	}
	if len(c.endpoint.uses) != 0 || strings.Contains(stdout+stderr, cliResetOrg) {
		t.Errorf("%d use(s); stdout+stderr must not name the organization", len(c.endpoint.uses))
	}
}

func TestResetsJSONIsAVersionedContract(t *testing.T) {
	c := newResetsCLI(t)
	code, stdout, stderr := c.run("--json")
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var got struct {
		SchemaVersion int `json:"schemaVersion"`
		Accounts      []struct {
			Number int `json:"number"`
			Grants []struct {
				ID        string    `json:"id"`
				Left      int       `json:"left"`
				Clears    []string  `json:"clears"`
				UsableNow bool      `json:"usableNow"`
				WhyNot    string    `json:"whyNot"`
				EndsAt    time.Time `json:"endsAt"`
			} `json:"grants"`
			CooldownUntil *time.Time `json:"cooldownUntil"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.SchemaVersion != schemaVersion || len(got.Accounts) != 2 || len(got.Accounts[0].Grants) != 2 || got.Accounts[0].CooldownUntil == nil {
		t.Fatalf("view = %+v", got)
	}
	if g := got.Accounts[0].Grants[0]; g.ID != "weekly-1" || !g.UsableNow || g.WhyNot != "" || g.Left != 1 || len(g.Clears) != 2 {
		t.Errorf("grant = %+v", g)
	}
	if g := got.Accounts[0].Grants[1]; g.UsableNow || g.WhyNot != quota.ResetCooldown {
		t.Errorf("grant = %+v", g)
	}
	if !strings.Contains(stdout, `"grants": []`) {
		t.Error("an account without resets has no empty list")
	}
}

func TestResetsExitCodesTellNoneFromNotRead(t *testing.T) {
	c := newResetsCLI(t)
	if code, stdout, stderr := c.run("home"); code != exitNothing || stdout != "" || !strings.Contains(stderr, "/limit-reset") {
		t.Errorf("no reset: exit %d, %q, %q; want %d and where to look", code, stdout, stderr, exitNothing)
	}
	c.endpoint.err = &quota.StatusError{Status: 401}
	if code, _, stderr := c.run("home"); code != exitError || !strings.Contains(stderr, "http-401") {
		t.Errorf("a list that could not be read: exit %d, %s; want %d", code, stderr, exitError)
	}
	for _, args := range [][]string{{"use"}, {"1", "2"}, {"use", "1", "weekly-1", "extra"}} {
		if code, _, stderr := c.run(args...); code != exitError || !strings.Contains(stderr, "usage: kyomei") {
			t.Errorf("%v: exit %d, want the usage", args, code)
		}
	}
}

func TestResetsUseAsksNamingTheAccountTheGrantAndItsWindows(t *testing.T) {
	c := newResetsCLI(t)
	c.typing("y\n")
	code, stdout, stderr := c.run("use", "a@example.invalid")
	if code != exitActed || len(c.endpoint.uses) != 1 || c.endpoint.uses[0].GrantID != "weekly-1" {
		t.Fatalf("exit %d, uses %+v: %s", code, c.endpoint.uses, stderr)
	}
	for _, want := range []string{"account 1", "a@example.invalid", "weekly-1", "Synthetic weekly", "5h, Fable", "cannot be undone", "39%", "[y/N]"} {
		if !strings.Contains(c.terminal.shown.String(), want) {
			t.Errorf("the question has no %q: %s", want, c.terminal.shown.String())
		}
	}
	if stdout != "1\tweekly-1\treset\n" || c.usage.reads != 1 {
		t.Errorf("stdout = %q, %d usage read(s)", stdout, c.usage.reads)
	}
}

func TestResetsUseSendsNothingWithoutAYes(t *testing.T) {
	for _, typed := range []string{"\n", "n\n", "yep\n", ""} {
		c := newResetsCLI(t)
		c.typing(typed)
		if code, _, stderr := c.run("use", "1"); code != exitNothing || len(c.endpoint.uses) != 0 || !strings.Contains(stderr, "nothing was sent") {
			t.Errorf("%q: exit %d, %d use(s): %s", typed, code, len(c.endpoint.uses), stderr)
		}
	}
	c := newResetsCLI(t)
	if code, _, stderr := c.run("use", "1"); code != exitError || len(c.endpoint.uses) != 0 || !strings.Contains(stderr, "--yes") {
		t.Errorf("no terminal: exit %d, %d use(s): %s", code, len(c.endpoint.uses), stderr)
	}
}

func TestResetsUseExitCodes(t *testing.T) {
	for name, c := range map[string]struct {
		args   []string
		answer quota.ResetAnswer
		err    error
		code   int
		says   string
	}{
		"reset":             {answer: quota.ResetAnswer{Outcome: quota.OutcomeReset}, code: exitActed, says: "used weekly-1"},
		"already used":      {answer: quota.ResetAnswer{Outcome: quota.OutcomeAlreadyUsed}, code: exitNothing, says: "already"},
		"not at a limit":    {answer: quota.ResetAnswer{Outcome: quota.OutcomeNotLimited}, code: exitBlocked, says: "nothing was used"},
		"cooldown":          {answer: quota.ResetAnswer{Outcome: quota.OutcomeCooldown}, code: exitBlocked, says: "nothing was used"},
		"ineligible":        {answer: quota.ResetAnswer{Outcome: quota.OutcomeIneligible, Reason: "tenure"}, code: exitBlocked, says: "tenure"},
		"token refused":     {err: &quota.StatusError{Status: 401}, code: exitBlocked, says: "kyomei renew 1"},
		"answer lost":       {err: quota.ErrUnreachable, code: exitError, says: "not known whether"},
		"not usable":        {args: []string{"use", "1", "later-1", "--yes"}, code: exitBlocked, says: "cooling down"},
		"no such grant":     {args: []string{"use", "1", "other-1", "--yes"}, code: exitError, says: "other-1"},
		"nothing banked":    {args: []string{"use", "home", "--yes"}, code: exitNothing, says: "no banked limit reset"},
		"flags anywhere":    {args: []string{"use", "1", "weekly-1", "--json", "--yes"}, answer: quota.ResetAnswer{Outcome: quota.OutcomeReset}, code: exitActed},
		"no such account":   {args: []string{"use", "nobody", "--yes"}, code: exitError, says: "nobody"},
		"flags without REF": {args: []string{"use", "--yes"}, code: exitError, says: "needs REF"},
	} {
		t.Run(name, func(t *testing.T) {
			cli := newResetsCLI(t)
			cli.endpoint.answer, cli.endpoint.useErr = c.answer, c.err
			args := c.args
			if args == nil {
				args = []string{"use", "1", "--yes"}
			}
			code, stdout, stderr := cli.run(args...)
			if code != c.code || !strings.Contains(stderr, c.says) {
				t.Errorf("exit %d, want %d saying %q: %s", code, c.code, c.says, stderr)
			}
			if strings.Contains(stdout+stderr, "sk-ant-") || strings.Contains(stdout+stderr, cliResetOrg) {
				t.Error("a token or the organization was printed")
			}
		})
	}
}

// The outcome is unknown: the output says so, the list shows it, and the next
// use sends the same request, telling the operator that it is one.
func TestAnUnknownOutcomeStaysOpenUntilItIsSettled(t *testing.T) {
	c := newResetsCLI(t)
	c.endpoint.useErr = quota.ErrUnreachable
	code, stdout, stderr := c.run("use", "1", "--yes", "--json")
	var got struct {
		SchemaVersion int    `json:"schemaVersion"`
		Account       int    `json:"account"`
		Grant         string `json:"grant"`
		Outcome       string `json:"outcome"`
		Reason        string `json:"reason"`
		Definite      bool   `json:"definite"`
		Resent        bool   `json:"resent"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if code != exitError || got.SchemaVersion != schemaVersion || got.Account != 1 || got.Grant != "weekly-1" || got.Outcome != "unknown" || got.Reason != "unreachable" || got.Definite {
		t.Errorf("exit %d, view %+v", code, got)
	}
	path := filepath.Join(os.Getenv("XDG_STATE_HOME"), "kyomei", "resets.json")
	if !strings.Contains(stderr, "kyomei resets use 1") || !strings.Contains(stderr, path) {
		t.Errorf("stderr does not say how to settle it: %s", stderr)
	}

	if code, stdout, stderr := c.run("--json"); code != exitActed || !strings.Contains(stdout, `"pending"`) || strings.Contains(stdout+stderr, c.endpoint.uses[0].RequestID) {
		t.Errorf("exit %d; the list shows the open request, without its id: %s", code, stdout)
	}

	c.endpoint.useErr, c.endpoint.answer = nil, quota.ResetAnswer{Outcome: quota.OutcomeAlreadyUsed}
	c.typing("y\n")
	code, _, stderr = c.run("use", "1")
	if code != exitNothing || len(c.endpoint.uses) != 2 || c.endpoint.uses[0] != c.endpoint.uses[1] {
		t.Errorf("exit %d, uses %+v: %s", code, c.endpoint.uses, stderr)
	}
	if shown := c.terminal.shown.String(); !strings.Contains(shown, "same request again") || !strings.Contains(shown, "weekly-1") {
		t.Errorf("the question does not say it is a re-send: %s", shown)
	}
	if _, stdout, _ := c.run("--json"); strings.Contains(stdout, `"pending"`) {
		t.Error("a settled request is still listed")
	}
}

func TestResetsWithoutAccountsBlamesNobody(t *testing.T) {
	newCLIHost(t, false)
	code, _, stderr := runCLI("resets")
	if code != exitNothing || !strings.Contains(stderr, "no accounts yet") || strings.Contains(stderr, "Anthropic") {
		t.Errorf("exit %d, %q", code, stderr)
	}
}
