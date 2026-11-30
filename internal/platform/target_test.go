package platform

// Story 003, task 1.1 -- the host's real file layout (R1.1-R1.4, R1.6).
//
// Authored test-first from the requirement, before ResolveTarget exists. The
// expected paths are literals taken from briefing 13 §5.1 and design.md, never
// recomputed the way the resolver computes them.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// envOf is a getenv over a fixed map: the real environment is never read, so
// these tests cannot pick up the operator's own CLAUDE_CONFIG_DIR.
func envOf(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// targetHome is a sandbox home with a ~/.claude directory in it. Real
// directories, because the resolver stats <ConfigDir>/.config.json.
func targetHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}

	return home
}

func touchFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func resolveOrFail(t *testing.T, configDir string, env map[string]string, home string) ClaudeTarget {
	t.Helper()
	target, err := ResolveTarget(configDir, envOf(env), home)
	if err != nil {
		t.Fatalf("ResolveTarget(%q, %v, %q) = %v", configDir, env, home, err)
	}

	return target
}

func checkTarget(t *testing.T, what string, got ClaudeTarget, wantConfigDir, wantGlobal string) {
	t.Helper()
	if got.ConfigDir != wantConfigDir {
		t.Errorf("%s: ConfigDir = %q, want %q", what, got.ConfigDir, wantConfigDir)
	}
	if got.GlobalConfig != wantGlobal {
		t.Errorf("%s: GlobalConfig = %q, want %q", what, got.GlobalConfig, wantGlobal)
	}
}

// R1.1: the plain host keeps .claude.json BESIDE ~/.claude, not inside it.
func TestResolveTargetPlainHostKeepsTheGlobalConfigBesideTheConfigDir(t *testing.T) {
	home := targetHome(t)
	// A stray .claude.json inside ~/.claude is the tempting wrong answer:
	// it is where a CLAUDE_CONFIG_DIR keeps it, and Claude Code on the host
	// never reads it.
	touchFile(t, filepath.Join(home, ".claude", ".claude.json"))

	got := resolveOrFail(t, "", nil, home)
	checkTarget(t, "plain host", got, filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"))
	if want := filepath.Join(home, ".claude", ".credentials.json"); got.Credentials() != want {
		t.Errorf("Credentials() = %q, want %q", got.Credentials(), want)
	}
}

// R1.2: CLAUDE_CONFIG_DIR moves both files inside that directory.
func TestResolveTargetConfigDirVariableMovesBothFilesInside(t *testing.T) {
	home := targetHome(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := os.Mkdir(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	// The host's own ~/.claude.json exists and must NOT be chosen: with the
	// variable set, Claude Code reads <cfg>/.claude.json and nothing in home.
	touchFile(t, filepath.Join(home, ".claude.json"))

	got := resolveOrFail(t, "", map[string]string{"CLAUDE_CONFIG_DIR": cfg}, home)
	checkTarget(t, "CLAUDE_CONFIG_DIR host", got, cfg, filepath.Join(cfg, ".claude.json"))
	if want := filepath.Join(cfg, ".credentials.json"); got.Credentials() != want {
		t.Errorf("Credentials() = %q, want %q", got.Credentials(), want)
	}
}

// R1.6 and its converse. Hostile halves first: an explicit directory that only
// LOOKS like the host must not collapse onto the host layout, and the host
// written differently must not split away from it.
func TestResolveTargetExplicitDirectoryTakesTheHostLayoutOnlyWhenItIsTheHost(t *testing.T) {
	home := targetHome(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	for _, dir := range []string{
		cfg,
		filepath.Join(home, ".claude-work"),
		filepath.Join(home, ".claude", "nested"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a prefix sibling of the host is not the host", func(t *testing.T) {
		dir := filepath.Join(home, ".claude-work")
		got := resolveOrFail(t, dir, nil, home)
		checkTarget(t, dir, got, dir, filepath.Join(dir, ".claude.json"))
	})
	t.Run("a directory inside the host is not the host", func(t *testing.T) {
		dir := filepath.Join(home, ".claude", "nested")
		got := resolveOrFail(t, dir, nil, home)
		checkTarget(t, dir, got, dir, filepath.Join(dir, ".claude.json"))
	})
	t.Run("~/.claude is not the host while CLAUDE_CONFIG_DIR points elsewhere", func(t *testing.T) {
		dir := filepath.Join(home, ".claude")
		got := resolveOrFail(t, dir, map[string]string{"CLAUDE_CONFIG_DIR": cfg}, home)
		checkTarget(t, dir, got, dir, filepath.Join(dir, ".claude.json"))
	})
	t.Run("the host written with a trailing separator is still the host", func(t *testing.T) {
		got := resolveOrFail(t, filepath.Join(home, ".claude")+string(filepath.Separator), nil, home)
		checkTarget(t, "~/.claude/", got, filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"))
	})
	t.Run("the host written with a dot segment is still the host", func(t *testing.T) {
		got := resolveOrFail(t, filepath.Join(home, ".claude")+"/.", nil, home)
		checkTarget(t, "~/.claude/.", got, filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"))
	})
	t.Run("an explicit CLAUDE_CONFIG_DIR host keeps its files inside", func(t *testing.T) {
		got := resolveOrFail(t, cfg, map[string]string{"CLAUDE_CONFIG_DIR": cfg}, home)
		checkTarget(t, "explicit == CLAUDE_CONFIG_DIR", got, cfg, filepath.Join(cfg, ".claude.json"))
	})
	t.Run("an unrelated explicit directory keeps its files inside", func(t *testing.T) {
		got := resolveOrFail(t, cfg, nil, home)
		checkTarget(t, "explicit jail", got, cfg, filepath.Join(cfg, ".claude.json"))
	})
}

// R1.3: a legacy .config.json inside the config dir is the global config, for
// every kind of target. Hostile half first: a .config.json OUTSIDE the config
// dir is not the legacy file.
func TestResolveTargetLegacyConfigJSONInsideTheConfigDirWins(t *testing.T) {
	home := targetHome(t)
	touchFile(t, filepath.Join(home, ".config.json"))

	got := resolveOrFail(t, "", nil, home)
	checkTarget(t, "host with ~/.config.json (outside ~/.claude)", got,
		filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"))

	legacy := filepath.Join(home, ".claude", ".config.json")
	touchFile(t, legacy)
	got = resolveOrFail(t, "", nil, home)
	checkTarget(t, "host with ~/.claude/.config.json", got, filepath.Join(home, ".claude"), legacy)

	cfg := filepath.Join(t.TempDir(), "cfg")
	touchFile(t, filepath.Join(cfg, ".config.json"))
	got = resolveOrFail(t, "", map[string]string{"CLAUDE_CONFIG_DIR": cfg}, home)
	checkTarget(t, "CLAUDE_CONFIG_DIR with .config.json", got, cfg, filepath.Join(cfg, ".config.json"))

	jail := filepath.Join(t.TempDir(), "jail")
	touchFile(t, filepath.Join(jail, ".config.json"))
	got = resolveOrFail(t, jail, nil, home)
	checkTarget(t, "explicit directory with .config.json", got, jail, filepath.Join(jail, ".config.json"))
}

// GOTCHA legacy config: the check runs on every call, never cached.
func TestResolveTargetLegacyConfigJSONIsCheckedOnEveryCall(t *testing.T) {
	home := targetHome(t)
	jail := filepath.Join(t.TempDir(), "jail")
	if err := os.Mkdir(jail, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(jail, ".config.json")

	got := resolveOrFail(t, jail, nil, home)
	checkTarget(t, "before .config.json appears", got, jail, filepath.Join(jail, ".claude.json"))

	touchFile(t, legacy)
	got = resolveOrFail(t, jail, nil, home)
	checkTarget(t, "after .config.json appears", got, jail, legacy)

	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	got = resolveOrFail(t, jail, nil, home)
	checkTarget(t, "after .config.json is removed", got, jail, filepath.Join(jail, ".claude.json"))
}

func TestResolveTargetRefusesAHostItCannotLocate(t *testing.T) {
	if _, err := ResolveTarget("", envOf(nil), ""); err == nil {
		t.Error("no home, no CLAUDE_CONFIG_DIR and no directory resolved without an error")
	}
}

// Only "does not exist" means "no legacy file"; any other stat failure is an
// error naming the path, never a silent fallback to the wrong global config.
func TestResolveTargetReportsAStatFailureOtherThanNotExist(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 directory; the permission error cannot be produced")
	}
	home := targetHome(t)
	jail := filepath.Join(t.TempDir(), "jail")
	if err := os.Mkdir(jail, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jail, 0o700) })

	_, err := ResolveTarget(jail, envOf(nil), home)
	if err == nil {
		t.Fatal("an unreadable config directory resolved without an error")
	}
	if want := filepath.Join(jail, ".config.json"); !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want it to name %s", err, want)
	}
}

// R1.4: the three locks, in Claude Code's order, with its staleness values.
// Lock 3 belongs to the GLOBAL CONFIG, never to the config dir (GOTCHA lock 3).
func TestClaudeTargetLocksFollowTheGlobalConfig(t *testing.T) {
	cases := []struct {
		name   string
		target ClaudeTarget
		want   []string
	}{
		{
			name:   "host: lock 3 beside ~/.claude.json, not inside ~/.claude",
			target: ClaudeTarget{ConfigDir: "/home/u/.claude", GlobalConfig: "/home/u/.claude.json"},
			want:   []string{"/home/u/.claude/.oauth_refresh.lock", "/home/u/.claude.lock", "/home/u/.claude.json.lock"},
		},
		{
			name:   "legacy .config.json: lock 3 is .config.json.lock",
			target: ClaudeTarget{ConfigDir: "/home/u/.claude", GlobalConfig: "/home/u/.claude/.config.json"},
			want:   []string{"/home/u/.claude/.oauth_refresh.lock", "/home/u/.claude.lock", "/home/u/.claude/.config.json.lock"},
		},
		{
			name:   "CLAUDE_CONFIG_DIR: everything inside, lock 2 beside it",
			target: ClaudeTarget{ConfigDir: "/x/claude", GlobalConfig: "/x/claude/.claude.json"},
			want:   []string{"/x/claude/.oauth_refresh.lock", "/x/claude.lock", "/x/claude/.claude.json.lock"},
		},
	}
	stale := []time.Duration{60 * time.Second, 60 * time.Second, 10 * time.Second}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			locks := tc.target.Locks()
			if len(locks) != len(tc.want) {
				t.Fatalf("Locks() returned %d locks, want %d", len(locks), len(tc.want))
			}
			for i, l := range locks {
				if l.Path != tc.want[i] {
					t.Errorf("lock %d = %s, want %s", i+1, l.Path, tc.want[i])
				}
				if l.Stale != stale[i] {
					t.Errorf("lock %d staleness = %s, want %s", i+1, l.Stale, stale[i])
				}
			}
		})
	}
}

func TestClaudeTargetLocksAndCredentialsOfAResolvedHost(t *testing.T) {
	home := targetHome(t)
	got := resolveOrFail(t, "", nil, home)
	want := []string{
		filepath.Join(home, ".claude", ".oauth_refresh.lock"),
		filepath.Join(home, ".claude.lock"),
		filepath.Join(home, ".claude.json.lock"),
	}
	locks := got.Locks()
	if len(locks) != len(want) {
		t.Fatalf("Locks() returned %d locks, want %d", len(locks), len(want))
	}
	for i, l := range locks {
		if l.Path != want[i] {
			t.Errorf("lock %d = %s, want %s", i+1, l.Path, want[i])
		}
	}
}
