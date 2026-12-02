package platform

import (
	"errors"
	"path/filepath"
)

// Paths is where kyomei keeps its state on this machine.
type Paths struct {
	// VaultFile holds the encrypted accounts.
	VaultFile string

	// KeyFile holds the vault's key. It lives under the config directory and
	// the vault under the data directory, so the two are never in one file and
	// a copy of the data directory alone -- a backup, a sync -- carries no key
	// (ROADMAP 0.7.2).
	KeyFile string

	// MemberFile is a member machine's side of the team coordinator: its
	// private keys, the coordinator's address and the highest epoch seen.
	// Config, not data: it is what the machine IS, not what it accumulated.
	MemberFile string
}

// DefaultPaths resolves the XDG locations from getenv, which is os.Getenv in
// production and a map in tests. KYOMEI_VAULT and KYOMEI_KEY override each
// file, for tests and for a second, isolated keyring.
func DefaultPaths(getenv func(string) string, home string) (Paths, error) {
	dataHome := getenv("XDG_DATA_HOME")
	configHome := getenv("XDG_CONFIG_HOME")
	if (dataHome == "" || configHome == "") && home == "" {
		return Paths{}, errors.New("platform: no home directory and no XDG directories to keep the vault in")
	}
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}

	paths := Paths{
		VaultFile:  filepath.Join(dataHome, "kyomei", "vault.json"),
		KeyFile:    filepath.Join(configHome, "kyomei", "vault.key"),
		MemberFile: filepath.Join(configHome, "kyomei", "member.json"),
	}
	if v := getenv("KYOMEI_VAULT"); v != "" {
		paths.VaultFile = v
	}
	if v := getenv("KYOMEI_KEY"); v != "" {
		paths.KeyFile = v
	}
	if v := getenv("KYOMEI_MEMBER"); v != "" {
		paths.MemberFile = v
	}

	return paths, nil
}
