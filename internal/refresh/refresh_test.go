package refresh

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

func token(prefix, fill string) string { return prefix + strings.Repeat(fill, 95) }

var testNow = time.UnixMilli(1_900_000_000_000)

// RotatingRenewer stands in for the token endpoint: every call consumes the
// refresh token it is given and issues the next one, as Anthropic's does.
type RotatingRenewer struct {
	calls atomic.Int32
	delay time.Duration
}

func (r *RotatingRenewer) Renew(ctx context.Context, refreshToken string) (Grant, error) {
	n := r.calls.Add(1)
	time.Sleep(r.delay)

	return Grant{
		AccessToken:  token("sk-ant-oat01-", string(rune('a'+n))),
		RefreshToken: token("sk-ant-ort01-", string(rune('a'+n))),
		ExpiresAt:    testNow.Add(8 * time.Hour),
	}, nil
}

// RefusingRenewer answers invalid_grant, as for a consumed refresh token.
type RefusingRenewer struct{}

func (RefusingRenewer) Renew(context.Context, string) (Grant, error) {
	return Grant{}, ErrInvalidGrant
}

func seeded(t *testing.T, expiresAt time.Time) *vault.Store {
	t.Helper()
	root := t.TempDir()
	store := vault.New(platform.Paths{VaultFile: filepath.Join(root, "v.json"), KeyFile: filepath.Join(root, "k", "key")})
	block, _ := json.Marshal(map[string]any{
		"accessToken":  token("sk-ant-oat01-", "0"),
		"refreshToken": token("sk-ant-ort01-", "0"),
		"expiresAt":    expiresAt.UnixMilli(),
		"scopes":       []string{"user:inference"},
	})
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "u", OAuth: block})

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return store
}

func TestAFreshTokenIsNotRenewed(t *testing.T) {
	renewer := &RotatingRenewer{}
	r := &Renewal{Store: seeded(t, testNow.Add(3*time.Hour)), Renewer: renewer, Now: func() time.Time { return testNow }}
	if _, err := r.EnsureFresh(context.Background(), "1", time.Hour); err != nil {
		t.Fatal(err)
	}
	if renewer.calls.Load() != 0 {
		t.Error("a token with three hours left was renewed")
	}
}

func TestARenewalIsPersistedWithEveryOtherField(t *testing.T) {
	store := seeded(t, testNow.Add(10*time.Minute))
	r := &Renewal{Store: store, Renewer: &RotatingRenewer{}, Now: func() time.Time { return testNow }}
	got, err := r.EnsureFresh(context.Background(), "1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := store.Read()
	persisted, _ := credential.ReadTokens(state.Accounts[0].OAuth)
	returned, _ := credential.ReadTokens(got.OAuth)
	if persisted != returned || !strings.HasSuffix(persisted.RefreshToken, "b") {
		t.Errorf("persisted %v, returned %v", persisted.ExpiresAtMillis, returned.ExpiresAtMillis)
	}
	if !strings.Contains(string(state.Accounts[0].OAuth), "user:inference") {
		t.Error("the renewal dropped the scopes")
	}
}

// TestConcurrentRenewalsCallUpstreamOnce is I-11. Without the
// compare-and-swap the second process would renew with the refresh token the
// first had just consumed -- invalid_grant on the real endpoint.
func TestConcurrentRenewalsCallUpstreamOnce(t *testing.T) {
	store := seeded(t, testNow.Add(time.Minute))
	renewer := &RotatingRenewer{delay: 50 * time.Millisecond}
	var wg sync.WaitGroup
	results := make([]string, 4)
	for i := range results {
		wg.Go(func() {
			r := &Renewal{Store: store, Renewer: renewer, Now: func() time.Time { return testNow }}
			got, err := r.EnsureFresh(context.Background(), "1", time.Hour)
			if err != nil {
				t.Error(err)

				return
			}
			tokens, _ := credential.ReadTokens(got.OAuth)
			results[i] = tokens.AccessToken
		})
	}
	wg.Wait()
	if n := renewer.calls.Load(); n != 1 {
		t.Errorf("upstream called %d times, want 1", n)
	}
	for _, r := range results {
		if r != results[0] {
			t.Errorf("processes disagree on the access token")
		}
	}
}

func TestInvalidGrantQuarantinesAndPersists(t *testing.T) {
	store := seeded(t, testNow.Add(-time.Minute))
	r := &Renewal{Store: store, Renewer: RefusingRenewer{}, Now: func() time.Time { return testNow }}
	if _, err := r.EnsureFresh(context.Background(), "1", time.Hour); !errors.Is(err, ErrQuarantined) {
		t.Fatalf("err = %v, want ErrQuarantined", err)
	}
	state, _ := store.Read()
	if !state.Accounts[0].Quarantined {
		t.Fatal("the quarantine was not persisted")
	}
	if _, err := r.EnsureFresh(context.Background(), "1", time.Hour); !errors.Is(err, ErrQuarantined) {
		t.Errorf("a quarantined account was tried again: %v", err)
	}
}

func TestHTTPRenewerSpeaksTheMeasuredProtocol(t *testing.T) {
	var body tokenRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s with %q", r.Method, r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"access_token":"A","refresh_token":"R","expires_in":28800}`))
	}))
	defer server.Close()

	renewer := &HTTPRenewer{Client: server.Client(), Endpoint: server.URL, Now: func() time.Time { return testNow }}
	grant, err := renewer.Renew(context.Background(), "old")
	if err != nil {
		t.Fatal(err)
	}
	if body.GrantType != "refresh_token" || body.RefreshToken != "old" || body.ClientID != clientID {
		t.Errorf("request = %+v", body)
	}
	if grant.AccessToken != "A" || grant.RefreshToken != "R" || !grant.ExpiresAt.Equal(testNow.Add(8*time.Hour)) {
		t.Errorf("grant = %+v", grant)
	}
}

func TestHTTPRenewerClassifiesRefusals(t *testing.T) {
	for _, tc := range []struct {
		status   int
		body     string
		terminal bool
	}{
		{400, `{"error":"invalid_grant","error_description":"sk-ant-ort01-secret"}`, true},
		{400, `{"error":"refresh_token_reused"}`, true},
		{429, `{"error":"rate_limited"}`, false},
		{500, `oops`, false},
		{200, `{"access_token":"A"}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		renewer := &HTTPRenewer{Client: server.Client(), Endpoint: server.URL, Now: time.Now}
		_, err := renewer.Renew(context.Background(), "t")
		server.Close()
		if err == nil {
			t.Errorf("%d %s: no error", tc.status, tc.body)

			continue
		}
		if errors.Is(err, ErrInvalidGrant) != tc.terminal {
			t.Errorf("%d %s: terminal=%v, err %v", tc.status, tc.body, !tc.terminal, err)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("error echoes the body: %v", err)
		}
	}
}
