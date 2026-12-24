package sensor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func TestAStopFailureLeavesOnlyItsNameAndTime(t *testing.T) {
	dir := t.TempDir()
	input := `{"hook_event_name":"StopFailure","error":"rate_limit","error_details":"private detail","last_assistant_message":"private text"}`
	if err := RecordStopFailure(strings.NewReader(input), dir, at); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, markerName))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"kind":"rate_limit","at":"2026-12-24T12:00:00Z"}`; string(raw) != want {
		t.Errorf("marker = %s, want %s", raw, want)
	}
	if got, ok := TakeFailure(dir, at); !ok || got.Kind != RateLimit || !got.At.Equal(at) {
		t.Errorf("TakeFailure = %+v, %v", got, ok)
	}
	if _, ok := TakeFailure(dir, at); ok {
		t.Error("a marker was taken twice")
	}
}

func TestOnlyAnAccountsFailureIsRecorded(t *testing.T) {
	for _, input := range []string{
		`{"hook_event_name":"StopFailure","error":"server_error"}`,
		`{"hook_event_name":"Stop","error":"rate_limit"}`,
		`{"hook_event_name":"StopFailure"}`,
	} {
		dir := t.TempDir()
		if err := RecordStopFailure(strings.NewReader(input), dir, at); err != nil {
			t.Errorf("%s: %v", input, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s left %v", input, entries)
		}
	}
	err := RecordStopFailure(strings.NewReader(`secret words`), t.TempDir(), at)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("a broken input answered %v", err)
	}
}

// A jailed session can write anything where the marker goes.
func TestAMarkerIsUntrustedInput(t *testing.T) {
	for name, content := range map[string]string{
		"unknown kind": `{"kind":"please_swap","at":"2026-12-24T11:59:00Z"}`,
		"the future":   `{"kind":"rate_limit","at":"2026-12-25T12:00:00Z"}`,
		"not json":     `rate_limit`,
		"too large":    `{"kind":"rate_limit","at":"2026-12-24T11:59:00Z"}` + strings.Repeat(" ", maxMarker),
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, markerName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, ok := TakeFailure(dir, at); ok {
			t.Errorf("%s: taken as %+v", name, got)
		}
		if _, err := os.Lstat(filepath.Join(dir, markerName)); !os.IsNotExist(err) {
			t.Errorf("%s: the marker stayed", name)
		}
	}
}

func TestALinkedMarkerIsNeitherReadNorWrittenThrough(t *testing.T) {
	dir := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "file")
	content := `{"kind":"rate_limit","at":"2026-12-24T11:59:00Z"}`
	if err := os.WriteFile(elsewhere, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, markerName)); err != nil {
		t.Fatal(err)
	}
	input := `{"hook_event_name":"StopFailure","error":"billing_error"}`
	if err := RecordStopFailure(strings.NewReader(input), dir, at); err == nil {
		t.Error("the hook wrote where a link stands")
	}
	if got, ok := TakeFailure(dir, at); ok {
		t.Errorf("a link was read: %+v", got)
	}
	if raw, err := os.ReadFile(elsewhere); err != nil || string(raw) != content {
		t.Errorf("the linked file is now %q (%v)", raw, err)
	}
}
