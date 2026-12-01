package coordinator

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// reissueBelow and neverIssueBelow are I-18: a badge is reissued while it
// still has an hour, and none is ever handed out with under half an hour --
// Claude Code's own threshold is five minutes, and a badge it cannot renew
// must not get anywhere near it.
const (
	reissueBelow    = 60 * time.Minute
	neverIssueBelow = 30 * time.Minute
)

const (
	credentialsFile = ".credentials.json"
	identityFile    = ".claude.json"
)

// ErrNotDelivered reports a configuration directory that holds a login of its
// own -- a refresh token kyomei did not put there. Overwriting it would throw
// that login away without asking, so redelivery leaves such a directory alone.
var ErrNotDelivered = errors.New("coordinator: the directory holds its own login, not a kyomei badge")

// Keyring is the local coordinator: it owns the vault, renews through
// refresh, and writes badges into Claude Code configuration directories.
type Keyring struct {
	Store   *vault.Store
	Renewal *refresh.Renewal
	Events  *observability.Emitter
}

// Delivered describes one badge written.
type Delivered struct {
	Account   int       `json:"account"`
	Email     string    `json:"email,omitempty"`
	ConfigDir string    `json:"configDir"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Deliver writes account ref's badge into configDir and records the directory
// for redelivery. The file is merged key by key (I-1), written atomically
// (I-5) under Claude Code's three locks (I-3), and carries no refresh token
// (I-2): a jail that reads it can use the account and cannot renew, leak or
// destroy it.
func (k *Keyring) Deliver(ctx context.Context, ref, configDir string) (Delivered, error) {
	dir, err := cleanDir(configDir)
	if err != nil {
		return Delivered{}, err
	}
	// Renewal happens before any Claude Code lock is taken: network I/O
	// inside them would stall a live session for as long as the call takes.
	account, err := k.Renewal.EnsureFresh(ctx, ref, reissueBelow)
	if err != nil {
		return Delivered{}, err
	}
	left, err := k.Renewal.Remaining(account.OAuth)
	if err != nil {
		return Delivered{}, err
	}
	if left < neverIssueBelow {
		return Delivered{}, fmt.Errorf("coordinator: account %d has %s left after renewal, under the %s floor", account.Number, left.Round(time.Second), neverIssueBelow)
	}

	if err := platform.EnsurePrivateDir(dir); err != nil {
		return Delivered{}, err
	}
	release, err := platform.AcquireAll(ctx, platform.ClaudeLocks(dir))
	if err != nil {
		return Delivered{}, err
	}
	writeErr := writeBadge(dir, account)
	if err := errors.Join(writeErr, release()); err != nil {
		return Delivered{}, err
	}

	if err := k.Store.Update(ctx, func(st *vault.State) error {
		st.RecordDelivery(dir, account.Number)

		return nil
	}); err != nil {
		return Delivered{}, err
	}
	k.emit(ctx, observability.EventBadgeIssued, account.Number)

	return Delivered{
		Account:   account.Number,
		Email:     account.Email,
		ConfigDir: dir,
		ExpiresAt: k.Renewal.Now().Add(left),
	}, nil
}

// Adopt moves the login in configDir into the vault and, when deliverBack is
// set, leaves a badge in its place, so the refresh token exists in exactly one
// copy afterwards. The vault is written first: if that fails the directory is
// untouched and still logged in.
//
// deliverBack is false for the scratch directory of `kyomei add`, which the
// caller deletes instead.
func (k *Keyring) Adopt(ctx context.Context, configDir, alias string, deliverBack bool) (vault.Account, bool, error) {
	dir, err := cleanDir(configDir)
	if err != nil {
		return vault.Account{}, false, err
	}
	release, err := platform.AcquireAll(ctx, platform.ClaudeLocks(dir))
	if err != nil {
		return vault.Account{}, false, err
	}

	stored, created, adoptErr := k.adoptLocked(ctx, dir, alias, deliverBack)

	return stored, created, errors.Join(adoptErr, release())
}

func (k *Keyring) adoptLocked(ctx context.Context, dir, alias string, deliverBack bool) (vault.Account, bool, error) {
	// Re-read under the locks, never from an earlier copy (I-4): Claude Code
	// may have renewed between any earlier read and now.
	creds, err := readDocument(filepath.Join(dir, credentialsFile))
	if err != nil {
		return vault.Account{}, false, err
	}
	block, err := credential.Account(creds)
	if err != nil {
		return vault.Account{}, false, fmt.Errorf("%s: %w", dir, err)
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return vault.Account{}, false, err
	}
	if tokens.RefreshToken == "" {
		return vault.Account{}, false, fmt.Errorf("%s: %w (a kyomei badge cannot be imported back)", dir, credential.ErrNoRefreshToken)
	}

	incoming := vault.Account{Alias: alias, OAuth: block}
	settings, err := readDocument(filepath.Join(dir, identityFile))
	if err != nil {
		return vault.Account{}, false, err
	}
	if identity, ok := settings.Get(credential.IdentityKey); ok {
		parsed, err := credential.ReadIdentity(identity)
		if err != nil {
			return vault.Account{}, false, err
		}
		incoming.Identity = identity
		incoming.Email = parsed.EmailAddress
		incoming.AccountUUID = parsed.AccountUUID
	}

	var stored vault.Account
	var created bool
	if err := k.Store.Update(ctx, func(st *vault.State) error {
		self := 0
		if incoming.AccountUUID != "" {
			for _, a := range st.Accounts {
				if a.AccountUUID == incoming.AccountUUID {
					self = a.Number
				}
			}
		}
		if err := st.ValidateAlias(alias, self); err != nil {
			return err
		}
		slot, isNew := st.Upsert(incoming)
		if deliverBack {
			st.RecordDelivery(dir, slot.Number)
		}
		stored, created = *slot, isNew

		return nil
	}); err != nil {
		return vault.Account{}, false, err
	}

	if deliverBack {
		if err := writeBadge(dir, stored); err != nil {
			return vault.Account{}, false, fmt.Errorf("account %d is in the vault, but writing its badge back to %s failed: %w", stored.Number, dir, err)
		}
		k.emit(ctx, observability.EventBadgeIssued, stored.Number, slog.String("via", "adopt"))
	}

	return stored, created, nil
}

// Redeliver rewrites every recorded directory whose badge is stale: under an
// hour left, or an access token the vault has since replaced. It answers how
// many it rewrote. A directory that vanished is forgotten; one that holds a
// login of its own again is reported and forgotten, never overwritten.
func (k *Keyring) Redeliver(ctx context.Context) (int, error) {
	state, err := k.Store.Read()
	if err != nil {
		return 0, err
	}

	written := 0
	var errs []error
	for _, d := range state.Deliveries {
		// Re-read per directory: a delivery earlier in this loop may have renewed the account,
		// and a renewal revokes the access token every other directory still holds (measured
		// 2026-11-28 against the real endpoint: "OAuth token revoked"). Judging the rest
		// against the snapshot taken before that renewal would miss it.
		current, err := k.Store.Read()
		if err != nil {
			return written, errors.Join(append(errs, err)...)
		}
		stale, err := k.badgeIsStale(current, d)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotDelivered) {
			if err := k.forget(ctx, d.ConfigDir); err != nil {
				errs = append(errs, err)
			}
			if errors.Is(err, ErrNotDelivered) {
				errs = append(errs, fmt.Errorf("%s: %w", d.ConfigDir, err))
			}

			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.ConfigDir, err))

			continue
		}
		if !stale {
			continue
		}
		if _, err := k.Deliver(ctx, fmt.Sprint(d.Account), d.ConfigDir); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.ConfigDir, err))

			continue
		}
		written++
	}

	return written, errors.Join(errs...)
}

func (k *Keyring) badgeIsStale(state *vault.State, d vault.Delivery) (bool, error) {
	if _, err := os.Stat(d.ConfigDir); err != nil {
		return false, err
	}
	account, err := state.Resolve(fmt.Sprint(d.Account))
	if err != nil {
		return false, err
	}
	creds, err := readDocument(filepath.Join(d.ConfigDir, credentialsFile))
	if err != nil {
		return false, err
	}
	block, err := credential.Account(creds)
	if errors.Is(err, credential.ErrNoAccount) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	onDisk, err := credential.ReadTokens(block)
	if err != nil {
		return true, nil
	}
	if onDisk.RefreshToken != "" {
		return false, ErrNotDelivered
	}
	inVault, err := credential.ReadTokens(account.OAuth)
	if err != nil {
		return false, err
	}
	if onDisk.AccessToken != inVault.AccessToken {
		return true, nil
	}
	left, err := k.Renewal.Remaining(block)
	if err != nil {
		return true, nil
	}

	return left < reissueBelow, nil
}

func (k *Keyring) forget(ctx context.Context, dir string) error {
	return k.Store.Update(ctx, func(st *vault.State) error {
		st.ForgetDelivery(dir)

		return nil
	})
}

// Forget drops dir from the redelivery list and nothing else: no renewal, no
// badge rewritten or removed anywhere. It answers the directory as the list
// held it, matched on the cleaned absolute path so `a/./b/` finds `a/b`, and
// false when dir was not on the list. Asked 2026-12-01 for a caller that
// deletes a scratch directory it had a badge delivered to: Redeliver forgets
// a vanished directory too, but it also renews an account with under an hour
// left and rewrites every other badge, which is not the caller's business.
func (k *Keyring) Forget(ctx context.Context, dir string) (string, bool, error) {
	want, err := filepath.Abs(dir)
	if err != nil {
		return "", false, fmt.Errorf("resolving %s: %w", dir, err)
	}
	want = filepath.Clean(want)

	var forgotten string
	err = k.Store.Update(ctx, func(st *vault.State) error {
		for _, d := range st.Deliveries {
			held, err := filepath.Abs(d.ConfigDir)
			if err != nil || filepath.Clean(held) != want {
				continue
			}
			forgotten = d.ConfigDir

			break
		}
		if forgotten == "" {
			return nil
		}
		st.ForgetDelivery(forgotten)

		return nil
	})
	if err != nil {
		return "", false, err
	}

	return forgotten, forgotten != "", nil
}

func (k *Keyring) emit(ctx context.Context, event observability.Event, account int, attrs ...slog.Attr) {
	if k.Events == nil {
		return
	}
	k.Events.Emit(ctx, event, append([]slog.Attr{slog.Int("account", account)}, attrs...)...)
}

// writeBadge merges account's badge into dir's .credentials.json and its
// identity into dir's .claude.json. The caller holds the three locks.
func writeBadge(dir string, account vault.Account) error {
	badge, err := credential.Badge(account.OAuth)
	if err != nil {
		return err
	}
	if err := mergeInto(filepath.Join(dir, credentialsFile), func(live credential.Document) (credential.Document, error) {
		return credential.WithAccount(live, badge)
	}); err != nil {
		return err
	}
	if len(account.Identity) == 0 {
		return nil
	}

	return mergeInto(filepath.Join(dir, identityFile), func(live credential.Document) (credential.Document, error) {
		return credential.WithIdentity(live, account.Identity)
	})
}

func mergeInto(path string, merge func(credential.Document) (credential.Document, error)) error {
	live, err := readDocument(path)
	if err != nil {
		return err
	}
	merged, err := merge(live)
	if err != nil {
		return err
	}
	encoded, err := credential.Encode(merged)
	if err != nil {
		return err
	}

	return platform.WriteFileAtomic(path, encoded, 0o600)
}

// readDocument reads a JSON file as a Document; an absent file is a nil one.
func readDocument(path string) (credential.Document, error) {
	raw, err := platform.ReadFileIfRegular(path)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	doc, err := credential.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return doc, nil
}

func cleanDir(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("coordinator: no configuration directory given")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("coordinator: resolving %s: %w", dir, err)
	}

	return filepath.Clean(abs), nil
}
