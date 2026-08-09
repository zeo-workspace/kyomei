// Package kyomei_test holds the module-level acceptance tests: the ones that
// assert what the module as a whole produces, rather than what any single
// package does. It is an external test package with no production counterpart
// at the module root, which is deliberate: the module root ships no code.
package kyomei_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// injectedVersion is deliberately distinctive. It can only reach a binary's
// stdout if -ldflags "-X main.version=..." actually resolved a symbol in that
// main package, so neither the "dev" default nor a stale binary left over from
// an earlier build can satisfy the assertion by accident.
const injectedVersion = "v0.0.0-test-9f3a2c"

// commandBinaries is every executable the module must produce (R1.1). The three
// are separate binaries on purpose: kyomei-hook runs inside a SessionEnd budget
// of 1.5 s shared across every hook on the machine, so its startup cost is the
// reason it is not a subcommand.
var commandBinaries = []string{"kyomei", "kyomeid", "kyomei-hook"}

// TestCommandVersion pins R1.1 and R1.2: each cmd/ tree builds with cgo
// disabled, and the resulting executable writes its build-injected version to
// stdout and exits 0.
func TestCommandVersion(t *testing.T) {
	for _, name := range commandBinaries {
		t.Run(name, func(t *testing.T) {
			bin := buildCommand(t, name)

			var stdout, stderr bytes.Buffer
			run := exec.Command(bin)
			run.Stdout = &stdout
			run.Stderr = &stderr

			if err := run.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					t.Fatalf("%s exited with code %d, want 0\nstdout: %q\nstderr: %q",
						name, exitErr.ExitCode(), stdout.String(), stderr.String())
				}
				t.Fatalf("running %s failed: %v\nstderr: %q", bin, err, stderr.String())
			}

			if code := run.ProcessState.ExitCode(); code != 0 {
				t.Errorf("%s exit code = %d, want 0", name, code)
			}

			if got := strings.TrimSuffix(stdout.String(), "\n"); got != injectedVersion {
				t.Errorf("%s stdout = %q, want %q", name, got, injectedVersion)
			}

			// stdout is the data channel; anything diagnostic belongs on stderr,
			// and at this stage there is nothing to diagnose.
			if stderr.Len() != 0 {
				t.Errorf("%s wrote %q to stderr, want nothing", name, stderr.String())
			}
		})
	}
}

// buildCommand builds ./cmd/<name> with the version injected and returns the
// path to the executable. It builds into the test's temporary directory so no
// artifact ever lands in the repository.
func buildCommand(t *testing.T, name string) string {
	t.Helper()

	exe := name
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	out := filepath.Join(t.TempDir(), exe)

	cmd := exec.Command("go", "build",
		"-ldflags", "-X main.version="+injectedVersion,
		"-o", out,
		"./cmd/"+name,
	)
	// CGO_ENABLED=0 is set explicitly rather than inherited: it is not the
	// ambient default on every machine, and a cgo build would silently defeat
	// the static, cross-compilable binary the project requires.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	// Report the real argv on failure, not an approximation of it: the exact
	// command is what someone reproduces by hand.
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=0 %s failed: %v\n%s", strings.Join(cmd.Args, " "), err, combined)
	}

	return out
}
