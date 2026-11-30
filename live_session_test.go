package kyomei_test

// Story 003, task 5.1 -- fakeClaudeSession, a second process that writes the
// sandbox's credential file the way Claude Code does (R8.2).
//
// The parent half lives here: start the child, read what it reports, stop it.
// The child half -- the lock protocol and the renewal -- is in
// live_session_child_test.go.
//
// A real process and not a goroutine: Claude Code's locks are mkdir
// directories shared between processes, and a goroutine would share this
// process's scheduler and clock with the code it is meant to contend with
// (design.md "Harness").

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// fakeClaudeSessionDirVar carries the sandbox directory to the child, and
	// its presence is what makes TestFakeClaudeSessionHelper act at all.
	fakeClaudeSessionDirVar = "KYOMEI_FAKE_CLAUDE_SESSION_DIR"

	// fakeClaudeSessionHelperRun selects the helper and nothing else in the
	// re-executed binary; anchored, so no other test runs in the child.
	fakeClaudeSessionHelperRun = "^TestFakeClaudeSessionHelper$"

	// fakeClaudeSessionStopWithin bounds a graceful stop. The child finishes
	// its current cycle and releases its locks; its longest wait is one
	// 250-500 ms jitter, so a child still running after this is stuck.
	fakeClaudeSessionStopWithin = 15 * time.Second

	// fakeClaudeSessionWaitDelay bounds Wait after a kill, so a child that
	// left its pipes open cannot hang the test's cleanup.
	fakeClaudeSessionWaitDelay = 5 * time.Second

	// fakeClaudeSessionOtherCap bounds the non-event output kept for an error
	// message: enough for a panic's first frames, never a whole log.
	fakeClaudeSessionOtherCap = 8 << 10
)

// The two events the child reports, one JSON line each.
const (
	fakeClaudeSessionRenewal     = "renewal"
	fakeClaudeSessionUnparseable = "unparseable"
)

// fakeClaudeSessionEvent is one line of the child's stdout. It carries entry
// keys and byte counts, never a token value (I-17).
type fakeClaudeSessionEvent struct {
	Event string `json:"event"`

	// At is the child's wall clock in Unix nanoseconds. Parent and child read
	// the same machine clock, which is what lets the parent count only the
	// renewals that happened inside a run (R8.3 "during the run").
	At int64 `json:"at"`

	Entry string `json:"entry,omitempty"`
	Bytes int    `json:"bytes,omitempty"`
}

// fakeClaudeSessionReport totals what the writer reported.
type fakeClaudeSessionReport struct {
	Renewals         int
	UnparseableReads int
}

// fakeClaudeSession is the running child.
type fakeClaudeSession struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser
	sink   *fakeClaudeSessionSink
	stderr *bytes.Buffer

	// waited is closed once cmd.Wait has returned; waitErr is its result and
	// is read only after waited is closed.
	waited  chan struct{}
	waitErr error
}

// startFakeClaudeSession starts the writer over dir and registers its kill on
// t's cleanup, so a failed test leaves no process touching lock directories
// (GOTCHA child process). Every failure to start is fatal and names its step.
func startFakeClaudeSession(t *testing.T, dir string) *fakeClaudeSession {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+fakeClaudeSessionHelperRun, "-test.count=1")
	cmd.Env = append(os.Environ(), fakeClaudeSessionDirVar+"="+dir)
	cmd.WaitDelay = fakeClaudeSessionWaitDelay

	// The child stops when its stdin reaches EOF: on Stop, and on its own when
	// this process dies and the pipe's write end closes with it.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatalf("fakeClaudeSession: opening the writer's stdin: %v", err)
	}

	sink := &fakeClaudeSessionSink{}
	var stderr bytes.Buffer
	cmd.Stdout = sink
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("fakeClaudeSession: starting %s: %v", os.Args[0], err)
	}

	s := &fakeClaudeSession{cmd: cmd, cancel: cancel, stdin: stdin, sink: sink, stderr: &stderr, waited: make(chan struct{})}
	go func() {
		s.waitErr = cmd.Wait()
		close(s.waited)
	}()

	// Registered after the sandbox's own TempDir cleanup, so it runs first:
	// the child is dead before its directory is removed.
	t.Cleanup(func() {
		cancel()
		<-s.waited
	})

	return s
}

// Stop asks the child to finish its cycle and exit, waits for it, and totals
// what it reported. A child that does not stop in time is killed and reported
// as an error, and so is one that exits non-zero.
func (s *fakeClaudeSession) Stop() (fakeClaudeSessionReport, error) {
	// Wait closes the pipe itself once the child has exited, so an
	// already-closed pipe only means the child went first.
	if err := s.stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		s.cancel()
		<-s.waited

		return s.sink.report(), fmt.Errorf("fakeClaudeSession: closing the writer's stdin: %w%s", err, s.diagnostics())
	}

	timer := time.NewTimer(fakeClaudeSessionStopWithin)
	defer timer.Stop()

	select {
	case <-s.waited:
	case <-timer.C:
		s.cancel()
		<-s.waited

		return s.sink.report(), fmt.Errorf("fakeClaudeSession: the writer was still running %s after its stdin closed and was killed%s",
			fakeClaudeSessionStopWithin, s.diagnostics())
	}
	s.cancel()

	if s.waitErr != nil {
		return s.sink.report(), fmt.Errorf("fakeClaudeSession: waiting for the writer: %w%s", s.waitErr, s.diagnostics())
	}

	return s.sink.report(), nil
}

// awaitRenewal reports whether the child has reported a renewal within the
// given time.
func (s *fakeClaudeSession) awaitRenewal(within time.Duration) bool {
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if s.sink.report().Renewals > 0 {
			return true
		}
	}

	return false
}

// diagnostics is the child's non-event output, for an error message. It is
// read only after the child has been waited for, when nothing writes to it.
func (s *fakeClaudeSession) diagnostics() string {
	var b strings.Builder
	if other := s.sink.otherOutput(); other != "" {
		b.WriteString("\nstdout:\n" + other)
	}
	if s.stderr.Len() > 0 {
		b.WriteString("\nstderr:\n" + s.stderr.String())
	}

	return b.String()
}

// fakeClaudeSessionSink splits the child's stdout into lines and keeps the
// events. Anything else -- the testing package's own PASS, a panic -- is kept
// for diagnostics, bounded.
type fakeClaudeSessionSink struct {
	mu      sync.Mutex
	partial []byte
	events  []fakeClaudeSessionEvent
	other   strings.Builder
}

func (k *fakeClaudeSessionSink) Write(p []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.partial = append(k.partial, p...)
	for {
		i := bytes.IndexByte(k.partial, '\n')
		if i < 0 {
			break
		}
		k.line(k.partial[:i])
		k.partial = k.partial[i+1:]
	}

	return len(p), nil
}

// line records one complete line. A line that is not an event is output, not
// a read the writer made, so it is never counted as an unparseable read.
func (k *fakeClaudeSessionSink) line(line []byte) {
	var event fakeClaudeSessionEvent
	if bytes.HasPrefix(line, []byte("{")) && json.Unmarshal(line, &event) == nil && event.Event != "" {
		k.events = append(k.events, event)

		return
	}
	if k.other.Len() < fakeClaudeSessionOtherCap {
		k.other.Write(line)
		k.other.WriteByte('\n')
	}
}

func (k *fakeClaudeSessionSink) report() fakeClaudeSessionReport {
	return k.reportBetween(time.Time{}, time.Time{})
}

// reportBetween totals the events; a non-zero window counts only the renewals
// inside it, while unparseable reads are counted over the writer's whole life
// -- a torn file is a failure whenever the writer met it.
func (k *fakeClaudeSessionSink) reportBetween(from, to time.Time) fakeClaudeSessionReport {
	k.mu.Lock()
	defer k.mu.Unlock()

	var r fakeClaudeSessionReport
	for _, e := range k.events {
		switch e.Event {
		case fakeClaudeSessionRenewal:
			if from.IsZero() || (e.At >= from.UnixNano() && e.At <= to.UnixNano()) {
				r.Renewals++
			}
		case fakeClaudeSessionUnparseable:
			r.UnparseableReads++
		}
	}

	return r
}

func (k *fakeClaudeSessionSink) otherOutput() string {
	k.mu.Lock()
	defer k.mu.Unlock()

	return k.other.String()
}
