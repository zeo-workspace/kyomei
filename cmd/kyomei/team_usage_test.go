package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// reported records what a member's machine said on the day back days ago.
func (h *cliHost) reported(t *testing.T, m vault.Member, back int, rows ...mesh.ModelUsage) {
	t.Helper()
	now := time.Now()
	r := mesh.Report{Sessions: map[int]int{1: 1}, Usage: &mesh.UsageReport{Days: []mesh.UsageDay{{Day: now.UTC().AddDate(0, 0, -back).Format(time.DateOnly), Models: rows}}}}
	if _, err := h.reports().Record(context.Background(), m, r, now); err != nil {
		t.Fatal(err)
	}
}

func (h *cliHost) reports() *coordinator.ReportStore {
	return &coordinator.ReportStore{Path: filepath.Join(h.home, ".local", "state", "kyomei", "team-reports.json")}
}

func used(account int, model string, input int64) mesh.ModelUsage {
	return mesh.ModelUsage{Account: account, Model: model, Tokens: mesh.Tokens{Input: input, Output: input / 10}}
}

func TestTeamUsageIsByPersonAccountAndModel(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	laptop, desk := ofPerson("ana", seen("laptop", time.Minute, 1, 2)), ofPerson("ana", seen("desk", time.Minute, 1))
	tablet, bia := ofPerson("ana", seen("tablet", time.Minute, 1)), seen("bia", time.Minute, 2)
	mine := ofPerson(vault.PersonMe, seen("notebook", time.Minute, 1))
	h.seedMembers(t, laptop, desk, tablet, bia, mine)
	h.reported(t, laptop, 0, used(1, "opus", 100), used(2, "haiku", 50))
	h.reported(t, laptop, 3, used(1, "opus", 1000))
	h.reported(t, laptop, 20, used(1, "opus", 1_000_000))
	h.reported(t, desk, 1, used(1, "opus", 10), used(mesh.UnknownAccount, "opus", 7))
	h.reported(t, mine, 0, used(1, "opus", 1))

	view := teamUsageJSON(t)
	ana := view.person(t, "ana")
	if usedBy(ana) != "1 opus 1110, 2 haiku 50, 0 opus 7" || ana.Machines != 3 || ana.Reporting != 2 || ana.Total.Input != 1167 {
		t.Errorf("ana: %+v (%s)", ana, usedBy(ana))
	}
	if bia := view.person(t, "bia"); bia.Reported || bia.Total != nil || bia.Usage == nil {
		t.Errorf("bia said nothing: %+v", bia)
	}
	// The operator's notebook reports; this machine does not count.
	if me := view.person(t, "me"); usedBy(me) != "1 opus 1" || me.Machines != 2 || me.Reporting != 1 {
		t.Errorf("me: %+v", me)
	}
	if a := view.Accounts; len(a) != 3 || a[0].Account != 1 || a[0].Input != 1111 || a[0].Email != "a@example.invalid" || a[2].Account != 0 {
		t.Errorf("accounts: %+v", a)
	}
	if m := view.Models; len(m) != 2 || m[0].Model != "opus" || m[0].Input != 1118 || m[1].Model != "haiku" {
		t.Errorf("models: %+v", m)
	}
	if month := teamUsageJSON(t, "--days", "30").person(t, "ana"); month.Total.Input != 1_001_167 {
		t.Errorf("thirty days: %+v", month)
	}

	_, stdout, _ := runCLIWith(context.Background(), "team", "usage")
	for _, want := range []string{"bia: not reported\n", "ana (2 of 3 machines report)", "unknown account  opus", "per account", "account 1  a@example.invalid", "1.2k", "per model"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the table does not say %q:\n%s", want, stdout)
		}
	}
	for _, days := range []string{"0", "91", "-1", "x"} {
		if code, _, _ := runCLIWith(context.Background(), "team", "usage", "--days", days); code != exitError {
			t.Errorf("--days %s: exit %d", days, code)
		}
	}
}

func TestARevokedMachineLeavesItsUsageAndNoSessions(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	laptop := ofPerson("ana", seen("laptop", time.Minute, 1))
	h.seedMembers(t, laptop, seen("bia", time.Minute, 2))
	h.reported(t, laptop, 0, used(1, "opus", 100))
	mustRun(t, "team", "revoke", "laptop", "--keep-badges")

	if ana := teamUsageJSON(t).person(t, "ana"); usedBy(ana) != "1 opus 100" || ana.Machines != 0 || ana.Reporting != 0 {
		t.Errorf("ana after the revocation: %+v", ana)
	}
	file, err := h.reports().Read()
	if err != nil || len(file.Members[laptop.ID].Sessions) != 0 {
		t.Errorf("sessions left behind: %+v, %v", file, err)
	}
}

func TestTeamUsageWithNobodyToShow(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	if code, stdout, stderr := runCLIWith(context.Background(), "team", "usage"); code != exitNothing || stdout != "" {
		t.Errorf("exit %d, %q: %s", code, stdout, stderr)
	}
	// Alone, but counting: a report of one, and of zero -- which was counted.
	mustRun(t, "report-usage", "on")
	if me := teamUsageJSON(t).person(t, "me"); !me.Reported || me.Total == nil || me.Total.Total() != 0 {
		t.Errorf("me, counting: %+v", me)
	}
}

func TestShortCount(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1k", 1234: "1.2k", 999_949: "999.9k", 999_950: "1M", 12_300_000: "12.3M", 4_000_000_000: "4G", 9_000_000_000_000_000: "9000T"} {
		if got := shortCount(n); got != want {
			t.Errorf("%d = %q, want %q", n, got, want)
		}
	}
}
