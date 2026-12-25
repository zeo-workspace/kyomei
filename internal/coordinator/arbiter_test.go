package coordinator

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// startArbiter runs arbiter/worker.js under node (arbiter/dev.mjs) admitting
// keys, and answers its base URL. node is required: a missing tool fails the
// gate, it does not skip it.
func startArbiter(t *testing.T, stateFile string, keys ...ed25519.PublicKey) (string, func()) {
	t.Helper()
	var extra []string
	if stateFile != "" {
		extra = []string{"--state", stateFile}
	}

	return startArbiterWith(t, extra, keys...)
}

// startArbiterWith is startArbiter passing extra to dev.mjs.
func startArbiterWith(t *testing.T, extra []string, keys ...ed25519.PublicKey) (string, func()) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("the arbiter tests run arbiter/worker.js under node, which is not on PATH: %v", err)
	}
	_, here, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(here), "..", "..", "arbiter", "dev.mjs")
	encoded := make([]string, len(keys))
	for i, k := range keys {
		encoded[i] = base64.RawURLEncoding.EncodeToString(k)
	}
	args := append([]string{script, "--keys", strings.Join(encoded, ",")}, extra...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, node, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		cancel()
	}
	t.Cleanup(stop)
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
		return strings.TrimPrefix(l, "listening "), stop
	case <-time.After(10 * time.Second):
		t.Fatal("the arbiter did not come up within 10 s")
	}

	return "", stop
}

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	return key
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func arbiterFor(url string, key ed25519.PrivateKey) *ArbiterBaton {
	return &ArbiterBaton{URL: url, Key: key, Client: &http.Client{Timeout: 5 * time.Second}}
}

func TestC1OneOfTwoCoordinatorsTakesTheArbitersBaton(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ctx := context.Background()

	lease, err := arbiterFor(url, a).Take(ctx, "a", time.Minute, time.Now())
	if err != nil {
		t.Fatalf("first take: %v", err)
	}
	if lease.Epoch != 1 {
		t.Errorf("epoch %d, want 1", lease.Epoch)
	}
	if _, err := arbiterFor(url, b).Take(ctx, "b", time.Minute, time.Now()); !errors.Is(err, ErrBatonHeld) {
		t.Fatalf("second take: %v, want ErrBatonHeld", err)
	}
}

func TestC2AKeyOutsideTheAllowlistIsRefusedNamingTheArbiter(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	_, err := arbiterFor(url, newKey(t)).Take(context.Background(), "x", time.Minute, time.Now())
	if !errors.Is(err, ErrArbiterRefused) || !strings.Contains(err.Error(), url) || !strings.Contains(err.Error(), "key-not-allowed") {
		t.Fatalf("err = %v, want ErrArbiterRefused naming %s and key-not-allowed", err, url)
	}
}

func rawPost(t *testing.T, url, path string, key ed25519.PrivateKey, signer ed25519.PrivateKey, body string) (int, string) {
	t.Helper()
	req, err := signedRequest(context.Background(), url, path, key, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if signer != nil {
		req.Header.Set("Kyomei-Signature", base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, signedMessage(path, []byte(body)))))
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)

	return resp.StatusCode, string(out)
}

func TestC3ABadSignatureAndAReplayAreRefused(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	body := `{"ts":` + strconv.FormatInt(time.Now().UnixMilli(), 10) + `,"ttlMs":60000}`

	if code, out := rawPost(t, url, "/v1/baton/take", a, b, body); code != 401 || !strings.Contains(out, "bad-signature") {
		t.Errorf("signed by another key: %d %s, want 401 bad-signature", code, out)
	}
	if code, out := rawPost(t, url, "/v1/baton/take", a, nil, body); code != 200 {
		t.Fatalf("first: %d %s", code, out)
	}
	if code, out := rawPost(t, url, "/v1/baton/take", a, nil, body); code != 401 || !strings.Contains(out, "replayed") {
		t.Errorf("replay: %d %s, want 401 replayed", code, out)
	}
	// A take signed for /take cannot be replayed against /release.
	if code, out := rawPost(t, url, "/v1/baton/release", a, nil, body); code != 401 && code != 400 {
		t.Errorf("cross-path: %d %s, want a refusal", code, out)
	}
}

func TestC4TakingSetsTheEpochAboveTheFloor(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ctx := context.Background()
	ab := arbiterFor(url, a)
	ab.Floor = func() (uint64, error) { return 41, nil }
	lease, err := ab.Take(ctx, "a", time.Minute, time.Now())
	if err != nil || lease.Epoch != 42 {
		t.Fatalf("lease %+v err %v, want epoch 42", lease, err)
	}
	if err := ab.Release(ctx, lease); err != nil {
		t.Fatal(err)
	}
	bb := arbiterFor(url, b)
	bb.Floor = func() (uint64, error) { return 3, nil }
	lease, err = bb.Take(ctx, "b", time.Minute, time.Now())
	if err != nil || lease.Epoch != 43 {
		t.Fatalf("lease %+v err %v, want epoch 43: never below the arbiter's", lease, err)
	}
}

func TestC5ACrashedHolderTakesItBackAndAnotherWaitsForTheLease(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ctx := context.Background()
	first, err := arbiterFor(url, a).Take(ctx, "a", 1500*time.Millisecond, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Same key, new process: no release in between.
	again, err := arbiterFor(url, a).Take(ctx, "a", 1500*time.Millisecond, time.Now())
	if err != nil || again.Epoch != first.Epoch+1 {
		t.Fatalf("restart: %+v %v", again, err)
	}
	if _, err := arbiterFor(url, b).Take(ctx, "b", time.Minute, time.Now()); !errors.Is(err, ErrBatonHeld) {
		t.Fatalf("before the lease ends: %v, want held", err)
	}
	time.Sleep(1700 * time.Millisecond)
	other, err := arbiterFor(url, b).Take(ctx, "b", time.Minute, time.Now())
	if err != nil || other.Epoch != again.Epoch+1 {
		t.Fatalf("after the lease: %+v %v", other, err)
	}
}

func TestC6AReleasedBatonIsFreeAtOnce(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ctx := context.Background()
	lease, err := arbiterFor(url, a).Take(ctx, "a", time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := arbiterFor(url, a).Release(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if _, err := arbiterFor(url, b).Take(ctx, "b", time.Minute, time.Now()); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestC7ARefreshAfterTheBatonWasTakenIsLost(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ctx := context.Background()
	ab := arbiterFor(url, a)
	lease, err := ab.Take(ctx, "a", time.Second, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := arbiterFor(url, b).Take(ctx, "b", time.Minute, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := ab.Refresh(ctx, lease, time.Minute, time.Now()); !errors.Is(err, ErrBatonLost) {
		t.Fatalf("refresh: %v, want ErrBatonLost", err)
	}
	// An expired lease nobody took is still the holder's to extend.
	c := newKey(t)
	url2, _ := startArbiter(t, "", pub(c))
	cb := arbiterFor(url2, c)
	lc, err := cb.Take(ctx, "c", time.Second, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := cb.Refresh(ctx, lc, time.Minute, time.Now()); err != nil {
		t.Fatalf("refresh of an expired, untaken lease: %v", err)
	}
}

func TestC8AnArbiterThatStopsAnsweringStopsRenewalBeforeTheLeaseEnds(t *testing.T) {
	a := newKey(t)
	url, stop := startArbiter(t, "", pub(a))
	s := newTestServerForBaton(t, arbiterFor(url, a))
	sent := time.Now()
	s.Now = func() time.Time { return sent }
	if _, err := s.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The lease is counted from this side's send time, not the arbiter's.
	if got := s.lease.Load().ExpiresAt; !got.Equal(sent.Add(s.leaseFor())) {
		t.Errorf("lease ends %v, want send time + lease %v", got, sent.Add(s.leaseFor()))
	}
	stop()
	s.refreshBaton(context.Background(), sent.Add(time.Minute))
	end := sent.Add(s.leaseFor())
	if s.mayRenew(end.Add(-29 * time.Second)) {
		t.Error("still renewing 29 s before the lease ends with the arbiter gone")
	}
	if !s.mayRenew(sent.Add(time.Second)) {
		t.Error("not renewing right after taking the baton")
	}
}

func TestC9TheArbiterCapsTheLeaseAndNamesABadField(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	now := time.Now()
	lease, err := arbiterFor(url, a).Take(context.Background(), "a", time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(10 * time.Minute); !lease.ExpiresAt.Equal(want) {
		t.Errorf("lease ends %v, want %v (10 min cap)", lease.ExpiresAt, want)
	}
	body := `{"ts":` + strconv.FormatInt(time.Now().UnixMilli(), 10) + `,"ttlMs":"long"}`
	if code, out := rawPost(t, url, "/v1/baton/take", a, nil, body); code != 400 || !strings.Contains(out, "ttlMs") {
		t.Errorf("bad ttlMs: %d %s, want 400 naming ttlMs", code, out)
	}
}

func TestC11AnUnknownStoredFormatIsRefused(t *testing.T) {
	a := newKey(t)
	state := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(state, []byte(`{"format":2,"epoch":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	url, _ := startArbiter(t, state, pub(a))
	_, err := arbiterFor(url, a).Take(context.Background(), "a", time.Minute, time.Now())
	if err == nil || !strings.Contains(err.Error(), "unknown-format") {
		t.Fatalf("err = %v, want unknown-format", err)
	}
	// Refused again: the foreign state was not overwritten.
	_, err = arbiterFor(url, a).Take(context.Background(), "a", time.Minute, time.Now())
	if err == nil || !strings.Contains(err.Error(), "unknown-format") {
		t.Fatalf("second take: %v, want unknown-format again", err)
	}
}

// newTestServerForBaton is a served coordinator whose baton is baton, the
// vault one given back first.
func newTestServerForBaton(t *testing.T, baton *ArbiterBaton) *Server {
	t.Helper()
	s := newServed(t)
	if err := s.server.ReleaseBaton(context.Background()); err != nil {
		t.Fatal(err)
	}
	baton.Store = s.f.keyring.Store
	s.server.Baton, s.server.Holder, s.server.LeaseFor = baton, "arbitered", 2*time.Minute

	return s.server
}

func TestC4TheCoordinatorRecordsTheArbitersEpochInItsVault(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	s := newTestServerForBaton(t, arbiterFor(url, a))
	before, _ := s.Keyring.Store.Read()
	epoch, err := s.TakeRole(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	after, _ := s.Keyring.Store.Read()
	if epoch != before.Epoch+1 || after.Epoch != epoch {
		t.Fatalf("vault epoch %d -> %d, role epoch %d; want the role one above and recorded", before.Epoch, after.Epoch, epoch)
	}
}

func TestC4AnEpochPastTheLargestExactIntegerIsRefused(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	body := `{"ts":` + strconv.FormatInt(time.Now().UnixMilli(), 10) + `,"ttlMs":1000,"floor":9007199254740991}`
	if code, out := rawPost(t, url, "/v1/baton/take", a, nil, body); code != 400 || !strings.Contains(out, "floor") {
		t.Fatalf("floor 2^53-1: %d %s, want 400 naming floor", code, out)
	}
}

// TestArbiterWorkerUnderNode runs arbiter/worker.test.mjs: the Durable Object
// driven directly, with bodies that never end or never stop growing -- which
// dev.mjs, buffering each body, cannot send.
func TestArbiterWorkerUnderNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("arbiter/worker.test.mjs runs under node, which is not on PATH: %v", err)
	}
	_, here, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(here), "..", "..", "arbiter")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "--test", filepath.Join(dir, "worker.test.mjs"), filepath.Join(dir, "succession.test.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test %s: %v\n%s", dir, err, out)
	}
}
