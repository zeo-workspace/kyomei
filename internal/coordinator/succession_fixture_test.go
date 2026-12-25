package coordinator

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// SingleUseUpstream stands in for the token endpoint the way it matters here:
// a refresh token works once, and using it again loses the account.
type SingleUseUpstream struct {
	mu     sync.Mutex
	clock  *shiftedClock
	next   int
	alive  map[string]int
	Reused []string
	Calls  int
	// Fail, when set, is what the next renewal answers.
	Fail error
}

func (u *SingleUseUpstream) login(account int) (access, refreshToken string) {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.issue(account)
}

func (u *SingleUseUpstream) issue(account int) (string, string) {
	u.next++
	refreshToken := fmt.Sprintf("sk-ant-ort01-%090d%05d", account, u.next)
	u.alive[refreshToken] = account

	return fmt.Sprintf("sk-ant-oat01-%090d%05d", account, u.next), refreshToken
}

func (u *SingleUseUpstream) Renew(_ context.Context, token string) (refresh.Grant, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Calls++
	if err := u.Fail; err != nil {
		u.Fail = nil

		return refresh.Grant{}, err
	}
	account, ok := u.alive[token]
	if !ok {
		u.Reused = append(u.Reused, token[len(token)-8:])

		return refresh.Grant{}, refresh.ErrInvalidGrant
	}
	delete(u.alive, token)
	access, next := u.issue(account)

	return refresh.Grant{AccessToken: access, RefreshToken: next, ExpiresAt: u.clock.Now().Add(8 * time.Hour)}, nil
}

// shiftedClock is the real clock, moved: the arbiter keeps its own, so only
// what the machines measure against each other's logins can be moved.
type shiftedClock struct{ shift atomic.Int64 }

func (c *shiftedClock) Now() time.Time          { return time.Now().Add(time.Duration(c.shift.Load())) }
func (c *shiftedClock) Advance(d time.Duration) { c.shift.Add(int64(d)) }

// machine is one coordinator: its vault, its server and its tunnel.
type machine struct {
	server  *Server
	arbiter *ArbiterBaton
	http    *httptest.Server
	up      *atomic.Bool
}

// pair is a coordinator and a successor behind one arbiter, with two accounts
// and a member that is neither.
type pair struct {
	clock     *shiftedClock
	upstream  *SingleUseUpstream
	url       string
	leader    *machine
	successor *machine
	standby   *Standby
	keys      mesh.MemberKeys
	member    *mesh.Client
}

func newMachine(t *testing.T, name, arbiterURL string, key ed25519.PrivateKey, clock *shiftedClock, upstream *SingleUseUpstream) *machine {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	store := vault.New(platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "cfg", "key")})
	gate := &RenewalGate{
		Holder: func() (string, error) { return name, nil }, Now: clock.Now,
		Dial: func(url string) (*ArbiterBaton, error) { return arbiterFor(url, key), nil },
	}
	m := &machine{up: &atomic.Bool{}, arbiter: arbiterFor(arbiterURL, key)}
	m.up.Store(true)
	m.arbiter.Store = store
	m.server = &Server{
		Keyring: &Keyring{Store: store, Home: root, Renewal: &refresh.Renewal{Store: store, Renewer: upstream, Now: clock.Now, Gate: gate.Allow}},
		Now:     clock.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		WaitPoll: 5 * time.Millisecond, WaitFor: 50 * time.Millisecond,
		Baton: m.arbiter, Holder: name, LeaseFor: 5 * time.Minute,
	}

	return m
}

// open publishes m through a tunnel that can go down.
func (m *machine) open(t *testing.T) {
	t.Helper()
	handler := m.server.Handler()
	m.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.up.Load() {
			w.WriteHeader(http.StatusBadGateway)

			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(m.http.Close)
	m.arbiter.Origin = m.http.URL
}

func (m *machine) read(t *testing.T) *vault.State {
	t.Helper()
	state, err := m.server.Keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return state
}

func (m *machine) account(t *testing.T, number int) vault.Account {
	t.Helper()
	account, err := m.read(t).Resolve(fmt.Sprint(number))
	if err != nil {
		t.Fatal(err)
	}

	return *account
}

func (m *machine) update(t *testing.T, fn func(st *vault.State) error) {
	t.Helper()
	if err := m.server.Keyring.Store.Update(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

// vanish is the machine gone without a word: its tunnel answers nothing and
// its lease ran out. What it believes about itself does not change.
func (m *machine) vanish(t *testing.T) {
	t.Helper()
	m.up.Store(false)
	lease := m.server.lease.Load()
	if err := m.arbiter.Release(context.Background(), *lease); err != nil {
		t.Fatal(err)
	}
}

func (u *SingleUseUpstream) account(t *testing.T, number int, left time.Duration) vault.Account {
	t.Helper()
	access, refreshToken := u.login(number)
	oauth, err := json.Marshal(map[string]any{
		"accessToken": access, "refreshToken": refreshToken, "expiresAt": u.clock.Now().Add(left).UnixMilli(),
		"scopes": []string{"user:inference", "user:profile"},
	})
	if err != nil {
		t.Fatal(err)
	}

	return vault.Account{
		Email: fmt.Sprintf("a%d@example.invalid", number), AccountUUID: fmt.Sprintf("acct-%d", number), OAuth: oauth,
		Identity: json.RawMessage(fmt.Sprintf(`{"accountUuid":"acct-%d"}`, number)),
	}
}

func approved(id string, keys mesh.MemberKeys, accounts, successor []int) vault.Member {
	return vault.Member{ID: id, Name: id, Code: id, SignPub: keys.SignPublic(), EncPub: keys.EncPublic(), Accounts: accounts, Successor: successor}
}

func newPair(t *testing.T) *pair {
	t.Helper()
	clock := &shiftedClock{}
	p := &pair{clock: clock, upstream: &SingleUseUpstream{clock: clock, alive: map[string]int{}}}
	leaderKey := newKey(t)
	p.url, _ = startArbiter(t, "", pub(leaderKey))
	p.leader = newMachine(t, "leader", p.url, leaderKey, clock, p.upstream)
	p.leader.open(t)

	var err error
	if p.keys, err = mesh.GenerateMemberKeys(); err != nil {
		t.Fatal(err)
	}
	memberKeys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	p.leader.update(t, func(st *vault.State) error {
		for n := 1; n <= 2; n++ {
			st.Upsert(p.upstream.account(t, n, 8*time.Hour))
		}
		st.Members = []vault.Member{approved("aaaaaaaa0001", p.keys, []int{1}, nil), approved("aaaaaaaa0002", memberKeys, []int{1, 2}, nil)}
		_, _, err := st.SetSuccessor("aaaaaaaa0001", []int{1})

		return err
	})

	if _, err := p.leader.server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.leader.server.CheckOnce(context.Background())
	coordinatorKey, err := p.leader.read(t).EnsureCoordinatorKey()
	if err != nil {
		t.Fatal(err)
	}

	p.successor = newMachine(t, "aaaaaaaa0001", p.url, p.keys.Sign, clock, p.upstream)
	p.successor.server.AnswerKey = p.keys.Sign
	p.successor.open(t)
	client := func(url, id string, keys mesh.MemberKeys, pinned ed25519.PublicKey) *mesh.Client {
		c, err := mesh.NewClient(url)
		if err != nil {
			t.Fatal(err)
		}
		c.MemberID, c.Keys, c.CoordinatorPub, c.Now = id, keys, pinned, clock.Now

		return c
	}
	p.member = client(p.url, "aaaaaaaa0002", memberKeys, mesh.PublicOf(coordinatorKey))
	p.standby = &Standby{
		Server: p.successor.server,
		Holder: client(p.url, "aaaaaaaa0001", p.keys, mesh.PublicOf(coordinatorKey)),
		Tunnel: client(p.successor.http.URL, "", mesh.MemberKeys{}, p.keys.SignPublic()),
		After:  10 * time.Minute, Every: 5 * time.Millisecond,
	}

	return p
}

// copied brings the successor's copy up to date.
func (p *pair) copied(t *testing.T) {
	t.Helper()
	copied, resp, err := p.standby.Holder.Succession(context.Background())
	if err != nil {
		t.Fatalf("fetching the copy: %v", err)
	}
	if err := p.standby.store(context.Background(), copied, resp); err != nil {
		t.Fatal(err)
	}
}

// takesOver runs the successor from the coordinator's silence to standing in.
func (p *pair) takesOver(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if alone, err := p.standby.follow(ctx); alone || err != nil {
		t.Fatalf("at the first silence: alone = %t, err = %v; want it to wait", alone, err)
	}
	p.clock.Advance(p.standby.After)
	alone, err := p.standby.follow(ctx)
	if !alone || err != nil {
		t.Fatalf("after %s of silence: alone = %t, err = %v", p.standby.After, alone, err)
	}
	if !p.standby.takeOver(ctx) {
		t.Fatal("the successor did not take over")
	}
}

func refreshOf(t *testing.T, a vault.Account) string {
	t.Helper()
	tokens, err := credential.ReadTokens(a.OAuth)
	if err != nil {
		t.Fatal(err)
	}

	return tokens.RefreshToken
}

func (p *pair) noReuse(t *testing.T) {
	t.Helper()
	p.upstream.mu.Lock()
	defer p.upstream.mu.Unlock()
	if len(p.upstream.Reused) > 0 {
		t.Errorf("a spent refresh token was used again: %v", p.upstream.Reused)
	}
}
