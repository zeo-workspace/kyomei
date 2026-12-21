package coordinator

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The route and the roster (docs/TEAM-MEMBER-PROPOSAL.md §10.2): members use
// the arbiter's URL and reach whichever coordinator holds the baton.

func b64(k []byte) string { return base64.RawURLEncoding.EncodeToString(k) }

// holderAt takes the arbiter's baton for key, naming origin as its tunnel.
func holderAt(t *testing.T, url string, key []byte, origin string, ttl time.Duration) (*ArbiterBaton, Lease) {
	t.Helper()
	b := arbiterFor(url, key)
	b.Origin = origin
	lease, err := b.Take(context.Background(), "h", ttl, time.Now())
	if err != nil {
		t.Fatalf("take naming %s: %v", origin, err)
	}

	return b, lease
}

func getVia(t *testing.T, url string, header http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)

	return resp.StatusCode, string(out)
}

func TestC13AnApprovedMemberGetsItsBadgesThroughTheArbiter(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	holderAt(t, url, a, s.http.URL, time.Minute)

	via := memberOf(t, url)
	via.MemberID, via.Keys = s.member.MemberID, s.member.Keys
	resp, err := via.Badges(context.Background())
	if err != nil {
		t.Fatalf("badges through the arbiter: %v", err)
	}
	if len(resp.Badges) != 1 || resp.Epoch != 1 {
		t.Fatalf("badges through the arbiter = %+v", resp)
	}
}

// echo is a holder's tunnel that answers what it received.
func echo(t *testing.T) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var mu sync.Mutex
	var seen []*http.Request
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r)
		mu.Unlock()
		w.Header().Set("Kyomei-Protocol", "1")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method, "uri": r.URL.RequestURI(), "body": string(body),
			"auth": r.Header.Get("Authorization"), "accessId": r.Header.Get("Cf-Access-Client-Id"),
			"accessSecret": r.Header.Get("Cf-Access-Client-Secret"),
		})
	}))
	t.Cleanup(ts.Close)

	return ts, &seen
}

func TestC13TheRequestReachesTheHolderUnchanged(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	tunnel, _ := echo(t)
	holderAt(t, url, a, tunnel.URL, time.Minute)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, url+"/v1/join?x=1&y=%2F", strings.NewReader(`{"name":"ana"}`))
	req.Header.Set("Authorization", "kyomei m1:1:n:sig")
	req.Header.Set("CF-Access-Client-Id", "id.access")
	req.Header.Set("CF-Access-Client-Secret", "not-a-real-secret")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("status %d: %v", resp.StatusCode, err)
	}
	want := map[string]string{
		"method": "POST", "uri": "/v1/join?x=1&y=%2F", "body": `{"name":"ana"}`,
		"auth": "kyomei m1:1:n:sig", "accessId": "id.access", "accessSecret": "not-a-real-secret",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s reached the holder as %q, want %q", k, got[k], v)
		}
	}
}

func TestC14WithNoHolderTheArbiterAnswers503(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	if code, out := getVia(t, url+"/readyz", nil); code != 503 || !strings.Contains(out, "no-holder") {
		t.Errorf("never taken: %d %s, want 503 no-holder", code, out)
	}

	tunnel, _ := echo(t)
	b, lease := holderAt(t, url, a, tunnel.URL, time.Minute)
	if err := b.Release(context.Background(), lease); err != nil {
		t.Fatal(err)
	}
	if code, out := getVia(t, url+"/readyz", nil); code != 503 || !strings.Contains(out, "no-holder") {
		t.Errorf("released: %d %s, want 503 no-holder", code, out)
	}

	holderAt(t, url, a, tunnel.URL, time.Second)
	time.Sleep(1200 * time.Millisecond)
	if code, out := getVia(t, url+"/readyz", nil); code != 503 || !strings.Contains(out, "no-holder") {
		t.Errorf("lease run out: %d %s, want 503 no-holder", code, out)
	}
}

func TestC15AHolderThatDoesNotAnswerIs502WithoutItsTunnel(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := "http://" + l.Addr().String()
	_ = l.Close()
	holderAt(t, url, a, gone, time.Minute)
	code, out := getVia(t, url+"/readyz", nil)
	if code != 502 || !strings.Contains(out, "holder-unreachable") || strings.Contains(out, l.Addr().String()) {
		t.Errorf("%d %s, want 502 holder-unreachable not naming %s", code, out, gone)
	}
}

func TestC16OnlyTheMemberPathsAreForwarded(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	tunnel, seen := echo(t)
	holderAt(t, url, a, tunnel.URL, time.Minute)
	for _, path := range []string{"/", "/admin", "/v1/other", "/v1/baton/../../admin", "/v1/badges/extra", "/v1/roster"} {
		code, _ := getVia(t, url+path, nil)
		if code != 404 {
			t.Errorf("GET %s: %d, want 404", path, code)
		}
	}
	for _, path := range []string{"/v1/badges", "/v1/wait?version=v", "/v1/quota", "/healthz", "/readyz"} {
		if code, out := getVia(t, url+path, nil); code != 200 {
			t.Errorf("GET %s: %d %s, want it forwarded", path, code, out)
		}
	}
	if len(*seen) != 5 {
		t.Errorf("the holder saw %d requests, want only the 5 member ones", len(*seen))
	}
}

func TestC17AfterTheHolderChangesRequestsReachTheNewOne(t *testing.T) {
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	first, firstSeen := echo(t)
	second, secondSeen := echo(t)
	ab, lease := holderAt(t, url, a, first.URL, time.Minute)
	getVia(t, url+"/healthz", nil)
	if err := ab.Release(context.Background(), lease); err != nil {
		t.Fatal(err)
	}
	holderAt(t, url, b, second.URL, time.Minute)
	getVia(t, url+"/healthz", nil)
	if len(*firstSeen) != 1 || len(*secondSeen) != 1 {
		t.Fatalf("first saw %d, second %d; want one each", len(*firstSeen), len(*secondSeen))
	}
}

func TestC18ABadOriginIsRefusedNamingTheField(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	bad := arbiterFor(url, a)
	for _, origin := range []string{
		"http://example.com", "https://example.com/path", "https://example.com/?q=1",
		"https://user:pw@example.com", "ftp://example.com", "not a url",
		"https://" + strings.Repeat("a", 520) + ".dev",
	} {
		b := bad
		b.Origin = origin
		_, err := b.Take(context.Background(), "h", time.Minute, time.Now())
		if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "origin") {
			t.Errorf("origin %.40q: %v, want 400 naming origin", origin, err)
		}
	}
	ok := arbiterFor(url, a) // one sender: its request times keep rising
	for _, origin := range []string{"https://r-a1.example.dev", "https://r.example.dev:8443/", "http://127.0.0.1:7650"} {
		b := ok
		b.Origin = origin
		lease, err := b.Take(context.Background(), "h", time.Minute, time.Now())
		if err != nil {
			t.Errorf("origin %q refused: %v", origin, err)

			continue
		}
		_ = b.Release(context.Background(), lease)
	}
}

func memberSeen(r Roster, id string) bool {
	for _, m := range r.Members {
		if m.ID == id {
			return true
		}
	}

	return false
}

func TestC19TheRosterNamesTheHolderTheCoordinatorsAndTheMembers(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	a, b := newKey(t), newKey(t)
	url, _ := startArbiter(t, "", pub(a), pub(b))
	ab, lease := holderAt(t, url, a, s.http.URL, time.Minute)
	if _, err := arbiterFor(url, b).Take(context.Background(), "b", time.Minute, time.Now()); err == nil {
		t.Fatal("b took a held baton")
	}
	via := memberOf(t, url)
	via.MemberID, via.Keys = s.member.MemberID, s.member.Keys
	if _, err := via.Badges(context.Background()); err != nil {
		t.Fatal(err)
	}

	roster, err := ab.Roster(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h := roster.Holder
	if h == nil || h.Key != b64(pub(a)) || h.Epoch != lease.Epoch || h.Origin != s.http.URL || h.ExpiresAt <= roster.Now {
		t.Errorf("holder = %+v, want key a, epoch %d, origin %s, still running", h, lease.Epoch, s.http.URL)
	}
	keys := map[string]bool{}
	for _, c := range roster.Coordinators {
		if c.LastSeen <= 0 {
			t.Errorf("coordinator %s with no last request", c.Key)
		}
		keys[c.Key] = true
	}
	if !keys[b64(pub(a))] || !keys[b64(pub(b))] {
		t.Errorf("coordinators %+v, want both keys", roster.Coordinators)
	}
	if !memberSeen(roster, s.member.MemberID) {
		t.Errorf("members %+v, want %s", roster.Members, s.member.MemberID)
	}

	_, err = arbiterFor(url, newKey(t)).Roster(context.Background())
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), url) {
		t.Errorf("a key not listed: %v, want 403 naming %s", err, url)
	}
	body := `{"ts":` + strconv.FormatInt(time.Now().UnixMilli()+5000, 10) + `}`
	if code, out := rawPost(t, url, "/v1/roster", a, b, body); code != 401 {
		t.Errorf("signed by another key: %d %s, want 401", code, out)
	}
}

func TestC20ARefusedMemberIsNotInTheRoster(t *testing.T) {
	s := newServed(t) // joined, never approved: the holder refuses its badges
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	ab, _ := holderAt(t, url, a, s.http.URL, time.Minute)
	via := memberOf(t, url)
	via.MemberID, via.Keys = s.member.MemberID, s.member.Keys
	if _, err := via.Badges(context.Background()); err == nil {
		t.Fatal("an unapproved member got its badges")
	}
	stranger := memberOf(t, url)
	stranger.MemberID = "m-forged"
	_, _ = stranger.Badges(context.Background())

	roster, err := ab.Roster(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(roster.Members) != 0 {
		t.Errorf("members %+v, want none: every request was refused", roster.Members)
	}
}

func TestC22AnUnknownRosterFormatIsRefusedAndTheRouteStillWorks(t *testing.T) {
	a := newKey(t)
	foreign := filepath.Join(t.TempDir(), "roster.json")
	if err := os.WriteFile(foreign, []byte(`{"format":2,"members":{"m1":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	url, _ := startArbiterWith(t, []string{"--roster", foreign}, pub(a))
	tunnel, seen := echo(t)
	ab, _ := holderAt(t, url, a, tunnel.URL, time.Minute)
	h := http.Header{"Authorization": {"kyomei m2:1:n:sig"}}
	if code, out := getVia(t, url+"/v1/badges", h); code != 200 || len(*seen) != 1 {
		t.Fatalf("route with a foreign roster: %d %s", code, out)
	}
	for range 2 {
		_, err := ab.Roster(context.Background())
		if err == nil || !strings.Contains(err.Error(), "unknown-format") {
			t.Fatalf("roster: %v, want unknown-format (and again: never overwritten)", err)
		}
	}
}

func TestC15TheHoldersEdgeAnswersNeverNameItsTunnel(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	const host = "secret-tunnel.example.dev"
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What Cloudflare answers for the holder: no Kyomei-Protocol header.
		w.Header().Set("Set-Cookie", "CF_AppSession=x; Domain="+host)
		if r.URL.Path == "/v1/badges" {
			w.Header().Set("Location", "https://team.cloudflareaccess.com/login/"+host)
			w.WriteHeader(http.StatusFound)

			return
		}
		w.WriteHeader(530)
		_, _ = io.WriteString(w, "Error 1033 Cloudflare Tunnel error: "+host)
	}))
	t.Cleanup(edge.Close)
	holderAt(t, url, a, edge.URL, time.Minute)
	for path, want := range map[string]int{"/v1/badges": 403, "/readyz": 502} {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url+path, nil)
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var headers strings.Builder
		_ = resp.Header.Write(&headers)
		if resp.StatusCode != want || strings.Contains(string(body), host) || strings.Contains(headers.String(), host) {
			t.Errorf("GET %s: %d %s %s; want %d naming no tunnel", path, resp.StatusCode, headers.String(), body, want)
		}
	}
}

func TestC21TheRosterShowsNoMemberUnseenFor30DaysNorAKeyNoLongerListed(t *testing.T) {
	a := newKey(t)
	dir := t.TempDir()
	old := time.Now().Add(-31 * 24 * time.Hour).UnixMilli()
	recent := time.Now().Add(-time.Hour).UnixMilli()
	roster := filepath.Join(dir, "roster.json")
	state := filepath.Join(dir, "state.json")
	if err := os.WriteFile(roster, []byte(`{"format":1,"members":{"m-old":`+strconv.FormatInt(old, 10)+`,"m-recent":`+strconv.FormatInt(recent, 10)+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(`{"format":1,"epoch":3,"holder":null,"expiresAt":0,"lastTs":{"gone-key":`+strconv.FormatInt(recent, 10)+`},"seenAt":{"gone-key":`+strconv.FormatInt(recent, 10)+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	url, _ := startArbiterWith(t, []string{"--roster", roster, "--state", state}, pub(a))
	r, err := arbiterFor(url, a).Roster(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Members) != 1 || r.Members[0].ID != "m-recent" {
		t.Errorf("members %+v, want only m-recent", r.Members)
	}
	if len(r.Coordinators) != 0 {
		t.Errorf("coordinators %+v, want none: gone-key is not listed, and a's roster read is not presence", r.Coordinators)
	}
}

func TestC25AnOriginOnTheArbitersOwnHostIsRefused(t *testing.T) {
	a := newKey(t)
	url, _ := startArbiter(t, "", pub(a))
	b := arbiterFor(url, a)
	for _, origin := range []string{url, url + "/"} {
		b.Origin = origin
		_, err := b.Take(context.Background(), "h", time.Minute, time.Now())
		if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "origin") {
			t.Errorf("origin %s, the arbiter itself: %v, want 400 naming origin", origin, err)
		}
	}
}
