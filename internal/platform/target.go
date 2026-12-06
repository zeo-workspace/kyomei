package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ClaudeTarget is where one Claude Code config home keeps the two files a
// switch touches. The two are not always side by side: on the plain host the
// global config is ~/.claude.json, BESIDE ~/.claude, while under
// CLAUDE_CONFIG_DIR it lives inside that directory (briefing 13 §5.1). Every
// path and lock a write needs is derived from these two fields, so a caller
// can never pair the right file with the wrong lock.
type ClaudeTarget struct {
	// ConfigDir holds .credentials.json and the first lock.
	ConfigDir string

	// GlobalConfig is the file holding oauthAccount: .claude.json, or the
	// legacy .config.json when Claude Code would read that instead.
	GlobalConfig string
}

const (
	credentialsName  = ".credentials.json"
	globalConfigName = ".claude.json"
	legacyConfigName = ".config.json"
)

// ResolveTarget resolves configDir to the files Claude Code reads for it.
// An empty configDir means the host: $CLAUDE_CONFIG_DIR when set, otherwise
// <home>/.claude. An explicit directory equal to the host's takes the host's
// layout, which is how a stored host delivery resolves back to ~/.claude.json.
// getenv and home are parameters so tests never read the operator's own
// environment.
func ResolveTarget(configDir string, getenv func(string) string, home string) (ClaudeTarget, error) {
	hostDir, hostBeside := hostConfigDir(getenv, home)

	var target ClaudeTarget
	switch {
	case configDir == "":
		if hostDir == "" {
			return ClaudeTarget{}, errors.New("platform: no CLAUDE_CONFIG_DIR and no home directory to find Claude Code's config in")
		}
		target = hostTarget(hostDir, hostBeside)
	case hostDir != "" && filepath.Clean(configDir) == hostDir:
		target = hostTarget(hostDir, hostBeside)
	default:
		dir := filepath.Clean(configDir)
		target = ClaudeTarget{ConfigDir: dir, GlobalConfig: filepath.Join(dir, globalConfigName)}
	}

	// Checked on every call, never cached: the legacy file can appear or go
	// away between two runs, and Claude Code follows it when it is there.
	legacy := filepath.Join(target.ConfigDir, legacyConfigName)
	switch _, err := os.Stat(legacy); {
	case err == nil:
		target.GlobalConfig = legacy
	case errors.Is(err, fs.ErrNotExist):
	default:
		return ClaudeTarget{}, fmt.Errorf("platform: checking for the legacy config %s: %w", legacy, err)
	}

	return target, nil
}

// hostConfigDir returns the host's config dir and whether its global config
// sits beside it (true only for the plain ~/.claude). Empty when neither
// CLAUDE_CONFIG_DIR nor a home is known.
func hostConfigDir(getenv func(string) string, home string) (string, bool) {
	if v := getenv("CLAUDE_CONFIG_DIR"); v != "" {
		// Claude Code resolves a relative value against its working directory,
		// and so does Abs. Left relative, it never equals an absolute
		// --config-dir naming the same directory, and the host is not refused.
		// Abs fails only when the working directory is gone; the cleaned value
		// is then the best name left.
		if abs, err := filepath.Abs(v); err == nil {
			return abs, false
		}
		return filepath.Clean(v), false
	}
	if home == "" {
		return "", false
	}

	return filepath.Join(filepath.Clean(home), ".claude"), true
}

func hostTarget(dir string, beside bool) ClaudeTarget {
	if beside {
		return ClaudeTarget{ConfigDir: dir, GlobalConfig: filepath.Join(filepath.Dir(dir), globalConfigName)}
	}

	return ClaudeTarget{ConfigDir: dir, GlobalConfig: filepath.Join(dir, globalConfigName)}
}

// Credentials is the credential file of this target.
func (t ClaudeTarget) Credentials() string {
	return filepath.Join(t.ConfigDir, credentialsName)
}

// Locks is the set of three locks Claude Code takes around a credential
// write, in its order (I-3): .oauth_refresh.lock inside the config dir, the
// config dir's own "<dir>.lock" beside it, then "<global config>.lock". Lock 3
// follows the global config, never the config dir: on the host that is
// ~/.claude.json.lock (briefing 13 §5.1).
func (t ClaudeTarget) Locks() []DirLock {
	return []DirLock{
		{Path: filepath.Join(t.ConfigDir, ".oauth_refresh.lock"), Stale: 60 * time.Second},
		{Path: t.ConfigDir + ".lock", Stale: 60 * time.Second},
		{Path: t.GlobalConfig + ".lock", Stale: 10 * time.Second},
	}
}
