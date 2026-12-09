package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lucascouts/kyomei/internal/vault"
)

// SleepGuard keeps the machine awake while it is held. Hold is idempotent,
// and is called on every renewal check so that a lock lost in between is
// taken again.
type SleepGuard interface {
	Hold(why string) error
	Release() error
}

// guardSleep holds the sleep lock exactly while some approved member receives
// an account: its badge lasts hours, and only this machine can renew it
// (docs/TEAM-MEMBER-PROPOSAL.md §9). With nobody depending on it, the machine
// is free to suspend. It logs on a change of state only, and a refused lock
// is a warning, never a reason to skip the renewals.
func (s *Server) guardSleep(ctx context.Context, state *vault.State) {
	if s.Sleep == nil {
		return
	}
	members := 0
	for _, m := range state.Members {
		if !m.Pending && len(m.Accounts) > 0 {
			members++
		}
	}
	note := ""
	if members == 0 {
		if err := s.Sleep.Release(); err != nil {
			note = "release failed: " + err.Error()
		}
	} else {
		why := fmt.Sprintf("%d members hold badges that only this machine renews", members)
		if members == 1 {
			why = "1 member holds a badge that only this machine renews"
		}
		note = "held"
		if err := s.Sleep.Hold(why); err != nil {
			note = "refused: " + err.Error()
		}
	}
	if note == s.sleepNote {
		return
	}
	s.sleepNote = note
	switch note {
	case "held":
		s.Log.InfoContext(ctx, "blocking sleep: members depend on this machine's renewals", slog.Int("members", members))
	case "":
		s.Log.InfoContext(ctx, "sleep allowed again: no member holds a badge")
	default:
		s.Log.WarnContext(ctx, "sleep is not blocked: a suspended coordinator renews nothing, and the members' badges expire",
			slog.Int("members", members), slog.String("error", note))
	}
}

// backUp runs the configured backup after a renewal check, when the vault
// holds something the last backup does not. It logs each backup taken, and a
// failure once per distinct error: the status file keeps the latest.
func (s *Server) backUp(ctx context.Context) {
	if s.Backup == nil {
		return
	}
	result, err := s.Backup.Run(ctx, false)
	note := ""
	switch {
	case errors.Is(err, ErrBackupOff):
	case err != nil:
		note = err.Error()
	case !result.Skipped:
		s.Log.InfoContext(ctx, "vault backed up", slog.String("remote", result.Remote), slog.String("object", result.Object),
			slog.Int("accounts", result.Accounts), slog.Int("members", result.Members), slog.Int("pruned", len(result.Pruned)))
		if result.PruneError != "" {
			s.Log.WarnContext(ctx, "old backups were not pruned", slog.String("error", result.PruneError))
		}
	}
	if note != "" && note != s.backupNote {
		s.Log.WarnContext(ctx, "the vault backup failed; the newest backup on the remote predates the last renewal", slog.String("error", note))
	}
	s.backupNote = note
}
