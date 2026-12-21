package platform

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
)

// arbiterKeyFormat heads the key file; another value is refused, never
// rewritten, so a newer kyomei's key survives an older one.
const arbiterKeyFormat = "kyomei-arbiter-key/1"

// ArbiterKey answers the Ed25519 key this machine signs its arbiter requests
// with, creating it on first use: the seed, base64url, after a format tag, in
// a 0600 file of its own. Like InstanceID it must survive a restart and must
// not travel with the vault. A file that does not hold a key is refused and
// left as it is.
func ArbiterKey(path string) (ed25519.PrivateKey, error) {
	raw, err := ReadFileIfRegular(path)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		tag, seed, ok := strings.Cut(string(bytes.TrimSpace(raw)), " ")
		if tag != arbiterKeyFormat {
			return nil, fmt.Errorf("platform: %s has key format %q, this kyomei reads %q", path, tag, arbiterKeyFormat)
		}
		decoded, err := base64.RawURLEncoding.DecodeString(seed)
		if !ok || err != nil || len(decoded) != ed25519.SeedSize {
			return nil, fmt.Errorf("platform: %s does not hold an arbiter key; remove it to make a new one (and list the new public key in the arbiter)", path)
		}

		return ed25519.NewKeyFromSeed(decoded), nil
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("platform: generating an arbiter key: %w", err)
	}
	if err := EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	line := arbiterKeyFormat + " " + base64.RawURLEncoding.EncodeToString(key.Seed()) + "\n"

	return key, WriteFileAtomic(path, []byte(line), 0o600)
}
