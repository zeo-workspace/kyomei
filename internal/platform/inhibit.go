package platform

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// inhibitSettle is how long Hold waits for systemd-inhibit to fail. It takes
// the lock before it runs its command, so a refusal (polkit, no logind) shows
// as an exit within milliseconds; still running after this, the lock is held.
const inhibitSettle = 300 * time.Millisecond

// SleepBlocker keeps the machine from suspending by holding a systemd-logind
// inhibitor lock (what=sleep, mode=block) for as long as it is held.
//
// Block, not delay: a delay lock postpones a suspend by a few seconds
// (logind's InhibitDelayMaxSec), which helps nothing here -- the members'
// badges die hours into the sleep, not at its start. polkit allows a block
// lock to a user's own processes, active or not, on a stock systemd
// (org.freedesktop.login1.inhibit-block-sleep), so a lingering user service
// can take it. A suspend the operator asks for by hand still goes through:
// their desktop asks first or overrides the lock.
//
// The lock is a child `systemd-inhibit … cat` rather than a D-Bus call, so no
// bus library is needed for it. The child reads this process's pipe: when the
// blocker releases it, or this process dies in any way, cat sees end of file
// and the lock goes with it.
type SleepBlocker struct {
	// Command is systemd-inhibit (elogind ships elogind-inhibit).
	Command string

	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.Closer
	done  chan struct{}
}

// Hold takes the lock, or does nothing when it is already held. why is shown
// by `systemd-inhibit --list` and by the desktop's "what is blocking sleep".
func (b *SleepBlocker) Hold(why string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.heldLocked() {
		return nil
	}
	cmd := exec.Command(b.Command, "--what=sleep", "--who=kyomeid", "--why="+why, "--mode=block", "cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("platform: blocking sleep: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("platform: blocking sleep with %s: %w", b.Command, err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
		return fmt.Errorf("platform: %s did not take the sleep lock: %w: %s", b.Command, waitErr, strings.TrimSpace(stderr.String()))
	case <-time.After(inhibitSettle):
	}
	b.cmd, b.stdin, b.done = cmd, stdin, done

	return nil
}

// Held reports whether the lock is held right now: a lock whose process is
// gone -- logind restarted, the child was killed -- is not.
func (b *SleepBlocker) Held() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.heldLocked()
}

func (b *SleepBlocker) heldLocked() bool {
	if b.cmd == nil {
		return false
	}
	select {
	case <-b.done:
		return false
	default:
		return true
	}
}

// Release gives the lock back. Releasing a lock that is not held is not an
// error.
func (b *SleepBlocker) Release() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd == nil {
		return nil
	}
	cmd, stdin, done := b.cmd, b.stdin, b.done
	b.cmd, b.stdin, b.done = nil, nil, nil
	closeErr := stdin.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		// cat did not see the end of file: a systemd-inhibit that does not
		// pass stdin on. The lock must not outlive the release.
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("platform: releasing the sleep lock: %w", err)
		}
		<-done
	}
	if closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
		return fmt.Errorf("platform: releasing the sleep lock: %w", closeErr)
	}

	return nil
}

// LingerEnabled reports whether systemd keeps user's services running with no
// session open (`loginctl enable-linger`). known is false where that cannot be
// told: no systemd under root. root is "/" outside tests.
func LingerEnabled(root, user string) (enabled, known bool) {
	if _, err := os.Stat(filepath.Join(root, "run", "systemd", "system")); err != nil {
		return false, false
	}
	_, err := os.Stat(filepath.Join(root, "var", "lib", "systemd", "linger", user))

	return err == nil, true
}
