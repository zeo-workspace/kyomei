package kyomei_test

// Story 003, task 5.1 -- the child half of fakeClaudeSession: Claude Code's
// lock protocol and one MCP renewal per cycle (briefing 13 §5.1, R8.2).
//
// Written independently of internal/platform on purpose. The writer stands in
// for Claude Code, so it must not share code with the switch it contends
// with: a bug in platform.AcquireAll or platform.WriteFileAtomic copied into
// the writer would agree with itself and hide.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

// Claude Code's own numbers (briefing 13 §5.1): staleness 60/60/10 s, a touch
// every 5 s while held, about 9 s per lock before giving up, and 250-500 ms of
// jitter between attempts.
const (
	fakeWriterStaleOuter  = 60 * time.Second
	fakeWriterStaleConfig = 10 * time.Second
	fakeWriterTouchEvery  = 5 * time.Second
	fakeWriterLockTimeout = 9 * time.Second
	fakeWriterJitterMin   = 250 * time.Millisecond
	fakeWriterJitterSpan  = 250 * time.Millisecond

	// fakeWriterIdleMin and fakeWriterIdleSpan pace the cycles: 50-150 ms
	// apart. Claude Code renews far less often; a writer that rarely writes
	// never contends with a hundred switches that take seconds, and proves
	// nothing (tasks.md, Task 5 risks).
	fakeWriterIdleMin  = 50 * time.Millisecond
	fakeWriterIdleSpan = 100 * time.Millisecond

	// fakeWriterRenewalLifetime is how far a renewal pushes expiresAt: one
	// hour in milliseconds, the interval MCP tokens renew at (I-1).
	fakeWriterRenewalLifetime = 3_600_000
)

// TestFakeClaudeSessionHelper is the child. It does nothing in an ordinary run
// -- a plain return, not a skip, so it adds no SKIP line to the suite -- and
// acts only when startFakeClaudeSession re-executes the binary with the
// sandbox directory in fakeClaudeSessionDirVar.
func TestFakeClaudeSessionHelper(t *testing.T) {
	dir := os.Getenv(fakeClaudeSessionDirVar)
	if dir == "" {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go fakeWriterStopOnEOF(os.Stdin, cancel)

	w := &fakeWriter{dir: filepath.Clean(dir), out: json.NewEncoder(os.Stdout)}
	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}
}

// fakeWriterStopOnEOF cancels when stdin ends. EOF and a read error mean the
// same thing here -- the parent closed the pipe or died -- so either stops the
// writer.
func fakeWriterStopOnEOF(stdin io.Reader, cancel context.CancelFunc) {
	buf := make([]byte, 64)
	for {
		if _, err := stdin.Read(buf); err != nil {
			cancel()

			return
		}
	}
}

// fakeWriter is one emulated Claude Code session over a CLAUDE_CONFIG_DIR.
type fakeWriter struct {
	dir string
	out *json.Encoder
}

// run loops until ctx ends: the three locks, one renewal, release in reverse,
// then an idle spent reading.
func (w *fakeWriter) run(ctx context.Context) error {
	for cycle := 0; ; cycle++ {
		release, err := w.acquire(ctx)
		if err != nil {
			return err
		}
		if release == nil {
			return nil
		}
		if err := errors.Join(w.renew(cycle), release()); err != nil {
			return err
		}

		if live, err := w.idle(ctx, fakeWriterIdleMin+randomBelow(fakeWriterIdleSpan)); err != nil || !live {
			return err
		}
	}
}

// idle reads the credential file back to back, without locks, for d: Claude
// Code reads its credentials before every request without locking, and a
// reader that looks only now and then would miss an in-place write's
// truncated instant, which lasts microseconds. It reports false once ctx ends.
func (w *fakeWriter) idle(ctx context.Context, d time.Duration) (bool, error) {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); {
		if ctx.Err() != nil {
			return false, nil
		}
		if _, err := w.read(); err != nil {
			return false, err
		}
		if err := w.readGlobal(); err != nil {
			return false, err
		}
	}

	return ctx.Err() == nil, nil
}

// readGlobal reads the global config -- the file lock 3 guards, which a switch
// also replaces -- as Claude Code does, without locks, and reports one that
// exists and does not parse. A missing one is not a tear: the harness may not
// have written it yet, and Claude Code starts without it.
func (w *fakeWriter) readGlobal() error {
	path := strings.TrimSuffix(w.configLock(), ".lock")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		if doc, parseErr := credential.Parse(raw); parseErr == nil && doc != nil {
			return nil
		}
	}

	return w.report(fakeClaudeSessionEvent{Event: fakeClaudeSessionUnparseable, Bytes: len(raw)})
}

// Locks 1 and 2 follow the config dir; lock 3 follows the global config,
// which is the legacy .config.json when it exists -- checked every cycle,
// as Claude Code does.
func (w *fakeWriter) refreshLock() string { return filepath.Join(w.dir, ".oauth_refresh.lock") }
func (w *fakeWriter) legacyLock() string  { return w.dir + ".lock" }
func (w *fakeWriter) configLock() string {
	if _, err := os.Stat(filepath.Join(w.dir, ".config.json")); err == nil {
		return filepath.Join(w.dir, ".config.json.lock")
	}

	return filepath.Join(w.dir, ".claude.json.lock")
}

// acquire takes the three locks in Claude Code's order and returns their
// release, or a nil release when ctx ended first. On contention of lock 2 it
// retries once while holding lock 1, then lets lock 1 go before waiting (CKi):
// holding it across the wait deadlocks against a session doing the reverse.
func (w *fakeWriter) acquire(ctx context.Context) (func() error, error) {
	for {
		first, err := fakeWriterTake(ctx, w.refreshLock(), fakeWriterStaleOuter)
		if err != nil {
			return nil, err
		}
		if first == nil {
			if ctx.Err() != nil {
				return nil, nil
			}

			continue
		}

		second, err := fakeWriterTry(w.legacyLock(), fakeWriterStaleOuter)
		if err == nil && second == nil && fakeWriterSleep(ctx, fakeWriterJitter()) {
			second, err = fakeWriterTry(w.legacyLock(), fakeWriterStaleOuter)
		}
		if err != nil {
			return nil, errors.Join(err, first.release())
		}
		if second == nil {
			if err := first.release(); err != nil {
				return nil, err
			}
			if !fakeWriterSleep(ctx, fakeWriterJitter()) {
				return nil, nil
			}

			continue
		}

		third, err := fakeWriterTake(ctx, w.configLock(), fakeWriterStaleConfig)
		if err != nil || third == nil {
			if relErr := errors.Join(second.release(), first.release()); relErr != nil || err != nil {
				return nil, errors.Join(err, relErr)
			}
			if ctx.Err() != nil {
				return nil, nil
			}

			continue
		}

		return func() error { return errors.Join(third.release(), second.release(), first.release()) }, nil
	}
}

// read reads the credential file as Claude Code would and reports an
// unparseable one. It returns nil bytes for that case; the error is only for
// a report the writer could not send.
func (w *fakeWriter) read() ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(w.dir, invarianceCredentialPath))
	if err == nil {
		if doc, parseErr := credential.Parse(raw); parseErr == nil && doc != nil {
			return raw, nil
		}
	}

	// A file that is missing or does not parse is the same failure to a
	// reader: the credential is gone for that instant (I-5).
	return nil, w.report(fakeClaudeSessionEvent{Event: fakeClaudeSessionUnparseable, Bytes: len(raw)})
}

// renew replaces the tokens of ONE authorized mcpOAuth entry -- one with a
// non-empty refreshToken -- and leaves every other key and entry as it found
// it. The registered-but-unauthorized entries are never candidates (design
// C7; Reviewer M6). The caller holds the three locks.
func (w *fakeWriter) renew(cycle int) error {
	raw, err := w.read()
	if err != nil || raw == nil {
		return err
	}

	var top map[string]json.RawMessage
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return fmt.Errorf("fakeClaudeSession: decoding the credential file: %w", err)
	}
	if err := json.Unmarshal(top["mcpOAuth"], &servers); err != nil {
		return fmt.Errorf("fakeClaudeSession: decoding mcpOAuth: %w", err)
	}

	authorized := fakeWriterAuthorized(servers)
	if len(authorized) == 0 {
		return errors.New("fakeClaudeSession: the credential file carries no authorized mcpOAuth entry to renew")
	}
	key := authorized[cycle%len(authorized)]

	entry, err := fakeWriterRenewEntry(servers[key], cycle)
	if err != nil {
		return fmt.Errorf("fakeClaudeSession: renewing mcpOAuth entry %q: %w", key, err)
	}
	servers[key] = entry
	if top["mcpOAuth"], err = json.Marshal(servers); err != nil {
		return fmt.Errorf("fakeClaudeSession: encoding mcpOAuth: %w", err)
	}
	encoded, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return fmt.Errorf("fakeClaudeSession: encoding the credential file: %w", err)
	}
	if err := fakeWriterReplace(filepath.Join(w.dir, invarianceCredentialPath), encoded); err != nil {
		return err
	}

	return w.report(fakeClaudeSessionEvent{Event: fakeClaudeSessionRenewal, Entry: key})
}

func (w *fakeWriter) report(event fakeClaudeSessionEvent) error {
	event.At = time.Now().UnixNano()
	if err := w.out.Encode(event); err != nil {
		return fmt.Errorf("fakeClaudeSession: reporting %s: %w", event.Event, err)
	}

	return nil
}

// fakeWriterAuthorized lists the entries carrying a non-empty refreshToken, in
// key order so the cycle index picks deterministically.
func fakeWriterAuthorized(servers map[string]json.RawMessage) []string {
	var keys []string
	for key, entry := range servers {
		var fields struct {
			RefreshToken string `json:"refreshToken"`
		}
		if json.Unmarshal(entry, &fields) == nil && fields.RefreshToken != "" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	return keys
}

// fakeWriterRenewEntry gives the entry a fresh access and refresh token and
// pushes an integer expiresAt one hour on; every other field is carried as it
// was read. The new values are labels, not credentials, and are never printed.
func fakeWriterRenewEntry(entry json.RawMessage, cycle int) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(entry, &fields); err != nil {
		return nil, err
	}
	for _, field := range []string{"accessToken", "refreshToken"} {
		value, err := json.Marshal(fmt.Sprintf("fake-claude-session-%d-%s-%d", os.Getpid(), field, cycle))
		if err != nil {
			return nil, err
		}
		fields[field] = value
	}
	if expiry, err := strconv.ParseInt(string(fields["expiresAt"]), 10, 64); err == nil {
		fields["expiresAt"] = json.RawMessage(strconv.FormatInt(expiry+fakeWriterRenewalLifetime, 10))
	}

	return json.Marshal(fields)
}

// fakeWriterReplace writes data beside path and renames it over path, so a
// reader sees the old file or the new one and never half of either.
func fakeWriterReplace(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".fake-session-*")
	if err != nil {
		return fmt.Errorf("fakeClaudeSession: creating a temporary file beside %s: %w", path, err)
	}
	name := tmp.Name()
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Chmod(0o600), tmp.Close()); err != nil {
		return errors.Join(fmt.Errorf("fakeClaudeSession: writing %s: %w", name, err), os.Remove(name))
	}
	if err := os.Rename(name, path); err != nil {
		return errors.Join(fmt.Errorf("fakeClaudeSession: renaming over %s: %w", path, err), os.Remove(name))
	}

	return nil
}

// fakeWriterHeld is a lock this child owns: a directory whose mtime a
// goroutine refreshes until release.
type fakeWriterHeld struct {
	path string
	stop chan struct{}
	done sync.WaitGroup
}

// fakeWriterTake waits for a lock: the lock, or nil when ctx ended or the
// lock stayed held past Claude Code's 9 s.
func fakeWriterTake(ctx context.Context, path string, stale time.Duration) (*fakeWriterHeld, error) {
	deadline := time.Now().Add(fakeWriterLockTimeout)
	for {
		held, err := fakeWriterTry(path, stale)
		if err != nil || held != nil {
			return held, err
		}
		if time.Now().After(deadline) || !fakeWriterSleep(ctx, fakeWriterJitter()) {
			return nil, nil
		}
	}
}

// fakeWriterTry makes one attempt: mkdir, and on a live holder nil. A lock
// whose mtime is older than stale is removed and retried; one that vanished
// between the mkdir and the stat is retried at once (briefing 13 §5.1 steps
// 2-5).
func fakeWriterTry(path string, stale time.Duration) (*fakeWriterHeld, error) {
	for {
		err := os.Mkdir(path, 0o700)
		if err == nil {
			return fakeWriterHold(path), nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("fakeClaudeSession: creating lock %s: %w", path, err)
		}

		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("fakeClaudeSession: inspecting lock %s: %w", path, err)
		case time.Since(info.ModTime()) <= stale:
			return nil, nil
		}
		if err := os.Remove(path); err != nil {
			// Lost the race to another claimant: another round, without spinning.
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func fakeWriterHold(path string) *fakeWriterHeld {
	h := &fakeWriterHeld{path: path, stop: make(chan struct{})}
	h.done.Go(func() {
		ticker := time.NewTicker(fakeWriterTouchEvery)
		defer ticker.Stop()
		for {
			select {
			case <-h.stop:
				return
			case now := <-ticker.C:
				// A lock that cannot be touched was taken over as stale;
				// Claude Code's toucher stops silently too.
				if err := os.Chtimes(h.path, now, now); err != nil {
					return
				}
			}
		}
	})

	return h
}

func (h *fakeWriterHeld) release() error {
	close(h.stop)
	h.done.Wait()
	if err := os.Remove(h.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("fakeClaudeSession: releasing lock %s: %w", h.path, err)
	}

	return nil
}

func fakeWriterJitter() time.Duration {
	return fakeWriterJitterMin + randomBelow(fakeWriterJitterSpan)
}

// fakeWriterSleep waits d and reports true, or reports false as soon as ctx
// ends.
func fakeWriterSleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// randomBelow is a uniform duration in [0, span), drawn from crypto/rand: the
// project's SAST floor (p/golang) refuses math/rand anywhere, and a jitter
// costs nothing to draw from the better source. A failing source -- it does
// not fail on Linux -- falls back to half the span rather than to no jitter.
func randomBelow(span time.Duration) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(span)))
	if err != nil {
		return span / 2
	}

	return time.Duration(n.Int64())
}
