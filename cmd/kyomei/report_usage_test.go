package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
)

// answered adds a synthetic answer to a folder's transcript, as Claude Code
// writes it.
func answered(t *testing.T, dir, id, model string, at time.Time, input int64) {
	t.Helper()
	path := filepath.Join(dir, "projects", "-synthetic", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := fmt.Fprintf(file, `{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":%q,"content":[{"type":"text","text":"PRIVATE"}],"usage":{"input_tokens":%d,"output_tokens":1}}}`+"\n",
		at.UTC().Format(time.RFC3339Nano), id, model, input); err != nil {
		t.Fatal(err)
	}
}

func teamUsageJSON(t *testing.T, args ...string) teamUsageView {
	t.Helper()
	code, stdout, stderr := runCLIWith(context.Background(), append([]string{"team", "usage", "--json"}, args...)...)
	if code != exitActed {
		t.Fatalf("team usage exit %d: %s", code, stderr)
	}
	var view teamUsageView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}

	return view
}

func (v teamUsageView) person(t *testing.T, name string) personUsage {
	t.Helper()
	for _, p := range v.People {
		if p.Person == name {
			return p
		}
	}
	t.Fatalf("%q is not in %+v", name, v.People)

	return personUsage{}
}

// usedBy writes a person's rows as "account model input".
func usedBy(p personUsage) string {
	var rows []string
	for _, row := range p.Usage {
		rows = append(rows, fmt.Sprint(row.Account, " ", row.Model, " ", row.Input))
	}

	return strings.Join(rows, ", ")
}

func TestReportUsageIsOffUntilTurnedOnHere(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	status := func() bool {
		t.Helper()
		_, stdout, stderr := r.cli(context.Background(), "status", "--json")
		var view statusView
		if err := json.Unmarshal([]byte(stdout), &view); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}

		return view.ReportUsage
	}
	if _, stdout, _ := r.cli(context.Background(), "report-usage"); stdout != "off\n" || status() {
		t.Errorf("before anybody chose: %q, status %v", stdout, status())
	}
	if code, _, _ := r.cli(context.Background(), "report-usage", "off"); code != exitNothing {
		t.Errorf("off again: exit %d", code)
	}
	code, stdout, stderr := r.cli(context.Background(), "report-usage", "on")
	if code != exitActed || !strings.HasPrefix(stdout, "on\tsince ") || !strings.Contains(stderr, "never a text") || !status() {
		t.Errorf("on: exit %d, %q, status %v\n%s", code, stdout, status(), stderr)
	}
	if code, _, _ := r.cli(context.Background(), "report-usage", "on"); code != exitNothing {
		t.Errorf("on again: exit %d", code)
	}
	if code, _, _ := r.cli(context.Background(), "report-usage", "maybe"); code != exitError {
		t.Errorf("maybe: exit %d", code)
	}
	if code, stdout, _ := r.cli(context.Background(), "report-usage", "off", "--json"); code != exitActed || !strings.Contains(stdout, `"reportUsage": false`) || status() {
		t.Errorf("off: exit %d, %s", code, stdout)
	}

	// The choice is for one team: joining another asks again.
	r.cli(context.Background(), "report-usage", "on")
	code, _, stderr = r.cli(context.Background(), "join", r.url, "--name", "ana-again", "--force")
	if code != exitActed {
		t.Fatalf("join --force exit %d: %s", code, stderr)
	}
	if status() {
		t.Error("another membership inherited the choice")
	}
}

// What a member's watch says: its sessions always, its usage only once turned
// on, only from then on, and only of the team's folders.
func TestAWatchReportsSessionsAlwaysAndUsageOnlyWhenTurnedOn(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	own := filepath.Join(t.TempDir(), "own")
	r.cli(context.Background(), "deliver", "1", "--config-dir", own)
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	r.sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 1, ConfigDir: r.jail}, {PID: 2, ConfigDir: r.jail + "/"}, {PID: 3, ConfigDir: own}, {PID: 4, ConfigDir: "/elsewhere"}}
	}
	watch := func(what string, until func() bool) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); r.cli(ctx, "pull", "--watch") }()
		defer func() { cancel(); <-done }()
		waitFor(t, what, until)
	}

	answered(t, r.jail, "before", "claude-opus-5-6", time.Now(), 1000)
	watch("the sessions to arrive", func() bool { return r.keyring.ReportedSessions(time.Now())[1] == 2 })
	if ana := teamUsageJSON(t).person(t, "ana"); ana.Reported || ana.Total != nil || ana.Machines != 1 {
		t.Errorf("with report-usage off: %+v", ana)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".local", "state", "kyomei", "usage-count.json")); !os.IsNotExist(err) {
		t.Errorf("transcripts were counted with report-usage off: %v", err)
	}

	if code, _, stderr := r.cli(context.Background(), "report-usage", "on"); code != exitActed {
		t.Fatalf("report-usage on exit %d: %s", code, stderr)
	}
	answered(t, r.jail, "m1", "claude-opus-5-6", time.Now(), 40)
	answered(t, r.jail, "m1", "claude-opus-5-6", time.Now(), 40)
	answered(t, own, "m2", "claude-haiku-5-5", time.Now(), 7)
	watch("the usage to arrive", func() bool { return teamUsageJSON(t).person(t, "ana").Total != nil })
	view := teamUsageJSON(t)
	if ana := view.person(t, "ana"); usedBy(ana) != "1 claude-opus-5-6 40" || ana.Reporting != 1 {
		t.Errorf("ana's usage: %+v", ana)
	}
	// In this rig the member's own keyring is the coordinator's, so its own
	// folder is the operator's -- and is not in ana's report.
	if me := view.person(t, "me"); usedBy(me) != "1 claude-haiku-5-5 7" {
		t.Errorf("me: %+v", me)
	}
	raw, err := os.ReadFile(r.keyring.Reports.Path)
	if err != nil || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), r.jail) {
		t.Errorf("the coordinator was told more than numbers (%v): %s", err, raw)
	}
}

// The account of a line is the one the folder held when it was written, noted
// by the very command that changed it.
func TestUsageFollowsTheFolderFromAccountToAccount(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	answered(t, dir, "own login", "x", time.Now(), 5000)
	mustRun(t, "report-usage", "on")
	answered(t, dir, "still its owner's", "x", time.Now(), 5000)
	mustRun(t, "deliver", "1", "--config-dir", dir)
	answered(t, dir, "m1", "x", time.Now(), 10)
	mustRun(t, "deliver", "2", "--config-dir", dir)
	answered(t, dir, "m2", "x", time.Now(), 200)

	moved := filepath.Join(h.root, "projects", "moved")
	if err := os.Rename(filepath.Dir(dir), moved); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "move-dir", filepath.Dir(dir), moved, "--apply")
	dir = filepath.Join(moved, "claude")
	answered(t, dir, "m3", "x", time.Now(), 3000)
	if me := teamUsageJSON(t).person(t, "me"); usedBy(me) != "2 x 3200, 1 x 10" {
		t.Errorf("me: %s", usedBy(me))
	}
	mustRun(t, "forget", "--config-dir", dir)
	answered(t, dir, "m4", "x", time.Now(), 5000)
	if me := teamUsageJSON(t).person(t, "me"); usedBy(me) != "2 x 3200, 1 x 10" {
		t.Errorf("after the folder was given back: %s", usedBy(me))
	}
}

func TestADamagedChoiceCountsNothingAndStopsNoCommand(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	mustRun(t, "report-usage", "on")
	if err := os.WriteFile(filepath.Join(h.root, "data", "usage-report.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stderr := mustRun(t, "list"); !strings.Contains(stderr, "nothing is counted") {
		t.Errorf("list does not say why the count stopped: %s", stderr)
	}
	if code, _, _ := runCLIWith(context.Background(), "report-usage", "on"); code != exitError {
		t.Errorf("report-usage on wrote over a damaged file: exit %d", code)
	}
}

func rowsOf(n int, account int) []mesh.ModelUsage {
	rows := make([]mesh.ModelUsage, n)
	for i := range rows {
		rows[i] = mesh.ModelUsage{Account: account, Model: fmt.Sprintf("model-%02d", i), Tokens: mesh.Tokens{Input: int64(i + 1)}}
	}

	return rows
}
