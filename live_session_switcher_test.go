package kyomei_test

// Story 003, task 5.2 -- the live-session mode runs the hundred switches with
// fakeClaudeSession alive (R8.1, R8.3, R8.4, R8.5).
//
// Three pieces: the production switch behind the harness's Switcher seam
// (switcherAdapter), the locked writes the harness itself makes in this mode,
// and the run that keeps the writer alive and asks it what it saw.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// invarianceLiveLockWait bounds each lock wait in this mode. Claude Code's own
// 9 s would let a deadlock run for half a minute; the writer holds its locks
// for milliseconds, so 2 s fails a deadlock in seconds and nothing else
// (design.md Performance Considerations).
const invarianceLiveLockWait = 2 * time.Second

// invarianceLivePause is the gap the live-session run leaves between two
// iterations, outside every lock. Measured 2026-11-30: with no gap the run
// held the locks for nearly all of its 822 ms and the writer renewed 0 times
// inside it. 25 ms leaves the locks free most of the time at the cost of
// 2.5 s per hundred switches.
const invarianceLivePause = 25 * time.Millisecond

// invarianceLiveGap leaves that gap after an iteration in the live-session
// mode, and nothing in any other. A real switch is human-paced; a hundred back
// to back hold the locks nearly all the time, and a writer retrying every
// 250-500 ms as Claude Code does would then never get in (R8.3).
func invarianceLiveGap(mode invarianceMode) {
	if mode == invarianceLiveSession {
		time.Sleep(invarianceLivePause)
	}
}

// invarianceLiveFirstRenewal bounds the wait for the writer's first renewal
// before the run starts: a writer that has not written yet cannot contend.
const invarianceLiveFirstRenewal = 30 * time.Second

// Verdict is the writer's half of R8.3: nil only when it renewed at least
// once and never read an unparseable file. Zero renewals means the run never
// met a writer, which proves nothing about one.
func (r fakeClaudeSessionReport) Verdict() error {
	var errs []error
	if r.Renewals < 1 {
		errs = append(errs, errors.New("the writer completed no renewal, so the run never contended with it"))
	}
	if r.UnparseableReads > 0 {
		errs = append(errs, fmt.Errorf("the writer read %d unparseable credential files (I-5)", r.UnparseableReads))
	}

	return errors.Join(errs...)
}

// invarianceLiveTarget resolves dir as an explicit CLAUDE_CONFIG_DIR, with an
// empty environment and no home, so nothing can resolve to the operator's own
// ~/.claude (GOTCHA HOME in tests). Every lock gets the short wait.
func invarianceLiveTarget(dir string) (platform.ClaudeTarget, []platform.DirLock, error) {
	target, err := platform.ResolveTarget(dir, func(string) string { return "" }, "")
	if err != nil {
		return platform.ClaudeTarget{}, nil, fmt.Errorf("resolving the sandbox %s as a Claude Code config dir: %w", dir, err)
	}
	locks := target.Locks()
	for i := range locks {
		locks[i].Wait = invarianceLiveLockWait
	}

	return target, locks, nil
}

// invarianceUnderLiveLocks runs fn under Claude Code's three locks in the
// live-session mode, and runs it as it is in every other mode.
func invarianceUnderLiveLocks(dir string, mode invarianceMode, fn func() error) (err error) {
	if mode != invarianceLiveSession {
		return fn()
	}

	_, locks, err := invarianceLiveTarget(dir)
	if err != nil {
		return err
	}
	release, err := platform.AcquireAll(context.Background(), locks)
	if err != nil {
		return fmt.Errorf("taking the writer's locks over %s: %w", dir, err)
	}
	defer func() {
		if relErr := release(); relErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the writer's locks over %s: %w", dir, relErr))
		}
	}()

	return fn()
}

// invarianceWriteLive writes the live file: in place in the sandbox, as it
// always did, and by temp+rename in the live-session mode, where an in-place
// write is a truncated file the writer can read halfway (R8.3, I-5).
func invarianceWriteLive(mode invarianceMode, path string, data []byte) error {
	if mode == invarianceLiveSession {
		return platform.WriteFileAtomic(path, data, 0o600)
	}

	return os.WriteFile(path, data, 0o600)
}

// switcherAdapter is the production switch behind the harness's Switcher seam
// (design.md "Harness", Reviewer H4): it takes the target's three locks,
// calls Keyring.SwitchHeld, and releases them.
type switcherAdapter struct {
	keyring *coordinator.Keyring
	target  platform.ClaudeTarget
	locks   []platform.DirLock

	// numbers maps a target's access token to its vault slot.
	numbers map[string]int
}

var _ credential.Switcher = (*switcherAdapter)(nil)

// newSwitcherAdapter builds the adapter over dir with a sandbox vault holding
// one account (OAuth and identity) per target. A badge target is stored with
// the full block it was cut from, found among the harness's accounts by access
// token, so the vault holds what `kyomei add` would; a target with no such
// block is stored as given.
func newSwitcherAdapter(t *testing.T, dir string, targets []json.RawMessage) *switcherAdapter {
	t.Helper()

	target, locks, err := invarianceLiveTarget(dir)
	if err != nil {
		t.Fatalf("switcherAdapter: %v", err)
	}
	full, err := invarianceDefaultAccounts()
	if err != nil {
		t.Fatalf("switcherAdapter: building the harness accounts: %v", err)
	}

	root := t.TempDir()
	store := vault.New(platform.Paths{
		VaultFile: filepath.Join(root, "data", "vault.json"),
		KeyFile:   filepath.Join(root, "config", "key"),
	})
	keyring := &coordinator.Keyring{Store: store, Getenv: func(string) string { return "" }, Home: root}

	tokens := make([]string, len(targets))
	seeded := make([]vault.Account, len(targets))
	for i, block := range targets {
		if tokens[i], err = switcherAdapterToken(block); err != nil {
			t.Fatalf("switcherAdapter: target %d: %v", i, err)
		}
		if seeded[i], err = switcherAdapterAccount(i, switcherAdapterFull(full, tokens[i], block)); err != nil {
			t.Fatalf("%v", err)
		}
	}

	numbers := make(map[string]int, len(targets))
	if err := store.Update(context.Background(), func(st *vault.State) error {
		for i, account := range seeded {
			slot, _ := st.Upsert(account)
			numbers[tokens[i]] = slot.Number
		}

		return nil
	}); err != nil {
		t.Fatalf("switcherAdapter: seeding the sandbox vault: %v", err)
	}

	return &switcherAdapter{keyring: keyring, target: target, locks: locks, numbers: numbers}
}

// Switch maps target to its account by access token, takes the three locks
// with a 2 s wait each, switches, and releases. A held lock comes back as
// platform.ErrLockTimeout with nothing written.
func (a *switcherAdapter) Switch(ctx context.Context, target json.RawMessage) (err error) {
	token, err := switcherAdapterToken(target)
	if err != nil {
		return err
	}
	number, ok := a.numbers[token]
	if !ok {
		return errors.New("switcherAdapter: the target matches no account in the sandbox vault")
	}
	state, err := a.keyring.Store.Read()
	if err != nil {
		return fmt.Errorf("switcherAdapter: reading the sandbox vault: %w", err)
	}
	account, err := state.Resolve(strconv.Itoa(number))
	if err != nil {
		return fmt.Errorf("switcherAdapter: account %d: %w", number, err)
	}

	release, err := platform.AcquireAll(ctx, a.locks)
	if err != nil {
		return fmt.Errorf("switcherAdapter: taking the locks of %s: %w", a.target.ConfigDir, err)
	}
	defer func() {
		if relErr := release(); relErr != nil {
			err = errors.Join(err, fmt.Errorf("switcherAdapter: releasing the locks of %s: %w", a.target.ConfigDir, relErr))
		}
	}()

	if _, err := a.keyring.SwitchHeld(ctx, a.target, *account); err != nil {
		return fmt.Errorf("switcherAdapter: switching %s to account %d: %w", a.target.ConfigDir, number, err)
	}

	return nil
}

func switcherAdapterToken(block json.RawMessage) (string, error) {
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return "", fmt.Errorf("switcherAdapter: reading the target's tokens: %w", err)
	}

	return tokens.AccessToken, nil
}

// switcherAdapterFull returns the full block among full carrying token, or
// fallback when none does.
func switcherAdapterFull(full []json.RawMessage, token string, fallback json.RawMessage) json.RawMessage {
	for _, block := range full {
		if t, err := switcherAdapterToken(block); err == nil && t == token {
			return block
		}
	}

	return fallback
}

// switcherAdapterAccount is slot i's vault record: the OAuth block and an
// identity of its own, so archive and AlreadyActive can tell the slots apart
// by accountUuid. Placeholder values, never a real account.
func switcherAdapterAccount(i int, oauth json.RawMessage) (vault.Account, error) {
	uuid := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
	email := fmt.Sprintf("live-session-%d@example.invalid", i+1)
	identity, err := json.Marshal(map[string]string{"accountUuid": uuid, "emailAddress": email})
	if err != nil {
		return vault.Account{}, fmt.Errorf("switcherAdapter: encoding slot %d's identity: %w", i+1, err)
	}

	return vault.Account{AccountUUID: uuid, Email: email, OAuth: oauth, Identity: identity}, nil
}

// invarianceRunLiveSession runs invarianceRun in the live-session mode with a
// fakeClaudeSession alive over dir for the whole run. The run starts only
// after the writer's first renewal, so the two overlap by construction, and
// the report counts the renewals that landed inside the run (R8.3 "during")
// and every unparseable read over the writer's life.
func invarianceRunLiveSession(t *testing.T, dir string, sw credential.Switcher, opts invarianceOptions) (fakeClaudeSessionReport, error) {
	t.Helper()

	if opts.Mode != invarianceLiveSession {
		return fakeClaudeSessionReport{}, fmt.Errorf("invarianceRunLiveSession was asked for the %s mode; "+
			"only the %s mode takes the writer's locks, and any other would tear the file under it",
			opts.Mode, invarianceLiveSession)
	}

	session := startFakeClaudeSession(t, dir)
	if !session.awaitRenewal(invarianceLiveFirstRenewal) {
		report, err := session.Stop()
		t.Fatalf("fakeClaudeSession: no renewal within %s of starting (report %+v, stop: %v)",
			invarianceLiveFirstRenewal, report, err)
	}

	start := time.Now()
	runErr := invarianceRun(dir, sw, opts)
	end := time.Now()

	total, err := session.Stop()
	if err != nil {
		t.Fatalf("fakeClaudeSession: stopping the writer after the run: %v", err)
	}
	during := session.sink.reportBetween(start, end)
	t.Logf("live-session run took %s; the writer renewed %d times during it (%d in total)",
		end.Sub(start).Round(time.Millisecond), during.Renewals, total.Renewals)

	return fakeClaudeSessionReport{Renewals: during.Renewals, UnparseableReads: total.UnparseableReads}, runErr
}
