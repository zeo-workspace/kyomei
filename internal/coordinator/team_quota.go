package coordinator

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// quota answers a member the usage of the accounts it is assigned
// (docs/TEAM-MEMBER-PROPOSAL.md §6), from this machine's cache. It reads
// nothing from the provider: readUsage does, on the renewal check's schedule.
func (s *Server) quota(w http.ResponseWriter, r *http.Request) {
	member, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	state, err := s.Keyring.Store.Read()
	if err != nil {
		s.internal(w, r, err)

		return
	}
	cache := &quota.Cache{}
	if s.Keyring.QuotaStore != nil {
		if cache, err = s.Keyring.QuotaStore.Read(); err != nil {
			s.internal(w, r, err)

			return
		}
	}
	resp := mesh.QuotaResponse{Accounts: []mesh.AccountQuota{}}
	for _, c := range candidatesOf(state, cache, s.Keyring.placed(), s.Keyring.liveSessions(state)) {
		// Only what this member receives: another member's account, or one
		// nobody was assigned, is none of its business.
		if !slices.Contains(member.Accounts, c.Account) {
			continue
		}
		entry := mesh.AccountQuota{
			Account: c.Account, Plan: c.Plan, Sessions: c.Sessions, PlanEnded: c.Ended, PlanEndsAt: c.EndsAt,
			// Not eligible once its plan ended, so that a member that does not
			// know PlanEnded keeps away from it too. A `disable` on this
			// machine is its own choice, as a member's is: it is not told.
			Eligible: (c.Eligible || c.Out == strategy.OutDisabled) && !c.Ended,
		}
		if c.Reading != nil {
			if entry.Reading, err = json.Marshal(c.Reading); err != nil {
				s.internal(w, r, err)

				return
			}
		}
		resp.Accounts = append(resp.Accounts, entry)
	}
	writeWire(w, http.StatusOK, resp)
}

// readUsage keeps the usage readings current while members depend on them.
// PollQuota already decides which accounts are due, and counts an assigned
// account as in use.
func (s *Server) readUsage(ctx context.Context, state *vault.State) {
	if s.Keyring.Quota == nil || s.Keyring.QuotaStore == nil || len(state.AssignedAccounts()) == 0 {
		return
	}
	if _, err := s.Keyring.PollQuota(ctx, false); err != nil {
		s.Log.WarnContext(ctx, "renewal check: reading usage", slog.String("error", err.Error()))
	}
}
