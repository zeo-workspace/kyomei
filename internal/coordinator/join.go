package coordinator

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// join is the one request nobody signs: the coordinator does not know the
// key yet. What stands in for the signature is the pairing code the operator
// compares, or -- for an invited join -- the proof only someone who opened
// the invite can make.
func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	if !s.joins.allow(s.Now()) {
		writeError(w, http.StatusTooManyRequests, mesh.CodeTooMany, "too many join requests; try again in a minute")

		return
	}
	var req mesh.JoinRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJoinBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the body is not a join request")

		return
	}
	name := strings.TrimSpace(req.Name)
	// An invited join is named by its invite; what the request says is unused.
	if req.InviteID == "" && !mesh.ValidMemberName(name) {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, fmt.Sprintf("the name must be 1 to %d printable characters", mesh.MaxNameLen))

		return
	}
	if err := mesh.ValidatePublicKeys(req.SignPub, req.EncPub); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the public keys are not usable")

		return
	}

	code := mesh.Fingerprint(req.SignPub, req.EncPub)
	var member vault.Member
	err := s.Keyring.Store.Update(r.Context(), func(st *vault.State) error {
		var err error
		if req.InviteID != "" {
			member, err = st.RedeemInvite(req.InviteID, func(proofKey []byte) bool {
				return mesh.VerifyJoinProof(proofKey, req.InviteID, req.SignPub, req.EncPub, req.Proof)
			}, code, req.SignPub, req.EncPub, s.Now())

			return err
		}
		member, err = st.RequestJoin(name, code, req.SignPub, req.EncPub, s.Now())

		return err
	})
	switch {
	case errors.Is(err, vault.ErrInviteRefused):
		s.event(r.Context(), observability.EventBadgeDenied, slog.String("code", mesh.CodeInviteRefused))
		writeError(w, http.StatusForbidden, mesh.CodeInviteRefused, "the invite is not valid: it expired, was already used, or the code was wrong")

		return
	case errors.Is(err, vault.ErrTooManyPending):
		writeError(w, http.StatusTooManyRequests, mesh.CodeTooMany, "too many join requests are waiting for the operator")

		return
	case errors.Is(err, vault.ErrNameTaken):
		writeError(w, http.StatusConflict, mesh.CodeBadRequest, "a member already has that name; choose another")

		return
	case err != nil:
		s.internal(w, r, err)

		return
	}
	if member.Pending {
		s.event(r.Context(), observability.EventMemberJoinRequested, slog.String("member", member.Name), slog.String("code", code))
	} else {
		s.event(r.Context(), observability.EventMemberApproved, slog.String("member", member.Name),
			slog.String("accounts", fmt.Sprint(member.Accounts)), slog.String("via", "invite"))
	}
	writeWire(w, http.StatusCreated, mesh.JoinResponse{MemberID: member.ID, Code: code, Approved: !member.Pending})
}

// joinLimiter allows a burst of joinBurst join requests, refilled one every
// joinEvery: an unauthenticated endpoint must not be a way to make the vault
// rewrite itself in a loop.
type joinLimiter struct {
	mu     sync.Mutex
	tokens float64
	at     time.Time
}

const (
	joinBurst = 10
	joinEvery = 6 * time.Second
)

func (l *joinLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at.IsZero() {
		l.tokens, l.at = joinBurst, now
	}
	l.tokens = min(joinBurst, l.tokens+now.Sub(l.at).Seconds()/joinEvery.Seconds())
	l.at = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--

	return true
}
