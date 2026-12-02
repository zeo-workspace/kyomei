package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lucascouts/kyomei/internal/platform"
)

// formatVersion is the envelope's version, present from the first write
// (ROADMAP 0.7.1): adding it later would make the first format change a
// migration of files that cannot say what they are.
const formatVersion = 1

// additionalData binds a ciphertext to this format, so a blob from another
// program or another version cannot be decrypted as a vault by accident.
const additionalData = "kyomei-vault-v1"

// envelope is the vault file on disk. Nothing in it is readable without the
// key: the account list, aliases and e-mails are inside the ciphertext too.
type envelope struct {
	Version    int    `json:"version"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

// ErrUnsupportedVersion reports a vault written by a newer kyomei.
var ErrUnsupportedVersion = errors.New("vault: the vault file has a version this build does not read")

// loadKey reads the 32-byte key, creating it on first use when create is set.
// The key is hex in a 0600 file under a 0700 directory, never beside the vault.
func loadKey(path string, create bool) ([]byte, error) {
	raw, err := platform.ReadFileIfRegular(path)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		if !create {
			return nil, fmt.Errorf("vault: no key at %s: %w", path, fs.ErrNotExist)
		}

		return createKey(path)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("vault: inspecting the key %s: %w", path, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("vault: the key %s is readable by others (mode %o); run chmod 600 on it", path, info.Mode().Perm())
	}

	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("vault: the key %s is not 32 hex-encoded bytes", path)
	}

	return key, nil
}

func createKey(path string) ([]byte, error) {
	if err := platform.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("vault: generating a key: %w", err)
	}
	if err := platform.WriteFileAtomic(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}

	return key, nil
}

func seal(key []byte, plaintext []byte) ([]byte, error) {
	nonce, ciphertext, err := sealWith(key, plaintext, additionalData)
	if err != nil {
		return nil, err
	}

	return json.MarshalIndent(envelope{Version: formatVersion, Nonce: nonce, Ciphertext: ciphertext}, "", "  ")
}

// sealWith encrypts plaintext under key with a fresh nonce, bound to aad: the
// vault and an export file use different aad, so neither opens as the other.
func sealWith(key, plaintext []byte, aad string) (nonce, ciphertext []byte, err error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("vault: generating a nonce: %w", err)
	}

	return nonce, aead.Seal(nil, nonce, plaintext, []byte(aad)), nil
}

func open(key []byte, file []byte) ([]byte, error) {
	var env envelope
	if err := json.Unmarshal(file, &env); err != nil {
		return nil, fmt.Errorf("vault: reading the envelope (%d bytes): %w", len(file), err)
	}
	if env.Version != formatVersion {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedVersion, env.Version)
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, env.Nonce, env.Ciphertext, []byte(additionalData))
	if err != nil {
		// The one cause worth naming: a key that is not this vault's.
		return nil, errors.New("vault: cannot decrypt the vault: wrong key, or the file was altered")
	}

	return plaintext, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: building the cipher: %w", err)
	}

	return cipher.NewGCM(block)
}
