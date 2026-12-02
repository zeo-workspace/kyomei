package platform

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listenTray stands in for zeo-systray: a datagram socket in a temp dir.
func listenTray(t *testing.T) (string, *net.UnixConn) {
	t.Helper()
	// Not t.TempDir(): its name repeats the test's, and under an ebuild's
	// TMPDIR (/var/tmp/portage/<cat>/<pf>/temp) the socket path passes the
	// 108-byte sun_path limit and bind fails with EINVAL -- found 2026-12-02
	// running the 0.4.0 ebuild's tests. A short-named directory keeps it far
	// below the limit.
	dir, err := os.MkdirTemp("", "ky")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "tray.sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return path, conn
}

// fakeNotifySend writes a notify-send stand-in that records its arguments,
// one per line, into the returned file.
func fakeNotifySend(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	script := filepath.Join(dir, "notify-send")
	body := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > '" + out + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}

	return script, out
}

func TestTheTrayGetsOneDatagramAndNoEmail(t *testing.T) {
	socket, tray := listenTray(t)
	script, out := fakeNotifySend(t)
	n := &DesktopNotifier{Socket: socket, NotifySend: script}

	via, err := n.NotifyNeedsLogin(context.Background(), LoginNotice{Account: 2, Alias: "work", Reason: ReasonRefused})
	if err != nil || via != "tray" {
		t.Fatalf("via %q, err %v", via, err)
	}
	_ = tray.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	size, err := tray.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	// The contract with zeo-systray: its tests/fixtures/account-needs-login.json
	// is this file, byte for byte, and its protocol tests parse it.
	fixture, err := os.ReadFile(filepath.Join("testdata", "account-needs-login.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:size]) != strings.TrimSpace(string(fixture)) {
		t.Errorf("datagram %s differs from the shared fixture %s", buf[:size], fixture)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(buf[:size], &got); err != nil {
		t.Fatalf("%s: %v", buf[:size], err)
	}
	want := map[string]any{"number": float64(2), "alias": "work", "reason": "refused"}
	for k, v := range want {
		if got["account_needs_login"][k] != v {
			t.Errorf("datagram %s: %s = %v, want %v", buf[:size], k, got["account_needs_login"][k], v)
		}
	}
	if len(got) != 1 || len(got["account_needs_login"]) != 3 {
		t.Errorf("datagram carries more than the notice: %s", buf[:size])
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("notify-send ran although the tray took the notice")
	}
}

func TestWithoutTheTrayNotifySendRunsWithAnArgsList(t *testing.T) {
	script, out := fakeNotifySend(t)
	n := &DesktopNotifier{Socket: filepath.Join(t.TempDir(), "absent.sock"), NotifySend: script}

	via, err := n.NotifyNeedsLogin(context.Background(), LoginNotice{Account: 3, Alias: "a'; rm -rf ~ #", Reason: ReasonRenewalFailing})
	if err != nil || via != "notify-send" {
		t.Fatalf("via %q, err %v", via, err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(args) != 4 || args[0] != "--app-name=kyomei" || args[1] != "--urgency=critical" {
		t.Fatalf("args = %q", args)
	}
	if !strings.Contains(args[2], "Claude account 3") || !strings.Contains(args[2], "a'; rm -rf ~ #") {
		t.Errorf("summary = %q: the alias must arrive as one literal argument", args[2])
	}
}

func TestAnAliasThatLooksLikeAnEmailIsNotSent(t *testing.T) {
	socket, tray := listenTray(t)
	n := &DesktopNotifier{Socket: socket}
	if _, err := n.NotifyNeedsLogin(context.Background(), LoginNotice{Account: 1, Alias: "op@example.invalid", Reason: ReasonRefused}); err != nil {
		t.Fatal(err)
	}
	_ = tray.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	size, err := tray.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(buf[:size]), "@") || !strings.Contains(string(buf[:size]), `"alias":null`) {
		t.Errorf("datagram = %s", buf[:size])
	}
}

func TestNoChannelAtAllIsAnError(t *testing.T) {
	n := &DesktopNotifier{Socket: filepath.Join(t.TempDir(), "absent.sock"), NotifySend: filepath.Join(t.TempDir(), "absent")}
	if via, err := n.NotifyNeedsLogin(context.Background(), LoginNotice{Account: 1, Reason: ReasonRefused}); err == nil {
		t.Errorf("delivered via %q with no tray and no notify-send", via)
	}
}

func TestTheTraySocketIsUnderTheRuntimeDir(t *testing.T) {
	env := map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000"}
	n := NewDesktopNotifier(func(k string) string { return env[k] })
	if n.Socket != "/run/user/1000/zeo-systray.sock" || n.NotifySend != "notify-send" {
		t.Errorf("notifier = %+v", n)
	}
	if NewDesktopNotifier(func(string) string { return "" }).Socket != "" {
		t.Error("no XDG_RUNTIME_DIR must mean no socket, never a world-readable fallback")
	}
}
