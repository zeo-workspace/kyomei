package kyomei_test

import (
	"bytes"
	crand "crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
var gateTools = []string{"go", "staticcheck", "gitleaks", "opengrep"}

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

// runGateRunner executes the runner with pathValue as its PATH and nothing else
// changed.
func runGateRunner(t *testing.T, pathValue string) gateRunnerResult {
	t.Helper()

	runner := gateRunnerPath(t)

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(runner)
	cmd.Dir = moduleRoot(t)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// os/exec keeps the last occurrence of a duplicated key, so appending
	// overrides the inherited PATH. The rest of the environment is inherited on
	// purpose: the go tool needs HOME and its build cache to work at all.
	cmd.Env = append(os.Environ(), "PATH="+pathValue)

	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not start %s: %v\nPATH=%s\nstderr: %s", runner, err, pathValue, stderr.String())
	}

	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// gateRunnerPath resolves the runner and asserts it can actually be executed.
// The executable bit is part of the contract: `make check` runs the file
// directly, so a runner without it is a runner nobody can invoke.
func gateRunnerPath(t *testing.T) string {
	t.Helper()

	p := filepath.Join(moduleRoot(t), filepath.FromSlash(gateRunnerRelPath))

	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("gate runner %s is missing: %v", gateRunnerRelPath, err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("gate runner %s is not executable (mode %v)", gateRunnerRelPath, info.Mode().Perm())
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

// freshToken returns a high-entropy, token-shaped value generated at run time.
//
// Generated, never a literal: a constant here would be a token-shaped string
// inside a file the gate scans, so the clean tree would stop being clean and
// this suite would be failing on its own fixture.
func freshToken(t *testing.T) string {
	t.Helper()

	raw := make([]byte, 30)
	if _, err := crand.Read(raw); err != nil {
		t.Fatalf("generating a planted token failed: %v", err)
	}

	return base64.RawURLEncoding.EncodeToString(raw)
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

	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = moduleRoot(t)

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("resolving the local HEAD failed: %v", err)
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
