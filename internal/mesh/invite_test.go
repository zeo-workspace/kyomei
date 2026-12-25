package mesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

func invitePayload() InvitePayload {
	return InvitePayload{
		URL: "https://kyomei.example.invalid", Name: "a-member-name-marker", InviteID: "inv-1",
		AccessID: "id.access", AccessSecret: "an-access-secret-marker",
		CoordinatorSignPub: bytes.Repeat([]byte{7}, ed25519.PublicKeySize), ExpiresAt: meshNow.Add(24 * time.Hour),
	}
}

func TestAnInviteCodeIsEightCharactersAHumanCanSay(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		code, err := NewInviteCode()
		if err != nil {
			t.Fatal(err)
		}
		// Crockford base32: no I, L, O or U, so nothing is misheard as 1 or 0.
		if !regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`).MatchString(code) {
			t.Fatalf("code %q is not 4-4 Crockford base32", code)
		}
		seen[code] = true
	}
	if len(seen) < 50 {
		t.Errorf("50 codes gave %d distinct ones", len(seen))
	}
}

// The string alone is ciphertext; the code said by voice is what opens it.
func TestAnInviteOpensOnlyWithItsCode(t *testing.T) {
	sealed, proofKey, err := SealInvite("K7Q4-XZ9M", invitePayload())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, InvitePrefix) {
		t.Fatalf("invite %q lacks the %q prefix", sealed, InvitePrefix)
	}
	// Looked for in the decoded bytes: base64 alone would hide them. The name
	// is long because three letters turn up in random text by themselves, which
	// failed this test about once in 650 runs.
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(sealed, InvitePrefix))
	if err != nil {
		t.Fatal(err)
	}
	for _, clear := range []string{"an-access-secret-marker", "kyomei.example.invalid", "a-member-name-marker"} {
		if bytes.Contains(raw, []byte(clear)) {
			t.Fatalf("the invite shows %q in clear", clear)
		}
	}
	// Typed the way people type what they heard: lower case, no dash, the
	// letter O for a zero, spaces around.
	for _, typed := range []string{"K7Q4-XZ9M", "k7q4xz9m", " K7Q4 XZ9M ", "k7q4-xz9m"} {
		got, gotKey, err := OpenInvite(typed, sealed)
		if err != nil {
			t.Fatalf("code typed as %q: %v", typed, err)
		}
		if got.Name != "a-member-name-marker" || got.AccessSecret != "an-access-secret-marker" || !got.ExpiresAt.Equal(meshNow.Add(24*time.Hour)) || !bytes.Equal(gotKey, proofKey) {
			t.Errorf("code typed as %q opened %+v", typed, got)
		}
	}
	if _, _, err := OpenInvite("K7Q4-XZ9N", sealed); !errors.Is(err, ErrInviteDoesNotOpen) {
		t.Errorf("a wrong code: err = %v, want ErrInviteDoesNotOpen", err)
	}
	tampered := sealed[:len(sealed)-4] + "AAAA"
	if _, _, err := OpenInvite("K7Q4-XZ9M", tampered); !errors.Is(err, ErrInviteDoesNotOpen) {
		t.Errorf("a tampered invite: err = %v, want ErrInviteDoesNotOpen", err)
	}
	for _, junk := range []string{"", "hello", "kyomei1.", "kyomei1.!!!", "kyomei2.AAAA"} {
		if _, _, err := OpenInvite("K7Q4-XZ9M", junk); !errors.Is(err, ErrNotAnInvite) {
			t.Errorf("%q: err = %v, want ErrNotAnInvite", junk, err)
		}
	}
	if _, _, err := OpenInvite("short", sealed); err == nil {
		t.Error("a code of the wrong length was tried against the invite")
	}
}

func TestAZeroTypedAsTheLetterOStillOpens(t *testing.T) {
	sealed, _, err := SealInvite("0010-0001", invitePayload())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenInvite("oOiO-oOol", sealed); err != nil {
		t.Errorf("O for 0 and I/L for 1: %v", err)
	}
}

// The proof ties a join to the invite and to the keys being joined: it is
// what lets the coordinator approve without the operator reading a code back.
func TestAJoinProofCoversTheInviteAndBothKeys(t *testing.T) {
	_, proofKey, err := SealInvite("K7Q4-XZ9M", invitePayload())
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := GenerateMemberKeys()
	other, _ := GenerateMemberKeys()
	proof := JoinProof(proofKey, "inv-1", keys.SignPublic(), keys.EncPublic())
	if !VerifyJoinProof(proofKey, "inv-1", keys.SignPublic(), keys.EncPublic(), proof) {
		t.Fatal("the proof does not verify")
	}
	for name, ok := range map[string]bool{
		"another invite":      VerifyJoinProof(proofKey, "inv-2", keys.SignPublic(), keys.EncPublic(), proof),
		"another signing key": VerifyJoinProof(proofKey, "inv-1", other.SignPublic(), keys.EncPublic(), proof),
		"another badge key":   VerifyJoinProof(proofKey, "inv-1", keys.SignPublic(), other.EncPublic(), proof),
		"another proof key":   VerifyJoinProof(bytes.Repeat([]byte{1}, 32), "inv-1", keys.SignPublic(), keys.EncPublic(), proof),
		"an empty proof":      VerifyJoinProof(proofKey, "inv-1", keys.SignPublic(), keys.EncPublic(), nil),
		"an empty proof key":  VerifyJoinProof(nil, "inv-1", keys.SignPublic(), keys.EncPublic(), JoinProof(nil, "inv-1", keys.SignPublic(), keys.EncPublic())),
	} {
		if ok {
			t.Errorf("%s verified", name)
		}
	}
}

// An answer is signed over the nonce of the request it answers, so an old
// answer cannot be replayed to a member that pinned the coordinator.
func TestACoordinatorAnswerVerifiesOnlyForItsRequest(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	body := []byte(`{"epoch":3}`)
	h := http.Header{}
	SignAnswer(h, key, http.StatusOK, "nonce-1", body)
	if !VerifyAnswer(h, pub, http.StatusOK, "nonce-1", body) {
		t.Fatal("the answer does not verify")
	}
	for name, ok := range map[string]bool{
		"another request's nonce": VerifyAnswer(h, pub, http.StatusOK, "nonce-2", body),
		"another status":          VerifyAnswer(h, pub, http.StatusForbidden, "nonce-1", body),
		"another body":            VerifyAnswer(h, pub, http.StatusOK, "nonce-1", []byte(`{"epoch":4}`)),
		"another coordinator":     VerifyAnswer(h, otherPub, http.StatusOK, "nonce-1", body),
		"no signature":            VerifyAnswer(http.Header{}, pub, http.StatusOK, "nonce-1", body),
		"no nonce":                VerifyAnswer(h, pub, http.StatusOK, "", body),
	} {
		if ok {
			t.Errorf("%s verified", name)
		}
	}
}
