package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// served is a coordinator over httptest with one account in its vault, and a
// member client already joined -- pending until the test approves it.
type served struct {
	f      *fixture
	server *Server
	http   *httptest.Server
	member *mesh.Client
	code   string
	// wire records every response body, to assert what crossed it.
	wire *bytes.Buffer
}

func newServed(t *testing.T) *served {
	t.Helper()
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "work", false); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Keyring: f.keyring, Now: func() time.Time { return testNow },
		Log:      slog.New(slog.NewJSONHandler(io.Discard, nil)),
		WaitPoll: 10 * time.Millisecond, WaitFor: 300 * time.Millisecond,
	}
	if _, err := s.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	wire := &bytes.Buffer{}
	handler := s.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		wire.Write(rec.Body.Bytes())
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(ts.Close)

	client := memberOf(t, ts.URL)
	joined, err := client.Join(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	client.MemberID = joined.MemberID

	return &served{f: f, server: s, http: ts, member: client, code: joined.Code, wire: wire}
}

func memberOf(t *testing.T, url string) *mesh.Client {
	t.Helper()
	client, err := mesh.NewClient(url)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	client.Keys, client.Now = keys, func() time.Time { return testNow }

	return client
}

func (s *served) approve(t *testing.T, accounts ...int) {
	t.Helper()
	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		_, err := st.Approve(s.code, accounts, testNow)

		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAMemberGetsNothingUntilApproved(t *testing.T) {
	s := newServed(t)
	if s.code != mesh.Fingerprint(s.member.Keys.SignPublic(), s.member.Keys.EncPublic()) {
		t.Errorf("join answered code %s, not the keys' fingerprint", s.code)
	}
	if _, err := s.member.Badges(context.Background()); !errors.Is(err, mesh.ErrPending) {
		t.Fatalf("badges before approval: err = %v, want ErrPending", err)
	}
}

// The core promise: the member gets a usable badge, the wire never carries a
// token in clear, and no refresh token reaches the member at all (I-2, I-9).
func TestAnApprovedMemberGetsASealedBadgeWithoutARefreshToken(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	resp, err := s.member.Badges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Epoch != 1 || len(resp.Badges) != 1 || len(resp.Unavailable) != 0 {
		t.Fatalf("badges = %+v", resp)
	}
	if bytes.Contains(s.wire.Bytes(), []byte("sk-ant-")) || bytes.Contains(s.wire.Bytes(), []byte("example.invalid")) {
		t.Fatal("a token or an e-mail crossed the wire in clear")
	}
	payload, err := mesh.OpenBadge(s.member.Keys.Enc, mesh.BadgeInfo(mesh.Protocol, resp.Epoch, s.member.MemberID), resp.Badges[0].Sealed)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := credential.ReadTokens(payload.OAuth)
	if err != nil || tokens.AccessToken == "" || tokens.RefreshToken != "" {
		t.Errorf("opened badge tokens = %+v, %v; want an access token and no refresh token", tokens, err)
	}
	if bytes.Contains(payload.OAuth, []byte("refreshToken")) {
		t.Error("the badge carries a refreshToken key (I-2: omit it, never blank it)")
	}
}

func TestAnotherKeyUnderTheMembersIDIsRefused(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	impostor := memberOf(t, s.http.URL)
	impostor.MemberID = s.member.MemberID
	if _, err := impostor.Badges(context.Background()); err == nil || errors.Is(err, mesh.ErrPending) {
		t.Fatalf("an impostor's request: err = %v, want a signature refusal", err)
	}
}

func TestARevokedMemberIsRefused(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		_, err := st.Revoke("ana")

		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.member.Badges(context.Background()); !errors.Is(err, mesh.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
	if _, err := s.member.Wait(context.Background(), ""); !errors.Is(err, mesh.ErrRefused) {
		t.Fatalf("wait err = %v, want ErrRefused", err)
	}
}

// A renewal revokes every earlier access token, so the member must learn of
// it: the held /v1/wait returns as soon as the version moves.
func TestWaitReturnsWhenTheCoordinatorRenews(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	first, err := s.member.Badges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := s.member.Wait(context.Background(), first.Version)
	if err != nil || quiet.Changed {
		t.Fatalf("a wait with nothing new = %+v, %v; want unchanged after the hold", quiet, err)
	}

	done := make(chan mesh.WaitResponse, 1)
	go func() {
		w, _ := s.member.Wait(context.Background(), first.Version)
		done <- w
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := s.f.keyring.Renewal.EnsureFresh(context.Background(), "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-done:
		if !w.Changed || w.Version == first.Version {
			t.Errorf("wait after a renewal = %+v", w)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the wait did not return after a renewal")
	}
}

func TestUnavailableAccountsAreNamedNotSilent(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	_ = s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.MarkExported(1, testNow)

		return nil
	})
	resp, err := s.member.Badges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Badges) != 0 || len(resp.Unavailable) != 1 || resp.Unavailable[0].Code != "exported" {
		t.Errorf("badges of an exported account = %+v", resp)
	}
}

func TestEachStartIsANewEpoch(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	if _, err := s.server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	resp, err := s.member.Badges(context.Background())
	if err != nil || resp.Epoch != 2 {
		t.Fatalf("epoch after a restart = %d, %v; want 2", resp.Epoch, err)
	}
}

func TestJoinRefusesWhatItCannotUse(t *testing.T) {
	s := newServed(t)
	post := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, s.http.URL+mesh.PathJoin, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(mesh.ProtocolHeader, strconv.Itoa(mesh.Protocol))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()

		return resp.StatusCode
	}
	if code := post(`{"name":"x","signPub":"AAAA","encPub":"AAAA"}`); code != http.StatusBadRequest {
		t.Errorf("unusable keys: HTTP %d, want 400", code)
	}
	if code := post(`not json`); code != http.StatusBadRequest {
		t.Errorf("not json: HTTP %d, want 400", code)
	}
	// ana is pending; four more fill MaxPending, the next is refused.
	for i := 0; i < vault.MaxPending-1; i++ {
		if _, err := memberOf(t, s.http.URL).Join(context.Background(), "m"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := memberOf(t, s.http.URL).Join(context.Background(), "one-too-many"); err == nil {
		t.Error("a join past MaxPending was accepted")
	}
}

// I-13: readiness never fails because the pool is empty.
func TestReadyAnswersOnAnEmptyVault(t *testing.T) {
	root := t.TempDir()
	store := vault.New(platform.Paths{VaultFile: filepath.Join(root, "v.json"), KeyFile: filepath.Join(root, "k")})
	s := &Server{Keyring: &Keyring{Store: store}, Now: time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, mesh.PathReadyz, nil))
	var ready mesh.Ready
	_ = json.Unmarshal(rec.Body.Bytes(), &ready)
	if rec.Code != http.StatusOK || ready.Status != "ok" || ready.Accounts != 0 {
		t.Errorf("readyz on an empty vault = %d %+v", rec.Code, ready)
	}
}

func TestTheStartupGuardSeesARunningCoordinator(t *testing.T) {
	s := newServed(t)
	client, _ := mesh.NewClient(s.http.URL)
	if err := s.f.keyring.GuardStartup(context.Background(), client); !errors.Is(err, ErrAnotherCoordinator) {
		t.Errorf("guard against a live coordinator: %v", err)
	}
	// What a tunnel answers while nothing listens behind it.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer down.Close()
	free, _ := mesh.NewClient(down.URL)
	if err := s.f.keyring.GuardStartup(context.Background(), free); err != nil {
		t.Errorf("guard against a 502: %v", err)
	}
}

func TestAMemberBadgeNeverOverwritesALoginOfItsOwn(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "own", 8*time.Hour)
	target, err := platform.ResolveTarget(dir, func(string) string { return "" }, "")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	badge, _ := json.Marshal(map[string]any{"accessToken": token("sk-ant-oat01-", "z"), "expiresAt": testNow.Add(time.Hour).UnixMilli()})
	if err := f.keyring.WriteMemberBadge(context.Background(), target, badge, nil); !errors.Is(err, ErrNotDelivered) {
		t.Fatalf("err = %v, want ErrNotDelivered", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".credentials.json")); !bytes.Equal(before, after) {
		t.Error("the directory's own login was touched")
	}
}
