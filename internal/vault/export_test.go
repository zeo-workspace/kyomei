package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const testPassphrase = "correct horse battery staple"

func fullOAuth(fill string, expiresAt time.Time) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"accessToken":  "sk-ant-oat01-" + strings.Repeat(fill, 95),
		"refreshToken": "sk-ant-ort01-" + strings.Repeat(fill, 95),
		"expiresAt":    expiresAt.UnixMilli(),
		"scopes":       []string{"user:inference"},
	})

	return raw
}

func sampleBundle() Bundle {
	return Bundle{
		Kind:       ExportFull,
		ExportedAt: time.Unix(1_900_000_000, 0).UTC(),
		Accounts: []ExportedAccount{{
			Alias: "work", Email: "a@example.invalid", AccountUUID: "uuid-a",
			OAuth: fullOAuth("r", time.Unix(1_900_000_000, 0)),
		}},
	}
}

func TestAnExportRoundTripsAndHoldsNothingInClear(t *testing.T) {
	file, err := SealBundle([]byte(testPassphrase), sampleBundle())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-ant-oat01-", "sk-ant-ort01-", "example.invalid", "uuid-a", "work"} {
		if bytes.Contains(file, []byte(secret)) {
			t.Errorf("the export file holds %q in clear (I-9)", secret)
		}
	}

	got, err := OpenBundle([]byte(testPassphrase), file)
	if err != nil {
		t.Fatal(err)
	}
	want := sampleBundle()
	if got.Kind != want.Kind || len(got.Accounts) != 1 || got.Accounts[0].Email != want.Accounts[0].Email ||
		!bytes.Equal(got.Accounts[0].OAuth, want.Accounts[0].OAuth) {
		t.Errorf("round trip = %+v", got)
	}
}

func TestAWrongPassphraseDoesNotOpenAnExport(t *testing.T) {
	file, _ := SealBundle([]byte(testPassphrase), sampleBundle())
	if _, err := OpenBundle([]byte(testPassphrase+"!"), file); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("err = %v, want ErrWrongPassphrase", err)
	}
}

func TestAShortPassphraseIsRefused(t *testing.T) {
	if _, err := SealBundle([]byte("short"), sampleBundle()); !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("err = %v, want ErrPassphraseTooShort", err)
	}
}

// Edited KDF parameters are bound into the ciphertext: the file fails to open
// instead of deriving another key from the same passphrase.
func TestEditedKDFParametersFailToOpen(t *testing.T) {
	file, _ := SealBundle([]byte(testPassphrase), sampleBundle())
	var env exportEnvelope
	_ = json.Unmarshal(file, &env)
	env.KDF.Time++
	edited, _ := json.Marshal(env)
	if _, err := OpenBundle([]byte(testPassphrase), edited); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("err = %v, want ErrWrongPassphrase", err)
	}
}

// A crafted file must not make restore allocate gigabytes before the
// passphrase is checked.
func TestOutOfRangeKDFParametersAreRefusedBeforeDerivation(t *testing.T) {
	file, _ := SealBundle([]byte(testPassphrase), sampleBundle())
	var env exportEnvelope
	_ = json.Unmarshal(file, &env)
	env.KDF.MemoryKiB = 64 * 1024 * 1024
	edited, _ := json.Marshal(env)
	if _, err := OpenBundle([]byte(testPassphrase), edited); !errors.Is(err, ErrNotAnExport) {
		t.Fatalf("err = %v, want ErrNotAnExport", err)
	}
}

func TestAVaultFileIsNotAnExport(t *testing.T) {
	store, paths := tempStore(t)
	_ = store.Update(context.Background(), func(st *State) error {
		st.Upsert(Account{Email: "a@example.invalid", OAuth: fullOAuth("r", time.Now())})

		return nil
	})
	raw, err := os.ReadFile(paths.VaultFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBundle([]byte(testPassphrase), raw); !errors.Is(err, ErrNotAnExport) {
		t.Fatalf("err = %v, want ErrNotAnExport", err)
	}
}
