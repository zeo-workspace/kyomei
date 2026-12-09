package mesh

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestAPeerWithoutTheHeaderSpeaksProtocolOne(t *testing.T) {
	h := http.Header{}
	if got := ProtocolOf(h); got != 1 {
		t.Errorf("no header = protocol %d, want 1 (kyomei 0.7.0 and older sent none)", got)
	}
	h.Set(ProtocolHeader, "7")
	if got := ProtocolOf(h); got != 7 {
		t.Errorf("header 7 = protocol %d", got)
	}
	for _, junk := range []string{"", "x", "-3", "0", "2.5"} {
		h.Set(ProtocolHeader, junk)
		if got := ProtocolOf(h); got != 1 {
			t.Errorf("header %q = protocol %d, want 1", junk, got)
		}
	}
}

// The protocol a member claims is inside what it signs: something between the
// two cannot raise an old member's claim to get it past the minimum.
func TestTheSignatureCoversTheProtocol(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	v := &Verifier{Now: func() time.Time { return meshNow }}
	req := signedRequest(t, keys, http.MethodGet, "/v1/badges", nil, meshNow)
	if got := ProtocolOf(req.Header); got != Protocol {
		t.Fatalf("a signed request claims protocol %d, want %d", got, Protocol)
	}
	req.Header.Set(ProtocolHeader, strconv.Itoa(Protocol+1))
	if _, err := v.Verify(req, nil, lookupOnly(keys)); !errors.Is(err, ErrBadSignature) {
		t.Errorf("a request whose protocol was altered verified: %v", err)
	}
}

func coordinatorAnswering(t *testing.T, protocol string, status int, body string) *Client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if protocol != "" {
			w.Header().Set(ProtocolHeader, protocol)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	client, err := NewClient(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := GenerateMemberKeys()
	client.Keys, client.MemberID = keys, "m1"

	return client
}

func TestAMemberRefusesACoordinatorBelowItsMinimum(t *testing.T) {
	const badges = `{"epoch":1,"version":"v","badges":[],"unavailable":[]}`
	// kyomei 0.7.0's coordinator: a well-formed answer, no protocol header.
	old := coordinatorAnswering(t, "", http.StatusOK, badges)
	if _, err := old.Badges(context.Background()); !errors.Is(err, ErrCoordinatorTooOld) {
		t.Errorf("badges from a coordinator without the header: err = %v, want ErrCoordinatorTooOld", err)
	}
	// Its refusals are refused the same way: "pending" from a coordinator this
	// member may not talk to is not an answer to act on.
	oldPending := coordinatorAnswering(t, "", http.StatusForbidden, `{"error":{"code":"pending","message":"x"}}`)
	if _, err := oldPending.Badges(context.Background()); !errors.Is(err, ErrCoordinatorTooOld) {
		t.Errorf("a refusal from an old coordinator: err = %v, want ErrCoordinatorTooOld", err)
	}
	current := coordinatorAnswering(t, strconv.Itoa(Protocol), http.StatusOK, badges)
	if _, err := current.Badges(context.Background()); err != nil {
		t.Errorf("badges from a current coordinator: %v", err)
	}
	// The startup guard asks /readyz of whatever answers, old or new.
	if _, err := old.Ready(context.Background()); err != nil {
		t.Errorf("readyz of an old coordinator: %v", err)
	}
}

func TestAMemberLearnsItMustUpgrade(t *testing.T) {
	c := coordinatorAnswering(t, "9", http.StatusUpgradeRequired, `{"error":{"code":"upgrade-required","message":"upgrade kyomei to 9.0.0 or newer"}}`)
	_, err := c.Badges(context.Background())
	if !errors.Is(err, ErrUpgradeRequired) {
		t.Fatalf("err = %v, want ErrUpgradeRequired", err)
	}
	if want := "upgrade kyomei to 9.0.0 or newer"; !contains(err.Error(), want) {
		t.Errorf("err = %q, want the coordinator's sentence %q in it", err, want)
	}
	// Cloudflare's own page still reads as Cloudflare's, not as an old coordinator.
	edge := coordinatorAnswering(t, "", http.StatusForbidden, "<html>Access denied</html>")
	if _, err := edge.Badges(context.Background()); err == nil || errors.Is(err, ErrCoordinatorTooOld) {
		t.Errorf("an edge refusal: err = %v, want the something-other-than-the-coordinator error", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}

	return false
}
