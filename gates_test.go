package kyomei_test

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// checkRunningEnv is the recursion marker exported by scripts/check.sh. Stage 4
// of that script is `go test -race ./...`, which runs this file, which invokes
// the script again. The marker is what breaks the loop: every test here skips
// itself when the runner is the caller.
//
// The name is duplicated between here and the script on purpose. A shared
// constant would need a Go package the script cannot read, so the coupling is
// documented at both ends instead: change one, change the other.
const checkRunningEnv = "KYOMEI_CHECK_RUNNING"

// gateRunnerRelPath is the single entry point under test, relative to the
// module root (R4.1). `make check` invokes this same file and nothing else, so
// testing the script tests the make target too.
const gateRunnerRelPath = "scripts/check.sh"

// gateTools is every executable the runner requires. The order is the stage
// order, because that is the order a missing tool is reported in.
var gateTools = []string{"go", "staticcheck", "openssl", "cosign", "node", "gitleaks", "opengrep"}

// installHintRe recognises an actionable installation command: a package
// manager invocation or a URL. R4.3 demands the runner print one, but pinning
// its exact wording would make this test break on every phrasing change, so the
// assertion is "there is a command here", not "the command reads exactly this".
var installHintRe = regexp.MustCompile(`(?i)\b(emerge|go install|apt(-get)? install|dnf install|pacman -S|brew install)\b|https?://`)

// failureRe recognises the runner announcing a failure, in any casing. Paired
// with a stage-name assertion it pins R4.2 ("identify which gate failed")
// without pinning the sentence around it.
var failureRe = regexp.MustCompile(`(?i)fail`)

// stubExitCode is what a stubbed tool exits with. It is neither 0 nor 1 so that
// a runner which invents its own exit code is still distinguishable from one
// that propagates the stage's.
const stubExitCode = 3

// TestGatesMissingToolNamesToolAndInstallCommand pins R4.3: a gate tool absent
// from PATH is a hard failure carrying the tool's name and how to install it,
// never a silent skip. Every tool is present on this machine, so absence is
// simulated by building a PATH that omits exactly one of them.
func TestGatesMissingToolNamesToolAndInstallCommand(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	for _, missing := range gateTools {
		t.Run(missing, func(t *testing.T) {
			got := runGateRunner(t, buildStubPATH(t, missing, ""))

			if got.code == 0 {
				t.Errorf("runner exited 0 with %q missing from PATH, want non-zero\nstdout: %s\nstderr: %s",
					missing, got.stdout, got.stderr)
			}

			toolRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(missing) + `\b`)
			if !toolRe.MatchString(got.stderr) {
				t.Errorf("stderr does not name the missing tool %q\nstderr: %s", missing, got.stderr)
			}

			if !installHintRe.MatchString(got.stderr) {
				t.Errorf("stderr carries no installation command for %q\nstderr: %s", missing, got.stderr)
			}
		})
	}
}

// TestGatesFailingStageIsNamedOnStderr pins R4.2: when one gate fails the
// runner exits non-zero and says which one. The failure is injected by putting
// a stub that exits non-zero on PATH in place of the real tool, so the
// repository is never modified to produce it: a gate runner that only reports
// correctly on a broken tree would be untestable without breaking the tree.
//
// Two stages are covered rather than one: a failure in the first stage would be
// reported correctly even by a runner that hardcodes the first stage's name.
func TestGatesFailingStageIsNamedOnStderr(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	cases := []struct {
		name string
		// failing is the tool replaced by a stub that exits non-zero.
		failing string
		// wantStage is the substring identifying the stage that must be named.
		wantStage string
	}{
		{name: "build", failing: "go", wantStage: "go build"},
		{name: "staticcheck", failing: "staticcheck", wantStage: "staticcheck"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runGateRunner(t, buildStubPATH(t, "", tc.failing))

			if got.code == 0 {
				t.Errorf("runner exited 0 with a failing %q, want non-zero\nstdout: %s\nstderr: %s",
					tc.failing, got.stdout, got.stderr)
			}

			if !strings.Contains(got.stderr, tc.wantStage) {
				t.Errorf("stderr does not identify the failing stage %q\nstderr: %s", tc.wantStage, got.stderr)
			}

			if !failureRe.MatchString(got.stderr) {
				t.Errorf("stderr does not report a failure\nstderr: %s", got.stderr)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The two scanners, and the scope they have to actually cover (R4.5, R6.5, I-9)
// ---------------------------------------------------------------------------

// gitleaksStageName and opengrepStageName are the two stage names the runner
// prints, and the words its failure line has to carry so a reader knows which
// scanner objected.
const (
	gitleaksStageName = "gitleaks"
	opengrepStageName = "opengrep"
)

// gitleaksConfigRelPath is the committed exception list. Six findings in this
// repository are documentation placeholders in archived upstream research that
// predates it; this file is where each one is named, scoped and justified.
//
// It is committed on purpose. An exception that lives in somebody's shell is
// not an exception, it is a bypass.
const gitleaksConfigRelPath = ".gitleaks.toml"

// allowlistedDocRelPath is one of the files carrying those placeholders. Every
// assertion below that plants a secret INTO it exists for one reason: to prove
// the allowlist did not simply switch the file off. A path glob would pass a
// clean-tree test and fail every one of these.
const allowlistedDocRelPath = "docs/briefing/research/upstream/bcf.md"

// allowlistedPlaceholderRe matches the placeholder that .gitleaks.toml permits
// inside allowlistedDocRelPath, WITHOUT reproducing it. The reproduction matters:
// this file is scanned by the very gate under test, so a token-shaped literal
// here would make the clean tree dirty and the suite would chase its own tail.
//
// It doubles as a tripwire. If the upstream document is ever reworded and the
// placeholder stops matching, the plant below changes nothing and the test says
// so out loud -- which is exactly when the allowlist needs revisiting.
var allowlistedPlaceholderRe = regexp.MustCompile(`btr-[0-9a-f]{16}\.\.\.`)

// plantedFileMode is 0600 rather than 0644: these files hold a token-shaped
// string for the length of one assertion, and there is no reason for anyone
// else on the machine to read them.
const plantedFileMode = 0o600

// sastFindingSource is a Go file opengrep's p/golang ruleset objects to
// (go.lang.security.audit.crypto.math_random.math-random-used). It carries no
// secret, so the gitleaks stage lets it through and the opengrep stage is the
// one that has to catch it -- which is what makes it usable as a probe for
// opengrep's scope specifically.
const sastFindingSource = `package scopeprobe

import (
	"fmt"
	"math/rand"
)

// Probe exists for the length of one assertion in gates_test.go.
func Probe() { fmt.Println(rand.Int()) }
`

// TestGatesScannersPassOnTheCurrentTree pins the other half of R4.5 and R6.5:
// the gate is only worth running if the tree it gates is clean today. Without
// this case the planted-secret assertions below would still pass on a runner
// that failed unconditionally.
func TestGatesScannersPassOnTheCurrentTree(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	got := runGateRunner(t, buildScannerOnlyPATH(t))

	if got.code != 0 {
		t.Fatalf("runner exited %d on an unmodified tree, want 0\nstdout: %s\nstderr: %s",
			got.code, got.stdout, got.stderr)
	}

	for _, stage := range []string{gitleaksStageName, opengrepStageName} {
		if !strings.Contains(got.stdout, stage) {
			t.Errorf("the runner never announced the %q stage, so nothing proves it ran\nstdout: %s",
				stage, got.stdout)
		}
	}
}

// TestGatesSecretScanConfigCarriesNoTestdataException pins a design constraint
// that no scan can pin by itself: testdata/ does not exist yet (sub-task 5.1
// creates it), and the decision is that it never gets an exception, because
// 5.1 keeps it free of token-shaped strings by construction. An allowlist entry
// for it would hide a real regression rather than a known placeholder.
func TestGatesSecretScanConfigCarriesNoTestdataException(t *testing.T) {
	skipWhenInvokedByGateRunner(t)

	path := filepath.Join(moduleRoot(t), filepath.FromSlash(gitleaksConfigRelPath))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the secret-scan config %s is missing: %v", gitleaksConfigRelPath, err)
	}

	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			// Prose may discuss testdata/. Only directives may not name it.
			continue
		}
		if strings.Contains(line, "testdata") {
			t.Errorf("%s carries a directive naming testdata/, which is exactly the "+
				"exception this story refuses to grant\nline: %s", gitleaksConfigRelPath, line)
		}
	}
}

// TestGatesSecretScanFailsOnAPlantedSecret pins R4.5, R6.5 and I-9: a
// token-shaped string anywhere in the tree makes the runner exit non-zero, and
// says gitleaks did it.
//
// The placements are not variations on one theme. Each one fails a different
// wrong implementation:
//
//	normal source location  -- a scan scoped to changed files rather than the tree
//	testdata/               -- an allowlist for the fixture directory
//	gitignored file         -- a scan that only walks what git tracks
//	allowlisted doc, new line -- an allowlist written as a path glob
//	allowlisted doc, on an allowlisted line -- an allowlist scoped by fingerprint,
//	                           which pins file+rule+LINE and would let a brand new
//	                           secret inherit the exception granted to the
//	                           placeholder it replaced
func TestGatesSecretScanFailsOnAPlantedSecret(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	cases := []struct {
		name string
		// plant writes the secret into the tree and returns the undo, which the
		// subtest defers. token is a fresh high-entropy value, never a literal
		// from this file.
		plant func(t *testing.T, token string) func()
	}{
		{
			name: "normal source location",
			plant: func(t *testing.T, token string) func() {
				return plantNewFile(t, "internal/vault/zz_scan_scope_probe.txt", secretAssignment(token)+"\n")
			},
		},
		{
			// R6.5's worst case in one path: under testdata/, and matching
			// .gitignore's testdata/**/*.materialized.json, which is where a
			// fixture rendered with a live token would actually land.
			name: "gitignored materialized fixture under testdata",
			plant: func(t *testing.T, token string) func() {
				return plantNewFile(t, "testdata/zz_scan_scope_probe.materialized.json", secretAssignment(token)+"\n")
			},
		},
		{
			name: "gitignored file",
			plant: func(t *testing.T, token string) func() {
				return plantNewFile(t, "bin/zz_scan_scope_probe.txt", secretAssignment(token)+"\n")
			},
		},
		{
			name: "allowlisted doc, new line",
			plant: func(t *testing.T, token string) func() {
				return plantIntoExistingFile(t, allowlistedDocRelPath, func(content string) string {
					return content + "\n" + secretAssignment(token) + "\n"
				})
			},
		},
		{
			name: "allowlisted doc, on an allowlisted line",
			plant: func(t *testing.T, token string) func() {
				return plantIntoExistingFile(t, allowlistedDocRelPath, func(content string) string {
					// Substituting the placeholder in place keeps the file, the
					// rule and the line number identical, so the finding's
					// fingerprint is the one already excused. Only the value
					// changed -- and the value is what the exception is keyed on.
					return allowlistedPlaceholderRe.ReplaceAllLiteralString(content, token)
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restore := tc.plant(t, freshToken(t))
			defer restore()

			got := runGateRunner(t, buildScannerOnlyPATH(t))

			if got.code == 0 {
				t.Fatalf("runner exited 0 with a secret planted (%s), want non-zero\nstdout: %s\nstderr: %s",
					tc.name, got.stdout, got.stderr)
			}
			if !strings.Contains(got.stderr, gitleaksStageName) {
				t.Errorf("stderr does not name the %q stage as the one that failed\nstderr: %s",
					gitleaksStageName, got.stderr)
			}
			if !failureRe.MatchString(got.stderr) {
				t.Errorf("stderr does not report a failure\nstderr: %s", got.stderr)
			}
		})
	}
}

// TestGatesSASTScansWhatTheDefaultsWouldSkip pins the other half of R4.5: the
// SAST stage covers the whole tree too. Both placements are files opengrep
// leaves out of a default scan -- one because git ignores it, one because
// opengrep's built-in ignore list drops *_test.go -- so both would pass a gate
// that merely runs the tool and reads its exit code.
func TestGatesSASTScansWhatTheDefaultsWouldSkip(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	cases := []struct {
		name string
		rel  string
	}{
		// Ignored by .gitignore (/bin/), so a git-aware target list never sees it.
		{name: "gitignored file", rel: "bin/zz_sast_scope_probe.go"},
		// Matched by opengrep's built-in *_test.go rule, so the tool's own
		// defaults drop it even though git tracks its neighbours.
		{name: "go test file", rel: "zz_sast_scope_probe_test.go"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restore := plantNewFile(t, tc.rel, sastFindingSource)
			defer restore()

			got := runGateRunner(t, buildScannerOnlyPATH(t))

			if got.code == 0 {
				t.Fatalf("runner exited 0 with a SAST finding planted in %s, want non-zero\nstdout: %s\nstderr: %s",
					tc.rel, got.stdout, got.stderr)
			}
			if !strings.Contains(got.stderr, opengrepStageName) {
				t.Errorf("stderr does not name the %q stage as the one that failed\nstderr: %s",
					opengrepStageName, got.stderr)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// The pre-push hook (C5): R5.1, R5.2, R5.3
// ---------------------------------------------------------------------------

// prePushHookRelPath is the hook under test. It lives in the repository rather
// than in .git/hooks/ so that it is versioned like any other file (C5).
const prePushHookRelPath = ".githooks/pre-push"

// prePushHookName is the word the hook has to put in its own output so a refused
// push is attributable. `git push` says only "failed to push some refs", which
// reads identically whether a hook declined or the remote was unreachable.
const prePushHookName = "pre-push"

// hooksPathConfigKey and hooksPathConfigValue are the one setting that turns the
// versioned file above into a hook git actually runs.
//
// This pair is the seam in the design, and these tests treat it as one. The FILE
// is versioned; the SETTING is not -- `git config core.hooksPath .githooks`
// writes to .git/config, which no clone carries. So every assertion below
// activates the hook explicitly with `git -c`, using the same key and the same
// value the repository is configured with permanently. A test that leaned on the
// ambient configuration would pass on the machine that ran the git config and
// fail in a fresh clone: it would be measuring the machine, not the hook.
//
// The ambient setting is pinned where it can be: `git config --get
// core.hooksPath` in this sub-task's validation, and `make hooks` for anyone who
// has to apply it -- which TestGatesHookActivationIsOneDocumentedCommand covers,
// because a make target IS versioned.
const (
	hooksPathConfigKey   = "core.hooksPath"
	hooksPathConfigValue = ".githooks"
)

// probeRefName is the branch the push assertions write into a throwaway bare
// repository under t.TempDir(). Nothing here reaches a real remote: this
// repository has none configured, and these tests add none -- they push to a
// path, so there is no remote left behind to forget to remove.
const probeRefName = "zz-pre-push-probe"

// zeroOID is the all-zeroes object name git puts on the remote side of a
// pre-push stdin line when the remote ref does not exist yet (man githooks).
const zeroOID = "0000000000000000000000000000000000000000"

// noVerifyFlag is the documented bypass. R5.3 is about this string being in the
// hook where a reader will meet it, because a bypass discovered by accident is a
// bypass that costs the gate its credibility.
const noVerifyFlag = "--no-verify"

// bypassRe and circumstanceRe keep R5.3's assertion loose on wording and strict
// on substance: the header must say what the flag DOES and name an occasion.
var (
	bypassRe       = regexp.MustCompile(`(?i)\b(bypass|skip|skips|skipped)\b`)
	circumstanceRe = regexp.MustCompile(`(?i)\b(when|if)\b`)
)

// minBypassProseLen is a floor, not a style rule. A circumstance takes a
// sentence or two; a header that merely names the flag has told nobody when
// reaching for it is honest and when it is just impatience.
const minBypassProseLen = 160

// TestGatesPrePushHookRefusesAPushWhileTheGateFails pins R5.1: with the hook
// active and the gate runner exiting non-zero, the push does not happen.
//
// The runner is made to fail by building a PATH without one of its tools, so its
// preflight refuses before any stage runs. That mechanism is chosen over
// breaking the tree for three reasons: it is fast, it is deterministic, and it
// mutates nothing -- a test that plants a fault in the repository to make a push
// fail is a test that can leave the fault behind.
//
// The exit code alone would not prove much: `git push` exits 1 when it cannot
// reach the remote, too. The output assertions are what separate "the gate
// refused" from "the test harness broke".
func TestGatesPrePushHookRefusesAPushWhileTheGateFails(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	bare := newBareRemote(t)
	if before := remoteRef(t, bare, probeRefName); before != "" {
		t.Fatalf("the throwaway remote already carries %s (%s), so a ref that does not "+
			"move would prove nothing", probeRefName, before)
	}

	const omitted = "opengrep"
	got := pushToScratchRemote(t, bare, buildHookPATH(t, omitted, ""))

	if got.code == 0 {
		t.Fatalf("the push succeeded while the gate runner was failing, want refused\noutput:\n%s",
			got.combined())
	}
	if !strings.Contains(got.combined(), prePushHookName) {
		t.Errorf("nothing in the push output names the %s hook, so the refusal is not "+
			"attributable to it rather than to git failing to reach the remote\noutput:\n%s",
			prePushHookName, got.combined())
	}
	if !strings.Contains(got.combined(), omitted) {
		t.Errorf("the push output never mentions the missing tool %q, so nothing shows the "+
			"hook actually ran the gate runner\noutput:\n%s", omitted, got.combined())
	}
	if !failureRe.MatchString(got.combined()) {
		t.Errorf("the push output reports no failure\noutput:\n%s", got.combined())
	}

	if after := remoteRef(t, bare, probeRefName); after != "" {
		t.Errorf("the remote ref %s moved to %s despite the refusal; the push was reported "+
			"as refused but the objects went anyway", probeRefName, after)
	}
}

// TestGatesPrePushHookAllowsAPushWhileTheGatePasses pins R5.2, and is the half
// without which R5.1 would be satisfied by a hook that refuses everything.
//
// The gate is made to pass with stubs rather than by running the six real
// stages, because what is under test here is the hook propagating a zero, not
// whether this tree is clean -- TestGatesScannersPassOnTheCurrentTree and `make
// check` measure that. The real stage 4 is `go test -race ./...`, which is this
// file: running it from inside a push started by this file would be measuring
// the recursion guard twice and costing minutes for it.
func TestGatesPrePushHookAllowsAPushWhileTheGatePasses(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	bare := newBareRemote(t)
	want := localHead(t)

	got := pushToScratchRemote(t, bare, buildHookPATH(t, "", ""))

	if got.code != 0 {
		t.Fatalf("the push was refused (exit %d) while the gate runner was passing, want allowed\noutput:\n%s",
			got.code, got.combined())
	}
	if after := remoteRef(t, bare, probeRefName); after != want {
		t.Errorf("the remote ref %s is %q after an allowed push, want the local HEAD %q; the "+
			"push reported success without moving anything", probeRefName, after, want)
	}
}

// TestGatesPrePushHookPropagatesTheRunnersExitCode pins the other half of R5.1,
// which no push can reach: git normalises a declined push to exit 1 whatever the
// hook returned, so the hook's own code has to be measured by running the hook.
//
// The stub exits 3, which is neither 0 nor 1, so a hook that hardcodes `exit 1`
// on failure is still caught -- and so is a hook that invokes `make check`
// instead of the script, since make reports its own 2 when a recipe fails.
func TestGatesPrePushHookPropagatesTheRunnersExitCode(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	got := runPrePushHook(t, buildHookPATH(t, "", "go"))

	if got.code != stubExitCode {
		t.Errorf("the hook exited %d, want the gate runner's own %d\nstdout: %s\nstderr: %s",
			got.code, stubExitCode, got.stdout, got.stderr)
	}
}

// TestGatesPrePushHookDocumentsItsOwnBypass pins R5.3: the header says that
// --no-verify walks past this hook, and when doing so is legitimate.
//
// The assertion is on the header specifically, not on the file: a mention
// buried below the code is a mention nobody reads on their way past.
func TestGatesPrePushHookDocumentsItsOwnBypass(t *testing.T) {
	skipWhenInvokedByGateRunner(t)

	header := prePushHookHeader(t)

	if !strings.Contains(header, noVerifyFlag) {
		t.Fatalf("the %s header never mentions %s, so the first person to discover the "+
			"bypass discovers it by accident\nheader:\n%s", prePushHookRelPath, noVerifyFlag, header)
	}

	prose := paragraphsMentioning(header, noVerifyFlag)
	if !bypassRe.MatchString(prose) {
		t.Errorf("the %s header names %s without saying it bypasses the gate\nprose:\n%s",
			prePushHookRelPath, noVerifyFlag, prose)
	}
	if !circumstanceRe.MatchString(prose) || len(prose) < minBypassProseLen {
		t.Errorf("the %s header does not say WHEN bypassing the gate is legitimate (%d chars "+
			"of prose around %s, want at least %d and an occasion)\nprose:\n%s",
			prePushHookRelPath, len(prose), noVerifyFlag, minBypassProseLen, prose)
	}
}

// TestGatesHookActivationIsOneDocumentedCommand pins the half of C5 that git
// refuses to version for us.
//
// `git config core.hooksPath .githooks` writes to .git/config. That file is not
// cloned, so a fresh checkout receives the hook and does not run it -- silently,
// which is the worst way for a gate to be absent. Nothing in this repository can
// fix that; what it can do is make the missing step one command that is itself
// versioned, and say so where a reader of the hook will see it.
func TestGatesHookActivationIsOneDocumentedCommand(t *testing.T) {
	skipWhenInvokedByGateRunner(t)

	raw, err := os.ReadFile(filepath.Join(moduleRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("reading the Makefile failed: %v", err)
	}
	makefile := string(raw)

	if !regexp.MustCompile(`(?m)^\.PHONY:.*\bhooks\b`).MatchString(makefile) {
		t.Errorf("the Makefile declares no phony `hooks` target, so activating the hook is "+
			"still a command someone has to remember\nMakefile:\n%s", makefile)
	}

	recipe := makeRecipe(makefile, "hooks")
	for _, want := range []string{"git config", hooksPathConfigKey, hooksPathConfigValue} {
		if !strings.Contains(recipe, want) {
			t.Errorf("the `hooks` target's recipe does not contain %q, so it does not activate "+
				"the versioned hooks\nrecipe:\n%s", want, recipe)
		}
	}

	// The hook itself carries the warning, because the person who needs it is
	// the one reading the hook and wondering why it never ran.
	header := prePushHookHeader(t)
	for _, want := range []string{hooksPathConfigKey, "make hooks"} {
		if !strings.Contains(header, want) {
			t.Errorf("the %s header never mentions %q, so a clone where the hook is inert says "+
				"nothing about how to fix it\nheader:\n%s", prePushHookRelPath, want, header)
		}
	}
}

// ---------------------------------------------------------------------------
// The clean checkout (C4): R4.4, R4.6
// ---------------------------------------------------------------------------

// design.md C4: "the runner assumes no warm state. It is validated by running it
// in a fresh `git clone` of the repository into a temporary directory, not in
// the working tree."
//
// A clone rather than a copy, and the difference is the whole point. A copy of
// this working tree carries the untracked files, the gitignored artefacts, the
// warm build cache and the .git/config a new contributor does not have. `git
// clone` carries committed history and nothing else, which is exactly the state
// R4.4 is a claim about.

// gateStageNames are the six stages the runner announces, in the order it runs
// them (docs/overview/03-technology.md section 8).
//
// The assertions below read these rather than any tool's output on purpose. The
// stage list is this repository's contract; the sentences gitleaks and opengrep
// print are upstream's, and pinning them would turn a version bump into a red
// gate test.
var gateStageNames = []string{"go build", "go vet", "staticcheck", "go test -race", "gitleaks", "opengrep"}

// The deliberate boundary violation of R4.6, planted in the clone and nowhere
// else.
//
// BR-4 by filename is the cheapest recipe available and the safest. A file named
// for an operating system this machine is not is excluded by the toolchain's own
// build constraints, so it cannot break compilation: the runner therefore fails
// at the stage that evaluates the boundary rules rather than at stage 1 for a
// reason nobody asked about. It also exercises the IgnoredGoFiles half of BR-4 --
// on Linux, go list never reports a _windows.go file under GoFiles -- which is
// the half a rule reading GoFiles alone would miss.
const (
	boundaryViolationDirRel = "internal/vault"
	boundaryViolationFile   = "vault_windows.go"
	boundaryViolationSource = "package vault\n"
)

// boundaryViolationStage is the stage that has to be the one reporting it. R4.6
// asks only for a non-zero exit, but a non-zero exit that came from somewhere
// else would satisfy that requirement while proving nothing, so the drill pins
// the attribution as well.
const boundaryViolationStage = "go test -race"

// cleanCheckoutBudget bounds one clone drill.
//
// Measured on this machine: a full cold-cache run of all six stages inside a
// fresh clone takes 10.6 s, of which the race build of the standard library is
// the bulk. This is roughly seventeen times that, and two drills running in
// sequence still fit inside `go test`'s own 10-minute package timeout -- which
// is the alternative, and it kills the whole package with no attribution.
const cleanCheckoutBudget = 3 * time.Minute

// recursionGuardBudget bounds the nested `go test` the guard census performs. It
// is deliberately short: a guard that stopped working makes that run invoke the
// gate runner, whose stage 4 is this package again, and the useful failure there
// is "it did not finish", reported quickly.
const recursionGuardBudget = 2 * time.Minute

// killedProcessWaitDelay is how long Wait may go on reading the output pipes of
// a process the budget above killed. Without it, killing the runner would leave
// Wait blocked on a grandchild -- go, or a test binary -- still holding the write
// end open, and the timeout would hang instead of reporting.
const killedProcessWaitDelay = 10 * time.Second

// TestGatesRunnerPassesInAFreshCloneWithAColdCache pins R4.4: the runner
// completes every gate from the state a new contributor actually starts in -- a
// clone, an empty build cache, none of this machine's go configuration -- and
// needs no artefact anybody built earlier.
//
// It is the only assertion in this file that runs all six stages for real. The
// others stub what they are not measuring, deliberately and for attribution;
// this one may not, because "without requiring a pre-existing artefact" is a
// claim about the stages themselves.
func TestGatesRunnerPassesInAFreshCloneWithAColdCache(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	clone := freshClone(t)
	cold := newColdEnv(t)

	// "Cold" is measured, not asserted. Without this the test would still pass
	// against an environment that had quietly handed the run a warm cache, and
	// R4.4 would be proven by nothing.
	if n := filesUnder(t, cold.buildCache); n != 0 {
		t.Fatalf("the build cache %s already holds %d file(s), so the run that follows would "+
			"not be the cold one R4.4 is about", cold.buildCache, n)
	}

	// The half of the hook activation git refuses to version, measured here
	// rather than taken from the documentation: a clone receives
	// .githooks/pre-push and does NOT receive the core.hooksPath that runs it,
	// so the hook in a fresh clone is inert until `make hooks`. That is why R4.4
	// invokes the runner directly, and why the make target exists at all
	// (TestGatesHookActivationIsOneDocumentedCommand).
	if got := gitConfigIn(t, clone, hooksPathConfigKey); got != "" {
		t.Errorf("the fresh clone already carries %s=%q. A clone cannot: the setting lives in "+
			".git/config. Something copied this machine's configuration into it, and the drill "+
			"is no longer measuring a fresh checkout", hooksPathConfigKey, got)
	}

	got := runGateRunnerIn(t, clone, cold.env)

	if got.code != 0 {
		t.Fatalf("the runner exited %d in a fresh clone with a cold cache, want 0.\n"+
			"Before reading this as an R4.4 defect, check which stage is named on stderr: the "+
			"opengrep stage fetches its ruleset from the registry on every run and is not cached, "+
			"so an outage there fails this drill for a reason that is environmental rather than "+
			"architectural.\nstdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
	}

	assertEveryStageAnnounced(t, got.stdout)

	// The other end of the cold-cache claim: the run has to have written the
	// cache it was given. An empty one afterwards would mean the stages were
	// served from somewhere this test does not control.
	if n := filesUnder(t, cold.buildCache); n == 0 {
		t.Errorf("the build cache %s is still empty after the run, so the stages were served "+
			"from some other cache and the cold one was never the one under test", cold.buildCache)
	}
}

// TestGatesRunnerFailsOnABoundaryViolationInAFreshClone pins R4.6: a deliberate
// boundary violation in the tree makes the runner exit non-zero.
//
// The violation is planted in the clone and never in this repository. That is
// not tidiness: a drill that breaks the working tree to prove the gate reports
// it is a drill that can leave the breakage behind.
func TestGatesRunnerFailsOnABoundaryViolationInAFreshClone(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	clone := freshClone(t)
	plantBoundaryViolation(t, clone)

	got := runGateRunnerIn(t, clone, newColdEnv(t).env)

	if got.code == 0 {
		t.Fatalf("the runner exited 0 with %s/%s planted in the clone, want non-zero\nstdout:\n%s\nstderr:\n%s",
			boundaryViolationDirRel, boundaryViolationFile, got.stdout, got.stderr)
	}

	// Attribution, because a non-zero exit on its own is not the claim. Three
	// separate facts have to line up, and each one rules out a different way of
	// being accidentally right: the failing stage is the one that evaluates the
	// boundaries, the rule that objected is named, and the file it objected to
	// is named.
	if !strings.Contains(got.stderr, boundaryViolationStage) {
		t.Errorf("stderr does not name %q as the failing stage, so the non-zero exit is not "+
			"attributable to the boundary check rather than to unrelated breakage\nstderr:\n%s",
			boundaryViolationStage, got.stderr)
	}
	if !strings.Contains(got.combined(), rulePlatformRuntime) {
		t.Errorf("nothing in the output names the %s rule the plant violates\nstdout:\n%s\nstderr:\n%s",
			rulePlatformRuntime, got.stdout, got.stderr)
	}
	if !strings.Contains(got.combined(), boundaryViolationFile) {
		t.Errorf("nothing in the output names the planted file %s, so a reader of the failure "+
			"cannot find what broke\nstdout:\n%s\nstderr:\n%s", boundaryViolationFile, got.stdout, got.stderr)
	}
	if !failureRe.MatchString(got.stderr) {
		t.Errorf("stderr does not report a failure\nstderr:\n%s", got.stderr)
	}
}

// guardCensusRunPattern selects every test in this file for the census below.
const guardCensusRunPattern = "^TestGates"

// guardControlTestName is the gate test the control half of the census runs. It
// is the cheapest one here -- it reads a file and shells out to nothing -- and
// its only job is to fail this test if the guard ever starts skipping
// unconditionally, which would satisfy the census perfectly and disable the
// entire suite silently.
//
// A rename breaks this constant, and that is the intended behaviour: `go test
// -run` matches nothing then, the PASS never appears, and the test says so.
const guardControlTestName = "TestGatesSecretScanConfigCarriesNoTestdataException"

// Names of the two clone drills above, as the census reads them back out of `go
// test -v` output. They are spelled out rather than derived because they are the
// two that must never run from inside the runner: each one clones the repository
// and runs all six stages, and stage 4 is this package.
const (
	cleanCloneTestName     = "TestGatesRunnerPassesInAFreshCloneWithAColdCache"
	violationCloneTestName = "TestGatesRunnerFailsOnABoundaryViolationInAFreshClone"
)

// goTestRunRe and goTestSkipRe read the per-test verdicts out of `go test -v`
// output. Subtests arrive as "Parent/Child" and are filtered out by the caller:
// the guard is applied once, at the top of each top-level test.
var (
	goTestRunRe  = regexp.MustCompile(`(?m)^=== RUN\s+(\S+)\s*$`)
	goTestSkipRe = regexp.MustCompile(`(?m)^\s*--- SKIP: (\S+) `)
)

// markerExportRe recognises the runner exporting the recursion marker. Anchored
// at `export` so that the paragraphs of the script that merely discuss the
// variable -- and this file's own const does too -- cannot satisfy it.
var markerExportRe = regexp.MustCompile(`(?m)^export\s+` + regexp.QuoteMeta(checkRunningEnv) + `=`)

// TestGatesRecursionGuardSkipsWhenTheRunnerIsTheCaller pins the guard that makes
// every other assertion in this file terminate.
//
// The loop it breaks: stage 4 of scripts/check.sh is `go test -race ./...`, which
// runs this package, several of whose tests invoke scripts/check.sh. The runner
// exports a marker; every test here skips when it sees it. Deleting either half
// does not fail a test -- it hangs the machine -- so the guard is the one thing
// in this file that nothing else would ever catch.
//
// It is asserted here, not reimplemented. Three facts, and the second and third
// are a pair: a census that only proved "everything skipped" would be satisfied
// by a guard that skips unconditionally, which is the same disaster in the other
// direction.
func TestGatesRecursionGuardSkipsWhenTheRunnerIsTheCaller(t *testing.T) {
	skipWhenInvokedByGateRunner(t)
	guardWorkingTreeUnchanged(t)

	// 1. The two halves agree on the marker's name. It is a string in a shell
	//    script and a string in this file, coupled by nothing else, and renaming
	//    one of them alone is the failure this assertion exists to turn into a
	//    red test rather than a hung machine.
	runner, err := os.ReadFile(gateRunnerPath(t))
	if err != nil {
		t.Fatalf("reading %s failed: %v", gateRunnerRelPath, err)
	}
	if !markerExportRe.MatchString(string(runner)) {
		t.Fatalf("%s does not export %s. This file skips on that variable and on no other, so "+
			"the runner's stage 4 would run these tests, which would invoke the runner",
			gateRunnerRelPath, checkRunningEnv)
	}

	// 2. With the marker set, every test in this file skips. Measured by
	//    performing a run and reading its verdicts, because whether a test
	//    skipped is a fact about a test run and nothing else can answer it.
	census := runGoTest(t, guardCensusRunPattern, append(os.Environ(), checkRunningEnv+"=1"))

	if census.code != 0 {
		t.Fatalf("`go test -run %s` exited %d with %s set, want 0: a run in which everything "+
			"skips is a passing run\nstdout:\n%s\nstderr:\n%s",
			guardCensusRunPattern, census.code, checkRunningEnv, census.stdout, census.stderr)
	}

	ran := topLevelTestNames(census.stdout, goTestRunRe)
	if len(ran) == 0 {
		t.Fatalf("`go test -run %s` reported no test at all, so the census below would be "+
			"vacuous\nstdout:\n%s\nstderr:\n%s", guardCensusRunPattern, census.stdout, census.stderr)
	}

	skipped := make(map[string]bool, len(ran))
	for _, name := range topLevelTestNames(census.stdout, goTestSkipRe) {
		skipped[name] = true
	}

	for _, name := range ran {
		if !skipped[name] {
			t.Errorf("%s did not skip with %s set; it would invoke the gate runner from inside "+
				"the gate runner", name, checkRunningEnv)
		}
	}

	// The three that must be in that census whatever else is. t.Name() survives
	// a rename and proves the census saw this very test; the two drills are the
	// expensive ones, each of which clones the repository and runs all six
	// stages.
	for _, name := range []string{t.Name(), cleanCloneTestName, violationCloneTestName} {
		if !skipped[name] {
			t.Errorf("%s is not among the tests that skipped with %s set\nstdout:\n%s",
				name, checkRunningEnv, census.stdout)
		}
	}

	// 3. The control. Without the marker, a gate test runs -- otherwise the
	//    census above is satisfied by a guard that has switched the suite off.
	control := runGoTest(t, "^"+guardControlTestName+"$", envWithout(os.Environ(), checkRunningEnv))

	if want := "--- PASS: " + guardControlTestName; !strings.Contains(control.stdout, want) {
		t.Errorf("`go test` without %s did not report %q, so nothing here shows the guard skips "+
			"only when the runner is the caller\nstdout:\n%s\nstderr:\n%s",
			checkRunningEnv, want, control.stdout, control.stderr)
	}
}

// skipWhenInvokedByGateRunner is the other half of the recursion guard. Deleting
// it does not fail a test: it hangs the machine.
//
// It matters twice over for the pre-push assertions above. They run `git push`,
// which fires the hook, which runs scripts/check.sh, whose stage 4 is `go test
// -race ./...` -- this file again. The marker stops the nesting at one level;
// without the call at the top of every one of those tests, the marker would be
// set and ignored, and the loop would not terminate.
func skipWhenInvokedByGateRunner(t *testing.T) {
	t.Helper()

	if v := os.Getenv(checkRunningEnv); v != "" {
		t.Skipf("%s=%s: scripts/check.sh is the caller, and its stage 4 is "+
			"`go test -race ./...`; running these tests here would invoke the runner again, forever",
			checkRunningEnv, v)
	}
}

// gateRunnerResult is one invocation of the runner: what it printed on each
// stream, and the exit code the caller of `make check` would see.
type gateRunnerResult struct {
	stdout string
	stderr string
	code   int
}

// combined is for the push assertions, where the split is not informative: git
// writes its own diagnostics to stderr and the hook's output arrives on the same
// stream, interleaved with it. What matters there is that the words appear at
// all, so both streams are searched as one.
func (r gateRunnerResult) combined() string {
	return r.stdout + r.stderr
}

// runGateRunner executes this repository's runner with pathValue as its PATH and
// nothing else changed.
func runGateRunner(t *testing.T, pathValue string) gateRunnerResult {
	t.Helper()

	// os/exec keeps the last occurrence of a duplicated key, so appending
	// overrides the inherited PATH. The rest of the environment is inherited on
	// purpose: the go tool needs HOME and its build cache to work at all. The
	// clone drills are the exception, and they build their environment from
	// nothing -- see newColdEnv.
	return runGateRunnerIn(t, moduleRoot(t), append(os.Environ(), "PATH="+pathValue))
}

// runGateRunnerIn executes the runner belonging to the checkout at root, in that
// checkout, with env as its entire environment.
//
// root is a parameter rather than this module's own directory because R4.4 is
// about a checkout that is not this one: the runner has to gate the tree it was
// invoked from, and it resolves that tree from its own location.
func runGateRunnerIn(t *testing.T, root string, env []string) gateRunnerResult {
	t.Helper()

	runner := gateRunnerIn(t, root)

	// A budget rather than `go test`'s package timeout: that one kills the
	// whole package after ten minutes and names no culprit.
	ctx, cancel := context.WithTimeout(context.Background(), cleanCheckoutBudget)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, runner)
	cmd.Dir = root
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = env
	cmd.WaitDelay = killedProcessWaitDelay

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%s did not finish within %s\nstdout:\n%s\nstderr:\n%s",
			runner, cleanCheckoutBudget, stdout.String(), stderr.String())
	}

	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not start %s: %v\nstderr: %s", runner, err, stderr.String())
	}

	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// gateRunnerPath resolves this repository's runner.
func gateRunnerPath(t *testing.T) string {
	t.Helper()

	return gateRunnerIn(t, moduleRoot(t))
}

// gateRunnerIn resolves the runner inside the checkout at root and asserts it
// can actually be executed. The executable bit is part of the contract twice
// over: `make check` runs the file directly, and a clone that arrived without it
// is a clone nobody can gate.
func gateRunnerIn(t *testing.T, root string) string {
	t.Helper()

	p := filepath.Join(root, filepath.FromSlash(gateRunnerRelPath))

	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("gate runner %s is missing from %s: %v", gateRunnerRelPath, root, err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("gate runner %s in %s is not executable (mode %v)",
			gateRunnerRelPath, root, info.Mode().Perm())
	}

	return p
}

// moduleRoot is the directory `go test` runs this package in, which for a root
// package is the module root. It is resolved rather than assumed because the
// real path here contains a space, and every consumer of it must carry that
// space through unsplit.
func moduleRoot(t *testing.T) string {
	t.Helper()

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("resolving the module root failed: %v", err)
	}

	return wd
}

// buildStubPATH returns a directory usable as a complete PATH for the runner.
// It always contains bash, because `#!/usr/bin/env bash` resolves the
// interpreter through PATH and a stub without it could not start the script at
// all. Beyond that: omit is left out entirely, failing is replaced by a script
// that exits non-zero, and every other gate tool is symlinked to the real one.
// Pass "" for either to skip that treatment.
func buildStubPATH(t *testing.T, omit, failing string) string {
	t.Helper()

	dir := t.TempDir()
	linkRealTool(t, dir, "bash")

	for _, tool := range gateTools {
		switch tool {
		case omit:
			continue
		case failing:
			writeFailingStub(t, dir, tool)
		default:
			linkRealTool(t, dir, tool)
		}
	}

	return dir
}

// linkRealTool symlinks the machine's own copy of tool into dir.
func linkRealTool(t *testing.T, dir, tool string) {
	t.Helper()

	real, err := exec.LookPath(tool)
	if err != nil {
		t.Skipf("%q is not installed, so a faithful stubbed PATH cannot be built: %v", tool, err)
	}
	if err := os.Symlink(real, filepath.Join(dir, tool)); err != nil {
		t.Fatalf("linking %s into the stubbed PATH failed: %v", tool, err)
	}
}

// writeFailingStub puts an executable named tool in dir that always fails. It
// writes to stderr so a runner that swallowed the stage's own output would
// still be caught by the stage-name assertion rather than by silence.
func writeFailingStub(t *testing.T, dir, tool string) {
	t.Helper()

	script := fmt.Sprintf("#!/bin/sh\necho 'stubbed %s failing on purpose' >&2\nexit %d\n", tool, stubExitCode)
	if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0o755); err != nil {
		t.Fatalf("writing the failing %s stub failed: %v", tool, err)
	}
}

// buildScannerOnlyPATH returns a PATH on which the two scanners are the
// machine's real ones and every other gate tool is a stub that succeeds.
//
// The reason is not speed, it is attribution. Some of the plants below are
// deliberately not valid members of this module -- the SAST probe declares its
// own package in the module root -- so a real `go build` would fail at stage 1
// and the runner would report stage 1, truthfully, while saying nothing about
// the scanner the test is asking about. Isolating stages 5 and 6 is what lets
// "the runner named opengrep" mean "opengrep saw the file".
//
// What is deliberately NOT stubbed is the runner. The script, its stage order
// and its exit-code propagation run exactly as a developer would run them; and
// `make check` covers the unstubbed pipeline end to end.
func buildScannerOnlyPATH(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	linkRealTool(t, dir, "bash")
	// opengrep shells out to git to decide what a project is, so a PATH without
	// it changes the behaviour under test rather than merely narrowing it.
	linkRealTool(t, dir, "git")
	// opengrep runs `uname -s` before fetching a registry ruleset (p/golang):
	// measured 2026-11-30, without it the scan exits 2 with "run ['uname'
	// '-s']: No such file or directory" on a clean tree.
	linkRealTool(t, dir, "uname")

	for _, tool := range gateTools {
		switch tool {
		case gitleaksStageName, opengrepStageName:
			linkRealTool(t, dir, tool)
		default:
			writePassingStub(t, dir, tool)
		}
	}

	return dir
}

// writePassingStub puts an executable named tool in dir that succeeds silently.
// Silence is the useful part for `go`: the runner reads `go env CC` to decide
// whether to demand a C compiler, and an empty answer makes it skip a check
// that is not what these tests measure.
func writePassingStub(t *testing.T, dir, tool string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing the passing %s stub failed: %v", tool, err)
	}
}

// freshTokenAttempts bounds the regeneration loop below. Three is generous by a
// wide margin -- about one candidate in a hundred is discarded, so three leave
// roughly one chance in a million of giving up on a working scanner -- and it is
// a bound rather than an unbounded loop because "the scanner finds nothing at
// all" has to surface as a failure rather than as a hang.
const freshTokenAttempts = 3

// freshToken returns a high-entropy, token-shaped value that this repository's
// secret scanner is known to find.
//
// Generated, never a literal: a constant here would be a token-shaped string
// inside a file the gate scans, so the clean tree would stop being clean and
// this suite would be failing on its own fixture.
//
// VERIFIED, and not merely generated, which is the half that was missing. Every
// assertion that plants one of these values assumes it is detectable, and that
// assumption was silently false about one run in a hundred: gitleaks'
// generic-api-key rule discards any capture containing one of its stopwords -- a
// list of several hundred short English fragments -- and a random base64 value
// lands on one now and then. Measured rather than reasoned: 297 of 300
// candidates found. Entropy is not the mechanism, and it is worth saying so,
// because entropy is what everyone reaches for first: the misses sat at Shannon
// 4.93 and 4.83, and changing a single character of one of them -- deleting the
// three letters that spelled a stopword -- made it detectable at the identical
// entropy.
//
// The check asks gitleaks itself rather than carrying a copy of its stopword
// list. A copy would couple this file to another project's internals and would
// drift silently the next time that list changed; asking the tool cannot.
func freshToken(t *testing.T) string {
	t.Helper()

	for range freshTokenAttempts {
		raw := make([]byte, 30)
		if _, err := crand.Read(raw); err != nil {
			t.Fatalf("generating a planted token failed: %v", err)
		}

		token := base64.RawURLEncoding.EncodeToString(raw)
		if scannerFindsSecretIn(t, token) {
			return token
		}
	}

	t.Fatalf("the secret scanner found none of %d freshly generated candidates. Every assertion that "+
		"plants one would then fail for a reason that is not the one it tests, so the failure is "+
		"reported here, where it says what actually happened", freshTokenAttempts)

	return ""
}

// scannerFindsSecretIn reports whether gitleaks finds a secret in an assignment
// carrying token, scanned on its own under this repository's committed config.
//
// The candidate is written into t.TempDir() and nowhere near the working tree.
// The gate scans that tree as ordinary files and honours neither .gitignore nor
// .semgrepignore, so a candidate left behind would fail the gate for everyone
// until somebody deleted it.
//
// The verdict is read off the JSON report rather than off the exit status,
// which says "a secret was found" and "something went wrong" with the same
// number. A report that will not decode fails the test: a silent false here
// would put the flake back exactly where it was, one level deeper.
//
// The stage name doubles as the executable name, which is the same equivalence
// gateTools already relies on.
func scannerFindsSecretIn(t *testing.T, token string) bool {
	t.Helper()

	dir := t.TempDir()

	probe := filepath.Join(dir, "candidate.txt")
	if err := os.WriteFile(probe, []byte(secretAssignment(token)+"\n"), 0o600); err != nil {
		t.Fatalf("writing the candidate probe failed: %v", err)
	}

	report := filepath.Join(dir, "report.json")

	cmd := exec.Command(gitleaksStageName, "detect", "--no-git",
		"--source", dir,
		"--config", filepath.Join(moduleRoot(t), filepath.FromSlash(gitleaksConfigRelPath)),
		"--report-format", "json",
		"--report-path", report,
		"--redact")

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		// A non-zero exit is what gitleaks reports for a finding, so it is an
		// expected outcome here and the report below is what decides. Anything
		// that is not an exit status means the tool never ran.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running the secret scanner over a candidate failed: %v\nstderr: %s",
				err, stderr.String())
		}
	}

	raw, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("the secret scanner wrote no report over a candidate: %v\nstderr: %s",
			err, stderr.String())
	}

	// Only the count is read. The findings themselves carry the candidate, and
	// this file makes a point of never printing one.
	var findings []struct{}
	if err := json.Unmarshal(raw, &findings); err != nil {
		t.Fatalf("the secret scanner's report over a candidate does not decode: %v\nstderr: %s",
			err, stderr.String())
	}

	return len(findings) > 0
}

// secretAssignment wraps a token in the shape a secret scanner recognises: a
// keyword, an assignment, a quoted high-entropy value. A bare token in a file
// with no context is not what leaks look like, and not what the rules match.
func secretAssignment(token string) string {
	return fmt.Sprintf("api_key = %q", token)
}

// plantNewFile creates rel with content and returns the undo. The undo removes
// the file, prunes any directory the plant had to create, and fails the test if
// either step did not take -- a planted secret left behind is a worse outcome
// than the assertion it was serving.
func plantNewFile(t *testing.T, rel, content string) func() {
	t.Helper()

	abs := filepath.Join(moduleRoot(t), filepath.FromSlash(rel))
	if _, err := os.Stat(abs); err == nil {
		t.Fatalf("refusing to plant over the existing file %s", rel)
	}

	created := createdDirs(t, filepath.Dir(abs))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatalf("creating the directory for the planted file %s failed: %v", rel, err)
	}
	if err := os.WriteFile(abs, []byte(content), plantedFileMode); err != nil {
		t.Fatalf("planting %s failed: %v", rel, err)
	}

	return func() {
		if err := os.Remove(abs); err != nil {
			t.Errorf("removing the planted file %s failed; the repository still carries it: %v", rel, err)
			return
		}
		if _, err := os.Stat(abs); !os.IsNotExist(err) {
			t.Errorf("the planted file %s survived removal", rel)
		}
		// Deepest first, so a directory is only removed once emptied.
		for _, dir := range created {
			if err := os.Remove(dir); err != nil {
				t.Errorf("removing the directory %s created for the plant failed: %v", dir, err)
			}
		}
	}
}

// createdDirs lists, deepest first, the directories on dir's path that do not
// exist yet -- that is, exactly the ones a following MkdirAll will create and a
// restore must therefore take back out.
func createdDirs(t *testing.T, dir string) []string {
	t.Helper()

	var missing []string
	for cur := dir; ; cur = filepath.Dir(cur) {
		if _, err := os.Stat(cur); err == nil {
			break
		}
		missing = append(missing, cur)
		if parent := filepath.Dir(cur); parent == cur {
			break
		}
	}

	return missing
}

// plantIntoExistingFile rewrites rel through transform and returns the undo,
// which puts the original bytes back and verifies byte for byte that they are
// back. Nothing here goes near `git checkout`, `git stash`, `git clean` or `git
// reset`: this repository has uncommitted work in it, and a blanket revert is a
// far bigger accident than the one it would be tidying up after.
func plantIntoExistingFile(t *testing.T, rel string, transform func(string) string) func() {
	t.Helper()

	abs := filepath.Join(moduleRoot(t), filepath.FromSlash(rel))

	info, err := os.Stat(abs)
	if err != nil {
		t.Fatalf("the file to plant into, %s, is missing: %v", rel, err)
	}
	original, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("reading %s before planting failed: %v", rel, err)
	}

	planted := transform(string(original))
	if planted == string(original) {
		t.Fatalf("planting into %s changed nothing, so the assertion that follows would "+
			"prove nothing; the file's content has probably drifted from what the "+
			"allowlist was written against", rel)
	}
	if err := os.WriteFile(abs, []byte(planted), info.Mode().Perm()); err != nil {
		t.Fatalf("planting into %s failed: %v", rel, err)
	}

	return func() {
		if err := os.WriteFile(abs, original, info.Mode().Perm()); err != nil {
			t.Errorf("restoring %s failed; the repository still carries the plant: %v", rel, err)
			return
		}
		back, err := os.ReadFile(abs)
		if err != nil {
			t.Errorf("re-reading %s after restoring it failed: %v", rel, err)
			return
		}
		if !bytes.Equal(back, original) {
			t.Errorf("restoring %s did not reproduce the original bytes", rel)
		}
	}
}

// guardWorkingTreeUnchanged fails the test if running the gate runner left the
// repository different from how it found it. A gate that mutates the tree it is
// gating cannot be trusted to report on it.
func guardWorkingTreeUnchanged(t *testing.T) {
	t.Helper()

	before, ok := workingTreeStatus(t)
	if !ok {
		return
	}

	t.Cleanup(func() {
		after, ok := workingTreeStatus(t)
		if !ok {
			t.Errorf("the working tree status became unreadable while the gate runner ran")
			return
		}
		if after != before {
			t.Errorf("the gate runner modified the working tree\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}

// workingTreeStatus returns `git status --porcelain` output, and false when git
// cannot answer: outside a checkout, for instance, where there is nothing to
// protect.
func workingTreeStatus(t *testing.T) (string, bool) {
	t.Helper()

	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = moduleRoot(t)

	out, err := cmd.Output()
	if err != nil {
		return "", false
	}

	return string(out), true
}

// ---------------------------------------------------------------------------
// Pre-push helpers
// ---------------------------------------------------------------------------

// prePushHookPath resolves the hook and asserts it can be executed. The
// executable bit is part of the contract: git runs the file directly, and a hook
// without it is skipped -- with a warning that is easy to miss and a gate that
// is simply not there.
func prePushHookPath(t *testing.T) string {
	t.Helper()

	p := filepath.Join(moduleRoot(t), filepath.FromSlash(prePushHookRelPath))

	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("the pre-push hook %s is missing: %v", prePushHookRelPath, err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("the pre-push hook %s is not executable (mode %v), so git would not run it",
			prePushHookRelPath, info.Mode().Perm())
	}

	return p
}

// prePushHookHeader returns the hook's leading comment block, with the shebang
// and the '#' markers stripped. It stops at the first line that is neither a
// comment nor blank -- that is, at the first line of code.
func prePushHookHeader(t *testing.T) string {
	t.Helper()

	raw, err := os.ReadFile(prePushHookPath(t))
	if err != nil {
		t.Fatalf("reading %s failed: %v", prePushHookRelPath, err)
	}

	var header []string
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if i == 0 && strings.HasPrefix(trimmed, "#!") {
			continue
		}
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "#") {
			break
		}
		header = append(header, strings.TrimSpace(strings.TrimPrefix(trimmed, "#")))
	}

	return strings.Join(header, "\n")
}

// paragraphsMentioning returns the blank-line-separated paragraphs of text that
// contain needle, joined. Scoping the R5.3 assertions to them keeps a long
// header from satisfying "says when" with a stray "when" three paragraphs away.
func paragraphsMentioning(text, needle string) string {
	var found []string

	for _, para := range strings.Split(text, "\n\n") {
		if strings.Contains(para, needle) {
			found = append(found, strings.TrimSpace(para))
		}
	}

	return strings.Join(found, "\n\n")
}

// makeRecipe returns the recipe lines of a make target: everything indented with
// a tab after the target's line, up to the first line that is not.
func makeRecipe(makefile, target string) string {
	var recipe []string
	inTarget := false

	for _, line := range strings.Split(makefile, "\n") {
		if strings.HasPrefix(line, target+":") {
			inTarget = true
			continue
		}
		if !inTarget {
			continue
		}
		if !strings.HasPrefix(line, "\t") {
			break
		}
		recipe = append(recipe, strings.TrimPrefix(line, "\t"))
	}

	return strings.Join(recipe, "\n")
}

// newBareRemote creates an empty bare repository under t.TempDir() and returns
// its path. It is the destination for every push below: a real remote is never
// involved, and because the pushes address it by path there is no remote entry
// added to this repository that a failed test could leave behind.
func newBareRemote(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "remote.git")
	out, err := exec.Command("git", "init", "--bare", "--quiet", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("creating the throwaway bare remote failed: %v\n%s", err, out)
	}
	// After a push git runs its maintenance in the background, still writing
	// here while t.TempDir() is being removed.
	if out, err := exec.Command("git", "-C", dir, "config", "receive.autogc", "false").CombinedOutput(); err != nil {
		t.Fatalf("turning the bare remote's maintenance off failed: %v\n%s", err, out)
	}

	return dir
}

// remoteRef returns the object name of refs/heads/<ref> in the bare repository,
// or "" when the ref does not exist. "Did the ref move?" is what separates a
// push that was really refused from one that was merely reported as refused.
func remoteRef(t *testing.T, bare, ref string) string {
	t.Helper()

	cmd := exec.Command("git", "--git-dir="+bare, "rev-parse", "--verify", "--quiet", "refs/heads/"+ref)

	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// --quiet turns "no such ref" into a silent exit 1.
			return ""
		}
		t.Fatalf("reading %s from the throwaway remote failed: %v", ref, err)
	}

	return strings.TrimSpace(string(out))
}

// localHead is the object name a push from this repository has to deliver.
func localHead(t *testing.T) string {
	t.Helper()

	return headOf(t, moduleRoot(t))
}

// headOf is the commit checked out in the repository at dir. It takes a
// directory because the clone drills need the same answer about a checkout that
// is not this one.
func headOf(t *testing.T, dir string) string {
	t.Helper()

	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("resolving HEAD in %s failed: %v", dir, err)
	}

	return strings.TrimSpace(string(out))
}

// pushToScratchRemote pushes this repository's HEAD to the throwaway bare
// repository with the hook active, and returns what the developer would see.
//
// The activation is passed with `git -c` rather than read from .git/config on
// purpose; the reason is with hooksPathConfigKey above. pathValue reaches the
// hook, and through it the gate runner, because a hook inherits the environment
// of the git process that ran it -- which is what lets these tests decide the
// gate's verdict without touching the tree.
func pushToScratchRemote(t *testing.T, bare, pathValue string) gateRunnerResult {
	t.Helper()

	// Resolving the hook here fails the test with "the hook is missing" instead
	// of with a push that mysteriously succeeded.
	prePushHookPath(t)

	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git",
		"-c", hooksPathConfigKey+"="+hooksPathConfigValue,
		"push", bare, "HEAD:refs/heads/"+probeRefName)
	cmd.Dir = moduleRoot(t)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), "PATH="+pathValue)

	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not run git push: %v\nPATH=%s\nstderr: %s", err, pathValue, stderr.String())
	}

	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// runPrePushHook invokes the hook the way git does -- two arguments naming the
// destination, and the refs on standard input in the documented format (man
// githooks) -- so the exit code it returns is the hook's own rather than git's
// normalisation of it.
func runPrePushHook(t *testing.T, pathValue string) gateRunnerResult {
	t.Helper()

	hook := prePushHookPath(t)
	// A ref that does not exist on the remote yet: all-zeroes on the remote side.
	refLine := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", localHead(t), zeroOID)

	// git's two arguments: the remote's name and its URL. The URL is unusable on
	// purpose. The hook gates the working tree and must never reach for the
	// destination, so if it ever does, it breaks here instead of quietly working.
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(hook, "probe-remote", "/dev/null/not-a-remote")
	cmd.Dir = moduleRoot(t)
	cmd.Stdin = strings.NewReader(refLine)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), "PATH="+pathValue)

	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not run %s: %v\nPATH=%s\nstderr: %s", prePushHookRelPath, err, pathValue, stderr.String())
	}

	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// buildHookPATH returns a PATH for a run that goes through the hook. git and
// bash are the machine's real ones -- git is performing the push and bash starts
// both the hook and the runner -- and each gate tool is omitted, stubbed to fail
// with stubExitCode, or stubbed to succeed. Pass "" for either to skip that
// treatment; with both empty the gate passes without a real tool running.
//
// Stubs rather than real tools, here specifically, because the question is what
// the HOOK does with the runner's verdict. Making the verdict cheap and certain
// is what keeps these assertions about the hook.
func buildHookPATH(t *testing.T, omit, failing string) string {
	t.Helper()

	dir := t.TempDir()
	linkRealTool(t, dir, "bash")
	linkRealTool(t, dir, "git")
	// opengrep runs `uname -s` before fetching a registry ruleset (p/golang):
	// measured 2026-11-30, without it the scan exits 2 with "run ['uname'
	// '-s']: No such file or directory" on a clean tree.
	linkRealTool(t, dir, "uname")

	for _, tool := range gateTools {
		switch tool {
		case omit:
			continue
		case failing:
			writeFailingStub(t, dir, tool)
		default:
			writePassingStub(t, dir, tool)
		}
	}

	return dir
}

// ---------------------------------------------------------------------------
// Clean-checkout helpers
// ---------------------------------------------------------------------------

// freshClone clones this repository into a directory under t.TempDir() and
// returns the clone's path. t.TempDir() removes it when the test ends, including
// the read-only objects git writes into .git; measured, not assumed.
//
// The directory name carries a space deliberately. This repository's own
// absolute path has one, and a runner that lost it somewhere would fail here
// rather than on the next contributor's machine.
func freshClone(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "fresh clone")

	// --quiet, because git's progress output is not evidence of anything and
	// would drown the drill's own. No --depth: a shallow clone is a different
	// thing from what a contributor gets.
	out, err := exec.Command("git", "clone", "--quiet", moduleRoot(t), dir).CombinedOutput()
	if err != nil {
		t.Fatalf("cloning %s into %s failed: %v\n%s", moduleRoot(t), dir, err, out)
	}

	// The clone is on the commit this working tree is on. Asserted rather than
	// assumed: a clone that landed somewhere else would gate other code than the
	// code under test, and would still pass every assertion that follows.
	if got, want := headOf(t, dir), localHead(t); got != want {
		t.Fatalf("the clone at %s is on commit %s, want this working tree's HEAD %s", dir, got, want)
	}

	return dir
}

// coldEnv is the neutralised environment for one clone drill, together with the
// build cache it points at, so a test can measure that the cache really was
// empty when the run began and really was written to by the time it ended.
type coldEnv struct {
	env        []string
	buildCache string
}

// newColdEnv builds the environment for a run that must not inherit this
// machine's warm state.
//
// It is assembled from nothing rather than filtered out of os.Environ(), because
// a deny-list only removes the variables somebody thought of.
//
// Neutralised, and what each one is for:
//
//	GOENV=off       ignore the go env configuration file. This machine has one
//	                (~/.config/go/env, setting GOPATH), and "no local environment
//	                file" in R4.4 is precisely about it.
//	GOCACHE         a fresh, empty build cache. go refuses a relative path here
//	                outright, which is why the paths below are asserted absolute.
//	GOMODCACHE      a fresh module cache, so nothing can be served from a warm
//	                one. The module requires golang.org/x/sys, so the cold run
//	                downloads it here.
//	GOPATH          a fresh one, so nothing the run installs lands in the
//	                developer's.
//	GOFLAGS         only -modcacherw, so no inherited flag reaches any stage.
//	                Without it go writes the module cache read-only and
//	                t.TempDir's cleanup fails with "permission denied".
//	GOWORK=off      no workspace file above the clone can redirect resolution.
//	XDG_CACHE_HOME  fresh: the go build cache is not the only warm cache on a
//	                machine, and staticcheck keeps its own.
//
// Deliberately inherited, named here so the claim is not overstated:
//
//	PATH  the toolchain itself. A clean checkout is not an empty machine, and a
//	      tool missing from PATH is already R4.3's subject.
//	HOME  gitleaks and opengrep both read configuration under it. opengrep also
//	      fetches its ruleset from the registry on every run, so that stage is
//	      not local whatever this function does.
func newColdEnv(t *testing.T) coldEnv {
	t.Helper()

	base := t.TempDir()
	buildCache := filepath.Join(base, "go build cache")
	modCache := filepath.Join(base, "go mod cache")
	goPath := filepath.Join(base, "gopath")
	xdgCache := filepath.Join(base, "xdg cache")

	for _, dir := range []string{buildCache, modCache, goPath, xdgCache} {
		if !filepath.IsAbs(dir) {
			t.Fatalf("%s is not absolute; go rejects a relative GOCACHE outright", dir)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("creating %s failed: %v", dir, err)
		}
	}

	return coldEnv{
		buildCache: buildCache,
		env: []string{
			"HOME=" + os.Getenv("HOME"),
			"PATH=" + os.Getenv("PATH"),
			"GOENV=off",
			"GOFLAGS=-modcacherw",
			"GOWORK=off",
			"GOCACHE=" + buildCache,
			"GOMODCACHE=" + modCache,
			"GOPATH=" + goPath,
			"XDG_CACHE_HOME=" + xdgCache,
		},
	}
}

// filesUnder counts the regular files under dir. It is how "the cache really was
// cold" and "the run really used it" are measured instead of asserted.
func filesUnder(t *testing.T, dir string) int {
	t.Helper()

	count := 0
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			count++
		}

		return nil
	})
	if err != nil {
		t.Fatalf("walking %s failed: %v", dir, err)
	}

	return count
}

// gitConfigIn returns the value of key in the repository at dir, or "" when it
// is not set. `git config --get` exits 1 on an unset key, which is not a failure
// here: an unset key is the answer this drill is looking for.
func gitConfigIn(t *testing.T, dir, key string) string {
	t.Helper()

	cmd := exec.Command("git", "config", "--get", key)
	cmd.Dir = dir

	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return ""
		}
		t.Fatalf("reading %s from the repository at %s failed: %v", key, dir, err)
	}

	return strings.TrimSpace(string(out))
}

// plantBoundaryViolation writes R4.6's deliberate violation into the clone.
//
// The first thing it does is refuse to write into this working tree. That check
// can never fire from the code above it; it is there because the cost of it
// firing one day is one failed test, and the cost of its absence would be a
// boundary violation committed by accident.
func plantBoundaryViolation(t *testing.T, clone string) {
	t.Helper()

	if clone == moduleRoot(t) {
		t.Fatalf("refusing to plant a boundary violation in the working tree at %s; "+
			"R4.6 is drilled in a clone and nowhere else", clone)
	}

	dir := filepath.Join(clone, filepath.FromSlash(boundaryViolationDirRel))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("the package directory %s the plant targets is not in the clone: %v",
			boundaryViolationDirRel, err)
	}

	abs := filepath.Join(dir, boundaryViolationFile)
	if _, err := os.Stat(abs); err == nil {
		t.Fatalf("%s already exists in the clone, so planting it would prove nothing", abs)
	}
	if err := os.WriteFile(abs, []byte(boundaryViolationSource), plantedFileMode); err != nil {
		t.Fatalf("planting %s failed: %v", abs, err)
	}
}

// assertEveryStageAnnounced checks that the runner announced all six stages, in
// the order it runs them. The order is asserted as well as the presence: a run
// that reached `go test -race` before `go build` would not be the pipeline the
// gate claims to be, and six unordered substrings would not notice.
func assertEveryStageAnnounced(t *testing.T, stdout string) {
	t.Helper()

	rest := stdout
	for _, stage := range gateStageNames {
		i := strings.Index(rest, stage)
		if i < 0 {
			t.Errorf("the runner never announced the %q stage, or announced it out of order, "+
				"so nothing proves every gate ran\nwant the stages in this order: %v\nstdout:\n%s",
				stage, gateStageNames, stdout)

			return
		}
		rest = rest[i+len(stage):]
	}
}

// runGoTest runs `go test` over this package and returns what a developer would
// see. Whether a test skipped is a fact about a test run, so the only honest way
// to read it is to perform one.
func runGoTest(t *testing.T, runPattern string, env []string) gateRunnerResult {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), recursionGuardBudget)
	defer cancel()

	// -count=1 defeats the result cache: a cached run prints one summary line
	// and none of the per-test verdicts this reads. The package is named "." so
	// the run stays in this one -- ./... would add nothing, since no other
	// package here has a test.
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "-run", runPattern, "-v", ".")
	cmd.Dir = moduleRoot(t)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = env
	cmd.WaitDelay = killedProcessWaitDelay

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("`go test -run %s` did not finish within %s. That is what a recursion guard "+
			"that stopped working looks like: the run invoked the gate runner, whose stage 4 is "+
			"this package again\nstdout:\n%s\nstderr:\n%s",
			runPattern, recursionGuardBudget, stdout.String(), stderr.String())
	}

	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not run go test: %v\nstderr: %s", err, stderr.String())
	}

	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// topLevelTestNames returns the test names re matched in `go test -v` output,
// with subtests left out. Subtests arrive as "Parent/Child", and the recursion
// guard is applied once, at the top of each top-level test.
func topLevelTestNames(output string, re *regexp.Regexp) []string {
	var names []string

	for _, match := range re.FindAllStringSubmatch(output, -1) {
		if strings.Contains(match[1], "/") {
			continue
		}
		names = append(names, match[1])
	}

	return names
}

// envWithout returns environ with every entry for key removed. os/exec keeps the
// last occurrence of a duplicated key, so a variable can be overridden by
// appending -- but it cannot be UNSET that way, and the control half of the
// recursion-guard census needs it genuinely absent.
func envWithout(environ []string, key string) []string {
	prefix := key + "="

	kept := make([]string, 0, len(environ))
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		kept = append(kept, entry)
	}

	return kept
}
