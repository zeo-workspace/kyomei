package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStopFailureWritesInTheSessionsConfigDir(t *testing.T) {
	home, configured := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	for variable, dir := range map[string]string{"": filepath.Join(home, ".claude"), configured: configured} {
		getenv := func(name string) string {
			if name == "CLAUDE_CONFIG_DIR" {
				return variable
			}

			return ""
		}
		input := strings.NewReader(`{"hook_event_name":"StopFailure","error":"rate_limit"}`)
		if err := stopFailure(input, getenv, home, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "kyomei-failure.json")); err != nil {
			t.Error(err)
		}
	}
}
