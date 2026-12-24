package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/sensor"
)

func TestADayIsBroughtWithinTheBoundsOfAReport(t *testing.T) {
	rows := append(rowsOf(50, 1), rowsOf(10, 2)...)
	fitted := fitDay(rows)
	if len(fitted) > mesh.MaxDayRows {
		t.Fatalf("%d rows, at most %d", len(fitted), mesh.MaxDayRows)
	}
	sum := map[int]int64{}
	for _, row := range fitted {
		sum[row.Account] += row.Input
	}
	if sum[1] != 50*51/2 || sum[2] != 10*11/2 {
		t.Errorf("tokens were lost in the fit: %v", sum)
	}
	huge := fitDay([]mesh.ModelUsage{{Account: 1, Model: "x", Tokens: mesh.Tokens{Input: 1 << 60}}})
	if huge[0].Input != mesh.MaxReportTokens {
		t.Errorf("a sum past the bound = %d", huge[0].Input)
	}
}

func TestOnlyChangedDaysAreSentInReportsACoordinatorTakes(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	var totals []sensor.UsageTotal
	for back := range 80 {
		for _, row := range rowsOf(3, 1) {
			totals = append(totals, sensor.UsageTotal{Day: now.AddDate(0, 0, -back).Format(time.DateOnly), Holder: sensor.TeamHolder(1, "m1"), Model: row.Model, Tokens: row.Tokens})
		}
	}
	totals = append(totals,
		sensor.UsageTotal{Day: "2026-12-24", Holder: sensor.OwnHolder(1), Model: "own", Tokens: mesh.Tokens{Input: 1}},
		sensor.UsageTotal{Day: "2026-12-24", Holder: sensor.TeamHolder(1, "another"), Model: "another team", Tokens: mesh.Tokens{Input: 1}})
	days := teamDays(totals, "m1")
	if len(days) != 80 || days[0].Day != "2026-12-24" || len(days[0].Models) != 3 {
		t.Fatalf("%d days, the first %+v", len(days), days[0])
	}

	var r memberReports
	reports, sent := usageReports(nil, days, nil), 0
	for _, report := range reports {
		if err := report.Validate(now); err != nil {
			t.Errorf("a report the coordinator refuses: %v", err)
		}
		sent += len(report.Usage.Days)
		r.took(report)
	}
	if sent != 80 || len(reports) < 4 {
		t.Errorf("%d days in %d reports", sent, len(reports))
	}
	if again := usageReports(nil, days, r.sent); len(again) != 1 || again[0].Usage == nil || len(again[0].Usage.Days) != 0 {
		t.Errorf("with nothing new: %+v", again)
	}
	days[3].Models[0].Input++
	if again := usageReports(nil, days, r.sent); len(again) != 1 || len(again[0].Usage.Days) != 1 || again[0].Usage.Days[0].Day != days[3].Day {
		t.Errorf("with one day changed: %+v", again)
	}
}

// reportRig is a member's watch pass on a clock the test moves, and a
// coordinator that only counts the reports it is sent.
func reportRig(t *testing.T, status int) (pass func(epoch uint64) int, clock *time.Time, journal *bytes.Buffer) {
	t.Helper()
	h := newCLIHost(t, false)
	h.seedTeam(t, map[string]int{"/team": 1}, teamAccount{Number: 1})
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set(mesh.ProtocolHeader, fmt.Sprint(mesh.Protocol))
		w.WriteHeader(status)
		_, _ = io.WriteString(w, map[bool]string{true: "{}"}[status == http.StatusOK])
	}))
	t.Cleanup(server.Close)
	now := time.Now()
	clock, journal = &now, &bytes.Buffer{}
	a, err := newApp(io.Discard, journal, deps{
		secrets: testSecrets, now: func() time.Time { return *clock },
		sessions: func() []platform.ClaudeSession { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := mesh.NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if client.Keys, err = mesh.GenerateMemberKeys(); err != nil {
		t.Fatal(err)
	}
	client.MemberID = "m1"
	var reports memberReports

	return func(epoch uint64) int {
		asked = 0
		a.reportPass(context.Background(), client, &memberState{MemberID: "m1", HighestEpoch: epoch}, &reports)

		return asked
	}, clock, journal
}

func TestAnOlderCoordinatorIsAskedRarelyAndInSilence(t *testing.T) {
	pass, clock, journal := reportRig(t, http.StatusNotFound)
	if n := pass(1); n != 1 {
		t.Fatalf("%d requests in the first pass", n)
	}
	*clock = clock.Add(time.Hour)
	if n := pass(1); n != 0 {
		t.Errorf("asked again within the hour: %d", n)
	}
	if n := pass(2); n != 1 {
		t.Errorf("the coordinator restarted, and was asked %d times", n)
	}
	*clock = clock.Add(reportRetryUnserved)
	if n := pass(2); n != 1 {
		t.Errorf("hours later: asked %d times", n)
	}
	if journal.Len() != 0 {
		t.Errorf("the journal says: %s", journal)
	}
}

func TestReportsGoOutOnceAMinuteAndAFailureIsSaidOnce(t *testing.T) {
	pass, clock, journal := reportRig(t, http.StatusOK)
	if first, second := pass(1), pass(1); first != 1 || second != 0 {
		t.Errorf("two passes at once: %d and %d requests", first, second)
	}
	*clock = clock.Add(reportEvery)
	if n := pass(1); n != 1 || journal.Len() != 0 {
		t.Errorf("a minute later: %d requests, journal %s", n, journal)
	}

	pass, clock, journal = reportRig(t, http.StatusInternalServerError)
	for range 3 {
		if n := pass(1); n != 1 {
			t.Errorf("%d requests to a failing coordinator", n)
		}
		*clock = clock.Add(reportEvery)
	}
	if n := strings.Count(journal.String(), "did not take"); n != 1 {
		t.Errorf("said %d times:\n%s", n, journal)
	}
}
