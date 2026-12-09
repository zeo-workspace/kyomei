package main

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
)

// A real invite against the real edge. Off unless both variables are set:
//
//	KYOMEI_LIVE_INVITE=kyomei1.… KYOMEI_LIVE_CODE=XXXX-XXXX go test ./cmd/kyomei/ -run TestLiveInviteAccessPair -v
//
// It opens the invite and asks the coordinator's /healthz through Cloudflare
// Access twice: with the pair the invite carries, which must pass, and
// without it, which must not. It joins nothing and prints no secret.
func TestLiveInviteAccessPair(t *testing.T) {
	invite, code := os.Getenv("KYOMEI_LIVE_INVITE"), os.Getenv("KYOMEI_LIVE_CODE")
	if invite == "" || code == "" {
		t.Skip("set KYOMEI_LIVE_INVITE and KYOMEI_LIVE_CODE to check a real invite's Access pair at the edge")
	}
	payload, _, err := mesh.OpenInvite(code, invite)
	if err != nil {
		t.Fatal(err)
	}
	if payload.AccessID == "" || payload.AccessSecret == "" {
		t.Fatal("the invite carries no Access pair")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ask := func(withPair bool) int {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, payload.URL+mesh.PathHealthz, nil)
		if withPair {
			req.Header.Set("CF-Access-Client-Id", payload.AccessID)
			req.Header.Set("CF-Access-Client-Secret", payload.AccessSecret)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()

		return resp.StatusCode
	}
	if status := ask(false); status == http.StatusOK {
		t.Fatalf("the edge answered 200 with no Access pair: Access is not in front of %s", payload.URL)
	}
	// A new policy takes a while to reach every edge (measured 2026-12-09:
	// up to a minute).
	deadline := time.Now().Add(2 * time.Minute)
	for {
		status := ask(true)
		if status == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the edge still answers %d to the invite's Access pair after two minutes", status)
		}
		time.Sleep(10 * time.Second)
	}
}
