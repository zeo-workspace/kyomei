package main

import (
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
)

// The members' swaps are decided with what the daemon tells them: it has to
// ask about the plans itself, and read the dates the operator gave.
func TestTheDaemonAsksAboutPlansAndReadsTheOperatorsDates(t *testing.T) {
	sandboxVault(t)
	server, err := build(io.Discard, slog.LevelInfo, slog.New(slog.DiscardHandler), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := server.Keyring.Plans.(*quota.HTTPPlanReader); !ok {
		t.Errorf("Plans = %T, want the profile endpoint's reader", server.Keyring.Plans)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err != nil {
		t.Fatal(err)
	}
	if server.Keyring.Placement == nil || server.Keyring.Placement.Path != paths.PlacementFile {
		t.Errorf("Placement = %+v, want the file `kyomei plan-ends` writes, %s", server.Keyring.Placement, paths.PlacementFile)
	}
}
