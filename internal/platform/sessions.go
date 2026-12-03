package platform

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ClaudeSession is a running Claude Code: the configuration directory it
// reads its login from, and the folder it works in.
type ClaudeSession struct {
	PID       int
	ConfigDir string
	WorkDir   string
}

// claudeComm is Claude Code's process name. The ACP adapter that spawns it
// shows as "claude-agent-ac" (comm is cut at 15 bytes), so an exact match is
// what keeps the adapter out (measured on this host 2026-12-03).
const claudeComm = "claude"

// RunningClaudeSessions lists the Claude Code processes under procRoot
// ("/proc" on Linux). A process whose files cannot be read -- another
// user's, or one that exited mid-scan -- is skipped: the answer is a view
// for the operator, never a gate. Without a /proc the list is empty.
func RunningClaudeSessions(procRoot string) []ClaudeSession {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var sessions []ClaudeSession
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(procRoot, e.Name())
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != claudeComm {
			continue
		}
		environ, err := os.ReadFile(filepath.Join(dir, "environ"))
		if err != nil {
			continue
		}
		configDir := sessionConfigDir(environ)
		if configDir == "" {
			continue
		}
		workDir, _ := os.Readlink(filepath.Join(dir, "cwd"))
		sessions = append(sessions, ClaudeSession{PID: pid, ConfigDir: configDir, WorkDir: workDir})
	}

	return sessions
}

// sessionConfigDir is the directory Claude Code reads for a process with
// this environment: the same rule as hostConfigDir, applied to its own.
func sessionConfigDir(environ []byte) string {
	vars := map[string]string{}
	for _, kv := range bytes.Split(environ, []byte{0}) {
		if name, value, ok := strings.Cut(string(kv), "="); ok {
			vars[name] = value
		}
	}
	dir, _ := hostConfigDir(func(name string) string { return vars[name] }, vars["HOME"])

	return dir
}
