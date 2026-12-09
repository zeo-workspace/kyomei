package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lucascouts/kyomei/internal/mesh"
)

// FakeCloudflare stands in for api.cloudflare.com: the four calls kyomei
// makes about one Access application, with the answers' real shape.
type FakeCloudflare struct {
	mu       sync.Mutex
	tokens   map[string]string // id -> name
	policies map[string]fakePolicy
	next     int
	calls    []string
	// refuse answers every call 403, like a token without the permission.
	refuse bool
}

type fakePolicy struct {
	Name       string
	Precedence int
	TokenID    string
}

const (
	fakeAccount  = "acc0000000000000000000000000000a"
	fakeApp      = "a9900000-0000-0000-0000-00000000000a"
	fakeAPIToken = "cf-api-token-that-must-stay-in-the-keyring"
)

func (f *FakeCloudflare) serve(t *testing.T) *httptest.Server {
	t.Helper()
	f.tokens, f.policies = map[string]string{}, map[string]fakePolicy{}
	base := "/client/v4/accounts/" + fakeAccount + "/access"
	ok := func(w http.ResponseWriter, result any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": result})
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, base))
		if r.Header.Get("Authorization") != "Bearer "+fakeAPIToken || strings.Contains(r.URL.String(), fakeAPIToken) {
			t.Errorf("%s %s: the API token is not in the Authorization header alone", r.Method, r.URL)
		}
		if f.refuse {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 10000, "message": "Authentication error"}}})

			return
		}
		body, _ := io.ReadAll(r.Body)
		path := strings.TrimPrefix(r.URL.Path, base)
		switch {
		case r.Method == http.MethodPost && path == "/service_tokens":
			var in struct{ Name, Duration string }
			_ = json.Unmarshal(body, &in)
			f.next++
			id := fmt.Sprintf("tok-%d", f.next)
			f.tokens[id] = in.Name
			ok(w, map[string]any{"id": id, "name": in.Name, "client_id": id + ".access", "client_secret": "secret-of-" + id, "expires_at": "2027-12-09T00:00:00Z", "duration": in.Duration})
		case r.Method == http.MethodGet && path == "/service_tokens":
			list := []map[string]any{}
			for id, name := range f.tokens {
				list = append(list, map[string]any{"id": id, "name": name})
			}
			ok(w, list)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/service_tokens/"):
			delete(f.tokens, strings.TrimPrefix(path, "/service_tokens/"))
			ok(w, map[string]any{})
		case r.Method == http.MethodGet && path == "/apps/"+fakeApp+"/policies":
			list := []map[string]any{}
			for id, p := range f.policies {
				list = append(list, map[string]any{"id": id, "name": p.Name, "precedence": p.Precedence})
			}
			ok(w, list)
		case r.Method == http.MethodPost && path == "/apps/"+fakeApp+"/policies":
			var in struct {
				Name       string
				Decision   string
				Precedence int
				Include    []struct {
					ServiceToken struct {
						TokenID string `json:"token_id"`
					} `json:"service_token"`
				}
			}
			_ = json.Unmarshal(body, &in)
			if in.Decision != "non_identity" || len(in.Include) != 1 {
				t.Errorf("policy = %s; want a Service Auth policy including exactly one service token", body)
			}
			for _, p := range f.policies {
				if p.Precedence == in.Precedence {
					t.Errorf("policy precedence %d is already taken", in.Precedence)
				}
			}
			f.next++
			id := fmt.Sprintf("pol-%d", f.next)
			f.policies[id] = fakePolicy{Name: in.Name, Precedence: in.Precedence, TokenID: in.Include[0].ServiceToken.TokenID}
			ok(w, map[string]any{"id": id})
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/apps/"+fakeApp+"/policies/"):
			delete(f.policies, strings.TrimPrefix(path, "/apps/"+fakeApp+"/policies/"))
			ok(w, map[string]any{})
		default:
			t.Errorf("unexpected Cloudflare call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)

	return ts
}

// accessRig is a memberRig whose coordinator is set up to make Access tokens.
func newAccessRig(t *testing.T) (*memberRig, *FakeCloudflare, func(args ...string) (int, string, string)) {
	t.Helper()
	r := newMemberRig(t)
	cf := &FakeCloudflare{}
	ts := cf.serve(t)
	_ = r.secrets.Put(context.Background(), "cloudflare", cloudflareTokenAttrs, []byte(fakeAPIToken))
	cli := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runWith(context.Background(), args, &stdout, &stderr, deps{secrets: r.secrets, cloudflareAPI: ts.URL + "/client/v4"})

		return code, stdout.String(), stderr.String()
	}
	if code, _, stderr := cli("team", "access", "--account-id", fakeAccount, "--app-id", fakeApp); code != exitActed {
		t.Fatalf("team access exit %d: %s", code, stderr)
	}

	return r, cf, cli
}

// The part of the invite the operator still did by hand: one command now
// makes the member's Access service token, lets it through the application,
// and puts both halves in the line.
func TestTeamInviteMakesTheMembersAccessToken(t *testing.T) {
	r, cf, cli := newAccessRig(t)
	code, stdout, stderr := cli("team", "invite", "nei", "--accounts", "1", "--url", r.url, "--json")
	if code != exitActed {
		t.Fatalf("team invite exit %d: %s", code, stderr)
	}
	if strings.Contains(stdout+stderr, fakeAPIToken) {
		t.Fatal("the Cloudflare API token was printed")
	}
	var view inviteView
	_ = json.Unmarshal([]byte(stdout), &view)
	payload, _, err := mesh.OpenInvite(view.Code, view.Invite)
	if err != nil {
		t.Fatal(err)
	}
	if payload.AccessID != "tok-1.access" || payload.AccessSecret != "secret-of-tok-1" {
		t.Errorf("the invite carries Access pair %q / %q, want the one Cloudflare just made", payload.AccessID, payload.AccessSecret)
	}
	if cf.tokens["tok-1"] != "kyomei-member-nei" || len(cf.policies) != 1 {
		t.Fatalf("at Cloudflare: tokens %v, policies %v", cf.tokens, cf.policies)
	}
	for _, p := range cf.policies {
		if p.TokenID != "tok-1" || !strings.Contains(p.Name, "nei") {
			t.Errorf("the policy = %+v, want one naming nei and admitting tok-1", p)
		}
	}
	// A second member gets a policy of its own, at the next precedence.
	if code, _, stderr := cli("team", "invite", "bia", "--accounts", "1", "--url", r.url, "--json"); code != exitActed {
		t.Fatalf("second invite exit %d: %s", code, stderr)
	}
	if len(cf.tokens) != 2 || len(cf.policies) != 2 {
		t.Errorf("after two invites: %d token(s), %d policies", len(cf.tokens), len(cf.policies))
	}
	// The secret is not kept on the coordinator: it exists in the line only.
	raw, _ := json.Marshal(func() any { st, _ := r.store.Read(); return st.Invites }())
	if bytes.Contains(raw, []byte("secret-of-tok")) {
		t.Error("the vault keeps the member's Access secret")
	}
}

// Removing a member takes its way through the edge away too.
func TestRevokingRemovesTheMembersAccessTokenAndPolicy(t *testing.T) {
	r, cf, cli := newAccessRig(t)
	_, stdout, _ := cli("team", "invite", "nei", "--accounts", "1", "--url", r.url, "--json")
	var view inviteView
	_ = json.Unmarshal([]byte(stdout), &view)
	codeFile := t.TempDir() + "/code"
	if err := writeCode(codeFile, view.Code); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := cli("join", "--invite", view.Invite, "--code-file", codeFile); code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
	if code, _, stderr := cli("team", "revoke", "nei", "--keep-badges"); code != exitActed {
		t.Fatalf("revoke exit %d: %s", code, stderr)
	}
	if len(cf.tokens) != 0 || len(cf.policies) != 0 {
		t.Errorf("after the revocation Cloudflare still has tokens %v, policies %v", cf.tokens, cf.policies)
	}

	// An invite nobody used is cleaned the same way.
	cli("team", "invite", "bia", "--accounts", "1", "--url", r.url, "--json")
	if code, _, stderr := cli("team", "revoke", "bia"); code != exitActed {
		t.Fatalf("revoking an invite exit %d: %s", code, stderr)
	}
	if len(cf.tokens) != 0 || len(cf.policies) != 0 {
		t.Errorf("after revoking an unused invite: tokens %v, policies %v", cf.tokens, cf.policies)
	}
}

func TestAnInviteIsNotRecordedWhenCloudflareRefuses(t *testing.T) {
	r, cf, cli := newAccessRig(t)
	cf.refuse = true
	code, _, stderr := cli("team", "invite", "nei", "--accounts", "1", "--url", r.url)
	if code != exitError || !strings.Contains(stderr, "Authentication error") {
		t.Errorf("invite with Cloudflare refusing exit %d, want 1 with its reason: %s", code, stderr)
	}
	if st, _ := r.store.Read(); len(st.Invites) != 0 {
		t.Error("an invite was recorded without its Access token")
	}
	// A token made by hand still works with Cloudflare refusing the API.
	if code, _, stderr := cli("team", "invite", "nei", "--accounts", "1", "--url", r.url, "--access-id", "x.access", "--access-secret-file", r.accessSecretFile(t)); code != exitActed {
		t.Errorf("invite with a hand-made token exit %d: %s", code, stderr)
	}
}

// Invites expire unused, and a failed step can leave something behind: the
// sweep removes what kyomei made and nothing references, and nothing else.
func TestTheSweepRemovesOnlyWhatKyomeiMadeAndNobodyUses(t *testing.T) {
	r, cf, cli := newAccessRig(t)
	cli("team", "invite", "nei", "--accounts", "1", "--url", r.url, "--json")
	cf.mu.Lock()
	// kyomei-nei is the name the first member's token got when it was made by
	// hand on 2026-12-09: the same prefix, not kyomei's to remove.
	cf.tokens["orphan"], cf.tokens["mine"], cf.tokens["by-hand"] = "kyomei-member-gone", "ci-deploy", "kyomei-nei"
	cf.policies["orphan-pol"] = fakePolicy{Name: "kyomei member gone", Precedence: 50, TokenID: "orphan"}
	cf.policies["theirs"] = fakePolicy{Name: "kyomei members", Precedence: 60, TokenID: "by-hand"}
	cf.mu.Unlock()

	// Without --apply it only says what it would remove.
	code, stdout, stderr := cli("team", "access", "--sweep")
	if code != exitActed || !strings.Contains(stdout, "kyomei-member-gone") || len(cf.tokens) != 4 || len(cf.policies) != 3 {
		t.Fatalf("a dry sweep exit %d, stdout %q, %d tokens, %d policies: %s", code, stdout, len(cf.tokens), len(cf.policies), stderr)
	}
	if code, _, stderr = cli("team", "access", "--sweep", "--apply"); code != exitActed {
		t.Fatalf("sweep --apply exit %d: %s", code, stderr)
	}
	left := []string{}
	for id := range cf.tokens {
		left = append(left, id)
	}
	slices.Sort(left)
	if !slices.Equal(left, []string{"by-hand", "mine", "tok-1"}) {
		t.Errorf("tokens after the sweep = %v, want the live invite's and the two kyomei did not make", left)
	}
	if _, kept := cf.policies["theirs"]; !kept || len(cf.policies) != 2 {
		t.Errorf("policies after the sweep = %v", cf.policies)
	}
	if code, _, _ = cli("team", "access", "--sweep", "--apply"); code != exitNothing {
		t.Errorf("a second sweep exit %d, want 2", code)
	}
}

func TestAccessNeedsItsAPITokenInTheKeyring(t *testing.T) {
	r, _, cli := newAccessRig(t)
	_ = r.secrets.Delete(context.Background(), cloudflareTokenAttrs)
	code, _, stderr := cli("team", "invite", "nei", "--accounts", "1", "--url", r.url)
	if code != exitError || !strings.Contains(stderr, "service=cloudflare") {
		t.Errorf("invite without the API token exit %d, want 1 naming where it is looked for: %s", code, stderr)
	}
}

func writeCode(path, code string) error {
	return writeFile0600(path, []byte(code+"\n"))
}
