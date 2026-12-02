package mesh

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
)

// MemberKeys are a member machine's two key pairs: Ed25519 to sign its
// requests, X25519 to receive badges. Both are generated on the member and the
// private halves never leave it; the coordinator only ever sees the public
// halves, sent at join.
type MemberKeys struct {
	Sign ed25519.PrivateKey
	Enc  *ecdh.PrivateKey
}

// GenerateMemberKeys creates a fresh pair of each.
func GenerateMemberKeys() (MemberKeys, error) {
	_, sign, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return MemberKeys{}, fmt.Errorf("mesh: generating the signing key: %w", err)
	}
	enc, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return MemberKeys{}, fmt.Errorf("mesh: generating the badge key: %w", err)
	}

	return MemberKeys{Sign: sign, Enc: enc}, nil
}

// LoadMemberKeys rebuilds the keys from the bytes MarshalSeeds produced.
func LoadMemberKeys(signSeed, encPriv []byte) (MemberKeys, error) {
	if len(signSeed) != ed25519.SeedSize {
		return MemberKeys{}, errors.New("mesh: the signing key seed has the wrong length")
	}
	enc, err := ecdh.X25519().NewPrivateKey(encPriv)
	if err != nil {
		return MemberKeys{}, fmt.Errorf("mesh: reading the badge key: %w", err)
	}

	return MemberKeys{Sign: ed25519.NewKeyFromSeed(signSeed), Enc: enc}, nil
}

// MarshalSeeds returns what a member stores: the Ed25519 seed and the X25519
// private scalar.
func (k MemberKeys) MarshalSeeds() (signSeed, encPriv []byte) {
	return k.Sign.Seed(), k.Enc.Bytes()
}

// SignPublic is the public half the coordinator verifies requests against.
func (k MemberKeys) SignPublic() []byte {
	return k.Sign.Public().(ed25519.PublicKey)
}

// EncPublic is the public half badges are sealed to.
func (k MemberKeys) EncPublic() []byte {
	return k.Enc.PublicKey().Bytes()
}

// ValidatePublicKeys refuses keys that cannot be used, before they are stored.
func ValidatePublicKeys(signPub, encPub []byte) error {
	if len(signPub) != ed25519.PublicKeySize {
		return errors.New("mesh: the signing public key has the wrong length")
	}
	pub, err := ecdh.X25519().NewPublicKey(encPub)
	if err != nil {
		return fmt.Errorf("mesh: the badge public key is not an X25519 key: %w", err)
	}
	if _, err := hpke.NewDHKEMPublicKey(pub); err != nil {
		return fmt.Errorf("mesh: the badge public key is not usable: %w", err)
	}

	return nil
}

// Fingerprint is the pairing code: 30 bits of SHA-256 over both public keys,
// as six base32 characters split 3-3 (K7Q-4XZ). The operator and the member
// read it to each other out of band; matching codes mean the keys the
// coordinator holds are the member's, not those of something in between.
// Thirty bits are enough because a pending request lives 15 minutes and the
// operator sees every one; they are few because a human reads them aloud.
func Fingerprint(signPub, encPub []byte) string {
	h := sha256.New()
	h.Write([]byte("kyomei-pairing-v1"))
	h.Write(signPub)
	h.Write(encPub)
	code := base32.StdEncoding.EncodeToString(h.Sum(nil)[:4])[:6]

	return code[:3] + "-" + code[3:]
}
