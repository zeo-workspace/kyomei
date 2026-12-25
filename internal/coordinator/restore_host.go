package coordinator

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrHostHasOwnLogin refuses a restore over a full login kyomei did not write:
// a `claude /login` after kyomei took the host. It is newer than anything the
// vault holds for the host, and overwriting it would end that token family.
var ErrHostHasOwnLogin = errors.New("coordinator: the host holds a login of its own that kyomei did not write")

// ErrRestoreDependents refuses a restore while other folders or team members
// take the account: once its refresh token leaves the vault kyomei can no
// longer renew it, and their badges would die within hours.
var ErrRestoreDependents = errors.New("coordinator: other folders take this account")

// ErrNotRestorable refuses an account that has no refresh token to give back
// (a setup token, an access-only restore).
var ErrNotRestorable = errors.New("coordinator: the account has no refresh token to give back")

// RestoreHostOptions tunes one RestoreHost.
type RestoreHostOptions struct {
	// Force proceeds past ErrRestoreDependents; those folders stop being
	// delivered, as with a full export.
	Force bool
	// BackupDir receives a timestamped copy of the two host files before they
	// are overwritten. Required.
	BackupDir string
	// Now stamps the backup and ExportedAt; time.Now when nil.
	Now func() time.Time
}

// RestoredHost is what RestoreHost did.
type RestoredHost struct {
	Account int
	// Backup is the directory holding what the host files were; empty when
	// nothing was written.
	Backup string
	// AlreadyRestored is set when the host already held the account's full
	// login and kyomei had stopped renewing it: nothing was written.
	AlreadyRestored bool
	// Undelivered are the other folders that stop being delivered (--force).
	Undelivered []string
}

// RestoreHost gives the host's Claude Code the full login of account ref --
// refresh token included -- and stops renewing it here (hub
// docs/SPIKE-6.79-6.82.md, §6.79). It is the way out of `switch`: the host
// keeps working on its own, with no kyomei timer behind it.
//
// It is a full export whose destination is the host, so it reuses
// ExportedAt: a refresh token is single-use, and the vault and the host
// renewing the same one would log each other out (I-2 holds for every
// delivery; this is the one command that hands the token out, on purpose).
//
// The order mirrors Switch: Claude Code's three locks, a re-read, the
// refusals, a backup, then the vault -- marked exported under its own lock, so
// a renewal either finished before (and its rotated token is the one given
// back) or is refused after -- and last the host files, merged key-wise
// (I-1). A failed host write takes the mark back.
func (k *Keyring) RestoreHost(ctx context.Context, ref string, target platform.ClaudeTarget, opts RestoreHostOptions) (_ RestoredHost, err error) {
	if opts.BackupDir == "" {
		return RestoredHost{}, errors.New("coordinator: restore needs a backup directory")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	state, err := k.Store.Read()
	if err != nil {
		return RestoredHost{}, err
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return RestoredHost{}, err
	}
	number := account.Number
	if err := restorable(*account); err != nil {
		return RestoredHost{}, err
	}

	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return RestoredHost{}, err
	}
	defer func() { err = errors.Join(err, release()) }()

	for _, path := range []string{target.Credentials(), target.GlobalConfig} {
		if err := platform.RequireRegularOrAbsent(path); err != nil {
			return RestoredHost{}, fmt.Errorf("coordinator: restoring %s: %w", target.ConfigDir, err)
		}
	}
	live, err := readDocument(target.Credentials())
	if err != nil {
		return RestoredHost{}, err
	}
	global, err := readDocument(target.GlobalConfig)
	if err != nil {
		return RestoredHost{}, err
	}

	// Re-read the vault under the host locks: a switch serialises on them.
	if state, err = k.Store.Read(); err != nil {
		return RestoredHost{}, err
	}
	if account, err = state.Resolve(strconv.Itoa(number)); err != nil {
		return RestoredHost{}, err
	}
	done, err := k.classifyHostForRestore(ctx, state, *account, live, global, target, opts.Now)
	if err != nil || done {
		return RestoredHost{Account: number, AlreadyRestored: done}, err
	}
	if account.ExportedAt != nil {
		return RestoredHost{}, fmt.Errorf("account %d: %w", number, vault.ErrExported)
	}
	dependents, err := k.restoreDependents(state, *account, target)
	if err != nil {
		return RestoredHost{}, err
	}
	if len(dependents) > 0 && !opts.Force {
		return RestoredHost{}, fmt.Errorf("account %d: %w: %s; kyomei stops renewing it once the host has it back, so they would lose it -- move them to another account first, or pass --force", number, ErrRestoreDependents, strings.Join(dependents, ", "))
	}

	backup, err := backupHostFiles(opts.BackupDir, opts.Now(), target)
	if err != nil {
		return RestoredHost{}, err
	}

	var given vault.Account
	var undelivered []string
	var hostHeld *int
	if err := k.Store.Update(ctx, func(st *vault.State) error {
		current, err := st.Resolve(strconv.Itoa(number))
		if err != nil {
			return err
		}
		if err := errors.Join(restorable(*current), st.CheckMayLeave(number)); err != nil {
			return err
		}
		if current.ExportedAt != nil {
			return fmt.Errorf("account %d: %w", number, vault.ErrExported)
		}
		given = *current
		hostHeld = deliveryOf(st, target.ConfigDir)
		st.ForgetDelivery(target.ConfigDir)
		undelivered = st.MarkExported(number, opts.Now())

		return nil
	}); err != nil {
		return RestoredHost{}, fmt.Errorf("coordinator: marking account %d handed back before writing %s: %w", number, target.ConfigDir, err)
	}

	if wrote, err := writeFullLogin(target, live, global, given); err != nil {
		if wrote {
			// The refresh token is on the host already: the mark must stay.
			return RestoredHost{}, fmt.Errorf("coordinator: %s has account %d's login back, but its identity was not written: %w", target.ConfigDir, number, err)
		}
		if undo := k.undoRestoreMark(ctx, number, target.ConfigDir, hostHeld, undelivered); undo != nil {
			return RestoredHost{}, fmt.Errorf("coordinator: restoring %s: %w (and the vault mark was not taken back: %v; run `kyomei reactivate %d`)", target.ConfigDir, err, undo, number)
		}

		return RestoredHost{}, fmt.Errorf("coordinator: restoring %s: %w", target.ConfigDir, err)
	}
	k.emit(ctx, observability.EventHostRestored, number, slog.Int("undelivered", len(undelivered)))

	return RestoredHost{Account: number, Backup: backup, Undelivered: undelivered}, nil
}

// restorable refuses an account with nothing to give back.
func restorable(a vault.Account) error {
	if a.LongLived || !a.HasRefreshToken() {
		return fmt.Errorf("account %d: %w", a.Number, ErrNotRestorable)
	}
	if a.Quarantined {
		return fmt.Errorf("account %d: its refresh token was refused upstream, so a restore would hand back a dead login: %w", a.Number, refresh.ErrQuarantined)
	}

	return nil
}

// classifyHostForRestore decides from the host's live login whether the
// restore may write (false, nil), is already done (true, nil), or must be
// refused. kyomei may overwrite only what it wrote: no login at all, or a
// badge it can name. A full login is either the account's own -- already
// given back -- or someone else's.
func (k *Keyring) classifyHostForRestore(ctx context.Context, state *vault.State, account vault.Account, live, global credential.Document, target platform.ClaudeTarget, now func() time.Time) (bool, error) {
	block, err := credential.Account(live)
	if errors.Is(err, credential.ErrNoAccount) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", target.ConfigDir, err)
	}
	onDisk, err := credential.ReadTokens(block)
	if err != nil {
		return false, fmt.Errorf("%s: reading the live credential: %w", target.ConfigDir, err)
	}
	if onDisk.RefreshToken == "" {
		identity, _, err := liveIdentity(global)
		if err != nil {
			return false, fmt.Errorf("%s: %w", target.GlobalConfig, err)
		}
		if _, ok := matchBadge(state, target, onDisk.AccessToken, identity.AccountUUID); !ok {
			return false, fmt.Errorf("%s: %w; restoring would overwrite a login kyomei did not write", target.ConfigDir, ErrUnknownBadge)
		}

		return false, nil
	}

	stored, err := credential.ReadTokens(account.OAuth)
	if err != nil {
		return false, fmt.Errorf("account %d: %w", account.Number, err)
	}
	if subtle.ConstantTimeCompare([]byte(stored.RefreshToken), []byte(onDisk.RefreshToken)) != 1 {
		return false, fmt.Errorf("%s: %w (a `claude /login` since kyomei took it); restoring account %d would end that login -- nothing was written. To keep both, run `kyomei switch` first, which stores the host's login in the vault", target.ConfigDir, ErrHostHasOwnLogin, account.Number)
	}
	if account.ExportedAt != nil {
		return true, nil
	}
	// The host holds the vault's own refresh token while the vault still
	// renews it -- a copy made outside kyomei. Stop renewing here: the host is
	// the copy in use, and two renewers quarantine each other.
	if err := k.Store.Update(ctx, func(st *vault.State) error {
		st.ForgetDelivery(target.ConfigDir)
		st.MarkExported(account.Number, now())

		return nil
	}); err != nil {
		return false, err
	}

	return true, nil
}

// restoreDependents names what else takes the account: folders it is
// delivered to, folders bound to it, team members assigned it.
func (k *Keyring) restoreDependents(state *vault.State, account vault.Account, target platform.ClaudeTarget) ([]string, error) {
	var out []string
	for _, d := range state.Deliveries {
		if d.Account == account.Number && d.ConfigDir != target.ConfigDir {
			out = append(out, d.ConfigDir)
		}
	}
	if k.Placement != nil {
		placement, err := k.Placement.Read()
		if err != nil {
			return nil, err
		}
		for dir, b := range placement.Bindings {
			if b.Ref == strconv.Itoa(account.Number) && b.Identifies(account.AccountUUID, account.Email) && !slices.Contains(out, dir) {
				out = append(out, dir)
			}
		}
	}
	for _, m := range state.Members {
		if slices.Contains(m.Accounts, account.Number) {
			out = append(out, "team member "+m.Name)
		}
	}
	slices.Sort(out)

	return out, nil
}

func deliveryOf(st *vault.State, dir string) *int {
	for _, d := range st.Deliveries {
		if d.ConfigDir == dir {
			n := d.Account

			return &n
		}
	}

	return nil
}

// undoRestoreMark takes back the vault half of a restore whose host write
// failed: the account renews here again and its deliveries come back.
func (k *Keyring) undoRestoreMark(ctx context.Context, number int, host string, hostHeld *int, undelivered []string) error {
	return k.Store.Update(ctx, func(st *vault.State) error {
		if acct, err := st.Resolve(strconv.Itoa(number)); err == nil {
			acct.ExportedAt = nil
		}
		for _, dir := range undelivered {
			st.RecordDelivery(dir, number)
		}
		if hostHeld != nil {
			st.RecordDelivery(host, *hostHeld)
		}

		return nil
	})
}

// backupHostFiles copies the two host files, as they are now, into a new
// directory under root. The copies are 0600 in a 0700 directory: they hold
// whatever the host held, a badge at least.
func backupHostFiles(root string, now time.Time, target platform.ClaudeTarget) (string, error) {
	if err := platform.EnsurePrivateDir(root); err != nil {
		return "", err
	}
	dir := filepath.Join(root, now.UTC().Format("20060102T150405.000000000Z"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("coordinator: creating the backup %s: %w", dir, err)
	}
	for _, src := range []string{target.Credentials(), target.GlobalConfig} {
		raw, err := platform.ReadFileIfRegular(src)
		if err != nil {
			return "", fmt.Errorf("coordinator: backing up %s: %w", src, err)
		}
		if raw == nil {
			continue
		}
		if err := platform.WriteFileAtomic(filepath.Join(dir, filepath.Base(src)), raw, 0o600); err != nil {
			return "", fmt.Errorf("coordinator: backing up %s: %w", src, err)
		}
	}

	return dir, nil
}

// writeFullLogin merges account's whole claudeAiOauth block -- the refresh
// token with it -- and its identity into the host's two files.
// wrote reports whether the credentials file -- the refresh token -- landed.
func writeFullLogin(target platform.ClaudeTarget, live, global credential.Document, account vault.Account) (wrote bool, err error) {
	if err := writeMerged(target.Credentials(), live, func(doc credential.Document) (credential.Document, error) {
		return credential.WithAccount(doc, account.OAuth)
	}); err != nil {
		return false, err
	}
	if len(account.Identity) == 0 {
		return true, nil
	}

	return true, writeMerged(target.GlobalConfig, global, func(doc credential.Document) (credential.Document, error) {
		return credential.WithIdentity(doc, account.Identity)
	})
}
