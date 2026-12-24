package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// reporting is a served coordinator that keeps reports, two accounts in its
// vault, ana approved for account 1, and a clock the test moves.
type reporting struct {
	*served
	now time.Time
}

func newReporting(t *testing.T) *reporting {
	t.Helper()
	r := &reporting{served: newServed(t), now: testNow}
	r.server.Now = func() time.Time { return r.now }
	r.server.verifier.Now = r.server.Now
	r.member.Now = r.server.Now
	r.f.keyring.Reports = &ReportStore{Path: filepath.Join(r.f.root, "state", "team-reports.json")}
	r.update(t, func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "other", OAuth: st.Accounts[0].OAuth})

		return nil
	})
	r.approve(t, 1)

	return r
}

func (r *reporting) update(t *testing.T, fn func(*vault.State) error) {
	t.Helper()
	if err := r.f.keyring.Store.Update(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

// second is another approved member, on accounts.
func (r *reporting) second(t *testing.T, name string, accounts ...int) *mesh.Client {
	t.Helper()
	client := memberOf(t, r.http.URL)
	client.Now = r.server.Now
	joined, err := client.Join(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	client.MemberID = joined.MemberID
	r.update(t, func(st *vault.State) error {
		_, err := st.Approve(joined.Code, accounts, testNow)

		return err
	})

	return client
}

func (r *reporting) today() string { return r.now.UTC().Format(time.DateOnly) }

func (r *reporting) kept(t *testing.T, client *mesh.Client) MemberReports {
	t.Helper()
	file, err := r.f.keyring.Reports.Read()
	if err != nil {
		t.Fatal(err)
	}

	return file.Members[client.MemberID]
}

func used(account int, model string, output int64) mesh.ModelUsage {
	return mesh.ModelUsage{Account: account, Model: model, Tokens: mesh.Tokens{Output: output}}
}

func usageOn(day string, rows ...mesh.ModelUsage) *mesh.UsageReport {
	return &mesh.UsageReport{Days: []mesh.UsageDay{{Day: day, Models: rows}}}
}

func send(t *testing.T, client *mesh.Client, report mesh.Report) mesh.ReportResponse {
	t.Helper()
	resp, err := client.Report(context.Background(), report)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

func TestReportedSessionsAddUpAndExpire(t *testing.T) {
	r := newReporting(t)
	bia := r.second(t, "bia", 1, 2)
	send(t, r.member, mesh.Report{Sessions: map[int]int{1: 2}})
	send(t, bia, mesh.Report{Sessions: map[int]int{1: 1, 2: 3}})
	if got := r.f.keyring.ReportedSessions(r.now); len(got) != 2 || got[1] != 3 || got[2] != 3 {
		t.Errorf("sessions = %v, want 3 on each", got)
	}
	// Each report is the whole of it: an account left out has none now.
	r.now = r.now.Add(6 * time.Minute)
	send(t, bia, mesh.Report{Sessions: map[int]int{2: 1}})
	if got := r.f.keyring.ReportedSessions(r.now); got[1] != 2 || got[2] != 1 {
		t.Errorf("after bia's second report: %v", got)
	}
	// ana's is ten minutes old, bia's is not.
	r.now = r.now.Add(5 * time.Minute)
	if got := r.f.keyring.ReportedSessions(r.now); len(got) != 1 || got[2] != 1 {
		t.Errorf("after ana's report went stale: %v", got)
	}
}

func TestARevokedMembersSessionsAreGoneAndItsUsageStaysWithItsPerson(t *testing.T) {
	r := newReporting(t)
	send(t, r.member, mesh.Report{Sessions: map[int]int{1: 2}, Usage: usageOn(r.today(), used(1, "claude-opus-5-6", 7))})
	r.update(t, func(st *vault.State) error {
		if err := st.SetPerson("ana", "Ana Lima"); err != nil {
			return err
		}

		return nil
	})
	var gone vault.Member
	r.update(t, func(st *vault.State) (err error) { gone, err = st.Revoke("ana"); return err })
	// At once: before anything told the reports file.
	if got := r.f.keyring.ReportedSessions(r.now); len(got) != 0 {
		t.Errorf("a revoked member still counts: %v", got)
	}
	if err := r.f.keyring.Reports.Revoked(context.Background(), []vault.Member{gone}, r.now); err != nil {
		t.Fatal(err)
	}
	kept := r.kept(t, r.member)
	if len(kept.Sessions) != 0 || kept.Reporting || kept.Person != "Ana Lima" || len(kept.Days[r.today()]) != 1 {
		t.Errorf("kept = %+v", kept)
	}
	if _, err := r.member.Report(context.Background(), mesh.Report{}); !errors.Is(err, mesh.ErrRefused) {
		t.Errorf("a revoked member's report: %v, want ErrRefused", err)
	}
}

func TestADayIsReplacedNeverAddedUp(t *testing.T) {
	r := newReporting(t)
	first := mesh.Report{Usage: usageOn(r.today(), used(1, "claude-opus-5-6", 7), used(1, "claude-haiku-5-5", 1))}
	send(t, r.member, first)
	send(t, r.member, first)
	if day := r.kept(t, r.member).Days[r.today()]; len(day) != 2 || day[0].Output+day[1].Output != 8 {
		t.Errorf("the same report twice: %+v", day)
	}
	send(t, r.member, mesh.Report{Usage: usageOn(r.today(), used(1, "claude-opus-5-6", 9))})
	if day := r.kept(t, r.member).Days[r.today()]; len(day) != 1 || day[0].Output != 9 {
		t.Errorf("a later total: %+v", day)
	}
	if !r.kept(t, r.member).Reporting {
		t.Error("a member sending usage is not marked as reporting")
	}
	send(t, r.member, mesh.Report{})
	if kept := r.kept(t, r.member); kept.Reporting || len(kept.Days) != 1 {
		t.Errorf("after it stopped reporting: %+v", kept)
	}
}

func TestDaysOlderThanTheWindowAreDropped(t *testing.T) {
	r := newReporting(t)
	oldest := r.now.UTC().AddDate(0, 0, -(mesh.ReportDays - 1)).Format(time.DateOnly)
	before := r.now.UTC().AddDate(0, 0, -mesh.ReportDays).Format(time.DateOnly)
	send(t, r.member, mesh.Report{Usage: &mesh.UsageReport{Days: []mesh.UsageDay{
		{Day: before, Models: []mesh.ModelUsage{used(1, "m", 1)}}, {Day: oldest, Models: []mesh.ModelUsage{used(1, "m", 1)}},
	}}})
	if days := r.kept(t, r.member).Days; len(days) != 1 || days[oldest] == nil {
		t.Errorf("kept %v, want only %s", days, oldest)
	}
	// Another member's report a day later drops it too, revoked or not.
	bia := r.second(t, "bia", 1)
	r.now = r.now.Add(24 * time.Hour)
	send(t, bia, mesh.Report{Usage: usageOn(r.today(), used(1, "m", 1))})
	if kept := r.kept(t, r.member); len(kept.Days) != 0 {
		t.Errorf("a day past the window stayed: %+v", kept)
	}
}

// The person asking is who signed. Nothing in the body says otherwise, and an
// account the member was not given is left out.
func TestAMemberWritesItsOwnNumbersOnly(t *testing.T) {
	r := newReporting(t)
	bia := r.second(t, "bia", 2)
	send(t, bia, mesh.Report{Sessions: map[int]int{2: 1}, Usage: usageOn(r.today(), used(2, "m", 5))})
	before := r.kept(t, bia)

	resp := send(t, r.member, mesh.Report{Sessions: map[int]int{1: 1, 2: 9}, Usage: usageOn(r.today(), used(1, "m", 3), used(2, "m", 99), used(mesh.UnknownAccount, "m", 4))})
	if resp.Ignored != 2 {
		t.Errorf("ignored %d entries, want account 2's sessions and row", resp.Ignored)
	}
	if day := r.kept(t, r.member).Days[r.today()]; len(day) != 2 || day[0].Account == 2 || day[1].Account == 2 {
		t.Errorf("ana's day = %+v", day)
	}
	if status := r.post(t, r.member, fmt.Sprintf(
		`{"memberId":%q,"person":"boss","name":"bia","members":{%q:{}},"sessions":{"1":1},"usage":{"days":[{"day":%q,"person":"boss","models":[{"account":1,"model":"m","output":3,"memberId":%q}]}]}}`,
		bia.MemberID, bia.MemberID, r.today(), bia.MemberID)); status != http.StatusOK {
		t.Errorf("fields nobody knows: HTTP %d", status)
	}
	after := r.kept(t, bia)
	if fmt.Sprint(before) != fmt.Sprint(after) || r.f.keyring.ReportedSessions(r.now)[2] != 1 {
		t.Errorf("bia's numbers changed: %+v, then %+v", before, after)
	}
	if kept := r.kept(t, r.member); kept.Person != "ana" || kept.Name != "ana" {
		t.Errorf("the body named the member: %+v", kept)
	}
}

// post sends body as it is, signed by client.
func (r *reporting) post(t *testing.T, client *mesh.Client, body string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.http.URL+mesh.PathReport, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := mesh.Sign(req, []byte(body), client.MemberID, client.Keys.Sign, r.now); err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	return resp.StatusCode
}

func TestAReportThatIsNotOneIsRefusedAndWritesNothing(t *testing.T) {
	r := newReporting(t)
	for name, body := range map[string]string{
		"an oversized body":       `{"sessions":{"1":1},"padding":"` + strings.Repeat("a", mesh.MaxSignedBody) + `"}`,
		"not json":                `sessions`,
		"two documents":           `{"sessions":{"1":1}} {"sessions":{"1":2}}`,
		"a fraction":              `{"sessions":{"1":1.5}}`,
		"a count past an int64":   `{"usage":{"days":[{"day":"` + r.today() + `","models":[{"account":1,"model":"m","output":99999999999999999999}]}]}}`,
		"a negative count":        `{"usage":{"days":[{"day":"` + r.today() + `","models":[{"account":1,"model":"m","output":-1}]}]}}`,
		"the day after tomorrow":  `{"usage":{"days":[{"day":"` + r.now.UTC().AddDate(0, 0, 2).Format(time.DateOnly) + `","models":[]}]}}`,
		"nested past any reading": `{"sessions":` + strings.Repeat("[", 8000) + strings.Repeat("]", 8000) + `}`,
	} {
		r.now = r.now.Add(time.Minute) // the pace has its own test
		if status := r.post(t, r.member, body); status != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d, want 400", name, status)
		}
	}
	if _, err := os.Stat(r.f.keyring.Reports.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused report wrote the file: %v", err)
	}
	stranger := memberOf(t, r.http.URL)
	stranger.Now, stranger.MemberID = r.server.Now, r.member.MemberID
	if _, err := stranger.Report(context.Background(), mesh.Report{}); err == nil {
		t.Error("a report signed by another key was taken")
	}
}

// Whatever a member sends for as long as it likes, its part of the file stays
// within what the bounds allow, and its pace is limited.
func TestAMemberCannotFillTheDisk(t *testing.T) {
	r := newReporting(t)
	refused := 0
	for range 40 {
		if _, err := r.member.Report(context.Background(), mesh.Report{}); err != nil {
			refused++
		}
	}
	if refused == 0 {
		t.Error("forty reports in one second were all taken")
	}

	full := mesh.Tokens{Input: mesh.MaxReportTokens, Output: mesh.MaxReportTokens, CacheRead: mesh.MaxReportTokens, CacheWrite: mesh.MaxReportTokens}
	member, err := r.f.keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		for d := range mesh.ReportDays + 30 {
			rows := make([]mesh.ModelUsage, mesh.MaxDayRows)
			for i := range rows {
				rows[i] = mesh.ModelUsage{Account: 1, Model: fmt.Sprintf("%0*d", mesh.MaxModelLen, round*1000+i), Tokens: full}
			}
			report := mesh.Report{Usage: usageOn(r.now.UTC().AddDate(0, 0, -d).Format(time.DateOnly), rows...)}
			if _, err := r.f.keyring.Reports.Record(context.Background(), member.Members[0], report, r.now); err != nil {
				t.Fatal(err)
			}
		}
	}
	info, err := os.Stat(r.f.keyring.Reports.Path)
	if err != nil || info.Size() > 700<<10 || info.Mode().Perm() != 0o600 {
		t.Errorf("one member's worst: %v bytes, mode %v, %v", info.Size(), info.Mode(), err)
	}
}

// An account taken from a member keeps what was reported while it had it.
func TestAReassignmentKeepsWhatWasReported(t *testing.T) {
	r := newReporting(t)
	send(t, r.member, mesh.Report{Usage: usageOn(r.today(), used(1, "m", 3))})
	r.update(t, func(st *vault.State) error { _, err := st.Assign("ana", []int{2}); return err })
	send(t, r.member, mesh.Report{Usage: usageOn(r.today(), used(1, "m", 900), used(2, "m", 4))})
	day := r.kept(t, r.member).Days[r.today()]
	got, _ := json.Marshal(day)
	if len(day) != 2 || !bytes.Contains(got, []byte(`"output":3`)) || !bytes.Contains(got, []byte(`"output":4`)) {
		t.Errorf("after moving to account 2: %s", got)
	}
}

// A coordinator with nowhere to keep reports answers what one from before
// them does.
func TestWithoutAStoreTheReportIsNotServed(t *testing.T) {
	r := newReporting(t)
	r.f.keyring.Reports = nil
	if _, err := r.member.Report(context.Background(), mesh.Report{}); !errors.Is(err, mesh.ErrNotServed) {
		t.Errorf("err = %v, want ErrNotServed", err)
	}
	if got := r.f.keyring.ReportedSessions(r.now); got == nil || len(got) != 0 {
		t.Errorf("sessions with no store = %v, want none", got)
	}
}

func TestADamagedReportsFileIsRefusedNotReplaced(t *testing.T) {
	r := newReporting(t)
	path := r.f.keyring.Reports.Path
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.member.Report(context.Background(), mesh.Report{}); err == nil {
		t.Error("a report was taken over a damaged file")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{" {
		t.Errorf("the damaged file was rewritten: %s", raw)
	}
	if got := r.f.keyring.ReportedSessions(r.now); len(got) != 0 {
		t.Errorf("sessions from a damaged file: %v", got)
	}
}
