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

	// QuotaFile is kyomei's usage cache (XDG_STATE_HOME: a reading is
	// regenerable state, not data), PolicyFile the swap policies per config
	// directory. Both live outside the vault: a vault field older kyomei
	// does not know is dropped when it writes.
	QuotaFile  string
	PolicyFile string

	// ResetsFile holds the banked limit resets asked for and not answered
	// yet (`kyomei resets use`). State, but not regenerable.
	ResetsFile string

	// TeamReportsFile is what the members told this coordinator (sessions,
	// token counts), beside the usage cache. UsageFile is this machine's
	// choice to count its own tokens, and which account each folder held
	// when, beside the vault; UsageCountFile is the count, which can be made
	// again and so is state.
	TeamReportsFile string
	UsageFile       string
	UsageCountFile  string

	// PlacementFile is where accounts go: each config directory's binding
	// and the accounts held out of the automatic choices. Outside the vault
	// for the policy file's reason.
	PlacementFile string

	// BackupFile is where the vault backup's configuration and last results
	// are kept (`kyomei backup`). Outside the vault for the policy file's
	// reason.
	BackupFile string

	// InstanceFile holds this machine's identity as a coordinator
	// (InstanceID). State, not data: it must not be copied with the vault.
	InstanceFile string

	// ArbiterKeyFile holds the Ed25519 key this machine signs its requests to
	// the arbiter with (ArbiterKey). State, for InstanceFile's reason: a vault
	// restored elsewhere is another holder.
	ArbiterKeyFile string

	// AccessFile names the Cloudflare Access application in front of this
	// coordinator (`kyomei team access`): ids only, the API token is in the
	// keyring.
	AccessFile string

	// HostBackupDir receives a timestamped copy of the host's two files
	// before `restore --host` overwrites them. State: it is this machine's
	// recent past, not data to carry elsewhere.
	HostBackupDir string
}

// DefaultPaths resolves the XDG locations from getenv, which is os.Getenv in
// production and a map in tests. KYOMEI_VAULT and KYOMEI_KEY override each
// file, for tests and for a second, isolated keyring.
func DefaultPaths(getenv func(string) string, home string) (Paths, error) {
	dataHome := getenv("XDG_DATA_HOME")
	configHome := getenv("XDG_CONFIG_HOME")
	stateHome := getenv("XDG_STATE_HOME")
	if (dataHome == "" || configHome == "") && home == "" {
		return Paths{}, errors.New("platform: no home directory and no XDG directories to keep the vault in")
	}
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	if stateHome == "" {
		stateHome = filepath.Join(home, ".local", "state")
		if home == "" {
			stateHome = filepath.Join(dataHome, "..", "state")
		}
	}

	paths := Paths{
		VaultFile:      filepath.Join(dataHome, "kyomei", "vault.json"),
		KeyFile:        filepath.Join(configHome, "kyomei", "vault.key"),
		MemberFile:     filepath.Join(configHome, "kyomei", "member.json"),
		QuotaFile:      filepath.Join(stateHome, "kyomei", "quota.json"),
		ResetsFile:     filepath.Join(stateHome, "kyomei", "resets.json"),
		PolicyFile:     filepath.Join(dataHome, "kyomei", "policy.json"),
		PlacementFile:  filepath.Join(dataHome, "kyomei", "placement.json"),
		BackupFile:     filepath.Join(dataHome, "kyomei", "backup.json"),
		InstanceFile:   filepath.Join(stateHome, "kyomei", "instance"),
		AccessFile:     filepath.Join(dataHome, "kyomei", "access.json"),
		HostBackupDir:  filepath.Join(stateHome, "kyomei", "host-backups"),
		ArbiterKeyFile: filepath.Join(stateHome, "kyomei", "arbiter.key"),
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
	if v := getenv("KYOMEI_QUOTA"); v != "" {
		paths.QuotaFile = v
	}
	if v := getenv("KYOMEI_RESETS"); v != "" {
		paths.ResetsFile = v
	}
	if v := getenv("KYOMEI_POLICY"); v != "" {
		paths.PolicyFile = v
	}
	if v := getenv("KYOMEI_PLACEMENT"); v != "" {
		paths.PlacementFile = v
	}
	if v := getenv("KYOMEI_BACKUP"); v != "" {
		paths.BackupFile = v
	}
	// Beside the files the variables above name, so that an isolated keyring
	// does not share these with the real one.
	paths.TeamReportsFile = filepath.Join(filepath.Dir(paths.QuotaFile), "team-reports.json")
	paths.UsageFile = filepath.Join(filepath.Dir(paths.VaultFile), "usage-report.json")
	paths.UsageCountFile = filepath.Join(filepath.Dir(paths.QuotaFile), "usage-count.json")

	return paths, nil
}
