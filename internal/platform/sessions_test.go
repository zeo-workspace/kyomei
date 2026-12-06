package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeProc writes one process into a fake /proc: its comm, its environment
// and a cwd link, the three files RunningClaudeSessions reads.
func fakeProc(t *testing.T, root, pid, comm string, env []string, cwd string) {
	t.Helper()
	dir := filepath.Join(root, pid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	environ := strings.Join(env, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(dir, "environ"), []byte(environ), 0o644); err != nil {
		t.Fatal(err)
	}
	if cwd != "" {
		if err := os.Symlink(cwd, filepath.Join(dir, "cwd")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunningClaudeSessionsReadsEachClaudeProcessConfigDirAndFolder(t *testing.T) {
	root := t.TempDir()
	fakeProc(t, root, "10", "claude", []string{"HOME=/h", "CLAUDE_CONFIG_DIR=/x/projects/p/claude/"}, "/work/p")
	// The ACP adapter's own process: its comm is truncated to 15 bytes and is
	// not Claude Code, so it is not a session.
	fakeProc(t, root, "11", "claude-agent-ac", []string{"CLAUDE_CONFIG_DIR=/x/projects/p/claude"}, "/work/p")
	// No CLAUDE_CONFIG_DIR: Claude Code reads <HOME>/.claude, the host's.
	fakeProc(t, root, "12", "claude", []string{"HOME=/h"}, "/work/host")
	fakeProc(t, root, "13", "bash", []string{"CLAUDE_CONFIG_DIR=/x/projects/p/claude"}, "/work/p")
	if err := os.MkdirAll(filepath.Join(root, "self"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := RunningClaudeSessions(root)
	want := []ClaudeSession{
		{PID: 10, ConfigDir: "/x/projects/p/claude", WorkDir: "/work/p"},
		{PID: 12, ConfigDir: "/h/.claude", WorkDir: "/work/host"},
	}
	slices.SortFunc(got, func(a, b ClaudeSession) int { return a.PID - b.PID })
	if !slices.Equal(got, want) {
		t.Fatalf("sessions = %+v, want %+v", got, want)
	}
}

func TestRunningClaudeSessionsSkipsAProcessItCannotRead(t *testing.T) {
	root := t.TempDir()
	// No environ file: a process of another user, or one that just exited.
	dir := filepath.Join(root, "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "comm"), []byte("claude\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := RunningClaudeSessions(root); len(got) != 0 {
		t.Fatalf("sessions = %+v, want none", got)
	}
	if got := RunningClaudeSessions(filepath.Join(root, "missing")); len(got) != 0 {
		t.Fatalf("a missing proc root gave %+v", got)
	}
}

// A relative CLAUDE_CONFIG_DIR is the process's own: Claude Code resolved it
// against its working directory, never against kyomei's.
func TestRunningClaudeSessionsResolvesARelativeConfigDirAgainstTheProcess(t *testing.T) {
	root := t.TempDir()
	fakeProc(t, root, "30", "claude", []string{"HOME=/h", "CLAUDE_CONFIG_DIR=cfg"}, "/work/q")

	got := RunningClaudeSessions(root)
	if len(got) != 1 || got[0].ConfigDir != "/work/q/cfg" {
		t.Fatalf("sessions = %+v, want one with ConfigDir /work/q/cfg", got)
	}
}
