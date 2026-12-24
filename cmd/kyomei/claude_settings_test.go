package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/sensor"
)

// fakeHook puts a kyomei-hook on PATH and answers its path.
func fakeHook(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kyomei-hook")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(path))

	return path
}

const ownSettings = `{
  "model": "opus",
  "env": {
    "ZED": "1",
    "ALPHA": "a && b <c>"
  },
  "hooks": {
    "StopFailure": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "my-own-hook >> log"
          }
        ]
      }
    ]
  },
  "x&y <z>": true,
  "big": 12345678901234567890
}
`

func settingsFile(t *testing.T, h *cliHost, content string) string {
	t.Helper()
	file := filepath.Join(h.configDir, "settings.json")
	if err := os.WriteFile(file, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}

	return file
}

func fileText(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func TestClaudeSettingsAddsItsTwoChoicesAndTakesThemBack(t *testing.T) {
	h := newCLIHost(t, false)
	hook := fakeHook(t)
	file := settingsFile(t, h, ownSettings)

	stderr := mustRun(t, "claude-settings", "--account-dialog=skip", "--report-failures=on")
	if !strings.Contains(stderr, "history") {
		t.Errorf("nothing about the history: %q", stderr)
	}
	got := fileText(t, file)
	for _, want := range []string{
		`"CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG": "1"`, `"command": "` + hook + ` stop-failure"`,
		`"matcher": "rate_limit|authentication_failed|oauth_org_not_allowed|account_on_hold|billing_error"`,
		`"my-own-hook >> log"`, `"a && b <c>"`, "12345678901234567890",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing from\n%s", want, got)
		}
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, %v", info.Mode().Perm(), err)
	}
	if code, _, _ := runCLI("claude-settings", "--account-dialog=skip", "--report-failures=on"); code != exitNothing {
		t.Errorf("the second time: exit %d, want %d", code, exitNothing)
	}
	if again := fileText(t, file); again != got {
		t.Errorf("the second time changed the file:\n%s", again)
	}

	_, stdout, _ := runCLI("claude-settings", "--json")
	var view claudeSettingsView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if view.AccountDialog != "skip" || view.ReportFailures != "on" || view.Changed || view.Path != file {
		t.Errorf("view = %+v", view)
	}

	mustRun(t, "claude-settings", "--account-dialog=ask", "--report-failures=off")
	if back := fileText(t, file); back != ownSettings {
		t.Errorf("taking both back left\n%s\nwant\n%s", back, ownSettings)
	}
}

func TestClaudeSettingsReplacesAHookOfAnOlderPath(t *testing.T) {
	h := newCLIHost(t, false)
	hook := fakeHook(t)
	old := `{"hooks":{"StopFailure":[{"hooks":[{"type":"command","command":"/old/kyomei-hook stop-failure"}]}]}}`
	file := settingsFile(t, h, old)
	mustRun(t, "claude-settings", "--report-failures=on")
	got := fileText(t, file)
	if strings.Contains(got, "/old/") || strings.Count(got, hook) != 1 {
		t.Errorf("settings are now\n%s", got)
	}
	mustRun(t, "claude-settings", "--report-failures=off")
	if got := fileText(t, file); got != "{}\n" {
		t.Errorf("off left %q", got)
	}
}

func TestClaudeSettingsKeepsOneOfItsOwnHooks(t *testing.T) {
	h := newCLIHost(t, false)
	hook := fakeHook(t)
	entry := func(path string) string {
		return `{"hooks":[{"type":"command","command":"` + path + ` stop-failure"}]}`
	}
	file := settingsFile(t, h, `{"hooks":{"StopFailure":[`+entry("/old/kyomei-hook")+`,`+entry(hook)+`]}}`)
	mustRun(t, "claude-settings", "--report-failures=on")
	if got := fileText(t, file); strings.Count(got, "stop-failure") != 1 || !strings.Contains(got, hook) {
		t.Errorf("settings are now\n%s", got)
	}
}

func TestClaudeSettingsCreatesAFileThatIsNotThere(t *testing.T) {
	h := newCLIHost(t, false)
	if _, stdout, _ := runCLI("claude-settings"); !strings.Contains(stdout, "ask") || !strings.Contains(stdout, "off") {
		t.Errorf("without a file it shows %q", stdout)
	}
	file := filepath.Join(h.configDir, "settings.json")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("showing the choices made the file (%v)", err)
	}
	mustRun(t, "claude-settings", "--account-dialog=skip")
	if got := fileText(t, file); !strings.Contains(got, accountDialogEnv) {
		t.Errorf("settings are %s", got)
	}
}

func TestClaudeSettingsRefusesWhatItCannotChangeSafely(t *testing.T) {
	h := newCLIHost(t, false)
	shared := settingsFile(t, h, ownSettings)
	project := h.jail(t, "web")
	if err := os.Symlink(shared, filepath.Join(project, "settings.json")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI("claude-settings", "--config-dir", project, "--account-dialog=skip")
	if code != exitError || !strings.Contains(stderr, shared) {
		t.Errorf("a link: exit %d, %s", code, stderr)
	}
	if code, stdout, _ := runCLI("claude-settings", "--config-dir", project); code != exitActed || !strings.Contains(stdout, "ask") {
		t.Errorf("showing a linked file: exit %d, %s", code, stdout)
	}
	t.Setenv("PATH", t.TempDir())
	if code, _, stderr := runCLI("claude-settings", "--report-failures=on"); code != exitError || !strings.Contains(stderr, "PATH") {
		t.Errorf("no kyomei-hook: exit %d, %s", code, stderr)
	}
	if got := fileText(t, shared); got != ownSettings {
		t.Errorf("a refusal changed the file:\n%s", got)
	}
	for _, broken := range []string{`{"env": {"A": 1},}`, `[]`, `{"env": []}`, `{} {}`, `{"a":1,"a":2}`} {
		settingsFile(t, h, broken)
		if code, _, _ := runCLI("claude-settings", "--account-dialog=skip"); code != exitError {
			t.Errorf("%s: exit %d", broken, code)
		}
		if got := fileText(t, shared); got != broken {
			t.Errorf("%s became %s", broken, got)
		}
	}
}

func TestAnAccountOnHoldReachesTheDesktopOnce(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	badge := filepath.Join(dir, ".credentials.json")
	notifier := &FakeNotifier{}
	tick := func(kind string) {
		past := time.Now().Add(-time.Minute)
		if err := os.Chtimes(badge, past, past); err != nil {
			t.Fatal(err)
		}
		input := strings.NewReader(`{"hook_event_name":"StopFailure","error":"` + kind + `"}`)
		if err := sensor.RecordStopFailure(input, dir, time.Now()); err != nil {
			t.Fatal(err)
		}
		var out, errs strings.Builder
		runWith(context.Background(), []string{"tick"}, &out, &errs, deps{secrets: testSecrets, notifier: notifier})
	}
	tick(sensor.RateLimit)
	if len(notifier.notices) != 0 {
		t.Fatalf("a full window was announced: %+v", notifier.notices)
	}
	tick(sensor.AccountOnHold)
	tick(sensor.AccountOnHold)
	if len(notifier.notices) != 1 || notifier.notices[0].Account != 1 || notifier.notices[0].Reason != platform.ReasonAccountBlocked {
		t.Errorf("notices = %+v", notifier.notices)
	}
}
