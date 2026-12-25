package mesh

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// A member pins the coordinator's key and refuses any other answer. When a
// successor answers in the coordinator's place it signs with its own key, and
// shows this: the coordinator's word, signed beforehand, that the key may
// answer for it. The coordinator's key itself never leaves its machine, so
// taking a successor out needs no member to pin anything new.

// DelegationHeader carries a Delegation on every answer of a successor.
const DelegationHeader = "Kyomei-Delegation"

// DelegationLife is how long a successor may answer after it last heard from
// the coordinator. A login lasts about as long, so a longer one would be good
// for nothing.
const DelegationLife = 30 * 24 * time.Hour

// Delegation says that Key may answer in the coordinator's place.
type Delegation struct {
	Key       []byte    `json:"key"`
	NotAfter  time.Time `json:"notAfter"`
	Signature []byte    `json:"signature"`
}

func delegationString(key []byte, notAfter time.Time) []byte {
	return fmt.Appendf(nil, "kyomei-delegation-v1\n%s\n%d", base64.RawURLEncoding.EncodeToString(key), notAfter.Unix())
}

// Delegate lets key answer for the owner of coordinator until notAfter.
func Delegate(coordinator ed25519.PrivateKey, key ed25519.PublicKey, notAfter time.Time) Delegation {
	notAfter = notAfter.UTC().Truncate(time.Second)

	return Delegation{Key: key, NotAfter: notAfter, Signature: ed25519.Sign(coordinator, delegationString(key, notAfter))}
}

// Valid answers whether the owner of coordinator signed d and it still holds.
func (d Delegation) Valid(coordinator ed25519.PublicKey, now time.Time) bool {
	return len(d.Key) == ed25519.PublicKeySize && len(coordinator) == ed25519.PublicKeySize &&
		now.Before(d.NotAfter) && ed25519.Verify(coordinator, delegationString(d.Key, d.NotAfter), d.Signature)
}

// SetDelegation shows d on an answer.
func SetDelegation(h http.Header, d Delegation) {
	raw, err := json.Marshal(d)
	if err == nil {
		h.Set(DelegationHeader, base64.RawURLEncoding.EncodeToString(raw))
	}
}

// verifyDelegated answers the key of the successor that signed an answer in the
// place of the pinned coordinator, or nil.
func verifyDelegated(h http.Header, coordinator ed25519.PublicKey, now time.Time, status int, nonce string, body []byte) ed25519.PublicKey {
	raw, err := base64.RawURLEncoding.DecodeString(h.Get(DelegationHeader))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var d Delegation
	if json.Unmarshal(raw, &d) != nil || !d.Valid(coordinator, now) || !VerifyAnswer(h, d.Key, status, nonce, body) {
		return nil
	}

	return d.Key
}

// PublicOf is key's public half.
func PublicOf(key ed25519.PrivateKey) ed25519.PublicKey {
	return key.Public().(ed25519.PublicKey)
}
