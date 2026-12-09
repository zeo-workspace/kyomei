package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A request is signed at the application layer because no transport can be
// trusted to say who sent it: behind a Cloudflare tunnel the TLS session ends
// at Cloudflare, so a client certificate would be Cloudflare's to check.
//
//	Authorization: kyomei <memberID>:<unix seconds>:<nonce>:<base64 signature>
//
// The signature is Ed25519 over signingString. The timestamp bounds how long a
// captured request stays valid; the nonce stops it being replayed inside that
// window.
const (
	authScheme = "kyomei "
	// MaxSkew is how far a request's clock may be from the coordinator's.
	MaxSkew = 60 * time.Second
	// nonceMemory outlives MaxSkew on both sides, so a nonce is remembered for
	// as long as its timestamp would still be accepted.
	nonceMemory = 2*MaxSkew + 10*time.Second
	maxNonces   = 100_000
)

// ErrUnsigned reports a request without a kyomei signature.
var ErrUnsigned = errors.New("mesh: the request is not signed")

// ErrBadSignature reports a signature that does not verify, a stale or future
// timestamp, or a replayed nonce. The caller learns nothing more on purpose.
var ErrBadSignature = errors.New("mesh: the request signature is not valid")

// ErrUnknownMember reports a signature by a member the coordinator does not
// know: never approved, or revoked.
var ErrUnknownMember = errors.New("mesh: the request is signed by an unknown member")

// signingString includes the protocol the sender declares, so nothing between
// the two can raise an old member's claim past the coordinator's minimum.
func signingString(protocol int, method, uri string, body []byte, ts int64, nonce string) []byte {
	sum := sha256.Sum256(body)

	return fmt.Appendf(nil, "kyomei-request-v2\n%d\n%s\n%s\n%s\n%d\n%s", protocol, method, uri, hex.EncodeToString(sum[:]), ts, nonce)
}

// Sign sets req's Authorization and Kyomei-Protocol headers. body must be
// exactly the bytes sent.
func Sign(req *http.Request, body []byte, memberID string, key ed25519.PrivateKey, now time.Time) error {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("mesh: generating a nonce: %w", err)
	}
	nonce := hex.EncodeToString(raw)
	ts := now.Unix()
	req.Header.Set(ProtocolHeader, strconv.Itoa(Protocol))
	sig := ed25519.Sign(key, signingString(Protocol, req.Method, req.URL.RequestURI(), body, ts, nonce))
	req.Header.Set("Authorization", fmt.Sprintf("%s%s:%d:%s:%s", authScheme, memberID, ts, nonce, base64.RawURLEncoding.EncodeToString(sig)))

	return nil
}

// Verifier checks signed requests and remembers nonces. One per server.
type Verifier struct {
	Now func() time.Time

	mu   sync.Mutex
	seen map[string]time.Time
}

// Verify returns the member that signed req, looking its public key up with
// lookup. body must be the request body, already read.
func (v *Verifier) Verify(req *http.Request, body []byte, lookup func(memberID string) (ed25519.PublicKey, bool)) (string, error) {
	header := req.Header.Get("Authorization")
	if !strings.HasPrefix(header, authScheme) {
		return "", ErrUnsigned
	}
	parts := strings.Split(strings.TrimPrefix(header, authScheme), ":")
	if len(parts) != 4 || parts[0] == "" || len(parts[2]) != 32 {
		return "", ErrBadSignature
	}
	memberID, nonce := parts[0], parts[2]
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", ErrBadSignature
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return "", ErrBadSignature
	}

	now := v.Now()
	if d := now.Sub(time.Unix(ts, 0)); d > MaxSkew || d < -MaxSkew {
		return "", ErrBadSignature
	}
	pub, ok := lookup(memberID)
	if !ok {
		return "", ErrUnknownMember
	}
	if !ed25519.Verify(pub, signingString(ProtocolOf(req.Header), req.Method, req.URL.RequestURI(), body, ts, nonce), sig) {
		return "", ErrBadSignature
	}
	// Remembered only after the signature verified: an attacker cannot fill
	// the cache with nonces nobody signed.
	if !v.remember(memberID+":"+nonce, now) {
		return "", ErrBadSignature
	}

	return memberID, nil
}

func (v *Verifier) remember(key string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = map[string]time.Time{}
	}
	for k, at := range v.seen {
		if now.Sub(at) > nonceMemory {
			delete(v.seen, k)
		}
	}
	if _, replayed := v.seen[key]; replayed || len(v.seen) >= maxNonces {
		return false
	}
	v.seen[key] = now

	return true
}
