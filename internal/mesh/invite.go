package mesh

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// An invite is everything a machine needs to join, in one line the operator
// can paste into any chat: the coordinator's address and key, the member's
// name, its Cloudflare Access pair. The line is ciphertext; the key comes from
// a short code the operator says by voice and never writes beside it
// (docs/TEAM-MEMBER-PROPOSAL.md §3).
//
//	kyomei1.<base64url( salt ‖ nonce ‖ AES-256-GCM(payload) )>
const (
	// InvitePrefix names the format and its version.
	InvitePrefix = "kyomei1."

	inviteAAD      = "kyomei-invite-v1"
	inviteSaltLen  = 16
	inviteEncInfo  = "kyomei-invite-enc-v1"
	inviteProofTag = "kyomei-invite-proof-v1"
	joinProofTag   = "kyomei-join-proof-v1"

	// Argon2id, RFC 9106 §4's second recommended option (t=3, 64 MiB, p=4):
	// the profile `export` uses. It is what makes each guess at the code cost
	// a tenth of a second and 64 MiB instead of a hash.
	inviteKDFTime      = 3
	inviteKDFMemoryKiB = 64 * 1024
	inviteKDFThreads   = 4

	// inviteCodeLen is 8 Crockford base32 characters, 40 bits. With the KDF
	// above and a single-use invite that lives a day, guessing it from a
	// captured line is ~2^39 half-second tries on average.
	inviteCodeLen = 8
	// crockford leaves out I, L, O and U: nothing is misheard as 1 or 0.
	crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// ErrNotAnInvite reports a string that is not a kyomei invite at all.
var ErrNotAnInvite = errors.New("mesh: this is not a kyomei invite (it starts with " + InvitePrefix + ")")

// ErrInviteDoesNotOpen reports an invite that does not open: a wrong code, or
// a line altered or cut on the way. GCM cannot tell the two apart.
var ErrInviteDoesNotOpen = errors.New("mesh: the invite does not open: the code is wrong, or the invite was cut or altered when it was copied")

// InvitePayload is what an invite carries once opened.
type InvitePayload struct {
	V        int    `json:"v"`
	URL      string `json:"url"`
	Name     string `json:"name"`
	InviteID string `json:"inviteId"`
	// AccessID and AccessSecret are the member's Cloudflare Access service
	// token; absent for a coordinator with no Access in front.
	AccessID     string `json:"accessId,omitempty"`
	AccessSecret string `json:"accessSecret,omitempty"`
	// CoordinatorSignPub is the key every answer of the coordinator is
	// checked against from then on. TLS ends at Cloudflare; this does not.
	CoordinatorSignPub []byte    `json:"coordinatorSignPub"`
	ExpiresAt          time.Time `json:"expiresAt"`
}

// NewInviteCode draws a code and formats it the way it is read aloud:
// K7Q4-XZ9M.
func NewInviteCode() (string, error) {
	raw := make([]byte, inviteCodeLen)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mesh: drawing an invite code: %w", err)
	}
	code := make([]byte, inviteCodeLen)
	for i, b := range raw {
		// 256 is a multiple of 32: the low five bits are uniform.
		code[i] = crockford[b&31]
	}

	return string(code[:4]) + "-" + string(code[4:]), nil
}

// normalizeInviteCode undoes what happens between hearing a code and typing
// it: case, the dash, spaces, and the letters Crockford maps to digits.
func normalizeInviteCode(typed string) (string, error) {
	var out strings.Builder
	for _, r := range strings.ToUpper(typed) {
		switch {
		case r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r':
		case r == 'O':
			out.WriteByte('0')
		case r == 'I' || r == 'L':
			out.WriteByte('1')
		case strings.ContainsRune(crockford, r):
			out.WriteRune(r)
		default:
			return "", fmt.Errorf("mesh: %q is not a character of an invite code", r)
		}
	}
	if out.Len() != inviteCodeLen {
		return "", fmt.Errorf("mesh: an invite code has %d characters, this one has %d", inviteCodeLen, out.Len())
	}

	return out.String(), nil
}

// inviteKeys derives, from the code and the invite's salt, the key the payload
// is encrypted under and the key a join is proved with. They are separate
// expansions of one argon2id output: the coordinator keeps the proof key, and
// holding it opens no invite.
func inviteKeys(code string, salt []byte) (encKey, proofKey []byte, err error) {
	master := argon2.IDKey([]byte(code), salt, inviteKDFTime, inviteKDFMemoryKiB, inviteKDFThreads, 32)
	if encKey, err = hkdf.Expand(sha256.New, master, inviteEncInfo, 32); err != nil {
		return nil, nil, err
	}
	if proofKey, err = hkdf.Expand(sha256.New, master, inviteProofTag, 32); err != nil {
		return nil, nil, err
	}

	return encKey, proofKey, nil
}

func inviteAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	return cipher.NewGCM(block)
}

// SealInvite encrypts p under code and answers the line to send and the proof
// key the coordinator keeps with the pending invite.
func SealInvite(code string, p InvitePayload) (invite string, proofKey []byte, err error) {
	normal, err := normalizeInviteCode(code)
	if err != nil {
		return "", nil, err
	}
	p.V = 1
	plaintext, err := json.Marshal(p)
	if err != nil {
		return "", nil, fmt.Errorf("mesh: encoding an invite: %w", err)
	}
	salt := make([]byte, inviteSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", nil, fmt.Errorf("mesh: generating a salt: %w", err)
	}
	encKey, proofKey, err := inviteKeys(normal, salt)
	if err != nil {
		return "", nil, err
	}
	aead, err := inviteAEAD(encKey)
	if err != nil {
		return "", nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", nil, fmt.Errorf("mesh: generating a nonce: %w", err)
	}
	sealed := aead.Seal(append(salt, nonce...), nonce, plaintext, []byte(inviteAAD))

	return InvitePrefix + base64.RawURLEncoding.EncodeToString(sealed), proofKey, nil
}

// OpenInvite decrypts an invite with the code as its receiver typed it.
func OpenInvite(code, invite string) (InvitePayload, []byte, error) {
	body, ok := strings.CutPrefix(strings.TrimSpace(invite), InvitePrefix)
	if !ok {
		return InvitePayload{}, nil, ErrNotAnInvite
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || len(raw) < inviteSaltLen+12+16 {
		return InvitePayload{}, nil, ErrNotAnInvite
	}
	normal, err := normalizeInviteCode(code)
	if err != nil {
		return InvitePayload{}, nil, err
	}
	salt := raw[:inviteSaltLen]
	encKey, proofKey, err := inviteKeys(normal, salt)
	if err != nil {
		return InvitePayload{}, nil, err
	}
	aead, err := inviteAEAD(encKey)
	if err != nil {
		return InvitePayload{}, nil, err
	}
	nonce, ciphertext := raw[inviteSaltLen:inviteSaltLen+aead.NonceSize()], raw[inviteSaltLen+aead.NonceSize():]
	plaintext, err := aead.Open(nil, nonce, ciphertext, []byte(inviteAAD))
	if err != nil {
		return InvitePayload{}, nil, ErrInviteDoesNotOpen
	}
	var p InvitePayload
	if err := json.Unmarshal(plaintext, &p); err != nil || p.V != 1 {
		return InvitePayload{}, nil, fmt.Errorf("mesh: the invite opened but is not one this kyomei reads (version %d)", p.V)
	}

	return p, proofKey, nil
}

// JoinProof is what a member sends with an invited join: an HMAC, under the
// invite's proof key, over the invite and the two public keys it is joining
// with. Only someone who opened the invite can make it, and it is good for
// those keys alone.
func JoinProof(proofKey []byte, inviteID string, signPub, encPub []byte) []byte {
	mac := hmac.New(sha256.New, proofKey)
	fmt.Fprintf(mac, "%s|%s|%s|%s", joinProofTag, inviteID, hex.EncodeToString(signPub), hex.EncodeToString(encPub))

	return mac.Sum(nil)
}

// VerifyJoinProof checks a proof in constant time. An empty key never
// verifies: an invite stored without one must not be redeemable by anybody.
func VerifyJoinProof(proofKey []byte, inviteID string, signPub, encPub, proof []byte) bool {
	if len(proofKey) != 32 || len(proof) == 0 {
		return false
	}

	return hmac.Equal(JoinProof(proofKey, inviteID, signPub, encPub), proof)
}

// The coordinator signs every answer, and a member that joined by invite
// checks each one against the key the invite carried. The signature covers
// the nonce the member sent with the request, so an answer recorded earlier
// is not an answer to this request.
const (
	// NonceHeader is sent by the member on every request.
	NonceHeader = "Kyomei-Nonce"
	// SignatureHeader carries the coordinator's signature of the answer.
	SignatureHeader = "Kyomei-Signature"
)

func answerSigningString(status int, nonce string, body []byte) []byte {
	sum := sha256.Sum256(body)

	return fmt.Appendf(nil, "kyomei-answer-v1\n%d\n%s\n%s", status, nonce, hex.EncodeToString(sum[:]))
}

// SignAnswer sets the signature header for an answer with status and body to
// the request that carried nonce.
func SignAnswer(h http.Header, key ed25519.PrivateKey, status int, nonce string, body []byte) {
	h.Set(SignatureHeader, base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, answerSigningString(status, nonce, body))))
}

// VerifyAnswer checks an answer's signature against the pinned key.
func VerifyAnswer(h http.Header, pub ed25519.PublicKey, status int, nonce string, body []byte) bool {
	sig, err := base64.RawURLEncoding.DecodeString(h.Get(SignatureHeader))
	if err != nil || len(sig) != ed25519.SignatureSize || nonce == "" || len(pub) != ed25519.PublicKeySize {
		return false
	}

	return ed25519.Verify(pub, answerSigningString(status, nonce, body), sig)
}
