package mesh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var reportNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func oneDay(day string, rows ...ModelUsage) Report {
	return Report{Sessions: map[int]int{1: 2}, Usage: &UsageReport{Days: []UsageDay{{Day: day, Models: rows}}}}
}

func TestAReportOutsideItsBoundsIsRefused(t *testing.T) {
	good := ModelUsage{Account: 1, Model: "claude-opus-5-6", Tokens: Tokens{Input: 10, Output: 5}}
	with := func(edit func(*ModelUsage)) ModelUsage {
		row := good
		edit(&row)

		return row
	}
	many := make([]ModelUsage, MaxDayRows+1)
	for i := range many {
		many[i] = with(func(r *ModelUsage) { r.Model = fmt.Sprintf("m%d", i) })
	}
	crowd := map[int]int{}
	for i := range MaxReportAccounts + 1 {
		crowd[i+1] = 1
	}
	spread := Report{Usage: &UsageReport{}}
	for i := range MaxReportDays + 1 {
		spread.Usage.Days = append(spread.Usage.Days, UsageDay{Day: reportNow.AddDate(0, 0, -i).Format(time.DateOnly)})
	}
	for name, r := range map[string]Report{
		"a negative count":          oneDay("2026-12-24", with(func(r *ModelUsage) { r.Output = -1 })),
		"a count past the bound":    oneDay("2026-12-24", with(func(r *ModelUsage) { r.CacheRead = MaxReportTokens + 1 })),
		"tomorrow":                  oneDay("2026-12-25", good),
		"not a day":                 oneDay("24/12/2026", good),
		"a day written another way": oneDay("2026-12-24T00:00:00Z", good),
		"a negative account":        oneDay("2026-12-24", with(func(r *ModelUsage) { r.Account = -1 })),
		"no model":                  oneDay("2026-12-24", with(func(r *ModelUsage) { r.Model = "" })),
		"a model with an escape":    oneDay("2026-12-24", with(func(r *ModelUsage) { r.Model = "a\x1b[2J" })),
		"a long model":              oneDay("2026-12-24", with(func(r *ModelUsage) { r.Model = strings.Repeat("a", MaxModelLen+1) })),
		"one row twice":             oneDay("2026-12-24", good, good),
		"too many rows in a day":    oneDay("2026-12-24", many...),
		"too many days":             spread,
		"one day twice":             {Usage: &UsageReport{Days: []UsageDay{{Day: "2026-12-24"}, {Day: "2026-12-24"}}}},
		"negative sessions":         {Sessions: map[int]int{1: -1}},
		"too many sessions":         {Sessions: map[int]int{1: MaxReportSessions + 1}},
		"sessions on no account":    {Sessions: map[int]int{0: 1}},
		"sessions on a crowd":       {Sessions: crowd},
	} {
		if err := r.Validate(reportNow); !errors.Is(err, ErrBadReport) {
			t.Errorf("%s: %v, want ErrBadReport", name, err)
		}
	}
	for name, r := range map[string]Report{
		"today":                  oneDay("2026-12-24", good, with(func(r *ModelUsage) { r.Account = UnknownAccount })),
		"nothing at all":         {},
		"reporting, nothing yet": {Usage: &UsageReport{}},
	} {
		if err := r.Validate(reportNow); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A member's clock may run ahead by what its signature may (MaxSkew).
	if err := oneDay("2026-12-25", good).Validate(time.Date(2026, 12, 24, 23, 59, 30, 0, time.UTC)); err != nil {
		t.Errorf("tomorrow, thirty seconds early: %v", err)
	}
}

// The coordinator reads a signed body up to MaxSignedBody: the largest report
// Validate accepts has to be one it reads.
func TestTheLargestReportFitsASignedBody(t *testing.T) {
	r := Report{Sessions: map[int]int{}, Usage: &UsageReport{}}
	for i := range MaxReportAccounts {
		r.Sessions[999_900+i] = MaxReportSessions
	}
	for i := range MaxReportDays {
		r.Usage.Days = append(r.Usage.Days, UsageDay{Day: reportNow.AddDate(0, 0, -i).Format(time.DateOnly), Models: []ModelUsage{}})
	}
	full := Tokens{Input: MaxReportTokens, Output: MaxReportTokens, CacheRead: MaxReportTokens, CacheWrite: MaxReportTokens}
	for i := range MaxReportRows {
		day := &r.Usage.Days[i%MaxReportDays]
		day.Models = append(day.Models, ModelUsage{Account: 999_999, Model: fmt.Sprintf("%0*d", MaxModelLen, i), Tokens: full})
	}
	if err := r.Validate(reportNow); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > MaxSignedBody {
		t.Errorf("%d bytes, %v; the coordinator reads %d", len(raw), err, MaxSignedBody)
	}
}

// A coordinator older than the endpoint answers 404 with its protocol header;
// a tunnel with nothing behind it answers 404 or 530 without one.
func TestAnOlderCoordinatorIsToldFromADeadTunnel(t *testing.T) {
	kyomei := true
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if kyomei {
			w.Header().Set(ProtocolHeader, "2")
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	client, err := NewClient(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	if client.Keys, err = GenerateMemberKeys(); err != nil {
		t.Fatal(err)
	}
	client.MemberID = "m"
	if _, err := client.Report(context.Background(), Report{}); !errors.Is(err, ErrNotServed) {
		t.Errorf("an older coordinator: %v, want ErrNotServed", err)
	}
	kyomei = false
	if _, err := client.Report(context.Background(), Report{}); err == nil || errors.Is(err, ErrNotServed) {
		t.Errorf("a tunnel's 404: %v, want an error that is not ErrNotServed", err)
	}
}
