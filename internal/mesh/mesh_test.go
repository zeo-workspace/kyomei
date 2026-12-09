package mesh

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"
)

var meshNow = time.Unix(1_900_000_000, 0)

func signedRequest(t *testing.T, keys MemberKeys, method, target string, body []byte, at time.Time) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if err := Sign(req, body, "m1", keys.Sign, at); err != nil {
		t.Fatal(err)
	}

	return req
}

func lookupOnly(keys MemberKeys) func(string) (ed25519.PublicKey, bool) {
	return func(id string) (ed25519.PublicKey, bool) {
		if id != "m1" {
			return nil, false
		}

		return keys.SignPublic(), true
	}
}

func TestASignedRequestVerifiesOnce(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	v := &Verifier{Now: func() time.Time { return meshNow }}
	req := signedRequest(t, keys, http.MethodGet, "/v1/wait?version=abc", nil, meshNow)

	if id, err := v.Verify(req, nil, lookupOnly(keys)); err != nil || id != "m1" {
		t.Fatalf("verify = %q, %v", id, err)
	}
	// The same request again is a replay.
	if _, err := v.Verify(req, nil, lookupOnly(keys)); !errors.Is(err, ErrBadSignature) {
		t.Errorf("a replayed request verified: %v", err)
	}
}

func TestAnAlteredRequestDoesNotVerify(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	cases := map[string]func() (*http.Request, []byte){
		"other path": func() (*http.Request, []byte) {
			req := signedRequest(t, keys, http.MethodGet, "/v1/badges", nil, meshNow)
			req.URL.Path = "/v1/wait"

			return req, nil
		},
		"other body": func() (*http.Request, []byte) {
			return signedRequest(t, keys, http.MethodPost, "/v1/badges", []byte("a"), meshNow), []byte("b")
		},
		"too old": func() (*http.Request, []byte) {
			return signedRequest(t, keys, http.MethodGet, "/v1/badges", nil, meshNow.Add(-2*MaxSkew)), nil
		},
		"from the future": func() (*http.Request, []byte) {
			return signedRequest(t, keys, http.MethodGet, "/v1/badges", nil, meshNow.Add(2*MaxSkew)), nil
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			v := &Verifier{Now: func() time.Time { return meshNow }}
			req, body := build()
			if _, err := v.Verify(req, body, lookupOnly(keys)); !errors.Is(err, ErrBadSignature) {
				t.Errorf("err = %v, want ErrBadSignature", err)
			}
		})
	}
}

func TestAnotherMembersKeyDoesNotVerify(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	other, _ := GenerateMemberKeys()
	v := &Verifier{Now: func() time.Time { return meshNow }}
	req := signedRequest(t, other, http.MethodGet, "/v1/badges", nil, meshNow)
	if _, err := v.Verify(req, nil, lookupOnly(keys)); !errors.Is(err, ErrBadSignature) {
		t.Errorf("err = %v, want ErrBadSignature", err)
	}
	unsigned := httptest.NewRequest(http.MethodGet, "/v1/badges", nil)
	if _, err := v.Verify(unsigned, nil, lookupOnly(keys)); !errors.Is(err, ErrUnsigned) {
		t.Errorf("err = %v, want ErrUnsigned", err)
	}
}

func TestABadgeOpensOnlyForItsMemberAndEpoch(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	other, _ := GenerateMemberKeys()
	payload := BadgePayload{Account: 1, OAuth: json.RawMessage(`{"accessToken":"sk-ant-oat01-marker"}`), Epoch: 3}
	sealed, err := SealBadge(keys.EncPublic(), BadgeInfo(Protocol, 3, "m1"), payload)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("sk-ant-oat01-marker")) {
		t.Fatal("the sealed badge holds the token in clear")
	}

	got, err := OpenBadge(keys.Enc, BadgeInfo(Protocol, 3, "m1"), sealed)
	if err != nil || got.Account != 1 || got.Epoch != 3 {
		t.Fatalf("open = %+v, %v", got, err)
	}
	for name, open := range map[string]func() error{
		"another member's key": func() error { _, err := OpenBadge(other.Enc, BadgeInfo(Protocol, 3, "m1"), sealed); return err },
		"another epoch":        func() error { _, err := OpenBadge(keys.Enc, BadgeInfo(Protocol, 4, "m1"), sealed); return err },
		"another member id":    func() error { _, err := OpenBadge(keys.Enc, BadgeInfo(Protocol, 3, "m2"), sealed); return err },
		"another protocol":     func() error { _, err := OpenBadge(keys.Enc, BadgeInfo(Protocol+1, 3, "m1"), sealed); return err },
	} {
		if open() == nil {
			t.Errorf("%s opened the badge", name)
		}
	}
}

func TestTheFingerprintIsStableAndShort(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	a := Fingerprint(keys.SignPublic(), keys.EncPublic())
	if a != Fingerprint(keys.SignPublic(), keys.EncPublic()) {
		t.Error("the fingerprint is not deterministic")
	}
	if !regexp.MustCompile(`^[A-Z2-7]{3}-[A-Z2-7]{3}$`).MatchString(a) {
		t.Errorf("fingerprint %q is not XXX-XXX in base32", a)
	}
	other, _ := GenerateMemberKeys()
	if a == Fingerprint(other.SignPublic(), keys.EncPublic()) {
		t.Error("a different signing key gave the same code")
	}
}

func TestKeysSurviveTheirSeeds(t *testing.T) {
	keys, _ := GenerateMemberKeys()
	loaded, err := LoadMemberKeys(keys.MarshalSeeds())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(loaded.SignPublic(), keys.SignPublic()) || !bytes.Equal(loaded.EncPublic(), keys.EncPublic()) {
		t.Error("reloaded keys differ")
	}
}

func TestPlainHTTPOnlyToLoopback(t *testing.T) {
	for addr, ok := range map[string]bool{
		"https://kyomei.example.com": true,
		"http://127.0.0.1:7650":      true,
		"http://localhost:7650":      true,
		"http://kyomei.example.com":  false,
		"ftp://kyomei.example.com":   false,
		"not a url":                  false,
	} {
		if _, err := NewClient(addr); (err == nil) != ok {
			t.Errorf("NewClient(%q) err = %v, want ok=%v", addr, err, ok)
		}
	}
}
