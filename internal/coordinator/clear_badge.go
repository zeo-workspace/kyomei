package coordinator

import (
	"context"
	"errors"
	"fmt"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrHostBadge reports a ClearBadge asked for the host's own Claude Code,
// which `switch` and `restore --host` manage.
var ErrHostBadge = errors.New("coordinator: the host's own Claude Code keeps its login")

// ClearBadge takes the badge out of configDir: the login block first, then the
// identity that goes with it. Everything else in both files stays. It answers
// whether there was one to take out.
//
// A login with a refresh token is the folder's own and is never touched. For
// an access-only one, mine decides: it gets the vault as it is now and the
// folder's access token, read under Claude Code's locks, so a delivery that
// landed since the caller last looked is seen.
func (k *Keyring) ClearBadge(ctx context.Context, configDir string, mine func(st *vault.State, accessToken string) bool) (bool, error) {
	dir, err := cleanDir(configDir)
	if err != nil {
		return false, err
	}
	target, err := k.resolve(dir)
	if err != nil {
		return false, err
	}
	if host, err := k.resolve(""); err == nil && host.ConfigDir == target.ConfigDir {
		return false, fmt.Errorf("%w: %s", ErrHostBadge, dir)
	}
	// Looked at without the locks first: a folder that holds no badge, or is
	// gone, must not get lock directories created beside it.
	if token, err := badgeToken(target); err != nil || token == "" {
		return false, err
	}

	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return false, err
	}
	cleared, clearErr := k.clearLocked(target, mine)

	return cleared, errors.Join(clearErr, release())
}

func (k *Keyring) clearLocked(target platform.ClaudeTarget, mine func(*vault.State, string) bool) (bool, error) {
	token, err := badgeToken(target)
	if err != nil || token == "" {
		return false, err
	}
	state, err := k.Store.Read()
	if err != nil {
		return false, err
	}
	if !mine(state, token) {
		return false, nil
	}
	if err := mergeInto(target.Credentials(), func(live credential.Document) (credential.Document, error) {
		return credential.WithoutAccount(live), nil
	}); err != nil {
		return false, err
	}
	settings, err := readDocument(target.GlobalConfig)
	if err != nil {
		return true, err
	}
	if _, ok := settings.Get(credential.IdentityKey); !ok {
		return true, nil
	}

	return true, mergeInto(target.GlobalConfig, func(live credential.Document) (credential.Document, error) {
		return credential.WithoutIdentity(live), nil
	})
}

// badgeToken is the access token of the access-only login in target, "" when
// it holds no login or one of its own.
func badgeToken(target platform.ClaudeTarget) (string, error) {
	creds, err := readDocument(target.Credentials())
	if err != nil {
		return "", err
	}
	block, err := credential.Account(creds)
	if errors.Is(err, credential.ErrNoAccount) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", target.ConfigDir, err)
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return "", fmt.Errorf("%s: %w", target.ConfigDir, err)
	}
	if tokens.RefreshToken != "" {
		return "", nil
	}

	return tokens.AccessToken, nil
}

// HoldsToken reports whether accessToken is the current one of an account in st.
func HoldsToken(st *vault.State, accessToken string) bool {
	for _, a := range st.Accounts {
		if accessToken != "" && accessTokenIn(a.OAuth) == accessToken {
			return true
		}
	}

	return false
}
