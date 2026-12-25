package coordinator

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Server is kyomeid's HTTP side (docs/TEAM-COORDINATOR-PROPOSAL.md §4). It
// listens on loopback; a tunnel, a tailnet or a LAN address publishes it. It
// trusts nothing the transport says: members are known by their signature,
// and every badge leaves sealed to the member's own key.
type Server struct {
	Keyring *Keyring
	Now     func() time.Time
	// Log is for one line per request at the boundary. Catalog events go
	// through Keyring.Events.
	Log *slog.Logger

	// WaitPoll is how often a held /v1/wait re-reads the vault; WaitFor how
	// long it holds. Zero means 2 s and mesh.WaitFor.
	WaitPoll time.Duration
	WaitFor  time.Duration

	// Sleep, when set, is held while members depend on this machine.
	Sleep SleepGuard
	// Backup, when set, runs after each renewal check.
	Backup *Backup
	// Baton is where the renewal lease lives; nil is this machine's vault.
	// Holder names this coordinator to it -- stable across restarts, so a
	// restarted coordinator takes its own baton back -- and LeaseFor is how
	// long a lease lasts unrefreshed (DefaultLease when zero).
	Baton    Baton
	Holder   string
	LeaseFor time.Duration
	// PublicURL is the address members use, when kyomeid was told it; it is
	// recorded in the vault at TakeRole for `team invite` to put in an invite.
	PublicURL string

	verifier mesh.Verifier
	// sleepNote is guardSleep's last logged state; only CheckOnce touches it.
	sleepNote string
	// backupNote is backUp's last logged failure, under the same rule.
	backupNote string
	// lease is the baton as this process holds it; nil before TakeRole and
	// after the baton was lost. lost is closed when that happens.
	lease     atomic.Pointer[Lease]
	lost      chan struct{}
	lostOnce  sync.Once
	batonNote string
	// betweenSealAndVersion is a test's way into the one moment of a badges
	// answer -- between reading the version and sealing -- where another
	// process may renew an account.
	betweenSealAndVersion func()
	joins                 joinLimiter
	reports               memberLimiter
	epoch                 atomic.Uint64
	// signKey signs every answer (mesh.SignAnswer); set by TakeRole.
	signKey   atomic.Pointer[ed25519.PrivateKey]
	lastCheck atomic.Pointer[time.Time]
}

const maxJoinBody = mesh.MaxSignedBody

// TakeRole makes this process the coordinator: it increments the vault's
// epoch and serves badges under the new one (I-10, 02-architecture §4.2 step 1).
func (s *Server) TakeRole(ctx context.Context) (uint64, error) {
	if s.Baton == nil {
		s.Baton = &VaultBaton{Store: s.Keyring.Store}
	}
	if s.Holder == "" {
		s.Holder = "local"
	}
	if s.lost == nil {
		s.lost = make(chan struct{})
	}
	// Taking the baton is what advances the epoch: a coordinator that cannot
	// take it serves nobody, under any epoch.
	lease, err := s.Baton.Take(ctx, s.Holder, s.leaseFor(), s.Now())
	if err != nil {
		return 0, err
	}
	var key ed25519.PrivateKey
	if err := s.Keyring.Store.Update(ctx, func(st *vault.State) error {
		if s.PublicURL != "" {
			st.PublicURL = s.PublicURL
		}
		// A baton kept elsewhere (the arbiter) advances an epoch of its own;
		// the vault follows it, so it is the floor next time.
		if lease.Epoch > st.Epoch {
			st.Epoch = lease.Epoch
		}
		var err error
		key, err = st.EnsureCoordinatorKey()

		return err
	}); err != nil {
		return 0, err
	}
	s.signKey.Store(&key)
	s.lease.Store(&lease)
	s.epoch.Store(lease.Epoch)
	s.event(ctx, observability.EventCoordinatorStart, slog.Uint64("epoch", lease.Epoch))
	s.event(ctx, observability.EventEpochBump, slog.Uint64("epoch", lease.Epoch))

	return lease.Epoch, nil
}

// Handler routes the wire.
func (s *Server) Handler() http.Handler {
	s.verifier.Now = s.Now
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+mesh.PathJoin, s.join)
	mux.HandleFunc("GET "+mesh.PathBadges, s.badges)
	mux.HandleFunc("GET "+mesh.PathWait, s.wait)
	mux.HandleFunc("GET "+mesh.PathQuota, s.quota)
	mux.HandleFunc("POST "+mesh.PathReport, s.report)
	mux.HandleFunc("GET "+mesh.PathHealthz, func(w http.ResponseWriter, _ *http.Request) {
		writeWire(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET "+mesh.PathReadyz, s.ready)

	return s.logRequests(s.signAnswers(requireProtocol(mux)))
}

func (s *Server) badges(w http.ResponseWriter, r *http.Request) {
	member, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	epoch := s.epoch.Load()
	resp := mesh.BadgesResponse{Epoch: epoch, Badges: []mesh.SealedBadge{}, Unavailable: []mesh.Unavailable{}}

	// The version is taken BEFORE the badges are sealed. Another process may
	// renew an account at any moment; read in this order, a badge can only be
	// as new as its version or newer, and a newer one costs the member one
	// extra fetch at its next wait. The other order sends the old badge under
	// the new version: the member then waits on a version that is already
	// current, holding a token the renewal revoked.
	state, err := s.Keyring.Store.Read()
	if err != nil {
		s.internal(w, r, err)

		return
	}
	resp.Version = badgeVersion(state, member.Accounts, epoch)
	if s.betweenSealAndVersion != nil {
		s.betweenSealAndVersion()
	}

	for _, number := range member.Accounts {
		sealed, code := s.sealOne(r.Context(), member, number, epoch)
		if code != "" {
			resp.Unavailable = append(resp.Unavailable, mesh.Unavailable{Account: number, Code: code})
			s.event(r.Context(), observability.EventBadgeDenied, slog.Int("account", number), slog.String("member", member.Name), slog.String("code", code))

			continue
		}
		resp.Badges = append(resp.Badges, sealed)
		s.event(r.Context(), observability.EventBadgeIssued, slog.Int("account", number), slog.String("member", member.Name), slog.String("via", "mesh"))
	}

	now := s.Now().UTC()
	// LastSeenAt is a convenience for `team list`; a failure to record it
	// must not cost the member its badges.
	_ = s.Keyring.Store.Update(r.Context(), func(st *vault.State) error {
		if m := st.FindMember(member.ID); m != nil {
			m.LastSeenAt = &now
		}

		return nil
	})
	writeWire(w, http.StatusOK, resp)
}

// sealOne renews account number if it is under the reissue threshold, then
// seals its badge to the member. A renewal revokes every earlier access token,
// so the account's local deliveries are rewritten here; the other members
// learn of it through their /v1/wait.
func (s *Server) sealOne(ctx context.Context, member vault.Member, number int, epoch uint64) (mesh.SealedBadge, string) {
	ref := fmt.Sprint(number)
	prior := s.Keyring.accessTokenOf(ref)
	var account vault.Account
	var left time.Duration
	var err error
	if s.mayRenew(s.Now()) {
		account, left, err = s.Keyring.freshAccount(ctx, ref)
	} else {
		// Without the baton nothing is renewed, here either: the account is
		// handed out as stored while its token is still worth handing out.
		if account, left, err = s.Keyring.storedAccount(ref); err == nil && left < neverIssueBelow {
			return mesh.SealedBadge{}, "not-renewing"
		}
	}
	if err != nil {
		return mesh.SealedBadge{}, unavailableCode(err)
	}
	if prior != "" && prior != accessTokenIn(account.OAuth) {
		_, _ = s.Keyring.redeliverAccount(ctx, number, "")
	}
	badge, err := credential.Badge(account.OAuth)
	if err != nil {
		return mesh.SealedBadge{}, "unreadable"
	}
	expires := s.Now().Add(left).UTC().Truncate(time.Second)
	sealed, err := mesh.SealBadge(member.EncPub, mesh.BadgeInfo(mesh.Protocol, epoch, member.ID), mesh.BadgePayload{
		Account: number, Email: account.Email, OAuth: badge, Identity: account.Identity, ExpiresAt: expires, Epoch: epoch,
	})
	if err != nil {
		return mesh.SealedBadge{}, "unsealable"
	}

	return mesh.SealedBadge{Account: number, ExpiresAt: expires, Sealed: sealed}, ""
}

func unavailableCode(err error) string {
	var failed *refresh.FailedRenewal
	switch {
	case errors.Is(err, vault.ErrExported):
		return "exported"
	case errors.Is(err, refresh.ErrQuarantined):
		return "needs-login"
	case errors.Is(err, credential.ErrNoRefreshToken):
		return "cannot-renew"
	case errors.Is(err, vault.ErrNoSuchAccount):
		return "no-such-account"
	case errors.As(err, &failed):
		return "renew-failed"
	default:
		return "unavailable"
	}
}

func (s *Server) wait(w http.ResponseWriter, r *http.Request) {
	member, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	known := r.URL.Query().Get("version")
	poll, hold := s.WaitPoll, s.WaitFor
	if poll == 0 {
		poll = 2 * time.Second
	}
	if hold == 0 {
		hold = mesh.WaitFor
	}
	ctx, cancel := context.WithTimeout(r.Context(), hold)
	defer cancel()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		epoch := s.epoch.Load()
		state, err := s.Keyring.Store.Read()
		if err != nil {
			s.internal(w, r, err)

			return
		}
		// Re-read the member too: an assignment changed by `team assign`
		// changes what the version covers.
		current := state.FindMember(member.ID)
		if current == nil {
			writeError(w, http.StatusUnauthorized, mesh.CodeUnknownMember, "this member was revoked")

			return
		}
		version := badgeVersion(state, current.Accounts, epoch)
		if version != known {
			writeWire(w, http.StatusOK, mesh.WaitResponse{Changed: true, Version: version, Epoch: epoch})

			return
		}
		select {
		case <-ctx.Done():
			writeWire(w, http.StatusOK, mesh.WaitResponse{Changed: false, Version: version, Epoch: epoch})

			return
		case <-ticker.C:
		}
	}
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	resp := mesh.Ready{Status: "ok", Epoch: s.epoch.Load(), LastCheckAt: s.lastCheck.Load()}
	state, err := s.Keyring.Store.Read()
	if err != nil {
		// 200 still: a supervisor restarting kyomeid does not make an
		// unreadable vault readable (I-13). The status says what is wrong.
		s.Log.ErrorContext(r.Context(), "readyz: reading the vault", slog.String("error", err.Error()))
		resp.Status = "vault-unreadable"
		writeWire(w, http.StatusOK, resp)

		return
	}
	resp.Accounts = len(state.Accounts)
	for _, m := range state.Members {
		if !m.Pending {
			resp.Members++
		}
	}
	writeWire(w, http.StatusOK, resp)
}

// authenticate verifies the signature and answers the member, or writes the
// refusal and answers false. It reads the body, up to maxJoinBody, and puts
// it back for the handler.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (vault.Member, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJoinBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the body is too large")

		return vault.Member{}, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	state, err := s.Keyring.Store.Read()
	if err != nil {
		s.internal(w, r, err)

		return vault.Member{}, false
	}
	state.ExpirePending(s.Now())
	id, err := s.verifier.Verify(r, body, func(id string) (ed25519.PublicKey, bool) {
		m := state.FindMember(id)
		if m == nil {
			return nil, false
		}

		return m.SignPub, true
	})
	switch {
	case errors.Is(err, mesh.ErrUnknownMember):
		s.event(r.Context(), observability.EventBadgeDenied, slog.String("code", mesh.CodeUnknownMember))
		writeError(w, http.StatusUnauthorized, mesh.CodeUnknownMember, "this member is not known here: revoked, or its join expired")

		return vault.Member{}, false
	case err != nil:
		s.event(r.Context(), observability.EventBadgeDenied, slog.String("code", mesh.CodeBadSignature))
		writeError(w, http.StatusUnauthorized, mesh.CodeBadSignature, "the request signature is not valid (check the member's clock)")

		return vault.Member{}, false
	}
	member := *state.FindMember(id)
	if member.Pending {
		writeError(w, http.StatusForbidden, mesh.CodePending, "the operator has not approved this member yet; read them your code")

		return vault.Member{}, false
	}

	return member, true
}

// badgeVersion changes whenever any badge the member would receive changes:
// a renewal, an export, a quarantine, a new epoch, a new assignment. It is a
// hash, so it says that something changed and nothing about the tokens.
func badgeVersion(state *vault.State, accounts []int, epoch uint64) string {
	h := sha256.New()
	fmt.Fprintf(h, "kyomei-badge-version-v1|%d", epoch)
	for _, number := range accounts {
		fmt.Fprintf(h, "|%d", number)
		account, err := state.Resolve(fmt.Sprint(number))
		if err != nil {
			h.Write([]byte(":gone"))

			continue
		}
		fmt.Fprintf(h, ":%s:%t:%t", accessTokenIn(account.OAuth), account.ExportedAt != nil, account.Quarantined)
	}

	return hex.EncodeToString(h.Sum(nil))[:16]
}

// RenewLoop keeps every account a member receives above the reissue
// threshold, and the local deliveries fresh, every interval until ctx ends.
// Members learn of each renewal through /v1/wait.
func (s *Server) RenewLoop(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		s.CheckOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CheckOnce is one pass of RenewLoop.
func (s *Server) CheckOnce(ctx context.Context) {
	now := s.Now().UTC()
	defer s.lastCheck.Store(&now)
	s.refreshBaton(ctx, now)
	state, err := s.Keyring.Store.Read()
	if err != nil {
		s.Log.ErrorContext(ctx, "renewal check: reading the vault", slog.String("error", err.Error()))

		return
	}
	s.guardSleep(ctx, state)
	if !s.mayRenew(now) {
		// No baton, or too little of its lease left to finish a renewal in:
		// nothing below may renew. The backup still runs -- it renews nothing.
		s.backUp(ctx)

		return
	}
	s.readUsage(ctx, state)
	for _, number := range state.AssignedAccounts() {
		ref := fmt.Sprint(number)
		prior := s.Keyring.accessTokenOf(ref)
		account, err := s.Keyring.Renewal.EnsureFresh(ctx, ref, reissueBelow)
		if err != nil {
			// The renewal already logged its own event; an exported or
			// quarantined account is reported to members as unavailable.
			continue
		}
		if prior != "" && prior != accessTokenIn(account.OAuth) {
			_, _ = s.Keyring.redeliverAccount(ctx, number, "")
		}
	}
	if _, err := s.Keyring.Redeliver(ctx); err != nil {
		s.Log.WarnContext(ctx, "renewal check: redelivering local directories", slog.String("error", err.Error()))
	}
	s.backUp(ctx)
}

func (s *Server) event(ctx context.Context, e observability.Event, attrs ...slog.Attr) {
	if s.Keyring.Events != nil {
		s.Keyring.Events.Emit(ctx, e, attrs...)
	}
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.ErrorContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.String("error", err.Error()))
	writeError(w, http.StatusInternalServerError, mesh.CodeInternal, "the coordinator could not answer; see its log")
}

// logRequests writes one line per request: the boundary, not the inside. The
// query is left out -- it carries nothing secret today, and a log that never
// holds one cannot leak one later.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.Log.InfoContext(r.Context(), "request",
			slog.String("method", r.Method), slog.String("path", r.URL.Path),
			slog.Int("protocol", mesh.ProtocolOf(r.Header)),
			slog.Int("status", rec.status), slog.Duration("took", s.Now().Sub(start)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func writeWire(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeWire(w, status, mesh.ErrorBody{Error: mesh.ErrorDetail{Code: code, Message: message}})
}
