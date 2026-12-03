package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

type policyJSON struct {
	SchemaVersion int `json:"schemaVersion"`
	Dirs          []struct {
		ConfigDir string `json:"configDir"`
		Policy    struct {
			FiveHour float64            `json:"fiveHour"`
			Weekly   float64            `json:"weekly"`
			Models   map[string]float64 `json:"models"`
			Pool     []int              `json:"pool"`
		} `json:"policy"`
		Account int `json:"account"`
	} `json:"dirs"`
}

func policyVault(t *testing.T) string {
	t.Helper()
	quotaVault(t)
	t.Setenv("KYOMEI_POLICY", filepath.Join(t.TempDir(), "policy.json"))

	return "/jail/claude" // delivered on account 1 by seededVault
}

func TestPolicySetsShowsAndClearsADirsPolicy(t *testing.T) {
	dir := policyVault(t)
	code, _, stderr := runCLI("policy", "--config-dir", dir, "--five-hour", "90", "--weekly", "85",
		"--model", "opus=80", "--model", "Fable=70", "--pool", "1,home")
	if code != exitActed {
		t.Fatalf("set: exit %d: %s", code, stderr)
	}

	code, stdout, stderr := runCLI("policy", "--list", "--json")
	if code != exitActed {
		t.Fatalf("list: exit %d: %s", code, stderr)
	}
	var got policyJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if len(got.Dirs) != 1 {
		t.Fatalf("dirs = %+v", got.Dirs)
	}
	d := got.Dirs[0]
	if d.ConfigDir != dir || d.Account != 1 || d.Policy.FiveHour != 90 || d.Policy.Weekly != 85 ||
		d.Policy.Models["opus"] != 80 || d.Policy.Models["Fable"] != 70 || len(d.Policy.Pool) != 2 || d.Policy.Pool[1] != 2 {
		t.Errorf("policy = %+v", d)
	}

	if code, _, stderr := runCLI("policy", "--config-dir", dir, "--off"); code != exitActed {
		t.Fatalf("off: exit %d: %s", code, stderr)
	}
	_, stdout, _ = runCLI("policy", "--list", "--json")
	got = policyJSON{}
	_ = json.Unmarshal([]byte(stdout), &got)
	if len(got.Dirs) != 0 {
		t.Errorf("after --off: %+v", got.Dirs)
	}
}

func TestPolicyRefusesWhatCannotBeAThreshold(t *testing.T) {
	dir := policyVault(t)
	for _, args := range [][]string{
		{"--five-hour", "101"},
		{"--weekly", "-5"},
		{"--model", "opus"},
		{"--model", "=80"},
		{"--pool", "9"},
	} {
		code, _, _ := runCLI(append([]string{"policy", "--config-dir", dir}, args...)...)
		if code != exitError {
			t.Errorf("policy %v: exit %d, want %d", args, code, exitError)
		}
	}
}

func TestTickWithNothingToDoExitsTwo(t *testing.T) {
	policyVault(t)
	// The seeded accounts have no refresh token and expired badges: nothing
	// to redeliver, nothing readable, no policy.
	code, _, stderr := runCLI("tick")
	if code != exitNothing {
		t.Errorf("exit %d, want %d: %s", code, exitNothing, stderr)
	}
}
