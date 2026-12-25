package vault

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/argon2"
)

// An export file carries accounts out of the vault, encrypted under a key
// derived from a passphrase. It cannot use the vault key: a backup that only
// opens on the machine it came from is not a backup (I-19), and moving
// accounts to another machine is the other reason the file exists.
const (
	exportFormat  = "kyomei-export"
	exportVersion = 1
	// exportAAD differs from the vault's additionalData, so a vault never
	// opens as an export nor an export as a vault, even under the same key.
	exportAAD = "kyomei-export-v1"
)

// MinPassphraseLen is the shortest passphrase an export accepts. The file may
// end up anywhere a backup goes; the passphrase is all that stands between it
// and every account in it.
const MinPassphraseLen = 12

// Argon2id parameters: RFC 9106 §4, the second recommended option (t=3,
// 64 MiB, p=4) -- the one meant for machines that cannot spare 2 GiB.
const (
	kdfName      = "argon2id"
	kdfTime      = 3
	kdfMemoryKiB = 64 * 1024
	kdfThreads   = 4
	kdfSaltLen   = 16
	kdfKeyLen    = 32
)

// Ceilings on what a file may ask for. The parameters are read from the file
// itself, so without them a crafted export could make `restore` allocate
// gigabytes before the passphrase is even checked.
const (
	maxKDFTime      = 10
	maxKDFMemoryKiB = 1024 * 1024
	maxKDFThreads   = 16
)

// ExportKind says what an export carries.
type ExportKind string

const (
	// ExportFull carries refresh tokens: the accounts move with it, and the
	// source stops renewing them (a refresh token is single-use).
	ExportFull ExportKind = "full"
	// ExportAccessOnly carries badges -- access tokens with no refresh token
	// (I-2). The source keeps renewing; the receiver can use each badge until
	// it expires and can never renew it.
	ExportAccessOnly ExportKind = "access-only"
)

// ErrNotAnExport reports a file that is not a kyomei export.
var ErrNotAnExport = errors.New("vault: the file is not a kyomei export")

// ErrWrongPassphrase reports an export that does not open: a wrong
// passphrase, or a file altered since it was written. GCM cannot tell the two
// apart, and saying more would help nobody but someone guessing.
var ErrWrongPassphrase = errors.New("vault: cannot open the export: wrong passphrase, or the file was altered")

// ErrPassphraseTooShort reports a passphrase under MinPassphraseLen.
var ErrPassphraseTooShort = fmt.Errorf("vault: the passphrase must have at least %d characters", MinPassphraseLen)

// Bundle is the decrypted content of an export.
type Bundle struct {
	Version    int               `json:"version"`
	Kind       ExportKind        `json:"kind"`
	ExportedAt time.Time         `json:"exportedAt"`
	Accounts   []ExportedAccount `json:"accounts"`
	// Team is set in a backup only (backup.go).
	Team *TeamSnapshot `json:"team,omitempty"`
}

// ExportedAccount is the part of a slot that travels. The slot number, the
// renewal health and the deliveries stay behind: they describe this machine.
type ExportedAccount struct {
	Alias       string          `json:"alias,omitempty"`
	Email       string          `json:"email,omitempty"`
	AccountUUID string          `json:"accountUuid,omitempty"`
	OAuth       json.RawMessage `json:"oauth"`
	Identity    json.RawMessage `json:"identity,omitempty"`
	// Number and LongLived travel in a backup only: the number so that the
	// members' assignments can be carried to the slots a restore gives, and
	// the long-lived mark because a backup restores the vault it came from.
	Number    int  `json:"number,omitempty"`
	LongLived bool `json:"longLived,omitempty"`
	// CopyVersion (backup only) is CopyState.Version: a restored vault finds
	// out from the arbiter whether a successor renewed the account since.
	CopyVersion uint64 `json:"copyVersion,omitempty"`
}

type kdfParams struct {
	Name      string `json:"name"`
	Salt      []byte `json:"salt"`
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memoryKiB"`
	Threads   uint8  `json:"threads"`
}

type exportEnvelope struct {
	Format     string    `json:"format"`
	Version    int       `json:"version"`
	KDF        kdfParams `json:"kdf"`
	Nonce      []byte    `json:"nonce"`
	Ciphertext []byte    `json:"ciphertext"`
}

// SealBundle encrypts b under passphrase and returns the file to write.
func SealBundle(passphrase []byte, b Bundle) ([]byte, error) {
	if len([]rune(string(passphrase))) < MinPassphraseLen {
		return nil, ErrPassphraseTooShort
	}
	b.Version = exportVersion
	plaintext, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("vault: encoding the export: %w", err)
	}

	salt := make([]byte, kdfSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("vault: generating a salt: %w", err)
	}
	params := kdfParams{Name: kdfName, Salt: salt, Time: kdfTime, MemoryKiB: kdfMemoryKiB, Threads: kdfThreads}
	aad, err := exportAADFor(params)
	if err != nil {
		return nil, err
	}
	nonce, ciphertext, err := sealWith(deriveKey(passphrase, params), plaintext, aad)
	if err != nil {
		return nil, err
	}

	return json.MarshalIndent(exportEnvelope{
		Format: exportFormat, Version: exportVersion, KDF: params, Nonce: nonce, Ciphertext: ciphertext,
	}, "", "  ")
}

// OpenBundle decrypts an export file written by SealBundle.
func OpenBundle(passphrase []byte, file []byte) (Bundle, error) {
	var env exportEnvelope
	if err := json.Unmarshal(file, &env); err != nil || env.Format != exportFormat {
		return Bundle{}, ErrNotAnExport
	}
	if env.Version != exportVersion {
		return Bundle{}, fmt.Errorf("%w: export %d", ErrUnsupportedVersion, env.Version)
	}
	if err := checkKDF(env.KDF); err != nil {
		return Bundle{}, err
	}
	aad, err := exportAADFor(env.KDF)
	if err != nil {
		return Bundle{}, err
	}
	aead, err := newAEAD(deriveKey(passphrase, env.KDF))
	if err != nil {
		return Bundle{}, err
	}
	if len(env.Nonce) != aead.NonceSize() {
		return Bundle{}, ErrNotAnExport
	}
	plaintext, err := aead.Open(nil, env.Nonce, env.Ciphertext, []byte(aad))
	if err != nil {
		return Bundle{}, ErrWrongPassphrase
	}

	var b Bundle
	if err := json.Unmarshal(plaintext, &b); err != nil {
		return Bundle{}, fmt.Errorf("vault: decoding the decrypted export: %w", err)
	}
	if b.Version != exportVersion {
		return Bundle{}, fmt.Errorf("%w: bundle %d", ErrUnsupportedVersion, b.Version)
	}
	if b.Kind != ExportFull && b.Kind != ExportAccessOnly && b.Kind != ExportBackup {
		return Bundle{}, fmt.Errorf("vault: the export has an unknown kind %q", b.Kind)
	}

	return b, nil
}

// exportAADFor binds the ciphertext to the KDF parameters next to it: a file
// whose parameters were edited fails to open instead of deriving another key.
func exportAADFor(params kdfParams) (string, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("vault: encoding the KDF parameters: %w", err)
	}

	return exportAAD + "|" + string(raw), nil
}

func checkKDF(p kdfParams) error {
	switch {
	case p.Name != kdfName:
		return fmt.Errorf("vault: the export uses an unknown key derivation %q", p.Name)
	case len(p.Salt) < kdfSaltLen,
		p.Time == 0 || p.Time > maxKDFTime,
		p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > maxKDFMemoryKiB,
		p.Threads == 0 || p.Threads > maxKDFThreads:
		return fmt.Errorf("%w: its key-derivation parameters are out of range", ErrNotAnExport)
	}

	return nil
}

func deriveKey(passphrase []byte, p kdfParams) []byte {
	return argon2.IDKey(passphrase, p.Salt, p.Time, p.MemoryKiB, p.Threads, kdfKeyLen)
}
