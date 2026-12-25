package coordinator

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The arbiter baton (docs/TEAM-MEMBER-PROPOSAL.md §10.2, phase A2): the lease
// lives in a Cloudflare Worker's Durable Object (arbiter/worker.js) that
// several coordinators reach, instead of in one machine's vault. The arbiter
// holds no account credential. Each request is signed with this machine's
// Ed25519 key, which the arbiter must list; the key, not Holder, is who holds
// the baton there.
//
// Clocks: the arbiter decides with its own clock, but the lease this side
// keeps ends at the time the request was SENT plus the lease granted. The
// arbiter's lease began later than that, so whatever the skew, this side
// stops renewing no later than the arbiter frees the baton.

// ErrArbiterRefused reports a request that an arbiter answered and would not
// take: a key it does not list, a bad signature, a stale or replayed request, a
// malformed body, or stored state it cannot read. It is there, then: a page of
// Cloudflare's own, once the Worker is deleted, is not this error.
var ErrArbiterRefused = errors.New("coordinator: the arbiter refused the request")

// arbiterDomain separates these signatures from any other use of the key.
const arbiterDomain = "kyomei-arbiter-v1\n"

// ArbiterBaton keeps the baton in the arbiter Worker.
type ArbiterBaton struct {
	// URL is the arbiter's base, e.g. https://arbiter.example.dev.
	URL string
	// Key signs every request; its public half is in the arbiter's HOLDER_KEYS.
	Key ed25519.PrivateKey
	// Client carries the requests; it must have a timeout.
	Client *http.Client
	// Store, when set, gives the floor for a new epoch: the vault's own, so a
	// coordinator moving onto an arbiter never serves below what its members
	// already saw.
	Store *vault.Store
	// Floor overrides Store as the source of the floor.
	Floor func() (uint64, error)
	// Origin is this machine's own tunnel, e.g. https://r-a1.example.dev:
	// while it holds the baton, the arbiter forwards members there. Empty,
	// the arbiter has nowhere to route and answers members no-holder.
	Origin string

	mu     sync.Mutex
	lastTS int64
}

type arbiterReply struct {
	Epoch     uint64 `json:"epoch"`
	TTLMs     int64  `json:"ttlMs"`
	Error     string `json:"error"`
	Detail    string `json:"detail"`
	Holder    string `json:"holder"`
	ExpiresAt int64  `json:"expiresAt"`
	// Version answers an announcement; Versions a take.
	Version  uint64             `json:"version"`
	Versions []AnnouncedVersion `json:"versions"`
	Arbiter  string             `json:"arbiter"`
}

// AnnouncedVersion is what the arbiter knows of one account's renewals.
type AnnouncedVersion struct {
	// Account is vault.Account.CopyID.
	Account string `json:"account"`
	Version uint64 `json:"version"`
	// Mine: this machine made the announcement, so no other can have spent
	// the token it was made for. It says nothing of a vault restored since
	// (Server.compareVersion).
	Mine bool `json:"mine"`
}

// Take implements Baton.
func (b *ArbiterBaton) Take(ctx context.Context, holder string, ttl time.Duration, now time.Time) (Lease, error) {
	floor, err := b.floor()
	if err != nil {
		return Lease{}, err
	}
	fields := map[string]any{"ttlMs": ttl.Milliseconds(), "floor": int64(floor)}
	if b.Origin != "" {
		fields["origin"] = b.Origin
	}
	reply, status, err := b.call(ctx, "take", fields)
	if err != nil {
		return Lease{}, err
	}
	if status == http.StatusConflict && reply.Error == "held" {
		return Lease{}, fmt.Errorf("%w (key %s at %s, until %s)", ErrBatonHeld, reply.Holder, b.URL,
			time.UnixMilli(reply.ExpiresAt).UTC().Format(time.RFC3339))
	}
	if err := b.refused("take", status, reply); err != nil {
		return Lease{}, err
	}

	lease := b.lease(holder, reply, ttl, now)
	lease.Versions, lease.ArbiterID = reply.Versions, reply.Arbiter

	return lease, nil
}

// Refresh implements Baton.
func (b *ArbiterBaton) Refresh(ctx context.Context, lease Lease, ttl time.Duration, now time.Time) (Lease, error) {
	reply, status, err := b.call(ctx, "refresh", map[string]any{"ttlMs": ttl.Milliseconds(), "epoch": int64(lease.Epoch)})
	if err != nil {
		return Lease{}, err
	}
	if status == http.StatusConflict && reply.Error == "lost" {
		return Lease{}, ErrBatonLost
	}
	if err := b.refused("refresh", status, reply); err != nil {
		return Lease{}, err
	}

	fresh := b.lease(lease.Holder, reply, ttl, now)
	fresh.ArbiterID = lease.ArbiterID

	return fresh, nil
}

// Release implements Baton.
func (b *ArbiterBaton) Release(ctx context.Context, lease Lease) error {
	reply, status, err := b.call(ctx, "release", map[string]any{"epoch": int64(lease.Epoch)})
	if err != nil {
		return err
	}

	return b.refused("release", status, reply)
}

// Announce says that a renewal of account is about to be made, from the copy
// held here, and answers the version of the token it will leave. It must
// succeed before the refresh token is used: from then on every copy below that
// version is known to be spent, even if this machine dies before it can tell
// anybody. A Fresh login owes nothing to the copies. The answer is
// ErrBatonLost when the baton is not this machine's, and *BehindError when this
// copy is not the current one.
func (b *ArbiterBaton) Announce(ctx context.Context, epoch uint64, account string, held vault.CopyState) (uint64, error) {
	from := held.Version
	fields := map[string]any{"epoch": int64(epoch), "account": account, "from": int64(from)}
	if held.Fresh {
		fields["fresh"] = true
	}
	reply, status, err := b.call(ctx, "announce", fields)
	if err != nil {
		return 0, err
	}
	switch {
	case status == http.StatusConflict && reply.Error == "lost":
		return 0, ErrBatonLost
	case status == http.StatusConflict && reply.Error == "behind":
		return 0, &BehindError{Version: reply.Version}
	case status == http.StatusConflict && reply.Error == "not-yours":
		return 0, ErrNotNamed
	}
	if err := b.refused("announce", status, reply); err != nil {
		return 0, err
	}
	if reply.Version <= from {
		return 0, fmt.Errorf("%w: it answered version %d to an announcement from %d", ErrArbiterRefused, reply.Version, from)
	}

	return reply.Version, nil
}

// BehindError reports a copy older than the last renewal announced.
type BehindError struct{ Version uint64 }

func (e *BehindError) Error() string {
	return fmt.Sprintf("coordinator: the account was renewed since (version %d): the copy here may be spent", e.Version)
}

// Unwrap makes it the refusal every other command knows.
func (e *BehindError) Unwrap() error { return refresh.ErrCopyBehind }

// ErrNotNamed reports a successor's announcement for an account it was not, or
// is no longer, named for.
var ErrNotNamed = errors.New("coordinator: this machine is not a successor for the account any more")

// NamedSuccessor is a successor as the arbiter knows it.
type NamedSuccessor struct {
	// Key is what it signs with, in base64url.
	Key string `json:"key"`
	// Accounts are the ones it may renew, by vault.Account.CopyID.
	Accounts []string `json:"accounts"`
}

// SetSuccessors names who, besides the leaders, may take the baton, and which
// accounts each may renew then. Only a leader's key is allowed to.
func (b *ArbiterBaton) SetSuccessors(ctx context.Context, named []NamedSuccessor) error {
	if named == nil {
		named = []NamedSuccessor{}
	}
	raw, status, err := b.send(ctx, "successors", "/v1/successors", map[string]any{"successors": named})
	if err != nil {
		return err
	}
	var reply arbiterReply
	_ = json.Unmarshal(raw, &reply)

	return b.refused("successors", status, reply)
}

func (b *ArbiterBaton) floor() (uint64, error) {
	switch {
	case b.Floor != nil:
		return b.Floor()
	case b.Store != nil:
		state, err := b.Store.Read()
		if err != nil {
			return 0, fmt.Errorf("coordinator: reading the vault's epoch before taking the arbiter's baton: %w", err)
		}

		return state.Epoch, nil
	}

	return 0, nil
}

// lease is the lease this side keeps: from the send time, for the shorter of
// what was asked and what was granted.
func (b *ArbiterBaton) lease(holder string, reply arbiterReply, asked time.Duration, sent time.Time) Lease {
	granted := time.Duration(reply.TTLMs) * time.Millisecond

	return Lease{Holder: holder, Epoch: reply.Epoch, ExpiresAt: sent.Add(min(asked, granted)).UTC()}
}

func (b *ArbiterBaton) refused(op string, status int, reply arbiterReply) error {
	if status == http.StatusOK {
		return nil
	}
	if reply.Error == "" {
		return fmt.Errorf("coordinator: something other than the arbiter answered %d to %s at %s", status, op, b.URL)
	}
	detail := reply.Error
	if reply.Detail != "" {
		detail += ": " + reply.Detail
	}

	return fmt.Errorf("%w: %s at %s answered %d %s", ErrArbiterRefused, op, b.URL, status, detail)
}

// timestamp is the request time in ms, strictly after the last one this
// process sent: the arbiter refuses any other as a replay.
func (b *ArbiterBaton) timestamp() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastTS = max(time.Now().UnixMilli(), b.lastTS+1)

	return b.lastTS
}

func (b *ArbiterBaton) marshal(v any) ([]byte, error) { return json.Marshal(v) }

func (b *ArbiterBaton) call(ctx context.Context, op string, fields map[string]any) (arbiterReply, int, error) {
	raw, status, err := b.send(ctx, op, "/v1/baton/"+op, fields)
	if err != nil {
		return arbiterReply{}, 0, err
	}
	var reply arbiterReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return arbiterReply{}, 0, fmt.Errorf("coordinator: the arbiter at %s answered %s with %d and no JSON", b.URL, op, status)
	}

	return reply, status, nil
}

// send posts fields to path, and again when the arbiter takes the request for
// a replay: kyomeid and the commands share this machine's key, so another
// request, stamped in the same millisecond or later, may arrive first.
func (b *ArbiterBaton) send(ctx context.Context, op, path string, fields map[string]any) ([]byte, int, error) {
	for tries := 1; ; tries++ {
		raw, status, err := b.sendOnce(ctx, op, path, fields)
		var reply arbiterReply
		if err != nil || status != http.StatusUnauthorized || tries == 3 ||
			json.Unmarshal(raw, &reply) != nil || reply.Error != "replayed" {
			return raw, status, err
		}
	}
}

// sendOnce signs fields, stamped with a fresh request time, and posts them.
func (b *ArbiterBaton) sendOnce(ctx context.Context, op, path string, fields map[string]any) ([]byte, int, error) {
	fields["ts"] = b.timestamp()
	body, err := b.marshal(fields)
	if err != nil {
		return nil, 0, err
	}
	req, err := signedRequest(ctx, b.URL, path, b.Key, body)
	if err != nil {
		return nil, 0, fmt.Errorf("coordinator: building the arbiter %s request for %s: %w", op, b.URL, err)
	}
	client := b.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("coordinator: asking the arbiter at %s to %s: %w", b.URL, describe(op), err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxArbiterAnswer))
	if err != nil {
		return nil, 0, fmt.Errorf("coordinator: reading the arbiter's %s answer from %s: %w", op, b.URL, err)
	}

	return raw, resp.StatusCode, nil
}

// maxArbiterAnswer bounds an answer: a roster of the arbiter's 1,000 members
// at most is well under it.
const maxArbiterAnswer = 256 << 10

func describe(op string) string {
	switch op {
	case "roster":
		return "list who is online"
	case "successors":
		return "name the successors"
	case "announce":
		return "announce a renewal"
	}

	return op + " the baton"
}

// Roster is who the arbiter has seen: the baton's holder, each coordinator
// key with its last request, and each member the holder answered through the
// route. Times are Unix milliseconds.
type Roster struct {
	// Arbiter is its id (Lease.ArbiterID).
	Arbiter      string              `json:"arbiter"`
	Now          int64               `json:"now"`
	Holder       *RosterHolder       `json:"holder"`
	Versions     []AnnouncedVersion  `json:"versions"`
	Coordinators []RosterCoordinator `json:"coordinators"`
	Members      []RosterMember      `json:"members"`
}

// RosterHolder is the baton's holder while its lease runs.
type RosterHolder struct {
	Key       string `json:"key"`
	Epoch     uint64 `json:"epoch"`
	ExpiresAt int64  `json:"expiresAt"`
	Origin    string `json:"origin"`
}

// RosterCoordinator is a listed key and the time of its last request.
type RosterCoordinator struct {
	Key      string `json:"key"`
	LastSeen int64  `json:"lastSeen"`
}

// RosterMember is a member the holder answered through the route.
type RosterMember struct {
	ID       string `json:"id"`
	LastSeen int64  `json:"lastSeen"`
}

// Roster asks the arbiter who is online; only a key it lists may ask.
func (b *ArbiterBaton) Roster(ctx context.Context) (Roster, error) {
	raw, status, err := b.send(ctx, "roster", "/v1/roster", map[string]any{})
	if err != nil {
		return Roster{}, err
	}
	if status != http.StatusOK {
		var reply arbiterReply
		_ = json.Unmarshal(raw, &reply)

		return Roster{}, b.refused("roster", status, reply)
	}
	var roster Roster
	if err := json.Unmarshal(raw, &roster); err != nil {
		return Roster{}, fmt.Errorf("coordinator: the arbiter at %s answered roster with no roster: %w", b.URL, err)
	}

	return roster, nil
}

// signedMessage is what the signature covers: the domain, the path, the body.
// Binding the path keeps a signed take from being replayed as a release.
func signedMessage(path string, body []byte) []byte {
	return append([]byte(arbiterDomain+path+"\n"), body...)
}

func signedRequest(ctx context.Context, base, path string, key ed25519.PrivateKey, body []byte) (*http.Request, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("no arbiter key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Kyomei-Key", base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	req.Header.Set("Kyomei-Signature", base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, signedMessage(path, body))))

	return req, nil
}
