package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestC10TheArbiterKeyIsMadeOnceAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "arbiter.key")
	first, err := ArbiterKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	again, err := ArbiterKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Equal(again) {
		t.Error("a second call made a new key")
	}
}

func TestC10ADamagedArbiterKeyIsRefusedNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "arbiter.key")
	damaged := []byte("kyomei-arbiter-key/1 not-a-key\n")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ArbiterKey(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v, want a refusal naming %s", err, path)
	}
	if got, _ := os.ReadFile(path); string(got) != string(damaged) {
		t.Error("the damaged file was overwritten")
	}
	if err := os.WriteFile(path, []byte("kyomei-arbiter-key/2 AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ArbiterKey(path); err == nil || !strings.Contains(err.Error(), "format") {
		t.Fatalf("err = %v, want an unknown-format refusal", err)
	}
}
