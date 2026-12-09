package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeInhibit writes a stand-in for systemd-inhibit: it records its arguments
// and then, like the real one running `cat`, lives until its stdin closes.
func fakeInhibit(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	path := filepath.Join(dir, "fake-systemd-inhibit")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> " + args + "\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	return path, args
}

func TestTheSleepBlockerHoldsOneLockUntilReleased(t *testing.T) {
	command, argsFile := fakeInhibit(t, "exec cat")
	b := &SleepBlocker{Command: command}
	if err := b.Hold("2 members hold badges"); err != nil {
		t.Fatal(err)
	}
	// Holding again must not take a second lock.
	if err := b.Hold("2 members hold badges"); err != nil {
		t.Fatal(err)
	}
	if !b.Held() {
		t.Fatal("not held after Hold")
	}
	raw, _ := os.ReadFile(argsFile)
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	want := []string{"--what=sleep", "--who=kyomeid", "--why=2 members hold badges", "--mode=block", "cat"}
	if strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("systemd-inhibit ran with %q, want %q (once)", args, want)
	}

	if err := b.Release(); err != nil {
		t.Fatal(err)
	}
	if b.Held() {
		t.Error("held after Release")
	}
	if err := b.Release(); err != nil {
		t.Errorf("a second Release: %v", err)
	}
}

func TestTheSleepBlockerReportsARefusedLock(t *testing.T) {
	command, _ := fakeInhibit(t, "echo 'Failed to inhibit: Access denied' >&2; exit 1")
	b := &SleepBlocker{Command: command}
	err := b.Hold("x")
	if err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Errorf("err = %v, want logind's refusal in it", err)
	}
	if b.Held() {
		t.Error("held after a refused lock")
	}
	missing := &SleepBlocker{Command: filepath.Join(t.TempDir(), "absent")}
	if err := missing.Hold("x"); err == nil {
		t.Error("a missing systemd-inhibit held the lock")
	}
}

// A lock whose process died -- logind restarted, someone killed it -- is not
// held any more, and the next Hold takes a new one.
func TestTheSleepBlockerNoticesALostLock(t *testing.T) {
	command, argsFile := fakeInhibit(t, "exec cat")
	b := &SleepBlocker{Command: command}
	if err := b.Hold("x"); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	_ = b.cmd.Process.Kill()
	b.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for b.Held() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if b.Held() {
		t.Fatal("still held after its process was killed")
	}
	if err := b.Hold("x"); err != nil || !b.Held() {
		t.Fatalf("holding again: %v, held=%v", err, b.Held())
	}
	raw, _ := os.ReadFile(argsFile)
	if n := strings.Count(string(raw), "--mode=block"); n != 2 {
		t.Errorf("systemd-inhibit ran %d times, want 2", n)
	}
	_ = b.Release()
}

func TestLingerIsReadFromSystemdsMarker(t *testing.T) {
	root := t.TempDir()
	if _, known := LingerEnabled(root, "ana"); known {
		t.Error("linger known on a root without systemd")
	}
	_ = os.MkdirAll(filepath.Join(root, "run", "systemd", "system"), 0o755)
	if enabled, known := LingerEnabled(root, "ana"); enabled || !known {
		t.Errorf("no marker: enabled=%v known=%v, want false, true", enabled, known)
	}
	_ = os.MkdirAll(filepath.Join(root, "var", "lib", "systemd", "linger"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "var", "lib", "systemd", "linger", "ana"), nil, 0o644)
	if enabled, known := LingerEnabled(root, "ana"); !enabled || !known {
		t.Errorf("with the marker: enabled=%v known=%v, want true, true", enabled, known)
	}
}

func TestTheInstanceIDIsMadeOnceAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "instance")
	first, err := InstanceID(path)
	if err != nil || len(first) != 32 {
		t.Fatalf("instance id = %q, %v", first, err)
	}
	second, err := InstanceID(path)
	if err != nil || second != first {
		t.Errorf("a second read = %q, %v; want the same id", second, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("instance file mode %o, want 0600", info.Mode().Perm())
	}
	// A damaged file is not silently replaced by a new identity.
	_ = os.WriteFile(path, []byte("short\n"), 0o600)
	if _, err := InstanceID(path); err == nil {
		t.Error("a damaged instance file was accepted")
	}
}
