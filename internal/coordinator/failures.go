package coordinator

import (
	"context"
	"log/slog"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/sensor"
)

// failureKeeps is how long a session's failure still says something about its
// account; a tick runs every minute, so an older one waited for a machine that
// slept.
const failureKeeps = time.Hour

// SessionFailure is a session's turn that ended because of its account.
type SessionFailure struct {
	Account   int    `json:"account"`
	ConfigDir string `json:"configDir"`
	Kind      string `json:"kind"`
}

// collectFailures takes the markers `kyomei-hook stop-failure` left in the
// folders kyomei delivers to, and makes the usage of their accounts due now.
// The marker decides nothing else: a jailed session can write one, so what
// moves a folder or pauses an account stays the usage read that follows.
//
// It runs before Redeliver, which rewrites badges: a failure older than the
// folder's badge may belong to the account the folder had before.
func (k *Keyring) collectFailures(ctx context.Context) ([]SessionFailure, error) {
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	now := k.Renewal.Now()
	var found []SessionFailure
	for _, d := range state.Deliveries {
		failure, ok := sensor.TakeFailure(d.ConfigDir, now)
		if !ok || now.Sub(failure.At) > failureKeeps {
			continue
		}
		target, err := platform.ResolveTarget(d.ConfigDir, k.getenv, k.Home)
		if err != nil {
			continue
		}
		written, err := platform.ModTime(target.Credentials())
		if err != nil || !failure.At.After(written) {
			continue
		}
		found = append(found, SessionFailure{Account: d.Account, ConfigDir: d.ConfigDir, Kind: failure.Kind})
		k.emit(ctx, observability.EventSessionFailure, d.Account,
			slog.String("configDir", d.ConfigDir), slog.String("kind", failure.Kind))
	}
	if len(found) == 0 || k.QuotaStore == nil {
		return found, nil
	}

	return found, k.QuotaStore.Update(ctx, func(c *quota.Cache) error {
		for _, f := range found {
			c.Hurry(f.Account, now)
		}

		return nil
	})
}
