package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// C8: on 2026-12-16 two Zeo projects were registered without their `/claude`,
// and nobody read the badges written there.
func TestAZeoProjectDirectoryIsRefusedWithItsClaudeFolderNamed(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	project := filepath.Join(h.root, "xdg-data", "zeo", "projects", "web-0123456789abcdef")
	claude := filepath.Join(project, "claude")
	if err := os.MkdirAll(claude, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"deliver", "1", "--config-dir", project},
		{"deliver", "--config-dir", project},
		{"bind", "--config-dir", project, "1"},
		{"policy", "--config-dir", project, "--weekly", "90"},
		{"pull", "--config-dir", project},
	} {
		code, _, stderr := runCLIWith(context.Background(), args...)
		if code != exitError || !strings.Contains(stderr, claude+" -- pass that") {
			t.Errorf("%v: exit %d, %q; want 1 naming %s", args, code, stderr, claude)
		}
	}
	if _, err := os.Stat(filepath.Join(project, ".credentials.json")); err == nil {
		t.Error("a badge was written into the project's directory")
	}

	// The folder itself is taken as before.
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", claude); code != exitActed {
		t.Errorf("deliver into the claude folder: exit %d, %s", code, stderr)
	}
	// A directory that only looks alike -- no claude/ inside -- is not refused.
	other := filepath.Join(h.root, "xdg-data", "zeo", "projects", "bare-0123456789abcdef")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", other); code != exitActed {
		t.Errorf("deliver into a projects/ directory with no claude/: exit %d, %s", code, stderr)
	}
}
