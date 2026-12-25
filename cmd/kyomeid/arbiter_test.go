package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var (
	builtOnce sync.Once
	builtPath string
	builtErr  error
)

// TestMain removes the binary the tests built.
func TestMain(m *testing.M) {
	code := m.Run()
	if builtPath != "" {
		_ = os.RemoveAll(filepath.Dir(builtPath))
	}
	os.Exit(code)
}

// kyomeidBinary builds this command once per test run: two coordinators are
// two processes, each with its own state directory.
func kyomeidBinary(t *testing.T) string {
	t.Helper()
	builtOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kyomeid-bin-")
		if err != nil {
			builtErr = err

			return
		}
		builtPath = filepath.Join(dir, "kyomeid")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, "go", "build", "-o", builtPath, ".").CombinedOutput()
		if err != nil {
			builtErr = errors.New(string(out))
		}
	})
	if builtErr != nil {
		t.Fatalf("building kyomeid: %v", builtErr)
	}

	return builtPath
}

// machine is one coordinator's environment: its own vault and state.
func machine(t *testing.T) []string {
	t.Helper()
	root := t.TempDir()

	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + filepath.Join(root, "home"),
		"XDG_DATA_HOME=" + filepath.Join(root, "data"),
		"XDG_CONFIG_HOME=" + filepath.Join(root, "config"),
		"XDG_STATE_HOME=" + filepath.Join(root, "state"),
		"KYOMEI_VAULT=" + filepath.Join(root, "data", "v.json"),
		"KYOMEI_KEY=" + filepath.Join(root, "config", "k"),
	}
}

func runKyomeid(t *testing.T, env []string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, kyomeidBinary(t), args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}

	return stdout.String(), stderr.String(), code
}

func arbiterKeyOf(t *testing.T, env []string) string {
	t.Helper()
	out, errOut, code := runKyomeid(t, env, "arbiter-key")
	if code != 0 {
		t.Fatalf("arbiter-key exit %d: %s", code, errOut)
	}

	return strings.TrimSpace(out)
}

// startArbiter runs arbiter/worker.js under node admitting keys.
func startArbiter(t *testing.T, keys ...string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("the arbiter tests run arbiter/worker.js under node, which is not on PATH: %v", err)
	}
	_, here, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(here), "..", "..", "arbiter", "dev.mjs")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, node, script, "--keys", strings.Join(keys, ","))
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait(); cancel() })
	line := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		if s.Scan() {
			line <- s.Text()
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	select {
	case l := <-line:
		return strings.TrimPrefix(l, "listening ")
	case <-time.After(10 * time.Second):
		t.Fatal("the arbiter did not come up within 10 s")
	}

	return ""
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	return l.Addr().String()
}

// serving starts `kyomeid serve --arbiter` and waits until it answers.
func serving(t *testing.T, env []string, arbiter string) *exec.Cmd {
	t.Helper()
	addr := freeAddr(t)
	cmd := exec.Command(kyomeidBinary(t), "serve", "--listen", addr, "--arbiter", arbiter, "--inhibit-sleep=false", "--check-every", "1h")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := client.Get("http://" + addr + "/readyz"); err == nil {
			_ = resp.Body.Close()

			return cmd
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("kyomeid --arbiter did not come up")

	return nil
}

func TestC10ArbiterKeyPrintsTheSamePublicKeyEachTime(t *testing.T) {
	env := machine(t)
	first, second := arbiterKeyOf(t, env), arbiterKeyOf(t, env)
	if len(first) != 43 || first != second {
		t.Fatalf("keys %q and %q: want one 43-character base64url key", first, second)
	}
}

func TestC1TwoKyomeidOneServesTheOtherExits3(t *testing.T) {
	a, b := machine(t), machine(t)
	arbiter := startArbiter(t, arbiterKeyOf(t, a), arbiterKeyOf(t, b))
	first := serving(t, a, arbiter)

	_, errOut, code := runKyomeid(t, b, "serve", "--listen", freeAddr(t), "--arbiter", arbiter, "--inhibit-sleep=false")
	if code != exitBlocked || !strings.Contains(errOut, "another coordinator holds the renewal baton") {
		t.Fatalf("second: exit %d, stderr %s; want 3 and the held message", code, errOut)
	}

	// C6: a clean stop gives the baton back; the other takes it at once.
	_ = first.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- first.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("first did not stop cleanly: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first did not stop within 10 s")
	}
	serving(t, b, arbiter)
}

func TestC2AKeyTheArbiterDoesNotListExits1NamingIt(t *testing.T) {
	arbiter := startArbiter(t, arbiterKeyOf(t, machine(t)))
	_, errOut, code := runKyomeid(t, machine(t), "serve", "--listen", freeAddr(t), "--arbiter", arbiter, "--inhibit-sleep=false")
	if code != exitError || !strings.Contains(errOut, arbiter) || !strings.Contains(errOut, "key-not-allowed") {
		t.Fatalf("exit %d, stderr %s; want 1 naming %s and key-not-allowed", code, errOut, arbiter)
	}
}

func TestC12AnUnreachableArbiterExits1NamingIt(t *testing.T) {
	gone := "http://" + freeAddr(t)
	_, errOut, code := runKyomeid(t, machine(t), "serve", "--listen", freeAddr(t), "--arbiter", gone, "--inhibit-sleep=false")
	if code != exitError || !strings.Contains(errOut, gone) {
		t.Fatalf("exit %d, stderr %s; want 1 naming %s", code, errOut, gone)
	}
}

func TestC18ABadTunnelURLExits1NamingTheFlagBeforeTheArbiter(t *testing.T) {
	// No arbiter at all: a refusal that named the arbiter would mean it was asked.
	gone := "http://" + freeAddr(t)
	for _, bad := range []string{"http://example.com", "https://h.example.dev#", "https://h.example.dev?", "https://h.example.dev:99999", "https://h.example.dev:0", "https://h.example.dev/p"} {
		_, errOut, code := runKyomeid(t, machine(t), "serve", "--listen", freeAddr(t), "--arbiter", gone, "--tunnel-url", bad, "--inhibit-sleep=false")
		if code != exitError || !strings.Contains(errOut, "--tunnel-url") || strings.Contains(errOut, gone) {
			t.Errorf("%s: exit %d, stderr %s; want 1 naming --tunnel-url and not the arbiter", bad, code, errOut)
		}
	}
	_, errOut, code := runKyomeid(t, machine(t), "serve", "--listen", freeAddr(t), "--tunnel-url", "https://r.example.dev", "--inhibit-sleep=false")
	if code != exitError || !strings.Contains(errOut, "--tunnel-url needs --arbiter") {
		t.Fatalf("without --arbiter: exit %d, stderr %s", code, errOut)
	}
}

// servingAt is serving with the holder's tunnel named: here, its own listen.
func servingAt(t *testing.T, env []string, arbiter string) string {
	t.Helper()
	addr := freeAddr(t)
	cmd := exec.Command(kyomeidBinary(t), "serve", "--listen", addr, "--arbiter", arbiter, "--tunnel-url", "http://"+addr, "--inhibit-sleep=false", "--check-every", "1h")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	client := &http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if resp, err := client.Get("http://" + addr + "/readyz"); err == nil {
			_ = resp.Body.Close()

			return addr
		}
	}
	t.Fatal("kyomeid did not come up")

	return ""
}

func TestC13AMemberReachesTheServingKyomeidThroughTheArbiter(t *testing.T) {
	a := machine(t)
	arbiter := startArbiter(t, arbiterKeyOf(t, a))
	servingAt(t, a, arbiter)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(arbiter + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"epoch":1`) {
		t.Fatalf("readyz through the arbiter: %d %s, want the holder's epoch 1", resp.StatusCode, body)
	}
}

func TestC23RosterPrintsTheHolderCoordinatorsAndMembers(t *testing.T) {
	a, b := machine(t), machine(t)
	keyA, keyB := arbiterKeyOf(t, a), arbiterKeyOf(t, b)
	arbiter := startArbiter(t, keyA, keyB)
	servingAt(t, a, arbiter)

	// b only asks: reading the roster does not make it online.
	for range 2 {
		if _, errOut, code := runKyomeid(t, b, "roster", "--arbiter", arbiter); code != 0 {
			t.Fatalf("roster exit %d: %s", code, errOut)
		}
	}
	out, errOut, code := runKyomeid(t, a, "roster", "--arbiter", arbiter)
	if code != 0 {
		t.Fatalf("roster exit %d: %s", code, errOut)
	}
	for _, want := range []string{"baton held by " + keyA, "epoch 1", "coordinator " + keyA + " online (this machine)"} {
		if !strings.Contains(out, want) {
			t.Errorf("roster output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, keyB) {
		t.Errorf("b, which never served, is in the roster:\n%s", out)
	}

	gone := "http://" + freeAddr(t)
	_, errOut, code = runKyomeid(t, b, "roster", "--arbiter", gone)
	if code != exitError || !strings.Contains(errOut, gone) {
		t.Fatalf("unreachable: exit %d, stderr %s; want 1 naming %s", code, errOut, gone)
	}
	_, errOut, code = runKyomeid(t, b, "roster")
	if code != exitError || !strings.Contains(errOut, "--arbiter") {
		t.Fatalf("no --arbiter: exit %d, stderr %s", code, errOut)
	}
}

func TestC25ATunnelURLOnTheArbitersHostExits1BeforeCallingIt(t *testing.T) {
	for _, c := range [][2]string{
		{"https://arbiter.example.dev", "https://arbiter.example.dev"},
		{"https://arbiter.example.dev/", "https://ARBITER.example.dev:8443"},
		{"http://127.0.0.1:7650", "http://127.0.0.1:7650/"},
	} {
		_, errOut, code := runKyomeid(t, machine(t), "serve", "--listen", freeAddr(t), "--arbiter", c[0], "--tunnel-url", c[1], "--inhibit-sleep=false")
		if code != exitError || !strings.Contains(errOut, "--tunnel-url") || !strings.Contains(errOut, "arbiter itself") {
			t.Errorf("--arbiter %s --tunnel-url %s: exit %d, stderr %s; want 1 naming --tunnel-url", c[0], c[1], code, errOut)
		}
	}
}
