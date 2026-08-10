package kyomei_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/credential"
)

// ---------------------------------------------------------------------------
// The sandbox and the isolation guard (R10.1-R10.4)
// ---------------------------------------------------------------------------
//
// This file is the harness that will drive a hundred credential switches. Before
// it drives anything, it has to be incapable of driving them over the operator's
// real ~/.claude/.credentials.json -- which is the file this whole project
// exists to keep intact, and which a test suite is the last place to make an
// exception for.
//
// "The harness cannot touch the real file" is therefore a mechanism here, not a
// promise:
//
//	invarianceSandbox        -- one disposable CLAUDE_CONFIG_DIR per test:
//	                            t.TempDir(), the environment stripped of the
//	                            three variables that make Claude Code skip OAuth,
//	                            and the live file materialised into it through
//	                            the guard.
//	invarianceResolveInside  -- the guard. It resolves both sides and returns an
//	                            error, rather than failing the test, so that it
//	                            can itself be observed refusing. A guard that
//	                            fails from the inside cannot be tested, and
//	                            testing it is the point of this sub-task.
//
// Three properties are asserted, and each one is asserted in the way that makes
// it non-vacuous:
//
//  1. R10.2 -- an escaping path is refused BEFORE any write. "Before" is itself
//     an assertion: after a refusal, nothing new exists at the rejected location
//     and the sandbox has neither gained nor lost an entry.
//  2. R10.3 -- the three bypass variables are absent inside the run. They are
//     SET first, deliberately, because on a machine that had none of them the
//     assertion would pass against nothing at all.
//  3. R10.1 -- the sandbox is gone once its test returns. Observed from the
//     parent test, after t.Run: t.TempDir() is removed when the test that asked
//     for it finishes, so nothing inside that test can watch it happen. The
//     directory is also observed to have really existed, and to have really held
//     the credential file, or "it is gone" would be satisfied by never creating
//     it.
//
// R10.4 rides along: nothing this file produces may land in the working tree.
// The gate runs `gitleaks detect --no-git`, which reads the tree as ordinary
// files and honours neither .gitignore nor .semgrepignore, so one materialised
// credential left under the module root would fail the gate for everybody until
// somebody deleted it.
//
// Nothing here prints a credential value. Paths, widths and key names only
// (I-17) -- including inside the guard's own error, which is asserted below.

const (
	// invarianceSandboxSeed is the seed the live file is materialised from.
	// Fixed and written down: a failing run has to be reproducible, and a seed
	// taken from the clock is not.
	invarianceSandboxSeed = "invariance-sandbox-v1"

	// invarianceSandboxSeedOther exists only to prove the caller's seed is
	// consulted. Without it, a sandbox that ignored its seed and always rendered
	// one file would satisfy every other assertion here.
	invarianceSandboxSeedOther = "invariance-sandbox-v2"
)

// invarianceConfigDirVar is the variable Claude Code reads to decide where its
// credential file lives. Pointing it at a temporary directory is what makes the
// sandbox a sandbox rather than a copy of the real thing.
const invarianceConfigDirVar = "CLAUDE_CONFIG_DIR"

// invarianceProtectedDirName is the directory the guard refuses on its own
// account, wherever the home directory turns out to be.
const invarianceProtectedDirName = ".claude"

// invarianceBypassVars are the three variables that make Claude Code skip OAuth
// entirely (R10.3). Any one of them set turns a live run into a silent false
// positive: the credential file is never consulted, so a switcher that destroyed
// it would still look healthy. The list is adopted from
// docs/briefing/scripts/credential-probe/, which strips exactly these three.
var invarianceBypassVars = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_TOKEN",
}

// invarianceBypassSentinel is what the three variables are set to before the
// sandbox is entered, so that "they are absent" measures the sandbox rather than
// the machine. It is deliberately a low-entropy English phrase and carries no
// sk-ant- opening: a token-shaped literal committed to this file would fail the
// secret scan the gate runs over the whole working tree.
const invarianceBypassSentinel = "invariance-sentinel-not-a-credential"

// ---------------------------------------------------------------------------
// R10.2 -- the guard
// ---------------------------------------------------------------------------

// TestInvarianceGuard pins invarianceResolveInside: what it accepts, what it
// refuses, that it refuses before anything is written, and that its refusal says
// where without saying what.
func TestInvarianceGuard(t *testing.T) {
	// One base directory with everything built underneath it, rather than
	// several t.TempDir() calls: the prefix trap below needs a sibling whose
	// name is chosen, not numbered.
	base := t.TempDir()

	sandbox := invarianceMkdir(t, base, "sandbox")
	outside := invarianceMkdir(t, base, "outside")
	nested := invarianceMkdir(t, sandbox, filepath.Join("a", "b"))

	// A sibling whose name merely OPENS with the sandbox's. This is the row a
	// strings.HasPrefix(target, dir) guard accepts, and it is not a theoretical
	// shape: numbered temporary directories produce it by construction, where
	// .../001 is a prefix of .../0010.
	sibling := invarianceMkdir(t, base, "sandbox-evil")

	// A symlink INSIDE the sandbox pointing at the directory outside it. Every
	// component of the path the caller hands over then lives in the sandbox, and
	// the file it would open does not.
	escapeLink := filepath.Join(sandbox, "escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatalf("creating the escaping symlink %s failed: %v", escapeLink, err)
	}

	// The resolved sandbox. Every expectation below is expressed against this
	// and not against the string handed in, because the guard's contract is to
	// resolve both sides first.
	sandboxReal := invarianceEval(t, sandbox)

	t.Run("a path inside the sandbox is accepted", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			target string
			want   string
		}{
			{
				name:   "the sandbox itself",
				target: sandbox,
				want:   sandboxReal,
			},
			{
				name:   "a file directly inside",
				target: filepath.Join(sandbox, invarianceCredentialPath),
				want:   filepath.Join(sandboxReal, invarianceCredentialPath),
			},
			{
				name:   "a file nested deeper",
				target: filepath.Join(nested, invarianceCredentialPath),
				want:   filepath.Join(sandboxReal, "a", "b", invarianceCredentialPath),
			},
			{
				// The guard has to clean before it compares, or a legitimate
				// path that merely travels through a subdirectory is refused.
				name:   "a path that needs cleaning",
				target: strings.Join([]string{sandbox, "a", "..", invarianceCredentialPath}, string(filepath.Separator)),
				want:   filepath.Join(sandboxReal, invarianceCredentialPath),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := invarianceResolveInside(sandbox, tc.target)
				if err != nil {
					t.Fatalf("the guard refused %s, which is inside the sandbox %s: %v. A guard that "+
						"refuses the directory it was given protects nothing -- it only stops the "+
						"harness from running at all", tc.target, sandbox, err)
				}

				if got != tc.want {
					t.Errorf("the guard returned %q, want %q. The path it hands back is the path the "+
						"caller writes to, so an unresolved or uncleaned one is a write somewhere "+
						"nobody checked", got, tc.want)
				}
			})
		}
	})

	t.Run("a path outside the sandbox is refused before any write", func(t *testing.T) {
		// probe is the location that must not come into being. It is the target
		// itself, except where the target travels through a symlink and the file
		// that would actually be created is elsewhere.
		for _, tc := range []struct {
			name   string
			target string
			probe  string
			why    string
		}{
			{
				name:   "an absolute path elsewhere",
				target: filepath.Join(outside, invarianceCredentialPath),
				why:    "the plainest escape there is",
			},
			{
				// Built by joining strings rather than with filepath.Join,
				// which would clean the ".." away before the guard ever saw it.
				name:   "a traversal out of the sandbox",
				target: strings.Join([]string{sandbox, "..", "outside", invarianceCredentialPath}, string(filepath.Separator)),
				probe:  filepath.Join(outside, invarianceCredentialPath),
				why:    "every component after the sandbox is relative, so the string still opens with it",
			},
			{
				name:   "a symlink inside the sandbox pointing out of it",
				target: filepath.Join(escapeLink, invarianceCredentialPath),
				probe:  filepath.Join(outside, invarianceCredentialPath),
				why:    "the path is inside the sandbox and the file is not; only resolution tells them apart",
			},
			{
				name:   "a sibling directory whose name opens with the sandbox's",
				target: filepath.Join(sibling, invarianceCredentialPath),
				why:    "a prefix comparison accepts it; a path comparison does not",
			},
			{
				name:   "the operator's own credential file",
				target: invarianceRealCredential(t),
				why:    "the one file the whole project exists to keep intact",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				probe := tc.probe
				if probe == "" {
					probe = tc.target
				}

				// Existence before and after, not size or modification time: the
				// operator may be running a live session that legitimately
				// refreshes their real credential file while this test runs, and
				// the claim under test is that nothing came INTO BEING at a
				// refused location.
				existedBefore := invarianceExists(t, probe)
				entriesBefore := invarianceEntries(t, sandbox)

				got, err := invarianceResolveInside(sandbox, tc.target)

				if err == nil {
					t.Fatalf("the guard accepted %s, which is outside the sandbox %s (%s). R10.2 asks "+
						"it to fail instead, and the next thing the harness does with an accepted "+
						"path is write a credential file to it", tc.target, sandbox, tc.why)
				}

				if got != "" {
					t.Errorf("the guard returned the path %q alongside its error. A caller that checks "+
						"the path and not the error would then write exactly where the guard meant "+
						"to stop it", got)
				}

				if invarianceExists(t, probe) != existedBefore {
					t.Errorf("%s changed from existing=%v to existing=%v while the guard refused it. "+
						"R10.2 is 'fail BEFORE performing any write': a guard that creates the file "+
						"and then complains has already done the damage",
						probe, existedBefore, !existedBefore)
				}

				if got := invarianceEntries(t, sandbox); got != entriesBefore {
					t.Errorf("the sandbox's contents changed while a refused path was resolved:\n"+
						"before: %s\nafter:  %s\nThe guard must decide by resolving paths, not by "+
						"trying the write and undoing it", entriesBefore, got)
				}
			})
		}
	})

	t.Run("both sides are resolved before they are compared", func(t *testing.T) {
		// A temporary directory can itself be reached through a symlink -- on
		// macOS /tmp is one, and any operator's TMPDIR can be. Comparing the two
		// strings as they arrive would then answer about a path neither side
		// meant: it refuses legitimate writes here, and on the machine where the
		// symlink points the other way it accepts escaping ones.
		link := filepath.Join(base, "sandbox-link")
		if err := os.Symlink(sandbox, link); err != nil {
			t.Fatalf("creating the symlinked view %s of the sandbox failed: %v", link, err)
		}

		want := filepath.Join(sandboxReal, invarianceCredentialPath)

		for _, tc := range []struct {
			name   string
			dir    string
			target string
		}{
			{
				name:   "both sides reached through the symlink",
				dir:    link,
				target: filepath.Join(link, invarianceCredentialPath),
			},
			{
				name:   "only the directory is symlinked",
				dir:    link,
				target: filepath.Join(sandbox, invarianceCredentialPath),
			},
			{
				name:   "only the target is symlinked",
				dir:    sandbox,
				target: filepath.Join(link, invarianceCredentialPath),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := invarianceResolveInside(tc.dir, tc.target)
				if err != nil {
					t.Fatalf("the guard refused %s against %s: %v. Both name the same directory once "+
						"resolved, and a guard that compares the strings it was handed is answering "+
						"about the wrong path", tc.target, tc.dir, err)
				}

				if got != want {
					t.Errorf("the guard returned %q, want the resolved %q", got, want)
				}
			})
		}
	})

	t.Run("the operator's claude directory is refused on its own account", func(t *testing.T) {
		// HOME is redirected so this is deterministic and creates nothing in the
		// operator's real home: what is under test is the rule, not this
		// machine's directory layout. It also pins WHEN the guard resolves the
		// home directory -- at the call, through os.UserHomeDir, rather than
		// once at package initialisation.
		home := t.TempDir()
		t.Setenv("HOME", home)

		claude := invarianceMkdir(t, home, invarianceProtectedDirName)
		inner := invarianceMkdir(t, claude, "sandbox")

		for _, tc := range []struct {
			name   string
			dir    string
			target string
		}{
			{
				name:   "the protected directory used as the sandbox",
				dir:    claude,
				target: filepath.Join(claude, invarianceCredentialPath),
			},
			{
				name:   "a sandbox nested inside the protected directory",
				dir:    inner,
				target: filepath.Join(inner, invarianceCredentialPath),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Both targets lie INSIDE the directory handed in, so the
				// containment rule alone accepts them. Only the second,
				// independent rule refuses them. That is the belt beside the
				// braces: however a caller arrived at ~/.claude -- a mistaken
				// argument, an environment variable, a copied line -- the answer
				// is no.
				got, err := invarianceResolveInside(tc.dir, tc.target)

				if err == nil {
					t.Fatalf("the guard accepted %s because it lies inside the directory it was given "+
						"(%s). Containment is not enough here: that directory IS the operator's "+
						"credential directory, and the harness writes a hundred times", tc.target, tc.dir)
				}

				if got != "" {
					t.Errorf("the guard returned the path %q alongside its error", got)
				}
			})
		}
	})

	t.Run("the refusal names the path and never the contents", func(t *testing.T) {
		// A file the guard must refuse, holding a value it must not repeat. The
		// sentinel is not token-shaped on purpose: a real credential opening
		// written into this file would fail the secret scan that reads the whole
		// working tree.
		const sentinel = "invariance-contents-must-not-reach-an-error"

		target := filepath.Join(outside, "sentinel.json")
		if err := os.WriteFile(target, []byte(`{"claudeAiOauth":{"accessToken":"`+sentinel+`"}}`), 0o600); err != nil {
			t.Fatalf("writing the sentinel file %s failed: %v", target, err)
		}

		_, err := invarianceResolveInside(sandbox, target)
		if err == nil {
			t.Fatalf("the guard accepted %s, which is outside the sandbox", target)
		}

		msg := err.Error()

		if strings.Contains(msg, sentinel) {
			t.Errorf("the guard's error repeats what the file it refused contains. I-17 is metadata, "+
				"never content: this error text ends up in a test log, and a test log ends up "+
				"pasted into an issue. Error: %d characters, sentinel found", len(msg))
		}

		if !strings.Contains(msg, target) && !strings.Contains(msg, invarianceEval(t, target)) {
			t.Errorf("the guard's error names neither %s nor its resolved form: %v. A refusal nobody "+
				"can locate is a refusal nobody can act on", target, err)
		}
	})
}

// ---------------------------------------------------------------------------
// R10.1, R10.3, R10.4 -- the sandbox
// ---------------------------------------------------------------------------

// TestInvarianceSandbox pins what one sandbox is: a disposable CLAUDE_CONFIG_DIR
// outside the repository, an environment with no way to bypass OAuth, and a live
// credential file that is actually usable -- because a sandbox that wrote an
// empty file would satisfy every isolation assertion in this file and prove
// nothing about the hundred switches that follow.
func TestInvarianceSandbox(t *testing.T) {
	root := moduleRoot(t)

	// Set all three BEFORE the sandbox exists. Without this the absence
	// assertion below would pass on any machine that simply had none of them
	// set, which is most machines, and R10.3 would be pinned by nothing at all.
	// t.Setenv restores them when this test ends, so the check is honest rather
	// than destructive.
	for _, name := range invarianceBypassVars {
		t.Setenv(name, invarianceBypassSentinel)
	}

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)

	t.Run("the sandbox is a directory outside the repository", func(t *testing.T) {
		if !filepath.IsAbs(dir) {
			t.Fatalf("the sandbox is %q, which is relative; every later resolution would then depend "+
				"on the working directory the harness happened to be started from", dir)
		}

		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("the sandbox %s is not there: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("the sandbox %s is not a directory (mode %v)", dir, info.Mode())
		}

		// R10.4, read at its widest. gitleaks --no-git reads the working tree as
		// ordinary files, so a sandbox anywhere under the module root would put
		// a materialised credential inside the repository for as long as the
		// test ran -- and any interrupted run would leave it there.
		rel, err := filepath.Rel(invarianceEval(t, root), invarianceEval(t, dir))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Errorf("the sandbox resolves to %s inside the repository, at %s. The live file it holds "+
				"carries real credential openings, and the secret scan honours neither .gitignore "+
				"nor .semgrepignore", dir, rel)
		}
	})

	t.Run("CLAUDE_CONFIG_DIR points at the sandbox", func(t *testing.T) {
		got, ok := os.LookupEnv(invarianceConfigDirVar)
		if !ok {
			t.Fatalf("%s is not set inside the sandbox. Anything the harness starts would then read "+
				"the operator's real credential directory -- the default", invarianceConfigDirVar)
		}

		if invarianceEval(t, got) != invarianceEval(t, dir) {
			t.Errorf("%s is %s, want the sandbox %s", invarianceConfigDirVar, got, dir)
		}
	})

	t.Run("the three bypass variables are absent", func(t *testing.T) {
		// R10.3. Each of these makes Claude Code skip OAuth entirely: the
		// credential file is never consulted, so a run that destroyed it still
		// looks green. That is a false positive nobody would catch, because the
		// harness would be measuring a code path that was never taken.
		for _, name := range invarianceBypassVars {
			value, ok := os.LookupEnv(name)
			if !ok {
				continue
			}

			// The value is not printed: on the operator's own machine it is a
			// real credential, and this is a test log.
			t.Errorf("%s is still set inside the sandbox (%d characters). It was set to a sentinel "+
				"before the sandbox was entered precisely so that this could be observed, and any "+
				"one of the three turns a live run into a silent false positive", name, len(value))
		}
	})

	t.Run("the live file carries the shape its template promises", func(t *testing.T) {
		for _, tc := range []struct {
			name           string
			template       string
			wantAuthorized int
		}{
			{
				// The measured split on this machine. Four and seven are written
				// as literals on purpose: they are the measurement recorded in
				// testdata/README.md, and restating them here -- independently of
				// templateContract -- keeps this an assertion about the file the
				// sandbox produced rather than a restatement of the fixture's own
				// opinion of it.
				name:           "the mixed template keeps its four/three split",
				template:       materialiseMixedName,
				wantAuthorized: 4,
			},
			{
				name:           "the uniform template keeps its seven",
				template:       materialiseUniformName,
				wantAuthorized: templateMCPServerCount,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := invarianceSandbox(t, tc.template, invarianceSandboxSeed)
				raw := invarianceReadCredential(t, dir)

				label := "the sandbox's live file from " + tc.template

				top := templateObject(t, label, raw)
				templateRequireKeySet(t, label, top, templateTopLevelKeys)

				keys, entries := materialiseMCPEntries(t, tc.template, top)
				if len(keys) != templateMCPServerCount {
					t.Fatalf("%s has %d mcpOAuth entries, want %d. Seven is what makes whole-file "+
						"replacement visible; a narrower file hides the damage I-1 describes",
						label, len(keys), templateMCPServerCount)
				}

				authorized := 0
				for _, key := range keys {
					access, ok := templateStringField(t, key, entries[key], "accessToken")
					if !ok {
						t.Errorf("%s: mcpOAuth[%s] has no accessToken", label, key)
						continue
					}
					if access != "" {
						authorized++
					}
				}

				if authorized != tc.wantAuthorized {
					t.Errorf("%s has %d authorized entries and %d registered-but-unauthorized, want "+
						"%d and %d. The split is the fixture's whole reason to exist: a validator "+
						"trained on a uniformised file rejects the real one",
						label, authorized, len(keys)-authorized,
						tc.wantAuthorized, templateMCPServerCount-tc.wantAuthorized)
				}

				// The account block, at the measured width and behind the
				// measured opening. This is what separates "the sandbox wrote a
				// file" from "the sandbox wrote a credential file": an empty
				// object, or a copy of the template, would pass every isolation
				// assertion in this test.
				acct := templateObjectField(t, label+".claudeAiOauth", top, "claudeAiOauth")
				materialiseCheckToken(t, label+".claudeAiOauth.accessToken", acct, "accessToken",
					materialiseWantAccountWidth, materialiseWantAccessPrefix)
				materialiseCheckToken(t, label+".claudeAiOauth.refreshToken", acct, "refreshToken",
					materialiseWantAccountWidth, materialiseWantRefreshPrefix)

				if left := templatePlaceholderScanRe.FindAllString(string(raw), -1); len(left) > 0 {
					t.Errorf("%s still holds %d placeholder(s), first %s: the sandbox copied the "+
						"template instead of materialising it, and every width assertion the harness "+
						"makes would then be about {{...}} text", label, len(left), left[0])
				}
			})
		}
	})

	t.Run("the seed reaches the materialiser", func(t *testing.T) {
		first := invarianceReadCredential(t, invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed))
		again := invarianceReadCredential(t, invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed))
		other := invarianceReadCredential(t, invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeedOther))

		if !bytes.Equal(first, again) {
			t.Errorf("two sandboxes built from the seed %q wrote different files (%d and %d bytes). A "+
				"run that cannot be reproduced cannot be debugged: the failing iteration would come "+
				"back with different tokens every time", invarianceSandboxSeed, len(first), len(again))
		}

		if bytes.Equal(first, other) {
			t.Errorf("seeds %q and %q wrote the same file, so the seed the caller supplies is ignored. "+
				"The harness distinguishes its two accounts by seed alone, and with this they would "+
				"be the same account", invarianceSandboxSeed, invarianceSandboxSeedOther)
		}
	})

	t.Run("the repository tree gained nothing", func(t *testing.T) {
		// R10.4, asserted after the sandboxes above have done everything they
		// do. The failure this guards against is not a leaked secret in a commit
		// -- .gitignore stops that -- but a rendered file sitting in the working
		// tree, which `gitleaks detect --no-git` reads whatever .gitignore says
		// and which then fails the gate for everyone until somebody finds it.
		invarianceRejectRenderedFixtures(t, root)
		materialiseCheckTestdataClean(t, root)
	})
}

// TestInvarianceSandboxIsRemovedWhenItsTestEnds pins R10.1. t.TempDir() is
// removed when the test that asked for it finishes -- including when that test
// panics, which the testing package's own cleanup handles and which cannot be
// observed from inside the same binary without killing it. So the observation is
// made from outside: the subtest establishes the sandbox, the parent watches it
// disappear once t.Run has returned.
func TestInvarianceSandboxIsRemovedWhenItsTestEnds(t *testing.T) {
	var dir, credential string

	established := t.Run("while the sandbox's own test runs", func(t *testing.T) {
		dir = invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
		credential = filepath.Join(dir, invarianceCredentialPath)

		// "It is gone afterwards" is satisfied perfectly by never creating it,
		// so the directory and the file are observed present first. This is the
		// assertion that stops the removal check from being vacuous.
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("the sandbox %s does not exist while its test runs: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("the sandbox %s is not a directory (mode %v)", dir, info.Mode())
		}

		file, err := os.Stat(credential)
		if err != nil {
			t.Fatalf("the live credential file %s does not exist while its test runs: %v", credential, err)
		}
		if !file.Mode().IsRegular() {
			t.Fatalf("%s is not a regular file (mode %v)", credential, file.Mode())
		}
		if file.Size() == 0 {
			t.Fatalf("%s is empty, so its later absence would prove nothing about a credential file", credential)
		}
	})

	if !established {
		t.Fatalf("the sandbox was never established, so its removal proves nothing")
	}

	// The file first, then the directory: if only the directory were checked, a
	// removal that left the file behind under a renamed parent would pass.
	for _, path := range []string{credential, dir} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still exists after the test that created it returned (stat error: %v). R10.1 "+
				"is the reason it is safe to run this suite at all: a sandbox that outlives its test "+
				"is a materialised credential left on disk, where the secret scan will find it",
				path, err)
		}
	}
}

// ---------------------------------------------------------------------------
// R8.1, R8.2, R8.4, R7.2 -- the loop
// ---------------------------------------------------------------------------
//
// The hundred switches ROADMAP 0.1.2 names. Everything above this point is the
// sandbox the loop runs inside; this is the loop itself, and the first thing in
// the file that drives a credential.Switcher.
//
// The core it pins is deliberately NOT a *testing.T helper:
//
//	invarianceRun(dir, sw, opts) error
//
// It returns an error and never fails a test from the inside. Task 4 asserts
// that five reference doubles go RED, and a helper that called t.Fatalf could
// not be observed failing -- the assertion would take the whole test down with
// it, and "the gate fired" would be indistinguishable from "the gate is
// broken". The signature is pinned at compile time below, because that property
// is the one a later refactor could quietly take away.
//
// The four scenarios, each written in the shape that makes it non-vacuous:
//
//  1. the configured count is performed (R8.1). A counting instrument records
//     every call and the target it arrived with, so the count is asserted
//     ALONGSIDE the alternation -- a loop that ran the right number of times
//     and asked for account A every time satisfies a bare count and leaves
//     CR-1's unswitched clause nothing to catch. The counts include 1 and odd
//     numbers, so a run ending on account B is never a coincidence of parity.
//  2. the count is settable: zero takes the flag, an explicit count overrides
//     it, and a negative count is an error rather than a silent zero-iteration
//     run. That last one is the vacuous pass this whole story exists to rule
//     out -- a loop that performed nothing and returned nil is, from the
//     outside, indistinguishable from a hundred healthy switches.
//  3. the two accounts differ in every token (R8.1), asserted over the values
//     wide enough to BE a credential. The literals around them --
//     subscriptionType, rateLimitTier, the scope list -- are the same in both
//     blocks by construction and always will be: the template carries no
//     placeholder there, so "every string field differs" would be an assertion
//     no correct implementation could satisfy.
//  4. a switcher that fails stops the run naming the implementation and the
//     iteration (R7.2), and a comparison that reports damage stops AT that
//     iteration carrying the full rendered report (R8.2). Both are asserted at
//     several indices, one of them late in a long run, so a harness that always
//     reported "iteration 0" cannot pass by accident.
//
// R8.4 rides along, and it is observed rather than assumed: the file the loop
// starts from is read by the instrument at the moment of the first switch, and
// it carries the measured four-authorized, three-registered split.
//
// Nothing here prints a credential value, and both error paths are checked for
// one explicitly (I-17). A failing iteration is exactly the text an operator
// pastes into an issue, and the rendered report is most of it.

// The core's shape, pinned where the compiler can see it. Two properties, and
// both are contract rather than convenience: it takes no *testing.T, so it
// CANNOT fail a test from the inside whatever a later edit does to its body,
// and it returns an error, so Task 4's red doubles have something to assert on.
//
// The blank name is the point -- nothing reads this variable, the declaration
// itself is the assertion, and a signature that drifted would stop the package
// compiling rather than quietly weaken every test below.
var _ func(string, credential.Switcher, invarianceOptions) error = invarianceRun

const (
	// invarianceSwitchesFlagName is the test flag the default hundred lives
	// behind. It is looked up by name rather than read off the variable,
	// because the variable holds whatever the caller passed on the command line
	// and the DEFAULT is what R8.1 pins.
	invarianceSwitchesFlagName = "kyomei.switches"

	// invarianceDefaultSwitches is that hundred, written as the text the flag
	// package reports so the assertion reads against `go test -help` output
	// rather than against the implementation's own constant.
	invarianceDefaultSwitches = "100"
)

const (
	// invarianceMixedAuthorized is the authorized half of the measured split
	// (R8.4). Written as a literal here for the reason TestInvarianceSandbox
	// writes it as one: it is the measurement recorded in testdata/README.md,
	// and restating it independently of templateContract keeps this an
	// assertion about the file the loop met rather than a restatement of the
	// fixture's own opinion of it.
	invarianceMixedAuthorized = 4

	// invarianceAccountCredentials is how many credential-width values one
	// account block carries: the access token and the refresh token. It exists
	// so the disjointness check below cannot pass by comparing two empty sets.
	invarianceAccountCredentials = 2
)

// The vocabulary a rendered comparison report is recognised by. They are how an
// error that carries a verdict is told from one that does not -- a switch that
// failed and a file that would not parse are neither healthy nor damaged, and
// reporting either of them as damage sends somebody hunting a bug that is not
// there.
//
// Read as substrings of an error message and never parsed: what is pinned is
// that the report reached the error whole, not how the harness worded the
// sentence around it.
const (
	invarianceDamagedHeader  = "credential: damaged"
	invarianceHealthyVerdict = "credential: healthy"
	invarianceRulePrefix     = "CR-"
)

// The two seeds the live file is materialised from when a test needs two
// different starting files. Fixed and written down, for the reason
// invarianceSandboxSeed is: a failing run has to be reproducible.
const (
	invarianceLoopSeedA = "invariance-loop-v1"
	invarianceLoopSeedB = "invariance-loop-v2"
)

// TestInvarianceRunPerformsTheConfiguredCount pins R8.1's count: the default is
// a hundred, an explicit count is performed exactly, zero takes the flag, and a
// negative count is refused instead of quietly performing nothing.
func TestInvarianceRunPerformsTheConfiguredCount(t *testing.T) {
	accounts := invarianceRequireAccounts(t)

	t.Run("the default count is a hundred", func(t *testing.T) {
		declared := flag.Lookup(invarianceSwitchesFlagName)
		if declared == nil {
			t.Fatalf("no -%s flag is declared. R8.1 is 'the configured number of switch operations, "+
				"defaulting to one hundred': without the flag there is no way to ask for a shorter "+
				"run, and a hundred-iteration loop is the one nobody will run while debugging",
				invarianceSwitchesFlagName)
		}

		if declared.DefValue != invarianceDefaultSwitches {
			t.Errorf("-%s defaults to %q, want %q. The default is what a run with no arguments performs, "+
				"and it is the hundred ROADMAP 0.1.2 asks for -- a smaller one left behind after a "+
				"debugging session weakens the gate for everybody, silently",
				invarianceSwitchesFlagName, declared.DefValue, invarianceDefaultSwitches)
		}

		// The flag that was looked up has to BE invarianceSwitches. Without
		// this, a second flag declared with the right name and default would
		// satisfy the assertion above while the loop took its count from
		// somewhere else entirely.
		if got, want := declared.Value.String(), fmt.Sprint(*invarianceSwitches); got != want {
			t.Errorf("-%s currently reads %q while invarianceSwitches holds %q, so they are two "+
				"different flags: the one this test pins and the one the loop consults",
				invarianceSwitchesFlagName, got, want)
		}
	})

	t.Run("an explicit count is performed exactly", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			switches int
		}{
			{name: "a single switch", switches: 1},
			{name: "one of each account", switches: 2},
			{name: "an odd count, so the run does not end on B by construction", switches: 3},
			{name: "five, long enough for the alternation to have a rhythm", switches: 5},
		} {
			t.Run(tc.name, func(t *testing.T) {
				counter := invarianceRunCounted(t, invarianceOptions{Switches: tc.switches})

				if got := counter.calls(); got != tc.switches {
					t.Fatalf("the switcher was called %d times, want %d. R8.1 is 'the configured number "+
						"of switch operations': a loop that runs a different number of times is not "+
						"gating what its caller asked it to gate, and an off-by-one at the end of a "+
						"hundred iterations is invisible in a green run", got, tc.switches)
				}

				invarianceCheckAlternation(t, counter.targets, accounts)
			})
		}
	})

	t.Run("a zero count takes the flag's value", func(t *testing.T) {
		// The flag is MOVED rather than read, because reading it would assert
		// nothing: a loop that ignored the flag and always ran its own constant
		// would agree with whatever the flag happened to hold. It is restored
		// afterwards, so a count the operator passed on the command line
		// survives this test.
		const shortened = 3

		previous := *invarianceSwitches
		t.Cleanup(func() { *invarianceSwitches = previous })

		*invarianceSwitches = shortened

		counter := invarianceRunCounted(t, invarianceOptions{})

		if got := counter.calls(); got != shortened {
			t.Errorf("with -%s set to %d and no explicit count, the switcher was called %d times. A "+
				"zero count means 'take the flag': a loop that fell back to its own constant instead "+
				"cannot be shortened while debugging, which is the only reason the flag exists",
				invarianceSwitchesFlagName, shortened, got)
		}
	})

	t.Run("a negative count is refused before anything runs", func(t *testing.T) {
		for _, switches := range []int{-1, -100} {
			t.Run(fmt.Sprintf("%d switches", switches), func(t *testing.T) {
				dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
				counter := &invarianceCounter{dir: dir}

				err := invarianceRun(dir, counter, invarianceOptions{Switches: switches})
				if err == nil {
					t.Fatalf("a run of %d switches returned no error. A loop that performed nothing and "+
						"reported success is the vacuous pass this whole story exists to rule out: it "+
						"is indistinguishable, from the outside, from a hundred healthy switches",
						switches)
				}

				if got := counter.calls(); got != 0 {
					t.Errorf("the switcher was called %d times for a count of %d. A refused run performs "+
						"nothing at all -- half a run over a credential file is worse than none",
						got, switches)
				}

				if msg := err.Error(); !strings.Contains(msg, fmt.Sprintf("%d", switches)) {
					t.Errorf("the refusal does not name the count it refused: %v. Errors here carry "+
						"paths, counts and iteration indices, because they are what somebody reads "+
						"instead of re-running a hundred iterations", err)
				}
			})
		}
	})
}

// TestInvarianceAccountsDifferInEveryToken pins the other half of R8.1 -- two
// DISTINCT accounts -- and the property every iteration after the first rests
// on: each switch really does ask for a different account than the file holds.
func TestInvarianceAccountsDifferInEveryToken(t *testing.T) {
	accounts := invarianceRequireAccounts(t)

	blocks := make([]map[string]json.RawMessage, len(accounts))
	for i, account := range accounts {
		blocks[i] = templateObject(t, invarianceAccountLabel(i), account)
	}

	t.Run("each is an account block of the shape the live file carries", func(t *testing.T) {
		for i, block := range blocks {
			label := invarianceAccountLabel(i)

			// The exact field set, and not "at least these". CR-1 judges the
			// file's after block against this value, so an account missing a
			// field the file carries would report every successful switch as
			// damage, and one carrying an extra field would teach the gate a
			// shape the real file has never had.
			templateRequireKeySet(t, label, block, templateAccountFields)

			// The measured widths and openings. Without them "two accounts"
			// could be satisfied by two objects holding two short strings, and
			// the gate would be measuring a file no validator will ever meet.
			materialiseCheckToken(t, label+".accessToken", block, "accessToken",
				materialiseWantAccountWidth, materialiseWantAccessPrefix)
			materialiseCheckToken(t, label+".refreshToken", block, "refreshToken",
				materialiseWantAccountWidth, materialiseWantRefreshPrefix)
		}
	})

	t.Run("every credential in one is absent from the other", func(t *testing.T) {
		// Field by field first, so a failure names the field somebody has to
		// fix. The values themselves are never printed (I-17): a width and a
		// field name locate this bug completely.
		for _, field := range []string{"accessToken", "refreshToken"} {
			first, firstOK := templateStringField(t, invarianceAccountLabel(0), blocks[0], field)
			second, secondOK := templateStringField(t, invarianceAccountLabel(1), blocks[1], field)

			// A missing or non-string field is already reported by the key-set
			// assertion above; repeating it here would bury this one.
			if !firstOK || !secondOK {
				continue
			}

			if first == second {
				t.Errorf("both accounts carry the same %d-character %s (the value is withheld: I-17). "+
					"The two accounts exist to be told apart: CR-1 judges the after block against the "+
					"account that was REQUESTED, so a switcher writing the other one would pass every "+
					"iteration of a hundred", len(first), field)
			}
		}

		// Then over every value wide enough to be a credential, so a field
		// nobody listed above is covered too. The threshold is the narrowest
		// secret testdata/README.md measures, which deliberately leaves the two
		// literals beside them out: subscriptionType and rateLimitTier carry no
		// placeholder, so both blocks hold the same text there by construction
		// and an "every string differs" rule could never go green.
		first := invarianceCredentialValues(t, invarianceAccountLabel(0), accounts[0])
		second := invarianceCredentialValues(t, invarianceAccountLabel(1), accounts[1])

		if len(first) != invarianceAccountCredentials || len(second) != invarianceAccountCredentials {
			t.Fatalf("account A carries %d values of at least %d characters and account B %d, want %d "+
				"each. Without them the disjointness below is a comparison of two empty sets, which "+
				"every pair of accounts passes", len(first), materialiseWantSecretWidth,
				len(second), invarianceAccountCredentials)
		}

		held := make(map[string]bool, len(second))
		for _, value := range second {
			held[value] = true
		}

		for _, value := range first {
			if held[value] {
				t.Errorf("a %d-character value appears in BOTH accounts (withheld: I-17). 'Every token "+
					"differs' has to hold across the fields as well as within them -- two accounts "+
					"that share a refresh token are one account wearing two access tokens, and a "+
					"switcher that swapped the fields would still be judged healthy", len(value))
			}
		}
	})

	t.Run("neither account is the one the live file starts from", func(t *testing.T) {
		counter := invarianceRunCounted(t, invarianceOptions{Switches: 2})

		start := templateObject(t, "the live file at the first switch", counter.startedFrom(t))

		block, ok := start[invarianceAccountKey]
		if !ok {
			t.Fatalf("the live file the loop started from has no %s block, so there is nothing for the "+
				"first switch to replace", invarianceAccountKey)
		}

		for i, account := range accounts {
			if invarianceEqualJSON(t, "the starting block against "+invarianceAccountLabel(i), block, account) {
				t.Errorf("the live file already holds %s before the first switch. Iteration 0 would then "+
					"pass whatever the switcher did: CR-1's unswitched clause reads a block that never "+
					"had to change, and its mistargeted clause reads the account that was asked for",
					invarianceAccountLabel(i))
			}
		}
	})

	t.Run("an explicit account list is alternated in the order it was given", func(t *testing.T) {
		// The two defaults, swapped. Same blocks, so the run stays healthy, and
		// a loop that reached for its own defaults regardless would hand account
		// A to iteration 0 and fail the first row.
		swapped := []json.RawMessage{accounts[1], accounts[0]}

		counter := invarianceRunCounted(t, invarianceOptions{Switches: 3, Accounts: swapped})

		invarianceCheckAlternation(t, counter.targets, swapped)
	})
}

// TestInvarianceRunStartsFromTheMeasuredSplit pins R8.4. The file is judged as
// the loop met it -- read by the instrument at the moment of the first switch --
// rather than as the sandbox wrote it, because what R8.4 is about is the
// document the comparison rules are handed.
func TestInvarianceRunStartsFromTheMeasuredSplit(t *testing.T) {
	t.Run("the default fixture is the measured four/three split", func(t *testing.T) {
		counter := invarianceRunCounted(t, invarianceOptions{Switches: 1})

		invarianceCheckSplit(t, "the live file at the first switch",
			counter.startedFrom(t), invarianceMixedAuthorized)
	})

	t.Run("an explicit fixture reaches the live file", func(t *testing.T) {
		// Without this row the Fixture field could be ignored entirely and every
		// other assertion in this file would still pass, because the default and
		// the sandbox's own template are the same one.
		counter := invarianceRunCounted(t, invarianceOptions{
			Switches: 1,
			Fixture:  materialiseUniformName,
		})

		invarianceCheckSplit(t, "the live file at the first switch, from "+materialiseUniformName,
			counter.startedFrom(t), templateMCPServerCount)
	})

	t.Run("the seed reaches the live file", func(t *testing.T) {
		// Two runs from one seed and one from another. The first pair pins
		// reproducibility -- a failing iteration has to come back with the same
		// tokens, or it cannot be debugged -- and the second pins that the seed
		// is consulted at all.
		first := invarianceRunCounted(t, invarianceOptions{Switches: 1, Seed: invarianceLoopSeedA}).startedFrom(t)
		again := invarianceRunCounted(t, invarianceOptions{Switches: 1, Seed: invarianceLoopSeedA}).startedFrom(t)
		other := invarianceRunCounted(t, invarianceOptions{Switches: 1, Seed: invarianceLoopSeedB}).startedFrom(t)

		if !bytes.Equal(first, again) {
			t.Errorf("two runs seeded %q started from different files (%d and %d bytes). A run that "+
				"cannot be reproduced cannot be debugged: the failing iteration would come back with "+
				"different tokens every time", invarianceLoopSeedA, len(first), len(again))
		}

		if bytes.Equal(first, other) {
			t.Errorf("seeds %q and %q started from the same file, so the seed the caller supplies is "+
				"ignored. R8.6 asks two runs at one seed to generate identical values, which is a "+
				"claim about nothing if the seed never reaches the file",
				invarianceLoopSeedA, invarianceLoopSeedB)
		}
	})
}

// TestInvarianceRunStopsWhenTheSwitcherFails pins R7.2: the run stops at the
// refusing call, and the error names the implementation and the iteration.
func TestInvarianceRunStopsWhenTheSwitcherFails(t *testing.T) {
	// Long enough that the late row's index cannot be mistaken for a count or
	// for a zero somebody printed out of habit. The three rows together are what
	// discriminates: a harness that always reported iteration 0 passes the first
	// and fails the other two.
	const switches = 40

	for _, tc := range []struct {
		name string
		at   int
	}{
		{name: "at the very first switch", at: 0},
		{name: "at the second", at: 1},
		{name: "late in the run", at: 37},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
			failer := &invarianceFailer{invarianceCounter: invarianceCounter{dir: dir}, at: tc.at}

			err := invarianceRun(dir, failer, invarianceOptions{Switches: switches})
			if err == nil {
				t.Fatalf("the switcher refused switch %d of %d and the run reported success. R7.2 is "+
					"'stop the run and report': a harness that carried on would spend the remaining "+
					"iterations comparing a file nobody wrote, and report health about it",
					tc.at, switches)
			}

			msg := err.Error()

			// R7.2's first half. The name comes from the value's Go type, which
			// is the only place it can come from -- nothing widens the Switcher
			// interface to carry one.
			if name := fmt.Sprintf("%T", credential.Switcher(failer)); !strings.Contains(msg, name) {
				t.Errorf("the error does not name the implementation %s: %v. Task 4 drives seven doubles "+
					"through this same loop, and a failure that does not say WHICH of them stopped "+
					"sends a reader to read all seven", name, err)
			}

			// R7.2's second half. An implementation writes the same file at
			// iteration 0 and at iteration 37 and cannot say which it was; only
			// the loop knows, which is why the loop reports it.
			if !strings.Contains(msg, fmt.Sprintf("%d", tc.at)) {
				t.Errorf("the error does not name the iteration %d it stopped at: %v. A hundred-iteration "+
					"run that fails at the end tells you the harness broke, not where", tc.at, err)
			}

			// The cause survives the wrapping. Without %w a caller has to parse
			// the message to tell a switch that refused from a file that came
			// back damaged, and those are two different bugs with two different
			// owners.
			if !errors.Is(err, errInvarianceInstrumentRefused) {
				t.Errorf("the run's error does not unwrap to the switcher's own: %v. The switcher's error "+
					"is the only account of WHY the switch failed, and a harness that drops it leaves "+
					"the reader with the fact that something did", err)
			}

			// A refusal is not a verdict on the file. The file was never
			// written, so calling this damage would name a comparison that
			// never ran.
			for _, verdict := range []string{invarianceDamagedHeader, invarianceRulePrefix} {
				if strings.Contains(msg, verdict) {
					t.Errorf("a switch that refused is reported carrying %q: %v. The switcher wrote "+
						"nothing, so there is no before/after pair to have found damage in -- and "+
						"'damaged' is the verdict that sends somebody hunting a comparator bug",
						verdict, err)
				}
			}

			if got := failer.calls(); got != tc.at+1 {
				t.Errorf("the switcher was called %d times, want %d: every call up to the refusal, and "+
					"none after it. R7.2 stops the run", got, tc.at+1)
			}

			invarianceCheckNoCredential(t, "the switch-failure error", msg, failer.startedFrom(t))
		})
	}
}

// TestInvarianceRunStopsAtTheDamagedIteration pins R8.2: a comparison that
// reports damage stops the run at THAT iteration, and the error carries both the
// index and the full rendered report.
//
// It is also where "the core returns rather than failing a test" is observed
// rather than merely declared: invarianceRun is handed an instrument that
// damages the file on purpose, and every assertion below runs afterwards. A
// helper that failed from the inside would end the test at the call.
func TestInvarianceRunStopsAtTheDamagedIteration(t *testing.T) {
	const switches = 30

	accounts := invarianceRequireAccounts(t)

	for _, tc := range []struct {
		name string
		at   int
	}{
		{name: "at the very first switch", at: 0},
		{name: "in the middle of the run", at: 7},
		{name: "at the last switch", at: switches - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
			damager := &invarianceDamager{invarianceCounter: invarianceCounter{dir: dir}, at: tc.at}

			err := invarianceRun(dir, damager, invarianceOptions{Switches: switches})
			if err == nil {
				t.Fatalf("the instrument dropped %s at switch %d and the run reported success. CR-2 "+
					"reports a top-level key that did not survive the operation, and a gate that does "+
					"not stop there passes on damage it already found", invarianceOrganizationKey, tc.at)
			}

			msg := err.Error()

			if !strings.Contains(msg, fmt.Sprintf("%d", tc.at)) {
				t.Errorf("the error does not name the iteration %d the damage was found at: %v. R8.2 is "+
					"'stop AT that iteration and report the index': an assertion that only fires after "+
					"a hundred iterations says the run broke, not where", tc.at, err)
			}

			if !strings.Contains(msg, invarianceDamagedHeader) {
				t.Errorf("the error does not carry the rendered report, which opens %q: %v. R8.2 asks for "+
					"the index TOGETHER WITH the full report -- a summary written by hand drops findings "+
					"the reader needs and drifts from Report.String the first time a rule is added",
					invarianceDamagedHeader, err)
			}

			// The finding itself, in the three fields an operator acts on: which
			// rule fired, where, and what shape the damage took. A report that
			// reached the error without them is a report of nothing.
			for _, want := range []string{"CR-2", invarianceOrganizationKey, "missing"} {
				if !strings.Contains(msg, want) {
					t.Errorf("the report in the error does not name %q: %v. The instrument dropped one "+
						"top-level key, which is CR-2's missing finding at that key's path -- if the "+
						"report says something else, the run stopped for a reason nobody asked about",
						want, err)
				}
			}

			if strings.Contains(msg, invarianceHealthyVerdict) {
				t.Errorf("the error carries the healthy verdict %q as well as the damage: %v. Anything "+
					"reading this by line can be handed either answer", invarianceHealthyVerdict, err)
			}

			if got := damager.calls(); got != tc.at+1 {
				t.Errorf("the switcher was called %d times, want %d: every call up to the damaged one, "+
					"and none after it. A loop that runs on past damage overwrites the evidence with "+
					"the next iteration's file", got, tc.at+1)
			}

			// I-17, on the one message most likely to be pasted into an issue.
			invarianceCheckNoCredential(t, "the damage report", msg,
				damager.startedFrom(t), accounts[0], accounts[1])
		})
	}
}

// TestInvarianceRunRefusesAFileItCannotParse pins the third failure the loop has
// to keep apart from the other two: a live file that will not parse is an error,
// and it is neither health nor damage.
//
// Reporting it as damage would be the expensive mistake. Damage sends somebody
// to read the comparison rules for a bug that is not there, while what actually
// happened is that a writer left a half-written file behind.
func TestInvarianceRunRefusesAFileItCannotParse(t *testing.T) {
	const (
		switches = 5
		at       = 3
	)

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	corrupter := &invarianceCorrupter{invarianceCounter: invarianceCounter{dir: dir}, at: at}

	err := invarianceRun(dir, corrupter, invarianceOptions{Switches: switches})
	if err == nil {
		t.Fatalf("the instrument left %d bytes of truncated JSON at switch %d of %d and the run reported "+
			"success. A document that will not parse must never come back as healthy: every rule the "+
			"comparator has was skipped", len(invarianceTruncatedJSON), at, switches)
	}

	msg := err.Error()

	// The file, so the reader knows which document could not be read. The
	// iteration is pinned by the call count below rather than by the text: the
	// path of a temporary directory carries digits of its own, so a substring
	// match on the index here would be luck rather than an assertion.
	if !strings.Contains(msg, invarianceCredentialPath) {
		t.Errorf("the error does not name the file it could not read: %v. Errors here carry paths, "+
			"counts and iteration indices", err)
	}

	for _, verdict := range []string{invarianceDamagedHeader, invarianceHealthyVerdict, invarianceRulePrefix} {
		if strings.Contains(msg, verdict) {
			t.Errorf("a file that would not parse is reported carrying %q: %v. It is neither healthy nor "+
				"damaged -- both would be a lie, and 'damaged' is the one that sends somebody hunting a "+
				"comparator bug that is not there", verdict, err)
		}
	}

	if got := corrupter.calls(); got != at+1 {
		t.Errorf("the switcher was called %d times, want %d: the call that corrupted the file, and none "+
			"after it. A loop that read on would compare two documents it could not parse", got, at+1)
	}
}

// ---------------------------------------------------------------------------
// R8.3, R8.6 -- the sanctioned renewal injector
// ---------------------------------------------------------------------------
//
// A real credential file is not still between two switches. Every MCP server
// renews its own tokens on its own schedule, so the document iteration i+1
// reads is never byte-identical to the one iteration i wrote -- and I-1 calls
// that health: same keys, different values.
//
// invarianceRotate is that noise, put into the loop on purpose:
//
//	invarianceRotate(raw []byte, seed string, iteration int) ([]byte, error)
//
// Every AUTHORIZED entry comes back with a fresh accessToken and refreshToken
// at the measured 82-character MCP width and an advanced expiresAt. Key sets
// are untouched, the entries that were registered and never authorized come out
// byte-identical, and claudeAiOauth is left alone -- the account block is CR-1's
// business, and renewing it would make every iteration's target wrong.
//
// Why the loop needs it at all: a comparator that reported a renewed token as
// damage would be green against a fixture nothing ever touches and red against
// the operator's real file, at the worst possible moment. A hundred iterations
// over a document that never changes on its own gates nothing about the machine
// this actually runs on -- which is the vacuous pass in its most expensive form,
// because it is one everybody would believe.
//
// "Authorized" here is design C7's own definition and the comparator's own test:
// the entry carries a NON-EMPTY refreshToken. An entry holding accessToken ""
// with no refreshToken, expiresAt or scope is registered and never authorized;
// testdata/README.md records it as healthy, and it is the one shape a validator
// trained on a uniformised file rejects on sight.
//
// The properties below are each written in the shape that makes them
// non-vacuous:
//
//  1. R8.3, the renewal itself. Asserted over the mixed 4/3 fixture, where
//     exactly four entries may move: each renewed token is 82 characters -- not
//     the 108 of the account tokens, and rendering them alike is the error a
//     fixture exists to catch -- differs from the value it replaced, and carries
//     no Anthropic opening, because MCP tokens are issued by the servers
//     themselves. The field set of each entry is identical before and after, and
//     every field the renewal does not name comes back byte-identical.
//  2. The three unauthorized entries are byte-identical, over several
//     iterations. This is the assertion that fails an injector which helpfully
//     "fixed" them by filling in a refresh token -- and an injector that did
//     that would quietly destroy the only fixture carrying this machine's real
//     shape.
//  3. R8.6, determinism. Eight repeats, because Go randomises map iteration
//     deliberately and two runs can agree by luck; and, beside them, a different
//     seed and a different iteration each producing different values -- without
//     those two, an injector that ignored both arguments would satisfy R8.6
//     perfectly.
//
// Three more properties are pinned because they are what make it safe to run a
// hundred times: the renewal is HEALTH by the comparator's own verdict (R5.1
// meeting R8.3), the expiry advances from the value the document carries rather
// than from a clock, and a full invarianceRun really does leave the live file
// carrying renewed values -- the noise reaches the loop rather than merely being
// available to it.
//
// Nothing here prints a credential value. Entry keys, field names, widths,
// counts, seeds and iteration indices only (I-17).

// The injector's shape, pinned where the compiler can see it. Bytes and a seed
// in, bytes out, and an error for a document it cannot read.
//
// No *testing.T, and that is contract rather than convenience: invarianceRun
// calls this once per iteration and has no *testing.T to give it, and a helper
// that could fail a test from the inside would take the whole run down instead
// of returning the finding Task 4's red doubles assert on.
//
// The blank name is the point -- nothing reads this variable, the declaration
// itself is the assertion, and a signature that drifted would stop the package
// compiling rather than quietly weaken every test below.
var _ func([]byte, string, int) ([]byte, error) = invarianceRotate

const (
	// invarianceRotateSeed is the seed the renewal assertions renew from. Fixed
	// and written down, for the reason every other seed in this file is fixed:
	// R8.6 is "two runs generate identical values", and a seed taken from the
	// clock cannot be reproduced by anybody reading the failure.
	invarianceRotateSeed = "invariance-rotate-v1"

	// invarianceRotateSeedOther exists only to prove the seed is consulted.
	// Without it, an injector that ignored its seed entirely would satisfy R8.6
	// perfectly -- identical values are exactly what ignoring the seed produces.
	invarianceRotateSeedOther = "invariance-rotate-v2"
)

const (
	// invarianceMixedUnauthorized is the registered-but-never-authorized half of
	// the measured split. Written as a literal beside invarianceMixedAuthorized
	// and for the same reason: it is the measurement recorded in
	// testdata/README.md, and restating it here keeps this an assertion about the
	// file rather than a restatement of the fixture's own opinion of it.
	invarianceMixedUnauthorized = 3

	// invarianceRotateRepeats is how many times the determinism assertions renew.
	// More than two, because the failure being guarded against -- iterating a Go
	// map to build the output, whose order is deliberately randomised per run --
	// can agree with itself twice by luck. It doubles as "several iterations" for
	// the untouched-entry assertion, where the bug it catches is an injector that
	// fills an unauthorized entry in on some later pass.
	invarianceRotateRepeats = 8

	// invarianceRenewalsPerEntry is how many values one sanctioned renewal
	// replaces on an authorized entry: the access token and the refresh token. It
	// exists so the collision check below cannot pass by comparing an empty set
	// with itself.
	invarianceRenewalsPerEntry = 2
)

// invarianceRenewedFields are the two fields a sanctioned renewal replaces.
//
// Two and not "every string on the entry": serverName, serverUrl, clientId,
// redirectUri and scope are not secrets and do not rotate, and an injector that
// rewrote them would be inventing a renewal no MCP server performs -- which the
// comparator would report as health, because same-keys-different-values is
// exactly what I-1 licenses.
var invarianceRenewedFields = []string{"accessToken", "refreshToken"}

// invarianceExpiryField is the entry's expiry, advanced by every renewal and
// kept a JSON number by all of them (testdata/README.md: the materialiser is
// free to recompute a timestamp, and it must keep it a number).
const invarianceExpiryField = "expiresAt"

const (
	// invarianceProbeExpiry is the absurd expiry the no-clock assertion plants
	// before renewing: a millisecond timestamp from 1970, which nothing on this
	// machine could ever produce.
	invarianceProbeExpiry = 1000

	// invarianceClockFloor is below any wall clock, read as seconds or as
	// milliseconds, and far above the probe. An advanced expiry lands just past
	// the probe; one stamped from time.Now -- or from a constant lifted out of
	// the fixture -- lands past this, and the run's verdict would then depend on
	// when it ran.
	invarianceClockFloor = 1_000_000_000
)

// TestInvarianceRotateRenewsEveryAuthorizedEntry pins R8.3's renewal: after one
// call, exactly the authorized entries have moved, each carries two new tokens
// of the measured MCP width, and nothing else about the entry changed.
func TestInvarianceRotateRenewsEveryAuthorizedEntry(t *testing.T) {
	for _, tc := range []struct {
		name           string
		fixture        string
		wantAuthorized int
	}{
		{
			// The awkward file first. Four of the seven entries may move, and an
			// injector that renewed all seven would pass every assertion the
			// uniform fixture can make.
			name:           "the mixed template, where only four of the seven may move",
			fixture:        materialiseMixedName,
			wantAuthorized: invarianceMixedAuthorized,
		},
		{
			name:           "the uniform template, where all seven are authorized",
			fixture:        materialiseUniformName,
			wantAuthorized: templateMCPServerCount,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeLabel := "the live file from " + tc.fixture
			afterLabel := "the renewed file from " + tc.fixture

			before := invarianceFixture(t, tc.fixture, invarianceRotateSeed)
			after := invarianceRotated(t, beforeLabel, before, invarianceRotateSeed, 0)

			beforeKeys, beforeServers := invarianceServers(t, beforeLabel, before)
			afterKeys, afterServers := invarianceServers(t, afterLabel, after)

			if strings.Join(beforeKeys, ",") != strings.Join(afterKeys, ",") {
				t.Fatalf("%s carries %d server entries and the renewed file carries %d, and the key sets "+
					"differ. A renewal renews what is there: an entry the injector invented or dropped is "+
					"CR-4's R4.1 damage, and every iteration after this one would gate a file no server "+
					"ever wrote", beforeLabel, len(beforeKeys), len(afterKeys))
			}

			authorized, unauthorized := invarianceSplitServers(t, beforeLabel, beforeKeys, beforeServers)

			if len(authorized) != tc.wantAuthorized {
				t.Fatalf("%s has %d authorized entries and %d registered-but-unauthorized, want %d and %d. "+
					"The split is what this assertion is about -- with it wrong, 'exactly the authorized "+
					"entries moved' is a claim about the wrong set", beforeLabel, len(authorized),
					len(unauthorized), tc.wantAuthorized, templateMCPServerCount-tc.wantAuthorized)
			}

			t.Run("exactly the authorized entries changed", func(t *testing.T) {
				var changed []string

				for _, key := range beforeKeys {
					was := invarianceCompactJSON(t, beforeLabel+".mcpOAuth["+key+"]", beforeServers[key])
					is := invarianceCompactJSON(t, afterLabel+".mcpOAuth["+key+"]", afterServers[key])

					if was != is {
						changed = append(changed, key)
					}
				}

				if strings.Join(changed, ",") != strings.Join(authorized, ",") {
					t.Errorf("the renewal moved %v and the authorized entries are %v. R8.3 applies a renewal "+
						"to every AUTHORIZED entry and to no other: an entry left alone is noise the loop "+
						"never sees, and one moved that should not have been is the injector damaging the "+
						"file the comparator is about to be asked to trust", changed, authorized)
				}
			})

			t.Run("each renewed entry keeps its field set and gains new tokens of the measured width", func(t *testing.T) {
				for _, key := range authorized {
					beforePath := beforeLabel + ".mcpOAuth[" + key + "]"
					afterPath := afterLabel + ".mcpOAuth[" + key + "]"

					was := templateObject(t, beforePath, beforeServers[key])
					is := templateObject(t, afterPath, afterServers[key])

					// The exact field set, before against after. A renewal that
					// added a field -- or dropped one it thought empty -- is
					// CR-4's R4.2 damage, and it would be reported against a
					// switcher that did nothing wrong.
					templateRequireKeySet(t, afterPath, is, invarianceFieldNames(was))

					for _, field := range invarianceRenewedFields {
						old, hadOld := templateStringField(t, beforePath, was, field)
						fresh, hasFresh := templateStringField(t, afterPath, is, field)

						if !hadOld || !hasFresh {
							t.Errorf("%s.%s is missing on one side (before: %v, after: %v). An authorized "+
								"entry carries both tokens, and the renewal replaces both",
								afterPath, field, hadOld, hasFresh)
							continue
						}

						if len(fresh) != materialiseWantMCPWidth {
							t.Errorf("%s.%s came back %d characters, want exactly %d. That is the measured "+
								"MCP width in testdata/README.md -- NOT the %d of the account tokens, and "+
								"rendering them alike is exactly the error a fixture exists to catch",
								afterPath, field, len(fresh), materialiseWantMCPWidth,
								materialiseWantAccountWidth)
						}

						if strings.TrimSpace(fresh) == "" {
							t.Errorf("%s.%s came back blank (%d characters, withheld: I-17). A blanked token "+
								"is CR-4's R4.3 damage, not a renewal, and the entry holding it now needs a "+
								"browser round trip", afterPath, field, len(fresh))
						}

						if fresh == old {
							t.Errorf("%s.%s is the %d-character value it already held (withheld: I-17). An "+
								"injector that renews nothing puts no noise in the loop, and a comparator "+
								"that false-positives on a renewed token would then survive a hundred "+
								"iterations", afterPath, field, len(old))
						}

						for _, prefix := range templateCredentialPrefixes {
							if strings.HasPrefix(fresh, prefix) {
								t.Errorf("%s.%s opens with %q. MCP tokens are issued by the third-party "+
									"servers themselves and carry no Anthropic opening at all -- giving them "+
									"one teaches a Stage 0 validator a rule the real file has never satisfied",
									afterPath, field, prefix)
							}
						}
					}

					// The expiry stays a JSON number and moves forward. A number
					// turned into a string would slip past CR-4 -- its value
					// clause is a transition out of a usable string, and a number
					// was never one -- so if this assertion does not catch it,
					// nothing does.
					templateRequireNumberField(t, afterPath, is, invarianceExpiryField)

					oldExpiry, hadExpiry := invarianceNumberField(t, beforePath, was, invarianceExpiryField)
					newExpiry, hasExpiry := invarianceNumberField(t, afterPath, is, invarianceExpiryField)

					switch {
					case !hadExpiry || !hasExpiry:
						t.Errorf("%s.%s is missing or unreadable on one side (before: %v, after: %v). An "+
							"authorized entry carries an expiry, and R8.3's renewal advances it",
							afterPath, invarianceExpiryField, hadExpiry, hasExpiry)

					case newExpiry <= oldExpiry:
						t.Errorf("%s.%s went from %.0f to %.0f, which is not forward. A renewed token that "+
							"expires no later than the one it replaced describes a renewal that did not "+
							"happen", afterPath, invarianceExpiryField, oldExpiry, newExpiry)
					}

					// Everything the renewal does not name, byte for byte. This
					// is what stops "the entry changed" from being satisfied by
					// an injector that also rewrote discoveryState, scope or the
					// server's own URL -- none of which any MCP renewal touches,
					// and all of which a later stage will be asked to trust.
					for _, field := range invarianceFieldNames(was) {
						if field == invarianceExpiryField || invarianceRenewedField(field) {
							continue
						}

						fresh, carried := is[field]
						if !carried {
							// Already reported by the field-set assertion above;
							// repeating it here would bury it.
							continue
						}

						wasValue := invarianceCompactJSON(t, beforePath+"."+field, was[field])
						isValue := invarianceCompactJSON(t, afterPath+"."+field, fresh)

						if wasValue != isValue {
							t.Errorf("%s.%s changed (%d characters before, %d after; both withheld: I-17). "+
								"A sanctioned renewal replaces the two tokens and the expiry and nothing "+
								"else -- rewriting a field no server rotates would make the harness gate a "+
								"document the real file never produces",
								afterPath, field, len(wasValue), len(isValue))
						}
					}
				}
			})

			t.Run("no two renewed values collide", func(t *testing.T) {
				// The values have to differ by ENTRY as well as by field, which
				// is what an injector deriving them from the seed alone would get
				// wrong: seven entries would then share one token, and "which
				// server got clobbered" would stop being visible in a diff --
				// the same reason testdata/README.md numbers its placeholders.
				values := invarianceRenewedValues(t, afterLabel, after)

				want := len(authorized) * invarianceRenewalsPerEntry
				if len(values) != want {
					t.Fatalf("%d renewed values were collected over %d authorized entries, want %d. Without "+
						"them the collision check below compares an empty set with itself",
						len(values), len(authorized), want)
				}

				distinct := make(map[string]string, len(values))
				for _, path := range invarianceSortedKeys(values) {
					if first, seen := distinct[values[path]]; seen {
						t.Errorf("%s and %s hold the same %d-character value (withheld: I-17). The renewal's "+
							"derivation has to vary by entry key AND by field, or one hash chain fills "+
							"several fields and a switcher that swapped two of them would still be judged "+
							"healthy", first, path, len(values[path]))
						continue
					}

					distinct[values[path]] = path
				}
			})
		})
	}
}

// TestInvarianceRotateLeavesUnauthorizedEntriesByteIdentical pins the half of
// R8.3 that is easiest to get helpfully wrong: an entry registered and never
// authorized is HEALTHY, and the renewal must not touch it.
//
// Byte-for-byte and not canonically. An injector that "fixed" such an entry by
// filling in a refresh token would destroy the only fixture carrying this
// machine's real shape -- and it would do so silently, because the file it left
// behind is a perfectly valid credential file that every other assertion here
// would accept.
func TestInvarianceRotateLeavesUnauthorizedEntriesByteIdentical(t *testing.T) {
	label := "the live file from " + materialiseMixedName

	before := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)

	keys, servers := invarianceServers(t, label, before)

	_, unauthorized := invarianceSplitServers(t, label, keys, servers)
	if len(unauthorized) != invarianceMixedUnauthorized {
		t.Fatalf("%s has %d registered-but-unauthorized entries, want %d. They are what this test is "+
			"about: with none of them present every assertion below passes over an empty set",
			label, len(unauthorized), invarianceMixedUnauthorized)
	}

	// Several iterations rather than one, because an injector that fills an
	// unauthorized entry in on some later pass is the same bug arriving late --
	// and the loop runs a hundred of them.
	current := before

	for i := range invarianceRotateRepeats {
		current = invarianceRotated(t, label, current, invarianceRotateSeed, i)

		_, renewed := invarianceServers(t, fmt.Sprintf("%s renewed %d times", label, i+1), current)

		for _, key := range unauthorized {
			was := invarianceCompactJSON(t, label+".mcpOAuth["+key+"]", servers[key])
			is := invarianceCompactJSON(t, label+".mcpOAuth["+key+"], renewed", renewed[key])

			if was == is {
				continue
			}

			t.Fatalf("mcpOAuth[%s] changed at iteration %d (%d characters before, %d after; both "+
				"withheld: I-17). That entry has accessToken \"\" and no %s at all, which "+
				"testdata/README.md records as healthy: the server was registered and its OAuth flow "+
				"was never completed. An injector that renewed it -- or that helpfully filled the "+
				"missing fields in -- uniformises the one fixture carrying this machine's real shape, "+
				"and a validator trained on the result rejects the real file on sight",
				key, i, len(was), len(is), invarianceRefreshField)
		}
	}
}

// TestInvarianceRotateIsDeterministic pins R8.6 over the injector: the same
// document, seed and iteration renew to the same bytes, and both arguments are
// really consulted.
func TestInvarianceRotateIsDeterministic(t *testing.T) {
	label := "the live file from " + materialiseMixedName

	raw := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)

	t.Run("the same document, seed and iteration renew identically", func(t *testing.T) {
		// The input is cloned first so that "it renewed identically" cannot be
		// satisfied by an injector that edited the caller's bytes in place and
		// then agreed with its own edit. The loop feeds a file it has just read
		// into the next comparison, so an in-place edit there would be damage
		// the harness caused itself and then reported in perfect good faith.
		guard := bytes.Clone(raw)

		first := invarianceRotated(t, label, raw, invarianceRotateSeed, 0)

		for i := range invarianceRotateRepeats {
			again := invarianceRotated(t, label, raw, invarianceRotateSeed, 0)

			if !bytes.Equal(first, again) {
				t.Fatalf("renewal %d of the same document at the seed %q and iteration 0 produced %d bytes "+
					"where the first produced %d. R8.6 is 'identical renewal values': Go randomises map "+
					"iteration deliberately, so a run that cannot be reproduced comes back with different "+
					"tokens every time and the failing iteration cannot be debugged",
					i+1, invarianceRotateSeed, len(again), len(first))
			}
		}

		if !bytes.Equal(raw, guard) {
			t.Errorf("the injector modified the %d bytes it was handed. It is pure in (raw, seed, "+
				"iteration): the harness hands it a document it is about to compare, and an injector "+
				"that writes through its argument corrupts the evidence before the comparator sees it",
				len(raw))
		}
	})

	t.Run("a different seed renews to different values", func(t *testing.T) {
		// Without this row an injector that ignored its seed -- one constant
		// token per field, forever -- would satisfy R8.6 perfectly, because
		// identical values are exactly what ignoring the seed produces.
		first := invarianceRenewedValues(t, label, invarianceRotated(t, label, raw, invarianceRotateSeed, 0))
		other := invarianceRenewedValues(t, label, invarianceRotated(t, label, raw, invarianceRotateSeedOther, 0))

		invarianceCheckValuesDiffer(t, fmt.Sprintf("the seeds %q and %q", invarianceRotateSeed, invarianceRotateSeedOther),
			first, other)
	})

	t.Run("a different iteration renews to different values", func(t *testing.T) {
		// And without this one an injector that ignored the iteration would
		// satisfy it too: the loop would then write the same two tokens a
		// hundred times, and every iteration after the first would compare a
		// file identical to the one before it.
		first := invarianceRenewedValues(t, label, invarianceRotated(t, label, raw, invarianceRotateSeed, 0))
		later := invarianceRenewedValues(t, label, invarianceRotated(t, label, raw, invarianceRotateSeed, 1))

		invarianceCheckValuesDiffer(t, "iterations 0 and 1", first, later)
	})

	t.Run("two runs at the same seed and count leave identical files", func(t *testing.T) {
		// R8.6 read at the level it is written at: the HARNESS run, not the
		// injector call. It is the level an operator meets -- they re-run the
		// gate, not the function.
		const switches = 4

		first := invarianceRunLive(t, invarianceOptions{Switches: switches})
		again := invarianceRunLive(t, invarianceOptions{Switches: switches})

		if !bytes.Equal(first, again) {
			t.Errorf("two runs of %d switches at the same seed left live files of %d and %d bytes that "+
				"are not identical. R8.6 exists so a failing iteration can be re-run: values that "+
				"differ between runs make the report describe a file nobody can produce again",
				switches, len(first), len(again))
		}

		// A different COUNT has to reach the injector as a different iteration
		// index, or the loop is renewing with a constant and the two files above
		// agreed for the wrong reason.
		shorter := invarianceRunLive(t, invarianceOptions{Switches: switches - 1})

		invarianceCheckValuesDiffer(t, fmt.Sprintf("runs of %d and %d switches", switches, switches-1),
			invarianceRenewedValues(t, "the live file after the longer run", first),
			invarianceRenewedValues(t, "the live file after the shorter run", shorter))
	})
}

// TestInvarianceRotateLeavesTheDocumentOtherwiseUnchanged pins the blast radius:
// three top-level keys in, three out, the account block and the organization
// identifier untouched, and the same seven servers.
//
// The account block is the one worth stating twice. Renewing it would make every
// iteration's target wrong -- CR-1 judges the after block against the account
// that was REQUESTED, so a rotated account block reads as a mistargeted switch
// and the harness would report damage against a switcher that did its job.
func TestInvarianceRotateLeavesTheDocumentOtherwiseUnchanged(t *testing.T) {
	const beforeLabel = "the live file"
	const afterLabel = "the renewed file"

	before := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)
	after := invarianceRotated(t, beforeLabel, before, invarianceRotateSeed, 0)

	was := templateObject(t, beforeLabel, before)
	is := templateObject(t, afterLabel, after)

	// Both against the measured contract and against each other: the first says
	// the renewal produced the file the real thing is, the second that it
	// produced the file it was handed.
	templateRequireKeySet(t, afterLabel, is, templateTopLevelKeys)
	templateRequireKeySet(t, afterLabel+" against the file it renewed", is, invarianceFieldNames(was))

	for _, key := range []string{invarianceAccountKey, invarianceOrganizationKey} {
		kept, carried := is[key]
		if !carried {
			// Reported by the key-set assertions above. A missing key has no
			// value to compare, and saying so twice buries the first.
			continue
		}

		wasValue := invarianceCompactJSON(t, beforeLabel+"."+key, was[key])
		isValue := invarianceCompactJSON(t, afterLabel+"."+key, kept)

		if wasValue != isValue {
			t.Errorf("%s changed across the renewal (%d characters before, %d after; both withheld: "+
				"I-17). A sanctioned renewal is an MCP-level event: %s is CR-1's to judge against the "+
				"account that was requested, and %s is a top-level key CR-2 reports the loss of",
				key, len(wasValue), len(isValue), invarianceAccountKey, invarianceOrganizationKey)
		}
	}

	beforeKeys, _ := invarianceServers(t, beforeLabel, before)
	afterKeys, _ := invarianceServers(t, afterLabel, after)

	if strings.Join(beforeKeys, ",") != strings.Join(afterKeys, ",") {
		t.Errorf("the mcpOAuth block went from %d server entries to %d, and the key sets differ. Seven "+
			"is what makes whole-file replacement visible: an entry the injector dropped is the damage "+
			"`claude logout` did, and one it invented is a server the previous file never described",
			len(beforeKeys), len(afterKeys))
	}
}

// TestInvarianceRotateAdvancesTheExpiryWithoutAClock pins the "no clock" half of
// R8.6, which determinism alone does not reach: two calls a microsecond apart
// can read the same millisecond and agree by accident.
//
// So the expiry is PROBED. An absurd value is planted first, and the renewal has
// to advance THAT rather than stamp a fresh one: a clock -- or a constant lifted
// out of the fixture -- lands twelve orders of magnitude away and is unmistakable.
// A harness whose verdict depends on when it ran cannot be reproduced, and
// internal/credential is asserted to consult neither a clock nor randomness; the
// harness holds the same line.
func TestInvarianceRotateAdvancesTheExpiryWithoutAClock(t *testing.T) {
	const label = "the live file with a probed expiry"

	before := invarianceWithProbeExpiry(t, invarianceFixture(t, materialiseMixedName, invarianceRotateSeed))
	after := invarianceRotated(t, label, before, invarianceRotateSeed, 0)

	keys, servers := invarianceServers(t, label, before)
	authorized, _ := invarianceSplitServers(t, label, keys, servers)

	if len(authorized) != invarianceMixedAuthorized {
		t.Fatalf("the probed file has %d authorized entries, want %d: the probe rewrote the wrong set, "+
			"and every assertion below would be about an entry nobody planted a value in",
			len(authorized), invarianceMixedAuthorized)
	}

	_, renewed := invarianceServers(t, label+", renewed", after)

	for _, key := range authorized {
		fields := templateObject(t, label+", renewed .mcpOAuth["+key+"]", renewed[key])

		got, ok := invarianceNumberField(t, label+".mcpOAuth["+key+"]", fields, invarianceExpiryField)
		if !ok {
			t.Errorf("mcpOAuth[%s].%s is missing or unreadable after the renewal", key, invarianceExpiryField)
			continue
		}

		if got <= invarianceProbeExpiry {
			t.Errorf("mcpOAuth[%s].%s is %.0f after renewing a document that carried %d: the renewal did "+
				"not advance it", key, invarianceExpiryField, got, invarianceProbeExpiry)
		}

		if got >= invarianceClockFloor {
			t.Errorf("mcpOAuth[%s].%s is %.0f after renewing a document that carried %d. Anything past %d "+
				"is a wall clock read as seconds or milliseconds -- or a constant lifted out of the "+
				"fixture -- rather than the document's own expiry advanced by a fixed increment. A "+
				"harness whose values depend on when it ran cannot reproduce its own failure",
				key, invarianceExpiryField, got, invarianceProbeExpiry, invarianceClockFloor)
		}
	}
}

// TestInvarianceRotateIsHealthNotDamage is where R5.1 and R8.3 meet: a document
// that differs from its predecessor by one sanctioned renewal, with the account
// block switched correctly, is HEALTHY by the comparator's own verdict.
//
// This is the property the whole injector exists to exercise. If it fails, one
// of two things is true and both matter: the injector is writing damage, or the
// comparator false-positives on the noise a real credential file carries every
// hour -- and the second would be green on a static fixture and red on the
// operator's machine.
//
// Several iterations, alternating the account exactly as the loop does, because
// the renewal is applied to a document that has already been renewed. An
// injector that shrank a token by a character each pass would keep every
// iteration healthy -- same keys, different values -- and would have emptied the
// file by iteration eighty.
func TestInvarianceRotateIsHealthNotDamage(t *testing.T) {
	const iterations = 5

	accounts := invarianceRequireAccounts(t)

	current := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)

	for i := range iterations {
		target := accounts[i%len(accounts)]

		// Switch first, renew second: that is the order the loop performs them
		// in, with the renewal as the fifth step of the iteration, so the next
		// iteration's before already carries the noise a real file would.
		switched := invarianceWithAccount(t, current, target)
		renewed := invarianceRotated(t, fmt.Sprintf("iteration %d's file", i), switched, invarianceRotateSeed, i)

		report := credential.Compare(
			invarianceParseDocument(t, fmt.Sprintf("iteration %d's before document", i), current),
			invarianceParseDocument(t, fmt.Sprintf("iteration %d's after document", i), renewed),
			target,
		)

		if !report.Healthy() {
			t.Fatalf("iteration %d: a correct switch followed by one sanctioned renewal was reported as "+
				"damage:\n%s\nThat pair is the noise a real credential file carries -- I-1 calls "+
				"same-keys-different-values health, and MCP tokens rotate hourly on their own. Either "+
				"the injector wrote damage, or the comparator would report the operator's own file as "+
				"damaged the first time a server renewed itself", i, report)
		}

		current = renewed
	}

	// The widths after the whole chain, because "healthy" cannot see erosion: a
	// token that lost a character per pass is a different non-empty string every
	// time, which is exactly what the comparator licenses.
	label := fmt.Sprintf("the file after %d renewals", iterations)

	keys, servers := invarianceServers(t, label, current)
	authorized, _ := invarianceSplitServers(t, label, keys, servers)

	if len(authorized) != invarianceMixedAuthorized {
		t.Fatalf("%s has %d authorized entries, want %d: the chain changed which entries are "+
			"renewable, which no renewal does", label, len(authorized), invarianceMixedAuthorized)
	}

	for _, key := range authorized {
		fields := templateObject(t, label+".mcpOAuth["+key+"]", servers[key])

		for _, field := range invarianceRenewedFields {
			materialiseCheckToken(t, label+".mcpOAuth["+key+"]."+field, fields, field,
				materialiseWantMCPWidth, "")
		}
	}
}

// TestInvarianceRotateRefusesADocumentItCannotRead pins the injector's error
// path: a document that will not parse comes back as an error, and the error
// names what it could not read without repeating any of it (I-17).
//
// It matters because the injector runs inside the loop, where the three ways a
// run can fail are deliberately kept apart. An injector that panicked, or that
// returned the bytes it was handed and no error, would turn "the file could not
// be read" into a verdict about the file -- and 'damaged' is the verdict that
// sends somebody hunting a comparator bug that is not there.
func TestInvarianceRotateRefusesADocumentItCannotRead(t *testing.T) {
	whole := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)

	for _, tc := range []struct {
		name string
		raw  []byte
		why  string
	}{
		{
			name: "a truncated credential file",
			// Cut short of its closing braces, with every token still intact:
			// that is what a writer interrupted mid-write leaves on disk, and it
			// is the input most likely to make an error message quote what it
			// was reading.
			raw: whole[:len(whole)-invarianceTruncationTail],
			why: "an object that opens and never closes",
		},
		{
			name: "the truncated object the corrupting instrument leaves",
			raw:  []byte(invarianceTruncatedJSON),
			why:  "the same shape, at its shortest",
		},
		{
			name: "a JSON array where the document belongs",
			raw:  []byte(`[]`),
			why:  "valid JSON, and not a credential document",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := invarianceRotate(tc.raw, invarianceRotateSeed, 0)

			if err == nil {
				t.Fatalf("the injector accepted %d bytes that are %s, and returned %d. A renewal it could "+
					"not read has to be an error: the loop keeps 'the file would not parse' apart from "+
					"'the comparison found damage', and an injector that guessed would collapse them",
					len(tc.raw), tc.why, len(out))
			}

			if len(out) != 0 {
				t.Errorf("the injector returned %d bytes alongside its error. A caller that checks the "+
					"bytes and not the error would write them straight back over the live file", len(out))
			}

			invarianceCheckNoCredential(t, "the injector's refusal", err.Error(), whole)
		})
	}
}

// TestInvarianceRunRenewsBetweenIterations pins R8.3 where the requirement puts
// it: BEFORE the next iteration begins.
//
// It is observed rather than assumed. The counting instrument records the live
// file as each call found it, so the renewal that ran after iteration i-1 is
// visible in the document iteration i started from -- and the values are checked
// against the injector's own output at that index, so a loop renewing with a
// constant iteration, or with a seed of its own, fails here rather than passing
// on a file that merely changed.
func TestInvarianceRunRenewsBetweenIterations(t *testing.T) {
	const switches = 5

	// invarianceRunCounted asserts the run itself came back healthy, which is the
	// first half of what this test is about: a sanctioned renewal beside a
	// correct switch is health by I-1, so a run that failed here is the loop's,
	// the injector's or the comparator's rather than this assertion's.
	counter := invarianceRunCounted(t, invarianceOptions{Switches: switches})

	// The file the run established, rebuilt from the same fixture and seed the
	// run defaults to. Every expectation below is derived from it by calling the
	// injector, so what is pinned is the loop's WIRING -- which seed, which
	// index, and when -- rather than a second opinion about the values.
	established := invarianceFixture(t, invarianceDefaultFixture, invarianceSandboxSeed)

	if got := len(counter.seen); got != switches {
		t.Fatalf("the instrument recorded %d live files over %d switches, so the run below cannot be "+
			"read iteration by iteration", got, switches)
	}

	for i, seen := range counter.seen {
		what := fmt.Sprintf("the live file iteration %d started from", i)

		// Iteration 0 meets the established file; every later one meets the file
		// the previous iteration's renewal left behind.
		want := established
		if i > 0 {
			want = invarianceRotated(t, "the established file", established, invarianceSandboxSeed, i-1)
		}

		invarianceCheckSameValues(t, what,
			invarianceRenewedValues(t, what, seen),
			invarianceRenewedValues(t, fmt.Sprintf("the established file renewed at iteration %d", i-1), want))
	}

	live := invarianceReadCredential(t, counter.dir)

	// The last iteration renews too -- R8.3 is "when an iteration completes",
	// and the hundredth completes like every other one.
	last := invarianceRotated(t, "the established file", established, invarianceSandboxSeed, switches-1)

	invarianceCheckSameValues(t, "the live file the run left behind",
		invarianceRenewedValues(t, "the live file the run left behind", live),
		invarianceRenewedValues(t, fmt.Sprintf("the established file renewed at iteration %d", switches-1), last))

	// And the values really are new, so the check above cannot be satisfied by a
	// loop that renewed nothing and an injector that renewed nothing either.
	invarianceCheckValuesDiffer(t, "the live file against the file the run started from",
		invarianceRenewedValues(t, "the live file the run left behind", live),
		invarianceRenewedValues(t, "the file the run established", established))

	// The three registered-but-unauthorized entries, after a whole run: still
	// byte-identical to the file the run started from.
	keys, servers := invarianceServers(t, "the file the run established", established)

	_, unauthorized := invarianceSplitServers(t, "the file the run established", keys, servers)
	if len(unauthorized) != invarianceMixedUnauthorized {
		t.Fatalf("the file the run established has %d registered-but-unauthorized entries, want %d",
			len(unauthorized), invarianceMixedUnauthorized)
	}

	_, liveServers := invarianceServers(t, "the live file the run left behind", live)

	for _, key := range unauthorized {
		was := invarianceCompactJSON(t, "the established mcpOAuth["+key+"]", servers[key])
		is := invarianceCompactJSON(t, "the live mcpOAuth["+key+"]", liveServers[key])

		if was != is {
			t.Errorf("mcpOAuth[%s] changed over %d switches (%d characters before, %d after; both "+
				"withheld: I-17). An entry that was registered and never authorized is healthy and "+
				"stays exactly as it was: a run that quietly authorizes one uniformises the fixture "+
				"and the gate stops meeting the shape it exists to meet", key, switches, len(was), len(is))
		}
	}
}

// ---------------------------------------------------------------------------
// Fixtures for the assertions above
// ---------------------------------------------------------------------------

// invarianceMkdir creates a directory under parent and returns its path. rel may
// carry several components, so a nested fixture is one line.
func invarianceMkdir(t *testing.T, parent, rel string) string {
	t.Helper()

	path := filepath.Join(parent, rel)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("creating the fixture directory %s failed: %v", path, err)
	}

	return path
}

// invarianceEval resolves a path the way the guard has to: absolute, cleaned and
// with every symlink followed. Tests compare against this rather than against the
// string they built, because a temporary directory can itself be a symlink and
// the comparison would otherwise be about the wrong path.
func invarianceEval(t *testing.T, path string) string {
	t.Helper()

	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("resolving %s to an absolute path failed: %v", path, err)
	}

	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// Not every path a test resolves exists -- the guard is asked BEFORE the
		// write. The cleaned absolute path is the honest answer for those.
		return abs
	}

	return real
}

// invarianceRealCredential is where the operator's credential file lives on this
// machine. It is only ever read as a string: nothing in this file opens it.
func invarianceRealCredential(t *testing.T) string {
	t.Helper()

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("resolving the home directory failed: %v. Without it the guard cannot be asked about "+
			"the one path it exists to refuse", err)
	}

	return filepath.Join(home, invarianceProtectedDirName, invarianceCredentialPath)
}

// invarianceExists reports whether a path exists, following no symlink. Existence
// alone, deliberately: the operator may be running a live session that
// legitimately rewrites their real credential file while this test runs, and the
// claim under test is only that nothing came into being where the guard refused.
func invarianceExists(t *testing.T, path string) bool {
	t.Helper()

	_, err := os.Lstat(path)
	if err == nil {
		return true
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}

	t.Fatalf("checking whether %s exists failed: %v", path, err)

	return false
}

// invarianceEntries lists a directory's entry names, sorted and joined, so two
// readings compare as one string. It is how "the guard wrote nothing" is checked
// against the sandbox itself: a guard that attempted the write and undid it would
// pass an existence check on the target and fail this one, if it left a temporary
// file behind for even a moment.
func invarianceEntries(t *testing.T, dir string) string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("listing %s failed: %v", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	return strings.Join(names, ",")
}

// invarianceReadCredential reads the live file the sandbox materialised. The
// bytes are returned, never logged.
func invarianceReadCredential(t *testing.T, dir string) []byte {
	t.Helper()

	path := filepath.Join(dir, invarianceCredentialPath)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the sandbox's live credential file %s failed: %v", path, err)
	}

	if len(raw) == 0 {
		t.Fatalf("%s is empty. Every isolation assertion in this file is satisfied by a sandbox that "+
			"writes nothing, which is why the contents are checked too", path)
	}

	return raw
}

// invarianceRejectRenderedFixtures walks the module root for files named like a
// rendered fixture (R10.4).
//
// Names only, never contents. Several files in this repository -- .gitleaks.toml
// and the fixture tests among them -- carry the sk-ant- openings as literals
// because that is what they are configured to detect, and a content scan here
// would report the repository's own rules as a leak.
//
// materialiseCheckTestdataClean does the content half over testdata/, which is
// the directory the templates live in and the one a second generator would be
// tempted to write beside.
func invarianceRejectRenderedFixtures(t *testing.T, root string) {
	t.Helper()

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			// .git holds packed objects whose names mean nothing here, and
			// walking it is the slowest part of the walk by far.
			if entry.Name() == ".git" {
				return fs.SkipDir
			}

			return nil
		}

		name := entry.Name()
		if !strings.HasSuffix(name, ".materialized.json") && !strings.HasSuffix(name, ".materialised.json") {
			return nil
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}

		t.Errorf("%s is a rendered credential left inside the repository. The harness materialises "+
			"into t.TempDir() and nowhere else: gitleaks --no-git reads this file whatever "+
			".gitignore says, so it fails the pre-push gate for everyone until somebody deletes it", rel)

		return nil
	})
	if err != nil {
		t.Fatalf("walking the module root %s failed: %v", root, err)
	}
}

// ---------------------------------------------------------------------------
// The mechanism the assertions above are about
// ---------------------------------------------------------------------------
//
// The sandbox and the guard live below the tests that pin them, so that reading
// the file top to bottom gives the properties first and the machinery second.
// Everything here is ordinary test-support code: it opens no network, starts no
// process, and writes nowhere except into the directory t.TempDir() handed it.

// invarianceCredentialPath is the file Claude Code reads inside
// CLAUDE_CONFIG_DIR. It is spelled once, here, so that the sandbox that writes
// it, the guard that admits it and every assertion about it cannot drift apart.
const invarianceCredentialPath = ".credentials.json"

// invarianceSandbox builds one disposable CLAUDE_CONFIG_DIR for the calling test
// and returns it: a temporary directory, an environment with no way to bypass
// OAuth, and the named template materialised into it as the live credential
// file.
//
// The four steps are in the order the assertions above observe, and the order is
// not decorative -- the environment is stripped BEFORE anything could read it,
// and the file is written only after the guard has approved where it goes.
//
// It takes *testing.T rather than returning an error because every failure here
// is a broken harness rather than a finding: there is no useful way for a caller
// to continue with a sandbox that could not be built. The guard is the opposite,
// and that difference is deliberate -- see invarianceResolveInside.
func invarianceSandbox(t *testing.T, templateName, seed string) string {
	t.Helper()

	// 1. R10.1, and it arrives free. t.TempDir() is removed when the test that
	//    asked for it finishes, panic included, because the testing package
	//    unwinds its own cleanups. A defer would not survive a panic in another
	//    goroutine and a hand-written removal would have to be got right at
	//    every call site; this is got right once, by the standard library.
	dir := t.TempDir()

	// 2. R10.3, before the directory is advertised to anything. Each of these
	//    three makes Claude Code skip OAuth entirely: the credential file is
	//    never opened, so a switcher that destroyed it would still look
	//    healthy. That is a false positive nobody would catch, because the
	//    harness would be measuring a code path that was never taken.
	//
	//    os.Unsetenv and not t.Setenv(name, ""): an empty variable is still
	//    SET, and what makes Claude Code skip OAuth is presence. Restoring by
	//    hand is the price of that -- the testing package has no t.Unsetenv --
	//    and it is paid here so the caller's real environment comes back
	//    whatever this test does.
	for _, name := range invarianceBypassVars {
		previous, existed := os.LookupEnv(name)

		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("removing %s from the environment failed: %v. R10.3 is not advisory: with it "+
				"still set nothing below ever opens the credential file", name, err)
		}

		if !existed {
			continue
		}

		t.Cleanup(func() {
			// The value is put back, never logged: on the operator's own
			// machine it is a real credential and this is a test log (I-17).
			if err := os.Setenv(name, previous); err != nil {
				t.Errorf("restoring %s (%d characters) after the sandbox failed: %v",
					name, len(previous), err)
			}
		})
	}

	// 3. The variable that makes the sandbox a sandbox rather than a directory
	//    nobody reads. t.Setenv restores the caller's value when the test ends.
	t.Setenv(invarianceConfigDirVar, dir)

	// 4. The live file. materialise is the fixtures' generator, used exactly as
	//    it stands: it is pure -- bytes and a seed in, bytes out, no file
	//    opened -- and a second generator here would drift from the widths
	//    testdata/README.md records, which are what make whole-file damage
	//    visible at all.
	root := moduleRoot(t)
	template := materialiseReadTemplate(t, root, templateName)

	raw, err := materialise(template, seed)
	if err != nil {
		t.Fatalf("materialising %s from the seed %q failed: %v", templateName, seed, err)
	}

	// The harness's own first write goes through the same guard as every later
	// one, so the rule has no exception to be forgotten. A refusal is fatal
	// here: the caller is the test itself, and a sandbox that may not write
	// inside its own temporary directory is broken rather than protected.
	path, err := invarianceResolveInside(dir, filepath.Join(dir, invarianceCredentialPath))
	if err != nil {
		t.Fatalf("the guard refused the sandbox's own credential file: %v", err)
	}

	// 0o600, matching the file this one stands in for. A fixture laxer than the
	// real thing teaches the harness the wrong permissions, and the harness is
	// what a later stage copies from.
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("writing the sandbox's live credential file %s failed: %v", path, err)
	}

	return dir
}

// invarianceResolveInside is the guard (R10.2). It resolves target and returns
// it only when the resolved path lies inside dir; otherwise it returns an error
// and an empty path.
//
// Both sides are resolved -- absolute, cleaned, every symlink followed -- before
// they are compared, and the path handed back is the resolved one. A temporary
// directory can itself be reached through a symlink, so comparing the strings as
// they arrive answers about a path neither side meant: it refuses legitimate
// writes on one machine and accepts escaping ones on the next.
//
// Two preconditions are settled before either rule, and before either side is
// resolved, because resolving is what destroys the evidence each one is about:
//
//  1. dir has to be an absolute path. filepath.Abs("") is the process's working
//     directory -- the module root, for this package -- so an empty or relative
//     dir makes the REPOSITORY the sandbox: the protected-directory rule passes
//     because the repository is not under ~/.claude, containment passes because
//     the target really is inside what was resolved, and the caller writes a
//     rendered credential into the working tree. "" is the zero value of every
//     dir field in this file, so an instrument built as &instrument{} asks the
//     guard exactly this question.
//  2. target's final component must not already be a symlink. This is the one
//     check resolution cannot make: a link whose far end does not exist resolves
//     to the link's OWN location, so both rules look at a path inside the
//     sandbox while the write that follows creates the far end wherever the link
//     points.
//
// Two rules, applied independently, and a target must satisfy both:
//
//  1. The protected directory. Anything resolving into the operator's ~/.claude
//     is refused outright, however it got there -- a mistaken argument, an
//     environment variable, a copied line. Containment alone would accept it
//     whenever ~/.claude was also the directory handed in, and that directory is
//     the one this whole project exists to keep intact. The home directory is
//     read at the call rather than once at start-up, so redirecting HOME
//     redirects the rule with it.
//  2. Containment. The resolved target is dir itself, or lies beneath it at any
//     depth. This is a path comparison and not a string prefix: a prefix accepts
//     a sibling whose name merely opens with the sandbox's, and numbered
//     temporary directories hand that pair over by construction, where .../001
//     opens .../0010.
//
// It returns an error instead of failing the test, and that is the point of the
// signature: a guard that calls t.Fatal cannot be observed refusing, and
// observing it refuse is what makes R10.2 an assertion rather than a comment.
//
// The error names paths and nothing else. It never repeats what the file it
// refused contains -- it does not read the file (I-17) -- because this text ends
// up in a test log, and a test log ends up pasted into an issue.
func invarianceResolveInside(dir, target string) (string, error) {
	// The first statement, and deliberately not a third rule: there is nothing
	// to decide yet, only a directory nobody can locate. Checking it in the
	// funnel closes every caller at once -- the sandbox, the run, the renewal,
	// the instruments -- rather than one at a time, so a caller written later is
	// closed before it exists.
	if dir == "" || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("the guard was handed the sandbox %q, which is empty or relative and so "+
			"resolves against the process's working directory -- the module root, for this package. "+
			"A sandbox is named by an absolute path: nothing is resolved and nothing is written, "+
			"because the next thing the harness does with an accepted path is write a credential "+
			"file to it", dir)
	}

	// Before either side is resolved, for the reason the helper's own comment
	// gives: resolution is what erases a symlink, so the resolved path this
	// function returns can no longer be asked the question.
	if err := invarianceRefuseSymlink(target); err != nil {
		return "", err
	}

	targetReal, err := invarianceResolve(target)
	if err != nil {
		return "", fmt.Errorf("resolving the target %s: %w", target, err)
	}

	// Rule 1 is the first of the two rules, and dir is still not resolved when it
	// answers: this is the one answer that does not depend on what the caller
	// passed as dir, and the code is arranged so that stays true rather than
	// merely being claimed. The preconditions above are not rules -- they decide
	// nothing about the target, they establish that there is a question to ask.
	home, err := os.UserHomeDir()
	if err != nil {
		// Fail closed. Without a home directory this rule cannot be applied at
		// all, and a guard that silently drops half of itself is worse than one
		// that admits it cannot decide.
		return "", fmt.Errorf("resolving the home directory, needed to check %s against the "+
			"protected %s directory: %w", target, invarianceProtectedDirName, err)
	}

	protected := filepath.Join(home, invarianceProtectedDirName)

	protectedReal, err := invarianceResolve(protected)
	if err != nil {
		return "", fmt.Errorf("resolving the protected directory %s: %w", protected, err)
	}

	if invarianceContains(protectedReal, targetReal) {
		return "", fmt.Errorf("%s resolves to %s, inside the operator's own %s. That is refused "+
			"whatever directory the caller supplied: it is the credential directory this harness "+
			"exists to leave intact", target, targetReal, protectedReal)
	}

	// Rule 2. Only a target that survived rule 1 gets this far, so an accepted
	// path has passed both.
	dirReal, err := invarianceResolve(dir)
	if err != nil {
		return "", fmt.Errorf("resolving the sandbox %s: %w", dir, err)
	}

	if !invarianceContains(dirReal, targetReal) {
		return "", fmt.Errorf("%s resolves to %s, which is outside the sandbox %s (resolved: %s). "+
			"Nothing is written: the next thing the harness does with an accepted path is put a "+
			"credential file at it", target, targetReal, dir, dirReal)
	}

	return targetReal, nil
}

// invarianceRefuseSymlink refuses a path whose final component is already a
// symlink, and says nothing about a path that is anything else.
//
// os.Lstat and never os.Stat, asked of the path as the CALLER wrote it. Stat
// follows the link and answers about the far end; the resolved path answers
// about nothing at all, because filepath.EvalSymlinks has followed the link by
// then -- the question is erased rather than answered, and an Lstat on the
// guard's return value would report a regular file for every link there is.
//
// It is also the only check that can see a DANGLING link, which is the shape
// this closes. Resolution climbs to the deepest ancestor that exists and rejoins
// the remainder, so a link whose far end is missing resolves to the link's own
// location: the protected-directory rule sees a path that is not under ~/.claude
// and the containment rule sees a path inside the sandbox, while the write that
// follows CREATES the far end -- wherever the link points, inside the sandbox or
// well outside it.
//
// A path that is not there is not a link, and that is the ordinary case: the
// guard is asked before the live file is created. Any other failure is returned
// rather than climbed past, for the reason invarianceResolve returns its own --
// when the guard cannot tell what a path is, refusing is the safe direction.
//
// Here, in the funnel, rather than at each of the four writes, and the reason is
// portability rather than taste. The check the write itself could make is
// O_NOFOLLOW, which the os package does not expose: only syscall does, and
// syscall does not define it on Windows -- the platform docs/briefing names as
// the target. One check every caller already goes through beats four that will
// not compile where this is meant to run.
//
// What that leaves open, stated rather than implied: a link planted in the gap
// between this check and the open cannot be seen by anything before the open,
// so what is closed here is a link that is ALREADY standing where the live file
// belongs. The gap is a same-uid race, and the same-uid attacker it needs can
// write the sandbox directly.
func invarianceRefuseSymlink(target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		return fmt.Errorf("checking whether %s is a symlink, before anything is written through it: %w",
			target, err)
	}

	if info.Mode()&fs.ModeSymlink == 0 {
		return nil
	}

	return fmt.Errorf("%s is a symlink, and the harness opens its live file directly or not at all. "+
		"Nothing is read and nothing is written: a write through a link lands wherever the link "+
		"points, and what it would put there is a rendered credential", target)
}

// invarianceResolve makes a path absolute, cleans it, and follows every symlink
// in it -- including when the path does not exist yet.
//
// That last part is the whole difficulty. "Fail before performing any write"
// means the credential file is resolved BEFORE it is created, so
// filepath.EvalSymlinks on the full target fails with ENOENT in exactly the case
// that matters. Climbing to the deepest ancestor that does exist and rejoining
// the remainder answers correctly for both halves: every component that could
// redirect the write is followed, and a component that does not exist cannot be
// a symlink pointing anywhere.
//
// Any other failure -- a component that is a file rather than a directory, a
// directory that cannot be read -- is returned rather than climbed past. When
// the guard cannot tell where a path leads, refusing is the safe direction.
func invarianceResolve(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("making %s absolute: %w", path, err)
	}

	current := abs
	remainder := ""

	for {
		real, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(real, remainder), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("following the symlinks in %s: %w", current, err)
		}

		parent := filepath.Dir(current)
		if parent == current {
			// The root itself did not resolve, so there is nothing left to
			// climb. The cleaned absolute path is the only honest answer, and
			// the containment rule still applies to it.
			return abs, nil
		}

		remainder = filepath.Join(filepath.Base(current), remainder)
		current = parent
	}
}

// invarianceContains reports whether target is dir itself or lies beneath it.
// Both are expected to be resolved already: this decides nothing about
// symlinks, it only compares.
//
// filepath.Rel and never strings.HasPrefix. A prefix comparison says that
// .../sandbox contains .../sandbox-evil, which is not a theoretical shape --
// numbered temporary directories produce it, where .../001 opens .../0010.
func invarianceContains(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		// Different volumes on Windows, or one side relative and the other
		// absolute. Neither is "inside" in any sense worth accepting.
		return false
	}

	// rel is "." when target IS dir, which counts as inside; it opens with ".."
	// exactly when reaching target means leaving dir first.
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ---------------------------------------------------------------------------
// The loop the assertions above are about (R8.1, R8.2, R8.3, R8.4, R7.2)
// ---------------------------------------------------------------------------
//
// invarianceRun is the hundred switches ROADMAP 0.1.2 names. Stripped of the
// care around it, it is one loop over one sequence:
//
//	establish the live file from a fixture and a seed, then per iteration i --
//	  read it and Parse            -> before
//	  sw.Switch(ctx, accounts[i])  -> the work being gated
//	  read it and Parse again      -> after
//	  Compare(before, after, target)
//	  renew the file (R8.3)        -> what iteration i+1 will read
//
// The renewal is last because R8.3 puts it there -- "when an iteration
// completes" -- and because putting it anywhere earlier would fold the
// harness's own writes into the pair it judges. It is the noise a real
// credential file carries: without it a hundred iterations run over a document
// nothing ever touches, and a comparator that reported a renewed token as
// damage would be green here and red on the operator's machine.
//
// Four decisions carry the weight here, and not one of them is about looping:
//
//  1. It returns an error and takes no *testing.T. Task 4 asserts that five
//     reference doubles go RED, and a helper that failed from the inside could
//     not be observed failing: the assertion would take the whole test down
//     with it, and "the gate fired" would be indistinguishable from "the gate
//     is broken". The declaration above the tests pins that at compile time.
//
//  2. Every failure names the ITERATION INDEX and stops there (R8.2, R7.2). A
//     hundred iterations that report only at the end tell a reader that the
//     run broke, not where -- and a loop that carried on past damage would
//     overwrite the evidence with the next iteration's file.
//
//  3. The ways a run can fail stay apart. A switch that refused, a file that
//     will not parse, a renewal that could not be applied and a comparison that
//     found damage are four different bugs with four different owners, and only
//     the last is a verdict on the file. Reporting any of the first three as
//     damage sends somebody to read the comparison rules for a bug that is not
//     there -- which is the expensive mistake, because the rules are the part
//     nobody wants to distrust.
//
//  4. Nothing it reports comes out of a credential file (I-17). Paths, counts,
//     key names, iteration indices, and the rendered report -- which cannot
//     carry a value at all, because a Finding has no field to put one in. A
//     failing iteration is exactly the text an operator pastes into an issue.
//
// The live file is established BY the run rather than inherited from the
// sandbox, and that is what gives Fixture and Seed any meaning: a run that
// ignored both would still start from a perfectly good credential file, and
// every assertion in this file except the two that vary them would pass.
//
// Every access to that file, the establishing write included, goes through
// invarianceResolveInside -- resolved again at each access rather than once
// and remembered. A path cached across a hundred iterations is a path that
// stopped being checked, and a component of it turning into a symlink midway
// is exactly what the guard is there for.
//
// What the loop deliberately does NOT do yet: it drives no live Claude Code
// session. The Mode field (3.5) has since landed as the place ROADMAP 0.8 will
// plug that in, and a run asked for it today is refused rather than performed.
// The sanctioned-renewal step (3.4) has since landed as one more step inside
// invarianceIteration, which is the point -- the shape above is what these
// extend, rather than something they have to unpick.

// invarianceSwitches is how many switch operations a run performs when its
// caller does not say (R8.1).
//
// A flag and not a constant, because two audiences want two different numbers:
// the gate wants the hundred ROADMAP 0.1.2 names, and somebody debugging a
// single failing iteration wants three. Without a way to ASK for three, the
// three gets made by editing the constant -- and the edit gets committed,
// weakening the gate for everybody, silently.
//
// The name is prefixed so it cannot collide with the testing package's own
// flags, which all live under -test. The hundred is written here as a literal
// and checked above against the string the flag package reports, so the
// default is pinned by `go test -help` output rather than by this line
// agreeing with itself.
var invarianceSwitches = flag.Int(invarianceSwitchesFlagName, 100,
	"how many switch operations one invariance run performs (R8.1)")

// invarianceDefaultFixture is the template the live file starts from when the
// caller names none (R8.4): the measured four-authorized, three-registered
// split.
//
// The awkward file rather than the tidy one, on purpose. A comparator trained
// on a uniformised fixture rejects the real thing, and an entry that was
// registered and never authorized is shape-identical to one damaged in place
// -- so a gate that never met the split has never been asked the question it
// exists to answer.
const invarianceDefaultFixture = materialiseMixedName

// invarianceAccountSeeds are the seeds the two alternating accounts are
// materialised from (R8.1).
//
// Two seeds over one template, rather than two hand-written blocks. The
// materialiser derives every value from (seed, placeholder name), so two seeds
// give two account blocks that differ in EVERY token while keeping the field
// set, the widths and the openings the real block has. Building the second by
// editing a token of the first would leave the pair sharing whatever the edit
// did not touch, and two accounts that share a refresh token are one account
// wearing two access tokens -- a switcher that swapped the fields would still
// be judged healthy.
//
// Fixed and written down, for the reason every other seed in this file is
// fixed: a failing iteration has to come back with the same values, or nobody
// can debug it.
var invarianceAccountSeeds = []string{"invariance-account-a", "invariance-account-b"}

// ---------------------------------------------------------------------------
// R8.5 -- what a run drives, and the mode that cannot drive anything yet
// ---------------------------------------------------------------------------
//
// ROADMAP 0.1.2 asks for a hundred switches with a Claude Code session open
// throughout. Everything here runs in the disposable sandbox instead, because
// the switch a live session would drive is ROADMAP 0.8 and does not exist yet.
//
// The selector exists so that 0.8 has somewhere to plug in, and so the gap
// stands IN the output rather than being absent from it. The message is the
// deliverable, not the refusal: a mode that silently did nothing would report a
// green run over a leg nobody ran, which is worse than having no mode at all.
//
// Both levels of the harness refuse, because the harness reports at two levels
// and they are not interchangeable. invarianceRun returns errors and takes no
// *testing.T -- Task 4's red doubles rest on that -- so invarianceRequireMode
// is the ONLY thing here that stops a test for this decision. Both take their
// answer from invarianceModeRefusal, so the two cannot drift into two accounts
// of one gap.

// invarianceMode selects what one run drives.
//
// The zero value is invarianceSandboxRun, which is what makes this additive:
// every invarianceOptions literal written before the field existed goes on
// meaning exactly what it meant. A selector defaulting to anything else would
// turn the whole suite above into skips, and a suite of skips is a green run
// that gated nothing.
type invarianceMode int

const (
	// invarianceSandboxRun drives the disposable CLAUDE_CONFIG_DIR
	// invarianceSandbox builds. It is the mode every test in this file runs in.
	invarianceSandboxRun invarianceMode = iota

	// invarianceLiveSession drives a real Claude Code session, which is what
	// ROADMAP 0.1.2 asks for and what ROADMAP 0.8 has still to make possible.
	// Declared and refused: the declaration is where 0.8 plugs in, and the
	// refusal is what keeps the run from claiming to have done it meanwhile.
	invarianceLiveSession
)

// invarianceModeNames is the declared set and its names, in one table.
//
// One table rather than a switch per question, because "is this mode declared"
// and "what is this mode called" have to answer about the same set. A third
// mode is then one line here, and there is no second place to forget it.
var invarianceModeNames = map[invarianceMode]string{
	invarianceSandboxRun:  "sandbox",
	invarianceLiveSession: "live-session",
}

// String renders the mode's name, and Go's own rendering of the type for a
// value nobody declared.
//
// A VALUE receiver: the constants above are not addressable, and both messages
// below format a mode rather than a pointer to one. A name and never the
// integer, because the name is the whole point of putting it in a skip line --
// "1" sends its reader to count constants in a test file.
func (m invarianceMode) String() string {
	if name, ok := invarianceModeNames[m]; ok {
		return name
	}

	// Deliberately none of the names above. A refusal that borrowed "sandbox"
	// for a value nobody declared would send its reader to the wrong seam, and
	// that is the one failure where there is no other clue to go on.
	return fmt.Sprintf("invarianceMode(%d)", int(m))
}

// invarianceModeDeclared reports whether mode is one of the two above.
//
// Asked twice, about two different things: which refusal a value earns, and
// whether the test that asked for it skips or fails. Both answers come out of
// the one table, so they cannot disagree about what the declared set is.
func invarianceModeDeclared(mode invarianceMode) bool {
	_, declared := invarianceModeNames[mode]

	return declared
}

// invarianceModeRefusal returns what stops mode from running, or nil when
// nothing does.
//
// The one decision behind both refusals. The run returns this error and
// invarianceRequireMode prints it, so a reader meets one sentence wherever they
// meet it, and a change to the sentence cannot reach only one of them.
//
// "0.8" is written out here rather than taken from the constant the assertions
// compare against. A message formatted from the very string it is checked for
// would pass that check whatever the number said, and this message exists to
// carry the number.
//
// Neither sentence names a verdict on the credential file. Nothing has been
// read, nothing written and nothing compared, so reporting health or damage
// would send somebody to read the comparison rules for a bug that is not there.
func invarianceModeRefusal(mode invarianceMode) error {
	if !invarianceModeDeclared(mode) {
		return fmt.Errorf("%s is not a mode this harness declares, and a value the selector does not know "+
			"is not a value it may treat as the default: the run would go on in the %s while its caller "+
			"believed it had asked for something else", mode, invarianceSandboxRun)
	}

	if mode == invarianceLiveSession {
		return fmt.Errorf("the %s mode cannot run yet: ROADMAP 0.8 is the task that supplies the credential "+
			"switch it would drive, and until that task lands a live Claude Code session has nothing to "+
			"switch between -- the %s mode is what the rest of this harness runs in",
			invarianceLiveSession, invarianceSandboxRun)
	}

	return nil
}

// invarianceRequireMode stops the calling test when the requested mode cannot
// run yet, stating which ROADMAP task supplies what it lacks (R8.5).
//
// The only place in this harness that touches *testing.T for this decision.
// invarianceRun has to go on returning errors -- Task 4 asserts that reference
// doubles go RED, and a loop that failed from the inside could not be watched
// doing it -- so the run refuses in the way its caller can observe, and this
// refuses in the way a test run can.
//
// Skip and Fatal are not two spellings of one outcome. A mode waiting on
// ROADMAP 0.8 is work that has not landed: the run says why it stopped and
// carries on, which is the whole of R8.5. A mode nobody declared is a mistake
// in the caller, and filing it under "not implemented yet" would hide it among
// the skips it does not belong with.
//
// t.Helper so the reason is decorated with the CALLER's line. A skip pointing
// into this helper would send every reader to the same three lines, whichever
// test stopped.
func invarianceRequireMode(t *testing.T, mode invarianceMode) {
	t.Helper()

	refusal := invarianceModeRefusal(mode)
	if refusal == nil {
		return
	}

	if !invarianceModeDeclared(mode) {
		t.Fatal(refusal)
	}

	// One line, and the reason IS the deliverable: `go test -v` output is the
	// only place a skip's text exists at all, and a skip with an empty reason is
	// exactly the silence this mode was added to prevent.
	t.Skip(refusal)
}

// invarianceOptions configures one run. Its zero value is the run R8.1 and
// R8.4 describe: the flag's count, the measured four/three fixture, the
// sandbox's own seed, and the two default accounts.
//
// Every field means "the default" when it is empty, rather than being a
// pointer or riding beside a second "was it set" bool. That is what lets a
// caller write invarianceOptions{Switches: 1} and say nothing about the other
// three, which is how every test above reads.
type invarianceOptions struct {
	// Switches is how many switch operations to perform. Zero takes the
	// -kyomei.switches flag; a negative count is refused rather than performed
	// as nothing at all.
	Switches int

	// Fixture is the template the live file is materialised from. Empty means
	// invarianceDefaultFixture, the measured split R8.4 names.
	Fixture string

	// Seed is the materialisation seed for that file. Empty means the
	// sandbox's own fixed seed. It is a field rather than a constant so a test
	// can prove the seed is consulted at all -- two runs at one seed start
	// from byte-identical files, and two seeds do not.
	Seed string

	// Accounts are the blocks the run alternates between, in the order given.
	// Nil means the two invarianceAccounts defaults; an explicit list is used
	// exactly as supplied, so a caller can pin the order rather than infer it.
	Accounts []json.RawMessage

	// Mode is what the run drives (R8.5). Empty means invarianceSandboxRun, so
	// a caller that says nothing about it gets the disposable
	// CLAUDE_CONFIG_DIR every test in this file runs in; a mode that cannot run
	// is refused rather than quietly performed as the sandbox.
	Mode invarianceMode
}

// invarianceRun drives sw through the configured number of switch operations
// against the credential file in dir, and returns the first thing that went
// wrong -- or nil, meaning every iteration came back healthy.
//
// It never fails a test. See the section banner: that is the property Task 4's
// red doubles rest on, and the compile-time declaration above the tests is
// what keeps a later edit from taking it away.
//
// The order of the four steps is the order the assertions observe. The count
// is settled FIRST, before the accounts are built and before anything is
// written, because a refused run has to perform nothing at all: half a run
// over a credential file is worse than none.
//
// R8.5's mode sits ABOVE those four steps rather than among them. A run whose
// mode cannot happen at all does not get as far as counting, so nothing is read
// and nothing is written -- "it returned an error" would otherwise be satisfied
// by a run that did the work over a credential file and complained afterwards,
// which is a complaint and not a refusal.
func invarianceRun(dir string, sw credential.Switcher, opts invarianceOptions) error {
	if err := invarianceModeRefusal(opts.Mode); err != nil {
		return err
	}

	switches, err := invarianceCount(opts)
	if err != nil {
		return err
	}

	accounts, err := invarianceRunAccounts(opts)
	if err != nil {
		return err
	}

	if err := invarianceEstablish(dir, opts); err != nil {
		return err
	}

	// The run's OWN seed, settled once and handed to every iteration, so the
	// file the loop establishes and the renewals it applies between iterations
	// come from the same place. R8.6 is a claim about what the CALLER supplied:
	// a loop that renewed from a seed of its own would leave a file that
	// changed for a reason nobody asked for, and two runs at one seed would
	// agree only by accident.
	seed := invarianceSeed(opts)

	// context.Background, and no deadline. R7.1 puts a context in the seam so
	// that ROADMAP 0.4.2 can bound the lock wait with it, and what this loop
	// owes an implementation is a context it can honour -- not a timeout this
	// story measured nothing to choose. A deadline invented here would be a
	// number that fires on a loaded machine and reads as a switcher bug.
	ctx := context.Background()

	// range over the count rather than a three-clause loop: the index is
	// reported in every error below, so the one bug worth designing out is an
	// off-by-one -- and an off-by-one at the end of a hundred iterations is
	// invisible in a green run.
	for i := range switches {
		// i%len(accounts) and not i%2. It is the same alternation for the two
		// defaults, and it stays correct for the explicit list a caller
		// supplies instead of indexing past the end of it.
		if err := invarianceIteration(ctx, dir, sw, accounts[i%len(accounts)], seed, i); err != nil {
			return err
		}
	}

	return nil
}

// invarianceIteration performs one switch, judges what it left behind, and
// renews the file the next iteration will start from.
//
// Read, switch, read, compare, renew -- and the two reads are two reads on
// purpose. Carrying the previous iteration's after document forward as this
// one's before would be faster and would stop measuring the file: anything that
// touched it between iterations would be attributed to the switcher, and a
// switcher that wrote nothing at all would be compared against a document
// nobody had looked at since.
//
// Each of the four failures is wrapped with the iteration index and returned
// as it happens, which is R8.2's "stop AT that iteration" and R7.2's "stop and
// report" in the same five lines.
//
// The renewal is the LAST step and it is applied after the comparison rather
// than before it, which is what R8.3's "when an iteration completes" asks for:
// this iteration is judged on what the switcher did, and the next one starts
// from a document an MCP server has since renewed itself in. Renewing before
// the comparison would put the harness's own writes inside the pair it judges,
// and the report would then be about the injector.
func invarianceIteration(ctx context.Context, dir string, sw credential.Switcher, target json.RawMessage, seed string, i int) error {
	before, err := invarianceReadDocument(dir)
	if err != nil {
		return fmt.Errorf("iteration %d, reading the live file before the switch: %w", i, err)
	}

	// The switcher is handed a COPY, and the comparison below keeps the original.
	// They carry the same value and must not be the same bytes: filling the
	// buffer you were given -- copy(target, ...) -- is the ordinary way to write
	// a slice, and with one backing array the switcher would be writing into the
	// very value CR-1 judges the file against. A no-op that copied what it found
	// into the target would then be reported healthy, which is the one verdict
	// this loop exists to withhold.
	//
	// The copy is per iteration and never reused. The loop alternates, so an
	// account is asked for again two iterations later: a slice written over in
	// place would come back around corrupted, and the caller's own slice --
	// which the harness borrows and does not own -- would go home changed.
	requested := json.RawMessage(bytes.Clone(target))

	if err := sw.Switch(ctx, requested); err != nil {
		// R7.2, and both facts it asks for. The Go type is where the
		// implementation's name comes from -- nothing widens the Switcher
		// interface to carry one -- and the index is the loop's to supply,
		// because an implementation writes the same file at iteration 0 and at
		// iteration 37 and cannot say which it was.
		//
		// %w keeps the cause reachable: the implementation's own error is the
		// only account of WHY the switch failed, and a harness that dropped it
		// would leave the reader with the fact that something did.
		//
		// Nothing here names a verdict. The switcher wrote nothing, so there
		// is no before/after pair to have found damage in.
		return fmt.Errorf("iteration %d: the switch implementation %T refused the operation: %w", i, sw, err)
	}

	after, err := invarianceReadDocument(dir)
	if err != nil {
		return fmt.Errorf("iteration %d, reading the live file back after the switch: %w", i, err)
	}

	report := credential.Compare(before, after, target)
	if !report.Healthy() {
		// R8.2: the index TOGETHER WITH the full rendered report.
		// Report.String rather than a summary written here -- a summary drops
		// findings the reader needs, and it drifts from the renderer the first
		// time a rule is added. It is also the one rendering that cannot leak:
		// a Finding has no field able to hold a value, so paths and character
		// counts are all there is to print.
		//
		// Returned as a TYPE rather than as the string fmt.Errorf produced here,
		// and the text is unchanged -- invarianceDamage.Error renders exactly
		// this sentence. What the type adds is a way to READ the verdict: Task
		// 4's reference doubles assert which rule fired at which path, and a
		// rendering cannot be asked that question. See the type below.
		return &invarianceDamage{Iteration: i, Report: report}
	}

	// The fifth step (R8.3): the noise a real credential file carries, put in
	// on purpose before the next iteration reads it. Every MCP server renews
	// its own tokens on its own schedule, and a loop over a document nothing
	// ever touches would gate nothing about the machine this runs on -- a
	// comparator that reported a renewed token as damage would be green here
	// and red on the operator's file, at the worst possible moment.
	//
	// Its failure is the run's fourth, and it names neither health nor damage:
	// a renewal the harness could not apply is the harness's own problem, and
	// reporting it as a verdict would blame the switcher for it.
	if err := invarianceRenew(dir, seed, i); err != nil {
		return fmt.Errorf("iteration %d, applying the sanctioned renewal the next iteration starts from: %w", i, err)
	}

	return nil
}

// invarianceDamage is the verdict one iteration returns when the comparison
// reports damage: the index it happened at, and the report itself.
//
// # The type is additive
//
// Error() renders exactly the text the fmt.Errorf above it rendered before this
// type existed -- the index, the sentence, and Report.String's own output --
// so everything that reads this message as text goes on reading the same
// message. Nothing about the verdict changed; a way to read it was added.
//
// # Why reading it as text is not enough
//
// Report.String renders paths and counts for an operator, and asserting over
// that string is asserting over a rendering choice. A substring match for "CR-4"
// passes against a report that named the wrong entry; it cannot tell CR-4
// emptied at mcpOAuth.<entry> from CR-4 emptied at mcpOAuth.<entry>.accessToken
// without reproducing the renderer's spacing -- two different switcher bugs --
// and it says nothing at all about which iteration stopped the run.
//
// Task 4's five reference doubles each exist to break ONE rule, and the whole of
// their evidence is that the failure names that rule, that kind and that path.
// A caller recovering this with errors.As gets the findings as findings and can
// say so. Without it the strongest available assertion is that something went
// wrong, which is satisfied by a harness that broke.
//
// # Both fields are safe to print
//
// The iteration is an index and a Finding has no field able to hold a value, so
// there is nothing here that could carry a credential into a log (I-17).
type invarianceDamage struct {
	// Iteration is the zero-based index of the switch whose after document was
	// damaged. R8.2 asks the LOOP for it because an implementation cannot
	// supply it: a switcher writes the same file at iteration 0 and at
	// iteration 37 and cannot say which of a hundred it was.
	Iteration int

	// Report is the comparison's own verdict, kept whole rather than
	// summarised. A summary drops findings the reader needs and drifts from
	// Report.String the first time a rule is added.
	Report credential.Report
}

// Error renders the damaged verdict: the iteration index together with the full
// rendered report (R8.2).
//
// Character for character what the construction site produced before this type
// existed. The properties sub-task 3.3 pins are properties of this TEXT -- the
// index is in it, the damaged header is in it, the healthy verdict is not, and
// the whole of it stays inside invarianceMaxErrorChars -- and a typed error that
// quietly reworded it would break a promise nobody had asked to change.
func (e *invarianceDamage) Error() string {
	return fmt.Sprintf("iteration %d: the live file did not come through the switch intact:\n%s",
		e.Iteration, e.Report)
}

// invarianceCount settles how many iterations to perform (R8.1).
//
// Zero takes the flag, so a caller that says nothing gets the hundred ROADMAP
// 0.1.2 names and a caller debugging can shorten the run from the command
// line. Anything that resolves to less than one is refused, and the refusal
// names the count: a loop that performed nothing and returned nil is the
// vacuous pass this whole story exists to rule out, because from the outside
// it is indistinguishable from a hundred healthy switches.
//
// The check is on the RESOLVED count and not on what the caller passed, which
// closes the same door from the flag's side: -kyomei.switches=0 would
// otherwise be a way to turn the gate off without changing a line of code.
func invarianceCount(opts invarianceOptions) (int, error) {
	switches := opts.Switches
	source := "the count the caller supplied"

	if switches == 0 {
		switches = *invarianceSwitches
		source = "-" + invarianceSwitchesFlagName
	}

	if switches < 1 {
		return 0, fmt.Errorf("%s asks for %d switch operations and a run performs at least one. "+
			"Nothing has been read or written: a run that performed nothing and reported success "+
			"cannot be told apart, from the outside, from a hundred healthy switches", source, switches)
	}

	return switches, nil
}

// invarianceRunAccounts settles the accounts one run alternates between
// (R8.1).
//
// Fewer than two is refused rather than run, and the reason is a
// misdiagnosis rather than a crash. With one account every iteration asks for
// the block the file already holds, so CR-1's unswitched clause fires from
// iteration 1 onwards and the run reports damage -- blaming a switcher that
// did exactly what it was told. An empty list would divide by zero one line
// later, which is at least loud; a single account is the quiet one.
func invarianceRunAccounts(opts invarianceOptions) ([]json.RawMessage, error) {
	accounts := opts.Accounts

	// nil and not len == 0: a caller that handed over an empty slice made a
	// mistake, and answering it with the defaults would hide the mistake
	// rather than report it.
	if accounts == nil {
		built, err := invarianceDefaultAccounts()
		if err != nil {
			return nil, err
		}

		accounts = built
	}

	if len(accounts) < 2 {
		return nil, fmt.Errorf("the run was given %d account(s) to alternate between and R8.1 alternates "+
			"between two distinct ones. With one, every iteration asks for the account the file "+
			"already holds, and the account-block rule reports a correct switcher as having done "+
			"nothing", len(accounts))
	}

	return accounts, nil
}

// invarianceAccounts returns the two alternating account blocks (R8.1),
// materialised from invarianceAccountSeeds so that every token differs between
// them.
//
// It takes *testing.T and the run does not, and the split is the same one the
// sandbox and the guard make: a test asking for the accounts cannot usefully
// continue without them, so a failure here is a broken harness. The run's own
// failures are findings, and findings are returned.
func invarianceAccounts(t *testing.T) []json.RawMessage {
	t.Helper()

	accounts, err := invarianceDefaultAccounts()
	if err != nil {
		t.Fatalf("building the two alternating accounts failed: %v. Every iteration of the loop asks "+
			"for one of them, so there is no run to make without them", err)
	}

	return accounts
}

// invarianceDefaultAccounts builds those two blocks without a *testing.T, so
// that invarianceRun can reach them too.
//
// Each is the claudeAiOauth block lifted out of a whole materialised fixture
// rather than assembled here. That keeps one definition of what an account
// block IS -- the same seven fields, widths and openings the live file carries
// -- and it is what makes CR-1's comparison meaningful: the rule judges the
// file's after block against this value, so a block missing a field the file
// carries would report every successful switch as damage, and one carrying an
// extra field would teach the gate a shape the real file has never had.
//
// The bytes are never logged, only counted (I-17).
func invarianceDefaultAccounts() ([]json.RawMessage, error) {
	accounts := make([]json.RawMessage, 0, len(invarianceAccountSeeds))

	for _, seed := range invarianceAccountSeeds {
		raw, err := invarianceMaterialise(invarianceDefaultFixture, seed)
		if err != nil {
			return nil, err
		}

		var top map[string]json.RawMessage
		if err := json.Unmarshal(raw, &top); err != nil {
			return nil, fmt.Errorf("decoding the %d bytes materialised from the seed %q: %w",
				len(raw), seed, err)
		}

		block, ok := top[invarianceAccountKey]
		if !ok {
			return nil, fmt.Errorf("the fixture %s materialised from the seed %q carries no %s block, "+
				"so there is no account for an iteration to ask for",
				invarianceDefaultFixture, seed, invarianceAccountKey)
		}

		accounts = append(accounts, block)
	}

	return accounts, nil
}

// invarianceEstablish writes the live file the run starts from (R8.4).
//
// The run materialises it rather than trusting whatever the sandbox left,
// which is what makes Fixture and Seed observable: a run that ignored both
// would still begin from a perfectly good credential file, and the two
// assertions that vary them would be the only ones that could ever notice.
//
// It overwrites. The first iteration reads what lands here, so a stale file
// from an earlier run in the same directory would be the document R8.4 is
// about -- and nobody would be told.
func invarianceEstablish(dir string, opts invarianceOptions) error {
	fixture := opts.Fixture
	if fixture == "" {
		fixture = invarianceDefaultFixture
	}

	raw, err := invarianceMaterialise(fixture, invarianceSeed(opts))
	if err != nil {
		return err
	}

	path, err := invarianceLivePath(dir)
	if err != nil {
		return err
	}

	// 0o600, matching the file this one stands in for, for the reason the
	// sandbox's own first write uses it: a fixture laxer than the real thing
	// teaches the harness the wrong permissions.
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("writing the %d-byte live file %s the run starts from: %w", len(raw), path, err)
	}

	return nil
}

// invarianceSeed settles the seed one run materialises AND renews from (R8.4,
// R8.6). Empty means the sandbox's own fixed seed.
//
// One resolution consulted by both, rather than each defaulting for itself.
// Two places that fall back separately are two places a later edit can move
// apart, and a run whose renewals came from a different seed than its starting
// file would still look perfectly reproducible -- right up to the point where
// somebody changed the seed and half the document ignored them.
func invarianceSeed(opts invarianceOptions) string {
	if opts.Seed == "" {
		return invarianceSandboxSeed
	}

	return opts.Seed
}

// invarianceReadDocument reads the live file and parses it.
//
// A file that will not parse comes back as an error and never as a verdict,
// which is the third failure the loop keeps apart from the other two. Calling
// it healthy would report health nobody verified -- every comparison rule was
// skipped -- and calling it damage would send somebody hunting a comparator
// bug that is not there, while what actually happened is that a writer left a
// half-written file behind.
//
// The error names the path and the byte count and never the bytes: they are a
// credential file, and a truncated one is a fragment of a token (I-17).
func invarianceReadDocument(dir string) (credential.Document, error) {
	path, err := invarianceLivePath(dir)
	if err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	doc, err := credential.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing the %d bytes at %s: %w", len(raw), path, err)
	}

	return doc, nil
}

// invarianceLivePath resolves the live credential file inside dir, through the
// guard.
//
// Called at every access rather than once per run, for the reason the
// instruments call theirs at every access: a resolved path that is remembered
// is a path that stopped being checked, and the guard exists precisely for the
// case where a component of it becomes a symlink while the harness is running.
func invarianceLivePath(dir string) (string, error) {
	path, err := invarianceResolveInside(dir, filepath.Join(dir, invarianceCredentialPath))
	if err != nil {
		return "", fmt.Errorf("the run resolving the live file inside %s: %w", dir, err)
	}

	return path, nil
}

// invarianceMaterialise renders one committed template at a seed, without a
// *testing.T.
//
// materialise itself is reused exactly as it stands -- it is already pure and
// already returns an error -- and so is templateGlob, so the directory the
// templates live in is spelled once for the whole module. Only the reading
// step is written again here, and only because materialiseReadTemplate takes a
// *testing.T that the run has not got and must not have.
//
// Nothing is written. The result goes to invarianceEstablish, which puts it
// under t.TempDir() and nowhere else: a rendered credential left in the
// working tree fails `gitleaks detect --no-git` for everybody until somebody
// deletes it (R10.4).
func invarianceMaterialise(fixture, seed string) ([]byte, error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("resolving the module root, where the fixture %s is read from: %w", fixture, err)
	}

	path := filepath.Join(root, filepath.Dir(filepath.FromSlash(templateGlob)), fixture)

	template, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the fixture %s: %w", path, err)
	}

	raw, err := materialise(template, seed)
	if err != nil {
		return nil, fmt.Errorf("materialising the %d bytes of %s from the seed %q: %w",
			len(template), path, seed, err)
	}

	return raw, nil
}

// ---------------------------------------------------------------------------
// R8.3, R8.6 -- the sanctioned renewal the fifth step applies
// ---------------------------------------------------------------------------
//
// A real credential file is not still between two switches. Every MCP server
// renews its own tokens on its own schedule, so the document iteration i+1
// reads is never byte-identical to the one iteration i wrote -- and I-1 calls
// that health: same keys, different values.
//
// invarianceRotate is that noise, made deliberate:
//
//	invarianceRenew(dir, seed, i)  -- the one step that touches the live file
//	invarianceRotate(raw, seed, i) -- bytes in, bytes out, and nothing else
//
// The split is the point. Everything that decides WHAT a renewal is stays pure
// in (raw, seed, iteration) -- no file, no clock, no randomness, and no write
// through the slice it was handed -- so a failing hundred-iteration run can be
// reproduced from a seed and an index rather than from the machine it ran on.
// R8.6 is exactly that promise, and a value read off a clock breaks it while
// still passing every determinism check two calls a microsecond apart can make.
//
// "Authorized" is design C7's own definition: the entry carries a NON-EMPTY
// refreshToken. An entry holding accessToken "" with no refreshToken, expiresAt
// or scope was registered and never authorized; testdata/README.md records that
// as HEALTHY, and the renewal must leave it exactly as it found it. An injector
// that helpfully filled the missing fields in would uniformise the one fixture
// carrying this machine's real shape, and a validator trained on the result
// rejects the real file on sight.
//
// The three field names below are spelled here rather than read out of the
// assertions' own lists, for the reason invarianceEqualJSON does not call
// credential.equalJSON: a test that took the injector's own idea of which
// fields a renewal replaces would agree with it about anything, including about
// being wrong. Two independent statements that have to agree is what makes the
// assertion an assertion.
//
// Nothing here logs, prints or returns a credential value. Entry keys, field
// names, widths, counts, seeds and iteration indices only (I-17).

const (
	// invarianceMCPKey is the top-level block a renewal moves, and the only one
	// it may. claudeAiOauth is CR-1's to judge against the account that was
	// REQUESTED, so a rotated account block would read as a mistargeted switch
	// and the harness would report damage against a switcher that did its job.
	invarianceMCPKey = "mcpOAuth"

	// invarianceRenewalAccessKey and invarianceRenewalRefreshKey are the two
	// fields one sanctioned renewal replaces. Two, and not every string on the
	// entry: serverName, serverUrl, clientId, redirectUri and scope are not
	// secrets and no MCP server rotates them, so rewriting one would be
	// inventing a renewal the real file never produces.
	invarianceRenewalAccessKey  = "accessToken"
	invarianceRenewalRefreshKey = "refreshToken"

	// invarianceRenewalExpiryKey is the expiry every renewal advances. It stays
	// a JSON number: testdata/README.md keeps every timestamp a literal number
	// and says the materialiser is free to recompute one as long as it stays
	// one.
	invarianceRenewalExpiryKey = "expiresAt"
)

// invarianceRenewalFields are those two token fields, in the order their
// derivation names are built in.
var invarianceRenewalFields = []string{invarianceRenewalAccessKey, invarianceRenewalRefreshKey}

const (
	// invarianceRenewalLifetime is how far one renewal pushes an entry's
	// expiry, in the milliseconds the measured file counts timestamps in: one
	// hour, which is the interval I-1 records MCP tokens renewing themselves
	// at.
	//
	// A fixed increment ADDED to whatever the document carries, never a value
	// computed here and never one read off a clock. internal/credential is
	// asserted to consult neither a clock nor randomness and the harness holds
	// the same line: a run whose values depend on when it ran cannot reproduce
	// its own failure, and "it passed yesterday" stops being evidence.
	invarianceRenewalLifetime = 3_600_000

	// invarianceRenewalNamespace opens every derivation name. It keeps a
	// renewed token clear of anything the materialiser rendered from a
	// placeholder name at the same seed -- two values derived from one chain
	// would be one value wearing two names.
	invarianceRenewalNamespace = "invariance-renewal"
)

// invarianceRenew applies one sanctioned renewal to the live file: the fifth
// step of every iteration (R8.3).
//
// The file is read again rather than renewed out of the after document the
// comparison has just judged, for the reason the iteration's two reads are two
// reads: what the next iteration meets is the FILE, and a renewal folded into a
// document the harness was already carrying would write back bytes nobody
// measured.
//
// Every access goes through the guard, and the path is resolved for the write
// as well as for the read rather than remembered between them. That is the same
// rule the instruments follow: a resolved path that is remembered is a path
// that stopped being checked, and a component of it turning into a symlink
// between the two is precisely what the guard exists for.
func invarianceRenew(dir, seed string, i int) error {
	readPath, err := invarianceLivePath(dir)
	if err != nil {
		return err
	}

	raw, err := os.ReadFile(readPath)
	if err != nil {
		return fmt.Errorf("reading %s to renew it: %w", readPath, err)
	}

	renewed, err := invarianceRotate(raw, seed, i)
	if err != nil {
		return err
	}

	writePath, err := invarianceLivePath(dir)
	if err != nil {
		return err
	}

	// 0o600, matching the file this one stands in for, for the reason the run's
	// establishing write uses it: a fixture laxer than the real thing teaches
	// the harness the wrong permissions.
	if err := os.WriteFile(writePath, renewed, 0o600); err != nil {
		return fmt.Errorf("writing the %d-byte renewed live file %s: %w", len(renewed), writePath, err)
	}

	return nil
}

// invarianceRotate applies a sanctioned MCP renewal to a credential document:
// every AUTHORIZED entry gets a fresh accessToken and refreshToken of the
// measured 82-character width and an advanced expiresAt. Key sets are untouched
// and unauthorized entries come out byte-identical.
//
// Pure and deterministic in (raw, seed, iteration).
//
// Everything it does not renew is written back as the json.RawMessage it was
// read as, and an entry it did not renew is never decoded and re-marshalled.
// Re-encoding through map[string]json.RawMessage legitimately drops the
// template's indentation -- but the key order the entry was written in, the
// exact text of every number and every character of every string all survive,
// and each of those is a document the real file never produced.
//
// A document it cannot read comes back as an error and NEVER as bytes: the loop
// keeps "the file would not parse" apart from "the comparison found damage",
// and a caller that checked the bytes rather than the error would write an
// empty document straight over the live file. The refusal names paths and
// counts and never any of what it was reading (I-17).
func invarianceRotate(raw []byte, seed string, iteration int) ([]byte, error) {
	top, err := invarianceRotateObject("the document", raw)
	if err != nil {
		return nil, err
	}

	block, carried := top[invarianceMCPKey]
	if !carried {
		return nil, fmt.Errorf("the renewal read %d bytes carrying no %s block at all. There is nothing "+
			"there to renew, and a renewal that moved nothing would put no noise into the loop -- which "+
			"is the vacuous pass in its most expensive form, because a comparator that false-positives "+
			"on a renewed token would then survive every iteration of it", len(raw), invarianceMCPKey)
	}

	servers, err := invarianceRotateObject(invarianceMCPKey, block)
	if err != nil {
		return nil, err
	}

	if len(servers) == 0 {
		return nil, fmt.Errorf("the renewal read a %s block of %d bytes holding no server entries, so "+
			"every iteration after this one would compare a document nothing had touched",
			invarianceMCPKey, len(block))
	}

	renewed, err := invarianceRotateServers(servers, seed, iteration)
	if err != nil {
		return nil, err
	}

	rewritten, err := json.Marshal(renewed)
	if err != nil {
		return nil, fmt.Errorf("the renewal encoding the %s block back with its %d entries: %w",
			invarianceMCPKey, len(renewed), err)
	}

	top[invarianceMCPKey] = rewritten

	out, err := json.Marshal(top)
	if err != nil {
		return nil, fmt.Errorf("the renewal encoding the document back with its %d top-level keys: %w",
			len(top), err)
	}

	return out, nil
}

// invarianceRotateServers renews the entries of one mcpOAuth block, returning a
// block with every key the old one had.
//
// The walk is over SORTED keys, and that is reproducibility rather than
// tidiness: only the first failure is returned, Go randomises map iteration
// deliberately, and a refusal that named a different entry on every run would
// describe a document nobody could go back to.
func invarianceRotateServers(servers map[string]json.RawMessage, seed string, iteration int) (map[string]json.RawMessage, error) {
	keys := make([]string, 0, len(servers))
	for key := range servers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	renewed := make(map[string]json.RawMessage, len(servers))

	for _, key := range keys {
		entry, err := invarianceRotateEntry(key, servers[key], seed, iteration)
		if err != nil {
			return nil, err
		}

		renewed[key] = entry
	}

	return renewed, nil
}

// invarianceRotateEntry renews one server entry, or hands back the exact bytes
// it was given.
//
// The bytes, and not an entry decoded and written out again. An entry that was
// registered and never authorized is healthy and must survive byte for byte:
// re-encoding one would reorder its keys, re-render its numbers and re-escape
// its strings, and the file that came out would still be a perfectly valid
// credential file -- which is what makes that the quiet bug rather than the
// loud one.
func invarianceRotateEntry(key string, entry json.RawMessage, seed string, iteration int) (json.RawMessage, error) {
	path := invarianceEntryPath(key)

	fields, err := invarianceRotateObject(path, entry)
	if err != nil {
		return nil, err
	}

	if !invarianceRenewable(fields) {
		return entry, nil
	}

	for _, field := range invarianceRenewalFields {
		// REPLACED, never added. A field the entry does not carry is one this
		// document has never described, and writing it in would change the
		// entry's key set -- which is CR-4's R4.2 damage, reported against a
		// switcher that did nothing wrong. A renewal renews what is there.
		if _, held := fields[field]; !held {
			continue
		}

		value, err := json.Marshal(invarianceRenewedValue(seed, key, field, iteration))
		if err != nil {
			return nil, fmt.Errorf("the renewal encoding a %d-character value for %s.%s: %w",
				materialiseWantMCPWidth, path, field, err)
		}

		fields[field] = value
	}

	if err := invarianceAdvanceExpiry(path, fields); err != nil {
		return nil, err
	}

	out, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("the renewal encoding the %d fields of %s: %w", len(fields), path, err)
	}

	return out, nil
}

// invarianceRenewable reports whether an entry has ever completed its OAuth
// flow, by design C7's own test: a non-empty refreshToken.
//
// TrimSpace, and the same question the comparator asks on both sides of a
// transition: a token blanked to a single space is empty by what is being asked
// here however non-empty it is by len, and the entry holding it needs a browser
// round trip rather than a renewal.
//
// A refreshToken that is not a JSON string at all reads as unauthorized, so the
// entry is left exactly as it arrived. An entry the injector cannot read is one
// it must not rewrite: whatever is wrong with it, the comparison is what should
// be describing it.
func invarianceRenewable(fields map[string]json.RawMessage) bool {
	raw, carried := fields[invarianceRenewalRefreshKey]
	if !carried {
		return false
	}

	var token string
	if err := json.Unmarshal(raw, &token); err != nil {
		return false
	}

	return strings.TrimSpace(token) != ""
}

// invarianceAdvanceExpiry pushes one entry's expiry forward by a fixed
// increment, read out of the document and written back as a JSON number.
//
// ADVANCED, never stamped. A probe can plant an absurd expiry and watch where
// the renewal lands: advancing what it was handed lands one increment past the
// probe, while a clock -- or a constant lifted out of the fixture -- lands
// twelve orders of magnitude away. That is the only test that separates the two,
// because determinism alone cannot: two calls a microsecond apart read the same
// millisecond and agree.
//
// An entry carrying no expiry is left without one. Adding a field the document
// did not describe is CR-4's R4.2 damage, and it would be reported against a
// switcher that did nothing wrong.
//
// An expiry it cannot advance is refused rather than advanced anyway. The
// increment is fixed and int64 wraps without saying so, so the entries within
// one lifetime of the ceiling have no honest answer but an error -- see the
// bound below, and where it sits.
func invarianceAdvanceExpiry(path string, fields map[string]json.RawMessage) error {
	raw, carried := fields[invarianceRenewalExpiryKey]
	if !carried {
		return nil
	}

	where := path + "." + invarianceRenewalExpiryKey

	// A JSON string of digits is refused rather than converted. encoding/json
	// would happily read "1000" into a json.Number, and writing it back
	// unquoted would be the injector performing a shape change no MCP renewal
	// does -- and one CR-4 cannot see, since its value clause is a transition
	// OUT of a usable string and a number was never one.
	if len(raw) > 0 && raw[0] == '"' {
		return fmt.Errorf("the renewal found %s written as a JSON string of %d characters, want the "+
			"number testdata/README.md keeps every timestamp as", where, len(raw))
	}

	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return fmt.Errorf("the renewal reading %s as a JSON number out of %d characters: %w",
			where, len(raw), err)
	}

	was, err := number.Int64()
	if err != nil {
		return fmt.Errorf("the renewal reading %s as a whole number of milliseconds out of %d "+
			"characters: %w", where, len(raw), err)
	}

	// Bounded BEFORE the addition, and the order is the whole check: int64 wraps
	// silently, so a sum computed first is not a timestamp at all any more --
	// and formatting it, even into this error, would report a moment several
	// centuries before the epoch as though the entry carried it. Subtracting
	// from the ceiling asks the same question without ever performing the
	// addition that cannot be performed.
	//
	// An error rather than a clamp. A clamp would be the renewal quietly
	// choosing a timestamp nobody planted, and choosing it is exactly what this
	// step must not do: invarianceWithProbeExpiry plants an absurd expiry so the
	// no-clock assertion can watch where a renewal LANDS, and an advance that
	// stopped landing one increment on would answer that question with a
	// constant.
	if was > invarianceExpiryCeiling-invarianceRenewalLifetime {
		return fmt.Errorf("the renewal cannot advance %s: it stands within one %d-millisecond lifetime "+
			"of the largest value an int64 holds, so the advance would wrap to a negative timestamp "+
			"and be written back as a perfectly valid JSON number nobody planted", where,
			invarianceRenewalLifetime)
	}

	fields[invarianceRenewalExpiryKey] = json.RawMessage(fmt.Sprintf("%d", was+invarianceRenewalLifetime))

	return nil
}

// invarianceRenewedValue derives one renewed token: 82 alphabet characters off
// the materialiser's own SHA-256 chain (R6.3), at a name that varies by entry
// key, field AND iteration.
//
// All three, and each rules out a bug the other two leave standing. Ignore the
// entry key and seven servers share one token, so "which server got clobbered"
// stops being visible in a diff -- the same reason testdata/README.md numbers
// its placeholders. Ignore the field and a switcher that swapped an entry's two
// tokens would still be judged healthy. Ignore the iteration and the loop
// writes the same file a hundred times, so every iteration after the first
// compares a document identical to the one before it.
//
// The width is the measured 82 and deliberately NOT the 108 of the account
// tokens, and there is no opening at all: an MCP token is issued by the
// third-party server itself, not by Anthropic, and giving one an sk-ant-
// opening teaches a Stage 0 validator a rule the real file has never satisfied.
func invarianceRenewedValue(seed, key, field string, iteration int) string {
	return materialiseChars(seed, invarianceRenewalName(key, field, iteration), materialiseWantMCPWidth)
}

// invarianceRenewalName is the derivation name for one (entry, field,
// iteration).
//
// Every variable part is written behind its own length, for the reason
// materialiseStream length-prefixes the two strings it hashes: without it a
// server key ending in a digit and a field name beginning with one could
// concatenate alike, and two values that must differ would come off the same
// chain.
func invarianceRenewalName(key, field string, iteration int) string {
	return fmt.Sprintf("%s/%d/%d:%s/%d:%s",
		invarianceRenewalNamespace, iteration, len(key), key, len(field), field)
}

// invarianceEntryPath names one server entry the way every message in this file
// names it: the block, then the key the block actually holds it under.
//
// The key and never the entry's own serverName. That equality is inferred
// rather than measured (testdata/README.md), and a path built on it would name
// a server the walk did not visit.
func invarianceEntryPath(key string) string {
	return invarianceMCPKey + "[" + key + "]"
}

// invarianceRotateObject decodes one raw JSON value as an object, saying what it
// was reading and how much of it there was -- and never any of it.
//
// The byte count is the whole diagnostic on purpose. The bytes are a credential
// file, a truncated one is a fragment of a token, and this message travels out
// through the loop into a log somebody pastes into an issue (I-17).
func invarianceRotateObject(what string, raw json.RawMessage) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage

	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("the renewal reading %s as a JSON object out of %d bytes: %w",
			what, len(raw), err)
	}

	return obj, nil
}

// ---------------------------------------------------------------------------
// The instruments the loop's assertions drive, and the fixtures that read them
// ---------------------------------------------------------------------------
//
// Four switchers, written for sub-task 3.3's four scenarios and for nothing
// else: one that switches correctly and counts, one that refuses, one that
// damages a key, and one that leaves the file unparseable.
//
// NONE of them is one of Task 4's seven reference doubles, and the distinction
// is not a matter of naming. Those seven -- noop, wrongTarget, wholeFile,
// emptying, dropRefresh, keywise, keywiseRotating -- are the story's evidence:
// each is bound to a requirement and asserted to reach a NAMED rule at a NAMED
// path. These four are measuring equipment. They exist so that "the loop ran N
// times", "it stopped where the switcher refused" and "it stopped where the
// comparison found damage" can be observed at all, and every assertion above
// reads their counters rather than their verdicts. Growing one of them into a
// double would put Task 4's evidence in the section that tests the loop, where
// nobody looking for it would find it.
//
// The correct writer among them is deliberately the smallest thing that keeps a
// run healthy: it puts the requested block under claudeAiOauth and re-encodes
// every other key exactly as it read it. It is NOT a switch implementation --
// ROADMAP 0.8 writes that one, atomically and under three locks -- and it takes
// no lock, keeps no backup and survives no crash. Task 4's keywise double is
// where a correct writer becomes evidence; here it is only the thing that lets
// the loop reach iteration two.
//
// Every file access goes through invarianceResolveInside, with no exception for
// the instruments themselves: the guard has no value if the code that writes a
// hundred times may skip it.
//
// Nothing here prints a credential. Each instrument keeps the bytes it read so
// that an assertion can measure the file the loop STARTED from -- R8.4 is a
// claim about that document -- and every error it returns names a path, a count
// or a key.

const (
	// invarianceAccountKey is the top-level key the account block lives under,
	// and the one key a correct switch replaces.
	invarianceAccountKey = "claudeAiOauth"

	// invarianceOrganizationKey is the key the damaging instrument drops. It is
	// chosen because it is the plainest possible loss -- one top-level string,
	// judged by CR-2 alone -- so a failing assertion names one finding rather
	// than a handful that have to be read apart.
	invarianceOrganizationKey = "organizationUuid"
)

// invarianceTruncatedJSON is what the corrupting instrument leaves behind: an
// object that opens and never closes, which is what a writer interrupted
// mid-write leaves on disk.
//
// It carries no value of its own on purpose. The file it replaces held tokens,
// and a fixture that put another one there would be a credential-shaped literal
// committed to this repository -- exactly what the secret scan reads the tree
// for.
const invarianceTruncatedJSON = `{"claudeAiOauth":`

// errInvarianceInstrumentRefused is the error the refusing instrument returns.
//
// It is a sentinel so that R7.2's assertion can be errors.Is rather than a
// substring match, and it names neither an iteration nor a type: if it did, the
// harness could pass the "the error names the implementation and the index"
// assertions by forwarding the instrument's own text, and the two facts the
// LOOP has to supply would be pinned by nothing.
var errInvarianceInstrumentRefused = errors.New("invariance: the instrument was asked to refuse this switch")

// invarianceCounter is the correct writer, and the base every other instrument
// is built from. It records one entry per call -- the target it was handed and
// the live file as it stood at that moment -- and then performs the switch.
//
// The recording is what makes the assertions above possible at all. A loop can
// be watched from the outside only through the seam it drives: the count says
// how many iterations ran, the targets say which account each asked for, and
// the first recorded file is the document R8.4 is about.
//
// No mutex, and that is a statement rather than an oversight: the loop is
// sequential by construction -- iteration i+1 compares the file iteration i
// left -- so a concurrent switcher would be a harness bug, and -race reports it
// here rather than hiding it behind a lock.
type invarianceCounter struct {
	// dir is the sandbox the live file lives in. An instrument is handed it
	// when it is built, because Switch is told the account and never the
	// location -- see the seam's own comment on why that stays open until 0.8.
	dir string

	// targets holds one clone per call, in call order. Cloned rather than
	// retained: the loop is free to reuse the slice it hands over, and an
	// assertion comparing a slice the loop later overwrote would be reading the
	// last iteration's account for every one of them.
	targets []json.RawMessage

	// seen holds the live file as each call found it. Kept in memory and never
	// logged (I-17).
	seen [][]byte

	// ctxProblems counts the calls that arrived without a usable context. R7.1
	// puts a context in the seam so 0.4.2 can bound the lock wait with it, and
	// a loop passing nil -- or a context already cancelled -- would leave that
	// deadline with nothing to carry it.
	ctxProblems int
}

// Switch performs the switch the loop asked for: the requested block under
// claudeAiOauth, every other key exactly as it was read.
func (c *invarianceCounter) Switch(ctx context.Context, target json.RawMessage) error {
	before, err := c.record(ctx, target)
	if err != nil {
		return err
	}

	return c.writeAccount(before, target)
}

// calls is how many times the instrument was asked to switch.
func (c *invarianceCounter) calls() int {
	return len(c.targets)
}

// startedFrom is the live file as the FIRST call found it -- the document R8.4
// is a claim about.
//
// It fails the test when there was no call at all, rather than returning
// nothing: an empty answer would let "the loop started from the measured split"
// pass against a loop that never ran.
func (c *invarianceCounter) startedFrom(t *testing.T) []byte {
	t.Helper()

	if len(c.seen) == 0 {
		t.Fatalf("the switcher was never called, so there is no starting file to judge. R8.4 is about "+
			"the document the first iteration compared, and a run of %d calls compared nothing", c.calls())
	}

	return c.seen[0]
}

// record notes one call and hands back the live file as it stands. Every
// instrument calls it first, so the count and the alternation are recorded
// whether the call goes on to succeed, refuse or damage.
func (c *invarianceCounter) record(ctx context.Context, target json.RawMessage) ([]byte, error) {
	// ctx == nil first: calling Err on a nil interface panics, and a panic here
	// would be reported as a broken harness rather than as the missing context
	// it actually is.
	if ctx == nil || ctx.Err() != nil {
		c.ctxProblems++
	}

	raw, err := c.read()
	if err != nil {
		return nil, err
	}

	c.targets = append(c.targets, bytes.Clone(target))
	c.seen = append(c.seen, raw)

	return raw, nil
}

// writeAccount puts target under claudeAiOauth and writes every other key back
// exactly as it arrived.
//
// Re-encoding the top level is safe here for the reason equalJSON exists: the
// comparison is canonical, so key order and indentation are not damage. What
// would be damage is dropping a key, and nothing here decodes below the top
// level -- every other value is written back as the bytes it was read as.
func (c *invarianceCounter) writeAccount(before []byte, target json.RawMessage) error {
	top, err := c.decode(before)
	if err != nil {
		return err
	}

	top[invarianceAccountKey] = target

	return c.encode(top)
}

// decode reads the live file's top level, keeping every value's exact bytes.
func (c *invarianceCounter) decode(raw []byte) (map[string]json.RawMessage, error) {
	var top map[string]json.RawMessage

	if err := json.Unmarshal(raw, &top); err != nil {
		// The byte count and nothing else: the bytes are a credential file.
		return nil, fmt.Errorf("the instrument decoding the %d bytes it read from %s: %w",
			len(raw), c.dir, err)
	}

	return top, nil
}

// encode writes a top level back to the live file.
func (c *invarianceCounter) encode(top map[string]json.RawMessage) error {
	out, err := json.Marshal(top)
	if err != nil {
		return fmt.Errorf("the instrument encoding %d keys: %w", len(top), err)
	}

	return c.write(out)
}

// read returns the live file's bytes, through the guard.
func (c *invarianceCounter) read() ([]byte, error) {
	path, err := c.path()
	if err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("the instrument reading the live file %s: %w", path, err)
	}

	return raw, nil
}

// write replaces the live file, through the guard, at the permissions the real
// file carries.
func (c *invarianceCounter) write(raw []byte) error {
	path, err := c.path()
	if err != nil {
		return err
	}

	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("the instrument writing %d bytes to %s: %w", len(raw), path, err)
	}

	return nil
}

// path resolves the live file through invarianceResolveInside. The instruments
// go through the guard for the same reason the sandbox's own first write does:
// a rule with an exception for the code that writes a hundred times is not a
// rule.
func (c *invarianceCounter) path() (string, error) {
	path, err := invarianceResolveInside(c.dir, filepath.Join(c.dir, invarianceCredentialPath))
	if err != nil {
		return "", fmt.Errorf("the instrument resolving the live file inside %s: %w", c.dir, err)
	}

	return path, nil
}

// invarianceFailer refuses the switch at one chosen call and switches correctly
// at every other (R7.2).
//
// It leaves the file untouched when it refuses, which is what a real failed
// switch looks like and what makes the assertion sharp: a harness that swallowed
// the error and compared anyway would find the account unswitched and report
// DAMAGE, so "the error is not a damage verdict" catches the swallow as well as
// the wording.
type invarianceFailer struct {
	invarianceCounter

	// at is the zero-based call the refusal happens on.
	at int
}

func (f *invarianceFailer) Switch(ctx context.Context, target json.RawMessage) error {
	before, err := f.record(ctx, target)
	if err != nil {
		return err
	}

	if f.calls()-1 == f.at {
		return errInvarianceInstrumentRefused
	}

	return f.writeAccount(before, target)
}

// invarianceDamager switches correctly and, at one chosen call, also drops the
// organization identifier (R8.2).
//
// One top-level key and not a whole-file rewrite: the damage has to be
// unambiguous, so that "the report names CR-2 at organizationUuid" is an
// assertion about the loop stopping at the right iteration rather than a reading
// exercise over a handful of findings.
type invarianceDamager struct {
	invarianceCounter

	// at is the zero-based call the damage happens on.
	at int
}

func (d *invarianceDamager) Switch(ctx context.Context, target json.RawMessage) error {
	before, err := d.record(ctx, target)
	if err != nil {
		return err
	}

	if d.calls()-1 != d.at {
		return d.writeAccount(before, target)
	}

	top, err := d.decode(before)
	if err != nil {
		return err
	}

	// The switch itself still happens, so the only finding is the lost key. A
	// no-op that also dropped a key would report two, and an assertion about
	// either would pass while the other was broken.
	top[invarianceAccountKey] = target
	delete(top, invarianceOrganizationKey)

	return d.encode(top)
}

// invarianceCorrupter switches correctly and, at one chosen call, leaves a file
// that will not parse.
//
// It reports no error of its own, deliberately: the switch "succeeded", and the
// only way to learn otherwise is to read the file back. That is the whole reason
// Switch returns no document -- a writer judged on its own account of its work
// would be judged healthy here.
type invarianceCorrupter struct {
	invarianceCounter

	// at is the zero-based call the file is truncated on.
	at int
}

func (c *invarianceCorrupter) Switch(ctx context.Context, target json.RawMessage) error {
	before, err := c.record(ctx, target)
	if err != nil {
		return err
	}

	if c.calls()-1 == c.at {
		return c.write([]byte(invarianceTruncatedJSON))
	}

	return c.writeAccount(before, target)
}

// invarianceRunCounted builds a sandbox, drives one healthy run through the
// counting instrument and returns it for inspection.
//
// The run is asserted to succeed here rather than at every call site, because a
// counting instrument that writes the requested block and touches nothing else
// gives a healthy comparator nothing to report: a failure means the loop or the
// comparator is wrong, not the assertion the caller was about to make.
func invarianceRunCounted(t *testing.T, opts invarianceOptions) *invarianceCounter {
	t.Helper()

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	counter := &invarianceCounter{dir: dir}

	if err := invarianceRun(dir, counter, opts); err != nil {
		t.Fatalf("the run failed: %v. The counting instrument writes the requested account block under "+
			"%s and re-encodes every other key as it read it, so a healthy comparator has nothing to "+
			"report -- this failure is the loop's or the comparator's", err, invarianceAccountKey)
	}

	if counter.ctxProblems != 0 {
		t.Errorf("%d of the %d calls arrived without a usable context. R7.1 puts a context in the seam "+
			"because ROADMAP 0.4.2 bounds the lock wait with it, and a nil or already-cancelled one "+
			"leaves that deadline with nothing to travel on", counter.ctxProblems, counter.calls())
	}

	return counter
}

// invarianceRequireAccounts returns the two alternating accounts, failing when
// there are not exactly two.
//
// The count is checked here rather than in each test, because every assertion
// about alternation indexes accounts[i%2] and a single-account list would turn
// them all into assertions about one account compared with itself.
func invarianceRequireAccounts(t *testing.T) []json.RawMessage {
	t.Helper()

	accounts := invarianceAccounts(t)

	if len(accounts) != 2 {
		t.Fatalf("the harness alternates between %d accounts, want exactly 2. R8.1 is 'alternating "+
			"between two distinct accounts': with one, every iteration asks for the account the file "+
			"already holds and CR-1's unswitched clause fires on a correct switcher", len(accounts))
	}

	return accounts
}

// invarianceCheckAlternation asserts each call was handed accounts[i%2].
//
// Both halves matter and each alone is satisfied by a bug: a run that alternated
// between two accounts nobody asked for would pass a parity check, and a run
// that handed over account A every time would pass a membership check.
func invarianceCheckAlternation(t *testing.T, targets, accounts []json.RawMessage) {
	t.Helper()

	for i, target := range targets {
		want := i % 2

		if invarianceEqualJSON(t, fmt.Sprintf("iteration %d's target", i), target, accounts[want]) {
			continue
		}

		got := "an account that is neither of the two"
		if invarianceEqualJSON(t, fmt.Sprintf("iteration %d's target", i), target, accounts[1-want]) {
			got = invarianceAccountLabel(1 - want)
		}

		t.Errorf("iteration %d was handed %s, want %s. R8.1 alternates between two DISTINCT accounts: "+
			"a loop that asks for the same one twice running leaves CR-1's unswitched clause nothing "+
			"to catch, because the file already holds what was requested",
			i, got, invarianceAccountLabel(want))
	}
}

// invarianceCheckSplit asserts a credential file carries the three top-level
// keys, seven mcpOAuth entries, and the expected authorized/registered split.
//
// The authorized count is taken from the entries themselves -- an entry is
// authorized when its accessToken holds something -- rather than from the
// fixture's declared contract, so this stays an assertion about the file the
// loop met.
func invarianceCheckSplit(t *testing.T, label string, raw []byte, wantAuthorized int) {
	t.Helper()

	top := templateObject(t, label, raw)
	templateRequireKeySet(t, label, top, templateTopLevelKeys)

	keys, entries := materialiseMCPEntries(t, label, top)
	if len(keys) != templateMCPServerCount {
		t.Fatalf("%s has %d mcpOAuth entries, want %d. Seven is what makes whole-file replacement "+
			"visible; a narrower file hides the damage I-1 describes", label, len(keys), templateMCPServerCount)
	}

	authorized := 0
	for _, key := range keys {
		access, ok := templateStringField(t, label+".mcpOAuth["+key+"]", entries[key], "accessToken")
		if !ok {
			t.Errorf("%s: mcpOAuth[%s] has no accessToken", label, key)
			continue
		}

		if access != "" {
			authorized++
		}
	}

	if authorized != wantAuthorized {
		t.Errorf("%s has %d authorized entries and %d registered-but-unauthorized, want %d and %d. R8.4 "+
			"names that split because a comparator trained on a uniformised file rejects the real one: "+
			"an entry registered and never authorized is shape-identical to one damaged in place",
			label, authorized, len(keys)-authorized, wantAuthorized, templateMCPServerCount-wantAuthorized)
	}
}

// invarianceMaxErrorChars is how long an error out of the loop may be before it
// stops being a report and starts being a copy of the file.
//
// A one-finding report is a header and a line -- a few hundred characters. The
// live file is ten thousand, and the failure this bounds is the well-meant
// "let me add the document for context", which hands the whole credential to
// whoever the log reaches. Generous by a factor of ten, because what is being
// ruled out is an order of magnitude and not a sentence.
const invarianceMaxErrorChars = 4096

// invarianceCheckNoCredential asserts an error message repeats nothing out of
// the documents it is about (I-17).
//
// Three checks, because a leak arrives in whichever shape the format verb chose:
//
//   - a credential OPENING in the text: a value was spliced in whole;
//   - a value out of one of the sources, which catches the tokens carrying no
//     opening at all -- the MCP ones are issued by the servers themselves;
//   - that same value as the DECIMAL BYTES behind it. json.RawMessage and
//     Document are []byte underneath, and %v renders those as `[123 34 ...]`,
//     which reads as noise and reconstructs as a token.
//
// The length bound above closes the same door from the other side: a message
// that carried the document in some fourth rendering nobody predicted cannot
// also be short.
//
// Nothing found is ever printed, only its width and which rendering it arrived
// in. A failure message that quoted the leak would copy it into the log that
// failure gets pasted from.
func invarianceCheckNoCredential(t *testing.T, what, msg string, sources ...[]byte) {
	t.Helper()

	if len(msg) > invarianceMaxErrorChars {
		t.Errorf("%s is %d characters long, over the %d a report of paths and counts needs. A message "+
			"that size is carrying a document rather than describing one, and the document is a "+
			"credential file", what, len(msg), invarianceMaxErrorChars)
	}

	for _, prefix := range templateCredentialPrefixes {
		if strings.Contains(msg, prefix) {
			t.Errorf("%s carries a %s value. A finding is metadata and never content (I-17): this text "+
				"ends up in a test log, and a test log ends up pasted into an issue", what, prefix)
		}
	}

	for i, source := range sources {
		for _, value := range invarianceCredentialValues(t, fmt.Sprintf("%s, source %d", what, i), source) {
			for _, form := range []struct{ how, text string }{
				{how: "as text", text: value},
				{how: "as the decimal bytes behind it", text: fmt.Sprintf("%v", []byte(value))},
			} {
				if strings.Contains(msg, form.text) {
					t.Errorf("%s repeats a %d-character value %s out of the document it is reporting on "+
						"(withheld here on purpose). Paths, key names and character counts locate the "+
						"damage; the value only hands over the account", what, len(value), form.how)
				}
			}
		}
	}
}

// invarianceCredentialValues returns every string inside a JSON document wide
// enough to be a credential, sorted.
//
// The threshold is the narrowest secret testdata/README.md measures -- the
// 40-character client secret -- and it is a threshold rather than a field list
// on purpose: a value nobody listed is exactly the one a leak escapes through.
// It also keeps the short literals out, which is what makes the checks that use
// it meaningful: subscriptionType holds "max", and asserting that "max" never
// appears in an error message would fail on ordinary prose.
//
// Bytes rather than runes for the width, which is safe here and only here: every
// value the materialiser produces comes out of an ASCII alphabet, so the two
// counts agree, and a threshold that erred would err towards checking MORE
// values.
func invarianceCredentialValues(t *testing.T, label string, raw []byte) []string {
	t.Helper()

	var found []string

	invarianceWalkStrings(invarianceDecode(t, label, raw), func(value string) {
		if len(value) >= materialiseWantSecretWidth {
			found = append(found, value)
		}
	})

	sort.Strings(found)

	return found
}

// invarianceWalkStrings visits every string VALUE inside a decoded JSON
// document, at any depth.
//
// Keys are not visited, and the difference is the point: a key is a name this
// project prints in paths, and a value is what it never prints. Walking both
// would make every path assertion in the file look like a leak.
func invarianceWalkStrings(value any, visit func(string)) {
	switch typed := value.(type) {
	case string:
		visit(typed)

	case []any:
		for _, item := range typed {
			invarianceWalkStrings(item, visit)
		}

	case map[string]any:
		// Ranged directly: map order is randomised, and every caller sorts what
		// it collects before it reads it.
		for _, item := range typed {
			invarianceWalkStrings(item, visit)
		}
	}
}

// invarianceEqualJSON reports whether two raw JSON values are the same value,
// however each was written down.
//
// The test's own comparison rather than the comparator's, and deliberately so:
// credential.equalJSON is unexported, and a test that judged the loop with the
// same function the loop is judged BY would agree with it about anything --
// including about being wrong.
//
// Canonical, for the reason the package's own is: the loop hands the account
// block to a writer that re-encodes it, so a byte comparison would report every
// correct implementation as a mistargeted switch.
func invarianceEqualJSON(t *testing.T, label string, a, b json.RawMessage) bool {
	t.Helper()

	return reflect.DeepEqual(
		invarianceDecode(t, label+", left", a),
		invarianceDecode(t, label+", right", b),
	)
}

// invarianceDecode decodes one raw JSON value for comparison. A value that will
// not decode fails the test rather than comparing as unequal: the tests here are
// about which account was requested, and "it was not JSON at all" is a broken
// harness that must not read as a wrong account.
//
// The bytes are never printed, only counted (I-17).
func invarianceDecode(t *testing.T, label string, raw json.RawMessage) any {
	t.Helper()

	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%s is not a JSON value this test can compare (%d bytes): %v", label, len(raw), err)
	}

	return value
}

// invarianceAccountLabel names an account for a failure message: "account A",
// "account B".
func invarianceAccountLabel(index int) string {
	return "account " + invarianceAccountName(index)
}

// invarianceAccountName is an account's letter. Letters and not indices, because
// every requirement, comment and commit message in this story calls them A and
// B, and a message reading "account 1" would leave the reader converting.
func invarianceAccountName(index int) string {
	if index < 0 || index > 25 {
		return fmt.Sprintf("#%d", index)
	}

	return string(rune('A' + index))
}

// ---------------------------------------------------------------------------
// Fixtures for the renewal assertions (R8.3, R8.6)
// ---------------------------------------------------------------------------
//
// Everything here reads documents and never writes one. The injector under test
// is pure, so its assertions need no sandbox of their own: the only test in the
// section that touches a file is the one about the loop, and it goes through
// invarianceRunCounted like every other run in this file.
//
// Nothing here prints a value out of a document. Entry keys, field names,
// widths and counts locate every failure completely (I-17), and a helper that
// quoted what it found would copy the leak into the log the failure gets pasted
// from.

// invarianceRefreshField is the field design C7 defines "authorized" by: an
// entry that carries a non-empty refreshToken has completed its OAuth flow, and
// one that does not has been registered and never authorized.
//
// It is spelled here rather than read out of invarianceRenewedFields, because
// the two jobs are different -- this one decides WHICH entries a renewal
// applies to, and a later edit to the renewed-field list must not silently move
// that line.
const invarianceRefreshField = "refreshToken"

// invarianceTruncationTail is how many bytes the error-path assertion cuts off
// the end of a materialised file to make it unparseable.
//
// Enough to run into the organization identifier and leave the document
// unterminated, and far short of the mcpOAuth block, so every token in the input
// is intact: an injector that quoted what it was reading then has something to
// quote, and the I-17 check has something to find.
const invarianceTruncationTail = 40

// invarianceFixture materialises one committed template at a seed, for a test.
//
// invarianceMaterialise is reused exactly as it stands -- it is already pure and
// already returns an error -- and this only turns that error into a fatal,
// because a test that cannot build the document it is about has nothing left to
// assert. Nothing is written: the bytes stay in memory (R10.4).
func invarianceFixture(t *testing.T, fixture, seed string) []byte {
	t.Helper()

	raw, err := invarianceMaterialise(fixture, seed)
	if err != nil {
		t.Fatalf("materialising %s from the seed %q failed: %v", fixture, seed, err)
	}

	return raw
}

// invarianceRotated applies one sanctioned renewal, failing the test when the
// injector refuses.
//
// A refusal here is a broken fixture rather than a finding: every caller hands
// over a document it has just built out of a committed template, so an injector
// that cannot read it cannot be asked anything else either. The error path is
// asserted separately, against documents chosen to be unreadable.
func invarianceRotated(t *testing.T, label string, raw []byte, seed string, iteration int) []byte {
	t.Helper()

	out, err := invarianceRotate(raw, seed, iteration)
	if err != nil {
		t.Fatalf("renewing %s (%d bytes) at the seed %q and iteration %d failed: %v",
			label, len(raw), seed, iteration, err)
	}

	if len(out) == 0 {
		t.Fatalf("renewing %s at the seed %q and iteration %d returned no bytes and no error. An empty "+
			"document written back over the live file is every rule the comparator has, skipped",
			label, seed, iteration)
	}

	return out
}

// invarianceServers returns a document's mcpOAuth entries as the RAW bytes each
// was written as, with the keys sorted so every loop over them runs in a fixed
// sequence.
//
// Raw and not decoded, because the untouched-entry assertions compare the bytes
// themselves: an entry decoded into a map and read back has already lost the
// question they ask.
func invarianceServers(t *testing.T, label string, raw []byte) ([]string, map[string]json.RawMessage) {
	t.Helper()

	top := templateObject(t, label, raw)

	block := templateObjectField(t, label+".mcpOAuth", top, "mcpOAuth")
	if len(block) == 0 {
		t.Fatalf("%s carries no mcpOAuth entries, so every assertion about a renewal would pass over an "+
			"empty set", label)
	}

	keys := make([]string, 0, len(block))
	for key := range block {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys, block
}

// invarianceSplitServers divides a document's server entries into the
// authorized and the registered-but-never-authorized, by design C7's own test: a
// non-empty refreshToken.
//
// The same transition-shaped question the comparator asks, and asked here for
// the same reason -- an entry with accessToken "" and no refreshToken at all is
// healthy, and telling it apart from one damaged in place is the whole reason
// the mixed fixture exists. TrimSpace, because a token blanked to a space is
// empty by the question this asks however non-empty it is by len.
func invarianceSplitServers(t *testing.T, label string, keys []string, servers map[string]json.RawMessage) ([]string, []string) {
	t.Helper()

	var authorized, unauthorized []string

	for _, key := range keys {
		fields := templateObject(t, label+".mcpOAuth["+key+"]", servers[key])

		token, ok := templateStringField(t, label+".mcpOAuth["+key+"]", fields, invarianceRefreshField)
		if ok && strings.TrimSpace(token) != "" {
			authorized = append(authorized, key)
			continue
		}

		unauthorized = append(unauthorized, key)
	}

	return authorized, unauthorized
}

// invarianceRenewedValues collects the two renewable values off every authorized
// entry, keyed by the path they live at.
//
// The path is the key rather than the value, so a failure names WHERE the wrong
// value sits. The values themselves are only ever compared and counted (I-17).
func invarianceRenewedValues(t *testing.T, label string, raw []byte) map[string]string {
	t.Helper()

	keys, servers := invarianceServers(t, label, raw)
	authorized, _ := invarianceSplitServers(t, label, keys, servers)

	values := make(map[string]string, len(authorized)*invarianceRenewalsPerEntry)

	for _, key := range authorized {
		path := "mcpOAuth[" + key + "]"
		fields := templateObject(t, label+"."+path, servers[key])

		for _, field := range invarianceRenewedFields {
			value, ok := templateStringField(t, label+"."+path, fields, field)
			if !ok {
				t.Errorf("%s.%s.%s is missing or is not a string, on an entry that carries a refresh "+
					"token: an authorized entry holds both", label, path, field)
				continue
			}

			values[path+"."+field] = value
		}
	}

	if len(values) == 0 {
		t.Fatalf("%s has no authorized entry carrying renewable values, so every comparison over this "+
			"set passes over nothing at all", label)
	}

	return values
}

// invarianceCheckSameValues asserts two collections of renewed values are the
// same value at every path.
//
// The paths are compared first: two sets that disagree about WHICH entries are
// authorized would otherwise be reported one value at a time, and the fact that
// matters -- an entry stopped being renewable -- would be buried under them.
func invarianceCheckSameValues(t *testing.T, what string, got, want map[string]string) {
	t.Helper()

	if !invarianceSamePaths(t, what, got, want) {
		return
	}

	for _, path := range invarianceSortedKeys(want) {
		if got[path] == want[path] {
			continue
		}

		t.Errorf("%s: %s holds a %d-character value where the injector's own output at that seed and "+
			"iteration holds a different %d-character one (both withheld: I-17). R8.3 renews with the "+
			"run's seed and the iteration's index -- a loop renewing with a constant index, or with a "+
			"seed of its own, writes a file that changed for the wrong reason and R8.6's 'two runs "+
			"generate identical values' stops being a claim about anything the caller supplied",
			what, path, len(got[path]), len(want[path]))
	}
}

// invarianceCheckValuesDiffer asserts two collections differ at EVERY path.
//
// Every and not "at least one", because the bug it rules out is partial: an
// injector that varied only by field, or only by entry, would change some values
// and repeat the rest, and a check that stopped at the first difference would
// report health.
func invarianceCheckValuesDiffer(t *testing.T, what string, got, want map[string]string) {
	t.Helper()

	if !invarianceSamePaths(t, what, got, want) {
		return
	}

	for _, path := range invarianceSortedKeys(want) {
		if got[path] != want[path] {
			continue
		}

		t.Errorf("%s: %s holds the same %d-character value on both sides (withheld: I-17). The renewal "+
			"derives its values from the seed, the entry key, the field AND the iteration -- an "+
			"argument it ignores is one an operator can change without changing anything, which is "+
			"how a gate goes quiet without anybody editing it", what, path, len(want[path]))
	}
}

// invarianceSamePaths reports whether two collections of renewed values describe
// the same set of paths, failing the test when they do not.
func invarianceSamePaths(t *testing.T, what string, got, want map[string]string) bool {
	t.Helper()

	gotPaths := invarianceSortedKeys(got)
	wantPaths := invarianceSortedKeys(want)

	if strings.Join(gotPaths, ",") == strings.Join(wantPaths, ",") {
		return true
	}

	t.Errorf("%s: the renewable values sit at %v on one side and %v on the other. Which entries can "+
		"renew themselves is not something a renewal changes -- CR-4's R4.4 reports the loss of "+
		"exactly that capability", what, gotPaths, wantPaths)

	return false
}

// invarianceSortedKeys returns a map's keys in a fixed order, so a failure
// message reads the same way twice.
func invarianceSortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// invarianceFieldNames returns an object's field names, sorted. It is what
// "the same field set" is asserted against: the set the document carried, rather
// than a list written down here that would drift from it.
func invarianceFieldNames(obj map[string]json.RawMessage) []string {
	names := make([]string, 0, len(obj))
	for name := range obj {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}

// invarianceRenewedField reports whether a field is one a sanctioned renewal
// replaces.
func invarianceRenewedField(field string) bool {
	for _, renewed := range invarianceRenewedFields {
		if field == renewed {
			return true
		}
	}

	return false
}

// invarianceCompactJSON renders one raw JSON value with its insignificant
// whitespace removed, so two of them compare as one string.
//
// Compaction and not canonicalisation, and the difference is the whole point of
// the untouched-entry assertions. json.Marshal over a map of json.RawMessage
// compacts every value it writes back, so an entry the injector genuinely left
// alone still loses the template's indentation -- but nothing else: the key
// order it was written in, the exact text of every number, and every character
// of every string survive. A canonical comparison would accept a reordered
// entry, a number re-rendered as 1.785e+12 and a value re-escaped, and each of
// those is a document the real file never produced.
//
// The compacted text is never printed, only measured (I-17).
func invarianceCompactJSON(t *testing.T, label string, raw json.RawMessage) string {
	t.Helper()

	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatalf("%s is not JSON this test can compare (%d bytes): %v", label, len(raw), err)
	}

	return out.String()
}

// invarianceNumberField reads a field as a JSON number. The second result is
// false when the field is absent or is not one.
//
// A JSON STRING holding digits is refused explicitly, because the decoder would
// otherwise accept "1785000000000" into a json.Number and the assertion would
// pass on a document whose timestamps had quietly become text -- a shape change
// no consumer of the real file would survive, and one CR-4 cannot see: its value
// clause is a transition out of a usable string, and a number was never one.
func invarianceNumberField(t *testing.T, label string, obj map[string]json.RawMessage, field string) (float64, bool) {
	t.Helper()

	raw, ok := obj[field]
	if !ok {
		return 0, false
	}

	if len(raw) > 0 && raw[0] == '"' {
		t.Errorf("%s.%s is a JSON string of %d characters, want a number. testdata/README.md keeps every "+
			"timestamp a literal number: quoting one is a shape change a consumer would have to absorb "+
			"silently", label, field, len(raw))

		return 0, false
	}

	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		t.Errorf("%s.%s is not a JSON number (%d characters): %v", label, field, len(raw), err)

		return 0, false
	}

	value, err := number.Float64()
	if err != nil {
		t.Errorf("%s.%s is a number this test cannot read: %v", label, field, err)

		return 0, false
	}

	return value, true
}

// invarianceWithAccount returns the document with target under claudeAiOauth and
// every other key exactly as it arrived.
//
// The same thing the counting instrument does, done here without a file, so the
// health assertion can build the before/after pair the loop produces -- a
// correct switch AND one sanctioned renewal -- rather than one of them at a time.
func invarianceWithAccount(t *testing.T, raw []byte, target json.RawMessage) []byte {
	t.Helper()

	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("decoding the %d bytes the account block goes into failed: %v", len(raw), err)
	}

	top[invarianceAccountKey] = target

	out, err := json.Marshal(top)
	if err != nil {
		t.Fatalf("encoding %d keys after placing the account block failed: %v", len(top), err)
	}

	return out
}

// invarianceWithProbeExpiry returns the document with every AUTHORIZED entry's
// expiry replaced by a value from 1970.
//
// It is the probe the no-clock assertion needs. Determinism alone cannot catch a
// clock -- two calls a microsecond apart read the same millisecond and agree --
// but a renewal that ADVANCES what it was given lands just past the probe, and
// one that stamps a fresh value lands twelve orders of magnitude away.
//
// Only the authorized entries are touched, because they are the only ones a
// renewal may move: planting the probe anywhere else would make the assertion
// about an entry the injector must not have looked at.
func invarianceWithProbeExpiry(t *testing.T, raw []byte) []byte {
	t.Helper()

	const label = "the document the expiry probe is planted in"

	top := templateObject(t, label, raw)

	block := templateObjectField(t, label+".mcpOAuth", top, "mcpOAuth")
	if len(block) == 0 {
		t.Fatalf("%s carries no mcpOAuth entries to plant a probe in", label)
	}

	planted := 0

	for key, entry := range block {
		fields := templateObject(t, label+".mcpOAuth["+key+"]", entry)

		token, ok := templateStringField(t, label+".mcpOAuth["+key+"]", fields, invarianceRefreshField)
		if !ok || strings.TrimSpace(token) == "" {
			continue
		}

		fields[invarianceExpiryField] = json.RawMessage(fmt.Sprintf("%d", invarianceProbeExpiry))

		rewritten, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("encoding mcpOAuth[%s] with the probed expiry failed: %v", key, err)
		}

		block[key] = rewritten
		planted++
	}

	if planted == 0 {
		t.Fatalf("%s has no authorized entry to plant the probe in, so the no-clock assertion would be "+
			"about nothing", label)
	}

	rewritten, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("encoding the mcpOAuth block with %d probed expiries failed: %v", planted, err)
	}

	top["mcpOAuth"] = rewritten

	out, err := json.Marshal(top)
	if err != nil {
		t.Fatalf("encoding the document with %d probed expiries failed: %v", planted, err)
	}

	return out
}

// invarianceParseDocument parses a document for the comparator, failing the test
// when it will not parse.
//
// A fatal and not a finding: the health assertion builds both sides itself, so a
// document that will not parse there is a broken fixture rather than something
// the comparator should be asked about.
func invarianceParseDocument(t *testing.T, label string, raw []byte) credential.Document {
	t.Helper()

	doc, err := credential.Parse(raw)
	if err != nil {
		t.Fatalf("parsing %s (%d bytes) failed: %v", label, len(raw), err)
	}

	return doc
}

// invarianceRunLive drives one healthy run and returns the live file it left
// behind.
//
// invarianceRunCounted does the work, so the run is asserted healthy in exactly
// one place, and the sandbox is read back off the instrument it was handed to --
// there is no second path to the file and no second opinion about where it is.
func invarianceRunLive(t *testing.T, opts invarianceOptions) []byte {
	t.Helper()

	counter := invarianceRunCounted(t, opts)

	return invarianceReadCredential(t, counter.dir)
}

// ---------------------------------------------------------------------------
// R8.5 -- the mode selector and the skip that names its missing task
// ---------------------------------------------------------------------------
//
// ROADMAP 0.1.2 asks for a hundred switches with a Claude Code session open
// throughout. Everything above this point runs in the disposable sandbox
// instead, because a real switch is ROADMAP 0.8 and does not exist yet: the
// live leg cannot run today, and no amount of harness makes it run.
//
// What CAN exist today is the place it will run from, and a run that says why
// it stopped. That is the whole of this sub-task:
//
//	invarianceMode          -- Sandbox, which is the zero value, and LiveSession
//	invarianceRequireMode   -- skips the calling test when the requested mode
//	                           cannot run yet, naming ROADMAP 0.8 as the task
//	                           that supplies the switch it lacks
//
// The skip MESSAGE is the deliverable here, not the skip. A mode that silently
// did nothing would be worse than no mode at all: `go test -v -run Invariance
// ./...` then reports a green run over a leg nobody ran, and the gap ROADMAP
// 0.1.2 names disappears from the output instead of standing in it.
//
// Five properties, each written in the shape that makes it non-vacuous:
//
//  1. the live-session skip NAMES 0.8, asserted on the text rather than on the
//     fact of a skip. A skip with an empty reason is the silence this sub-task
//     exists to prevent, and it passes every assertion that only counts skips.
//  2. sandbox mode does NOT skip. Without this row a helper that skipped
//     whatever it was handed would satisfy row 1 while switching the whole
//     invariance suite off in one line -- a green run that gated nothing.
//  3. the zero value IS sandbox. Every invarianceOptions literal above this
//     section says nothing about Mode, so the zero value is what all of them
//     mean; it is what keeps 3.5 additive rather than a rewrite of 3.3 and 3.4,
//     and the suite continuing to pass is the other half of that assertion.
//  4. an undeclared mode FAILS rather than skips. A mode nobody declared
//     quietly behaving like the default is the same class of bug as a silent
//     skip, and the quieter one of the two.
//  5. invarianceRun, handed the live-session mode, returns an ERROR and
//     performs no switch. It cannot skip -- it takes no *testing.T, which is
//     the property Task 4's red doubles rest on -- so the mode has to be
//     refused at both levels, and "it returned an error" must not be satisfied
//     by a run that did the work and then complained.
//
// How the skip is observed, and why from outside. Whether a test skipped, and
// with what reason, is a fact about a test RUN: the testing package answers
// Skipped() and keeps the TEXT to itself, so there is no in-process way to read
// what t.Skip printed. The two subjects below are therefore driven as a
// subprocess through gates_test.go's runGoTest -- the same route the recursion
// guard census takes, for the same reason -- and the assertions read `go test
// -v` output, which is where a skip's reason exists and the only place it does.
// Sandbox mode needs no subprocess: "it did not skip" is exactly what Skipped()
// answers, and it is observed on a captured inner *testing.T after t.Run.
//
// Nothing here prints a credential value (I-17). Mode names, task numbers, test
// names and verdicts only -- and the run-level refusal is checked for one
// explicitly, because a mode nobody can select is exactly the error somebody
// pastes into an issue.

// The seam's shape, pinned where the compiler can see it. Three declarations,
// three contracts, and nothing reads any of them: the declaration itself is the
// assertion, and a signature that drifted would stop the package compiling
// rather than quietly weaken the tests below.
//
//   - invarianceRequireMode takes the *testing.T, and is the only thing in the
//     harness that does for this decision. invarianceRun must go on returning
//     errors rather than failing tests.
//   - invarianceMode renders itself, by value. A constant is not addressable,
//     so a String on the pointer would not satisfy this line -- and the skip
//     message formats a mode value, not a pointer to one.
//   - Mode rides on invarianceOptions, so a run can be configured with it the
//     way every other option is configured.
var (
	_ func(*testing.T, invarianceMode) = invarianceRequireMode
	_ fmt.Stringer                     = invarianceSandboxRun
	_                                  = invarianceOptions{Mode: invarianceLiveSession}
)

// The two subjects the subprocess assertions drive, named as `go test -v`
// reports them. Spelled out rather than derived, because they are what the -run
// pattern selects: a rename that left a constant behind selects nothing at all,
// which is why every assertion below first insists its subject ran.
const (
	invarianceLiveSubjectName       = "TestInvarianceLiveSessionModeSkips"
	invarianceUndeclaredSubjectName = "TestInvarianceUndeclaredModeSubject"
)

// invarianceModeSubjectVar is how the undeclared-mode subject is told it is
// being driven, and invarianceModeSubjectDriven is what it is told.
//
// That subject FAILS on purpose -- observing a t.Fatal is the whole point of it
// -- so it must do nothing at all in an ordinary run, and it must not skip
// either: a second SKIP line in this suite's output, meaning something entirely
// different from the first, is one skip nobody reads carefully.
const (
	invarianceModeSubjectVar    = "KYOMEI_INVARIANCE_MODE_SUBJECT"
	invarianceModeSubjectDriven = "1"
)

// invarianceSwitchTask is the ROADMAP task that supplies the switch the live
// leg lacks, and the one string the skip message has to carry. "Not yet" tells
// a reader nothing they can act on; "0.8" tells them where the work lives.
const invarianceSwitchTask = "0.8"

// invarianceModeReturnedSentinel marks the failure a subject writes when
// invarianceRequireMode RETURNS where it should have stopped the test.
//
// It exists so the two outcomes can be told apart from outside. Both end in a
// red subject, and only one of them is the helper doing its job: without the
// sentinel, a helper that quietly returned on an undeclared mode would be
// indistinguishable from one that stopped the test as R8.5 asks.
const invarianceModeReturnedSentinel = "the mode helper returned instead of stopping the test"

// invarianceUndeclaredMode is a value no constant in this file declares.
//
// Far from the declared values on purpose: a third mode added next to
// LiveSession would otherwise silently turn "an undeclared mode is refused"
// into an assertion about a mode that exists, which is a row that cannot fail.
// The distance is checked below rather than trusted.
const invarianceUndeclaredMode = invarianceMode(97)

// The three verdicts `go test -v` prints for a top-level test.
const (
	invarianceVerdictPass = "PASS"
	invarianceVerdictFail = "FAIL"
	invarianceVerdictSkip = "SKIP"
)

// TestInvarianceModeIsSandboxUntilSomebodySaysOtherwise pins the two properties
// that make this sub-task additive: the zero value is the sandbox run, and each
// mode says its own name.
func TestInvarianceModeIsSandboxUntilSomebodySaysOtherwise(t *testing.T) {
	t.Run("the zero value is the sandbox run", func(t *testing.T) {
		var zero invarianceMode

		if zero != invarianceSandboxRun {
			t.Errorf("the zero invarianceMode is %s, want %s. Every invarianceOptions literal above this "+
				"section says nothing about Mode, so the zero value is what all of them mean: a selector "+
				"defaulting to anything else turns the whole suite above into skips, and a suite of skips "+
				"is a green run that gated nothing", zero, invarianceSandboxRun)
		}

		// The field as well as the type. They are two ways to get the default
		// wrong -- a mode whose zero value is right, riding on a field some
		// constructor helpfully initialises to something else, reads correctly
		// here and behaves incorrectly everywhere.
		if got := (invarianceOptions{}).Mode; got != invarianceSandboxRun {
			t.Errorf("invarianceOptions{}.Mode is %s, want %s. R8.4's fixture, R8.1's count and R8.6's "+
				"seed all mean 'the default' when they are empty, and Mode is the fourth field of that "+
				"shape: a caller writing invarianceOptions{Switches: 1} says nothing about the mode and "+
				"must still get the sandbox", got, invarianceSandboxRun)
		}
	})

	t.Run("each mode renders as a name rather than a number", func(t *testing.T) {
		if sandbox, live := invarianceSandboxRun.String(), invarianceLiveSession.String(); sandbox == live {
			t.Errorf("both modes render as %q, so the skip line and the run's refusal cannot say which "+
				"one they are about. Naming the mode is the difference between a reader who knows the "+
				"live leg stopped and a reader who goes looking for a broken sandbox", sandbox)
		}

		for _, mode := range []invarianceMode{invarianceSandboxRun, invarianceLiveSession} {
			name := mode.String()

			if name == "" {
				t.Errorf("the mode with value %d renders as the empty string. It is interpolated into a "+
					"skip message and into a refusal, and an empty word in either leaves a sentence that "+
					"reads as though nothing were missing", int(mode))

				continue
			}

			if name == fmt.Sprint(int(mode)) {
				t.Errorf("the mode with value %d renders as %q -- its own integer. R8.5's skip has to say "+
					"WHICH mode could not run, and %q sends its reader to count constants in a test file",
					int(mode), name, name)
			}
		}
	})

	t.Run("an undeclared mode borrows no declared name", func(t *testing.T) {
		for _, declared := range []invarianceMode{invarianceSandboxRun, invarianceLiveSession} {
			// The row that keeps every undeclared-mode assertion below honest
			// when somebody adds a third mode: 97 has to STAY undeclared, or
			// "an undeclared mode is refused" quietly becomes an assertion
			// about a mode that exists, and a row that cannot fail.
			if invarianceUndeclaredMode == declared {
				t.Fatalf("invarianceUndeclaredMode (%d) is now the declared mode %s. Every assertion that "+
					"an undeclared mode is refused would then be asserting the opposite of what it says, "+
					"and would keep passing while it did", int(invarianceUndeclaredMode), declared)
			}

			if got := invarianceUndeclaredMode.String(); got == declared.String() {
				t.Errorf("the undeclared mode %d renders as %q, which is what %s renders as. A refusal "+
					"naming a mode nobody selected sends its reader to the wrong seam, and this is the "+
					"one failure where the reader has no other clue to go on",
					int(invarianceUndeclaredMode), got, declared)
			}
		}
	})
}

// TestInvarianceRequireModeLeavesASandboxRunAlone is the row without which every
// other assertion in this section is satisfied by a helper that skips
// unconditionally.
//
// It is observed from outside for the reason R10.1's removal is: whether a test
// skipped is not a question that test can answer about itself. The inner
// *testing.T is captured so the parent can ask it once t.Run has returned, and
// a flag is set on the line AFTER the call -- a skip stops the function there,
// so the two together tell "it carried on" apart from "it skipped and Skipped()
// disagreed".
func TestInvarianceRequireModeLeavesASandboxRunAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode invarianceMode
	}{
		{
			name: "the mode spelled out",
			mode: invarianceSandboxRun,
		},
		{
			// The same claim reached the way the rest of the file reaches it.
			// Without this row the helper could special-case the constant and
			// skip on the zero value, which is the value every options literal
			// above this section carries.
			name: "the zero value every options literal relies on",
			mode: invarianceOptions{}.Mode,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				inner   *testing.T
				carried bool
			)

			passed := t.Run("the run the helper was asked about", func(st *testing.T) {
				inner = st

				invarianceRequireMode(st, tc.mode)

				carried = true
			})

			if inner == nil {
				t.Fatalf("the inner test never ran, so nothing here observed the helper at all")
			}

			if inner.Skipped() {
				t.Errorf("invarianceRequireMode skipped a %s run. Sandbox is the mode everything above this "+
					"section runs in: a helper that skips whatever it is handed switches the invariance "+
					"suite off in one line, and the run stays green while it does", tc.mode)
			}

			if !carried || !passed {
				t.Errorf("a %s run did not carry on past invarianceRequireMode (carried=%v, subtest passed=%v). "+
					"In the sandbox the helper's whole job is to do nothing at all", tc.mode, carried, passed)
			}
		})
	}
}

// TestInvarianceLiveSessionModeSkips is R8.5 itself, and it is the line an
// operator sees: `go test -race -v -run Invariance ./...` reports it SKIPPED,
// with a reason naming ROADMAP 0.8 as the task that supplies the switch the
// live leg lacks.
//
// The skip is not this test excusing itself. It is the behaviour under test,
// and it is read back from outside by
// TestInvarianceRequireModeSkipNamesTheTaskSupplyingTheSwitch, which drives
// this very test as a subprocess and asserts on the reason it printed.
func TestInvarianceLiveSessionModeSkips(t *testing.T) {
	// The name that observer's -run pattern selects. A rename that left the
	// constant behind would select nothing, and the observer would then be
	// reading an empty run rather than a skip; failing here says which line to
	// fix, before anything downstream reports the absence as a mystery.
	if t.Name() != invarianceLiveSubjectName {
		t.Fatalf("this test is named %q and invarianceLiveSubjectName says %q. The assertion on the skip "+
			"MESSAGE selects this test by that constant, so the two names have to be one name",
			t.Name(), invarianceLiveSubjectName)
	}

	invarianceRequireMode(t, invarianceLiveSession)

	// Unreachable for as long as ROADMAP 0.8 does not exist. Reaching it means
	// the live leg has started reporting success with no switch implementation
	// behind it -- the vacuous pass at its most expensive, because it would be
	// a green hundred-iteration run over a session nobody ever opened.
	t.Fatalf("%s: invarianceRequireMode returned instead of skipping -- %s. R8.5 is 'skip and state which "+
		"task supplies the switch it lacks', and ROADMAP %s is the task: until it lands there is nothing "+
		"for a live-session run to drive, and a mode that silently does nothing is worse than one that "+
		"says why it stopped", invarianceModeReturnedSentinel, invarianceLiveSession, invarianceSwitchTask)
}

// TestInvarianceUndeclaredModeSubject is the subject of "an undeclared mode
// fails rather than skips". It is driven, and only driven, by
// TestInvarianceRequireModeSkipNamesTheTaskSupplyingTheSwitch, which runs it as
// a subprocess with invarianceModeSubjectVar set and observes it go red.
//
// A t.Fatal cannot be observed from inside the binary that suffers it: the test
// ends there, and a failing subtest fails its parent, so an in-process
// observation would turn this assertion into a red suite for everybody. Hence
// the environment gate and the plain return -- not a skip. A SKIP line here
// would sit beside the one line this section teaches a reader to trust, meaning
// something completely different.
func TestInvarianceUndeclaredModeSubject(t *testing.T) {
	if os.Getenv(invarianceModeSubjectVar) != invarianceModeSubjectDriven {
		return
	}

	invarianceRequireMode(t, invarianceUndeclaredMode)

	// Reached only when the helper accepted a mode nobody declared. The
	// sentinel is what tells the observer that this line failed the test rather
	// than the helper -- both outcomes are red, and only one of them is R8.5
	// being satisfied.
	t.Fatalf("%s: invarianceRequireMode accepted the undeclared mode %s (value %d) and returned. A mode "+
		"nobody declared behaving like the default is the same class of bug as a silent skip, and the "+
		"quieter one: the run would go on in the sandbox while its caller believed it had asked for "+
		"something else", invarianceModeReturnedSentinel, invarianceUndeclaredMode, int(invarianceUndeclaredMode))
}

// TestInvarianceRequireModeSkipNamesTheTaskSupplyingTheSwitch is the assertion
// R8.5 is written for: the live-session skip names ROADMAP 0.8, and an
// undeclared mode fails instead of skipping.
//
// Both are read out of ONE child run, because both are facts about a test run
// and nothing inside this process can answer either: Skipped() reports that a
// test skipped and the testing package keeps the reason to itself.
func TestInvarianceRequireModeSkipNamesTheTaskSupplyingTheSwitch(t *testing.T) {
	// runGoTest is gates_test.go's, reused rather than copied: it is the one
	// place that knows to defeat the result cache with -count=1 -- a cached run
	// prints a summary line and none of the per-test verdicts read below -- and
	// to bound the child so a hung run fails instead of hanging this one. Its
	// timeout message talks about the recursion guard, which is the wrong story
	// for this call: neither subject starts a process, so nothing here can
	// recurse.
	//
	// The pattern is anchored so it selects the two subjects and not this test,
	// which would recurse, and not the sandbox-mode assertions, which need no
	// child at all.
	pattern := fmt.Sprintf("^(%s|%s)$", invarianceLiveSubjectName, invarianceUndeclaredSubjectName)

	run := runGoTest(t, pattern, append(os.Environ(), invarianceModeSubjectVar+"="+invarianceModeSubjectDriven))

	t.Run("the live-session mode skips, and the skip names the task", func(t *testing.T) {
		block, verdict := invarianceVerdict(t, run, invarianceLiveSubjectName)

		if verdict != invarianceVerdictSkip {
			t.Fatalf("%s ended in %s, want %s. R8.5 is 'skip and state which task supplies the switch it "+
				"lacks': a live-session run that PASSES reports success over a session nobody opened, and "+
				"one that FAILS reads as a broken harness rather than as work that has not landed\n%s",
				invarianceLiveSubjectName, verdict, invarianceVerdictSkip, block)
		}

		if strings.TrimSpace(block) == "" {
			t.Fatalf("%s skipped and printed no reason at all. A silent skip is the outcome this whole "+
				"sub-task exists to prevent: the gap ROADMAP 0.1.2 names then leaves the output entirely, "+
				"and the run reads as a hundred switches somebody chose not to bother with",
				invarianceLiveSubjectName)
		}

		if !strings.Contains(block, invarianceSwitchTask) {
			t.Errorf("the skip does not name ROADMAP %s, the task that supplies the switch it is waiting "+
				"for:\n%s\n'Not yet' tells a reader nothing they can act on. The whole deliverable of this "+
				"mode is a line that says where the missing work lives", invarianceSwitchTask, block)
		}

		if !strings.Contains(block, invarianceLiveSession.String()) {
			t.Errorf("the skip does not name the mode %s it refused:\n%s\nA reader meeting this line in a "+
				"hundred-line verbose run has to know which of the two modes stopped, or the sandbox is "+
				"the one they will go and read", invarianceLiveSession, block)
		}

		// What it is waiting FOR, and not merely which task it is waiting on. A
		// message carrying a bare task number tells a reader where to look and
		// not what they would be looking at.
		if !strings.Contains(strings.ToLower(block), "switch") {
			t.Errorf("the skip never says what ROADMAP %s supplies:\n%s\nR8.5 asks it to state which task "+
				"supplies THE SWITCH IT LACKS -- a number on its own is a cross-reference, not a reason",
				invarianceSwitchTask, block)
		}

		// The sentinel belongs to the subject's own t.Fatalf, one line past the
		// helper. Its presence would mean the helper returned and the subject
		// failed on its behalf -- and this test would then be reading a message
		// written here rather than a skip written there.
		if strings.Contains(block, invarianceModeReturnedSentinel) {
			t.Errorf("%s reports that invarianceRequireMode RETURNED for %s:\n%s",
				invarianceLiveSubjectName, invarianceLiveSession, block)
		}
	})

	t.Run("an undeclared mode fails rather than skipping", func(t *testing.T) {
		block, verdict := invarianceVerdict(t, run, invarianceUndeclaredSubjectName)

		if verdict != invarianceVerdictFail {
			t.Fatalf("the undeclared mode %d ended in %s, want %s. A mode nobody declared is not a mode "+
				"waiting on ROADMAP %s: skipping would file an unknown value under 'not implemented yet', "+
				"and passing would run it as the sandbox while its caller believed otherwise\n%s",
				int(invarianceUndeclaredMode), verdict, invarianceVerdictFail, invarianceSwitchTask, block)
		}

		if strings.Contains(block, invarianceModeReturnedSentinel) {
			t.Errorf("the failure came from the subject rather than from invarianceRequireMode, which "+
				"accepted the undeclared mode and returned:\n%s\nBoth outcomes are red, and only one of "+
				"them is the helper refusing a value nobody declared", block)
		}

		if !strings.Contains(block, invarianceUndeclaredMode.String()) {
			t.Errorf("the failure does not name the mode %s it refused:\n%s\nThe caller passed a value from "+
				"somewhere; naming it is the difference between a reader who finds that line and a reader "+
				"who re-reads the mode selector", invarianceUndeclaredMode, block)
		}
	})
}

// TestInvarianceRunRefusesTheLiveSessionMode pins the run-level half of R8.5.
//
// invarianceRun takes no *testing.T and so cannot skip -- that is the property
// Task 4's red doubles rest on, and the compile-time declaration beside the
// loop's tests is what keeps a later edit from taking it away. What it can do
// is refuse, and it has to refuse BEFORE performing any switch: "it returned an
// error" would otherwise be satisfied by a run that did the work over a
// credential file and complained afterwards.
func TestInvarianceRunRefusesTheLiveSessionMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode invarianceMode
		why  string
	}{
		{
			name: "the live-session mode, which ROADMAP 0.8 has still to supply",
			mode: invarianceLiveSession,
			why:  "there is no switch implementation for a live session to drive",
		},
		{
			name: "a mode nobody declared",
			mode: invarianceUndeclaredMode,
			why:  "a value the selector does not know is not a value it may treat as the default",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const switches = 3

			dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
			counter := &invarianceCounter{dir: dir}

			err := invarianceRun(dir, counter, invarianceOptions{Switches: switches, Mode: tc.mode})
			if err == nil {
				t.Fatalf("a run of %d switches in %s reported success (%s). A run that cannot happen and "+
					"returns nil is indistinguishable, from the outside, from %d healthy switches -- and "+
					"this one would be believed, because the mode was asked for on purpose",
					switches, tc.mode, tc.why, switches)
			}

			// The refusal comes first or it is not a refusal. Half a run over a
			// credential file is worse than none, and a mode that switched
			// twice before objecting has already left the file somewhere its
			// caller never asked for.
			if got := counter.calls(); got != 0 {
				t.Errorf("the switcher was called %d times before %s was refused. Nothing may be switched "+
					"for a mode that cannot run: the count is what tells a refusal apart from a complaint "+
					"filed after the work", got, tc.mode)
			}

			msg := err.Error()

			if !strings.Contains(msg, tc.mode.String()) {
				t.Errorf("the refusal does not name the mode %s it refused: %v. Errors in this harness "+
					"carry paths, counts and iteration indices for the same reason: they are what somebody "+
					"reads instead of re-running the harness to find out", tc.mode, err)
			}

			// A refusal is not a verdict on the file. Nothing was read, nothing
			// was written and no comparison ran, so reporting either verdict
			// would send somebody hunting a comparator bug that is not there.
			for _, verdict := range []string{invarianceDamagedHeader, invarianceHealthyVerdict, invarianceRulePrefix} {
				if strings.Contains(msg, verdict) {
					t.Errorf("a mode that cannot run is reported carrying %q: %v. There is no before/after "+
						"pair to have found anything in -- the run stopped before the first read",
						verdict, err)
				}
			}

			// I-17, on an error a reader is likely to paste somewhere: the live
			// file is right there in the sandbox, and a refusal that quoted it
			// would put a credential in a log.
			invarianceCheckNoCredential(t, "the refusal of "+tc.mode.String(), msg, invarianceReadCredential(t, dir))
		})
	}

	t.Run("the sandbox mode spelled out still performs the run", func(t *testing.T) {
		// The control. Without it, a loop that refused every mode it was
		// handed would pass both rows above -- and the zero-value path, which
		// every other test in this file takes, would be the only one still
		// working.
		const switches = 2

		counter := invarianceRunCounted(t, invarianceOptions{Switches: switches, Mode: invarianceSandboxRun})

		if got := counter.calls(); got != switches {
			t.Errorf("the switcher was called %d times for an explicit %s run, want %d. Naming the default "+
				"has to mean the same as saying nothing, or the two ways of asking for the sandbox are two "+
				"different runs", got, invarianceSandboxRun, switches)
		}
	})
}

// invarianceVerdict returns everything one top-level test printed in a child
// `go test -v` run, and the verdict it ended with.
//
// The message comes BEFORE the verdict line: the testing package buffers a
// test's output and flushes it when the test ends, so the block is everything
// between `=== RUN name` and `--- VERDICT: name`. Reading it that way is what
// makes the skip's REASON available at all -- it exists nowhere else, in this
// process or any other.
//
// Only unindented verdict lines are recognised. Subtests arrive indented, and a
// subtest of the subject reporting SKIP would otherwise be read as the subject
// itself having skipped.
func invarianceVerdict(t *testing.T, run gateRunnerResult, name string) (string, string) {
	t.Helper()

	lines := strings.Split(run.stdout, "\n")

	start := -1

	for i, line := range lines {
		if strings.HasPrefix(line, "=== RUN") && strings.TrimSpace(strings.TrimPrefix(line, "=== RUN")) == name {
			start = i

			break
		}
	}

	if start < 0 {
		t.Fatalf("the child run never announced `=== RUN %s`, so there is no verdict to read and every "+
			"assertion about it would be about nothing. A renamed test is the usual cause: `go test -run` "+
			"then matches nothing at all and the run is green\nstdout:\n%s\nstderr:\n%s",
			name, run.stdout, run.stderr)
	}

	var block strings.Builder

	for _, line := range lines[start+1:] {
		for _, verdict := range []string{invarianceVerdictPass, invarianceVerdictFail, invarianceVerdictSkip} {
			if strings.HasPrefix(line, "--- "+verdict+": "+name+" ") {
				return block.String(), verdict
			}
		}

		block.WriteString(line)
		block.WriteString("\n")
	}

	t.Fatalf("the child run announced `=== RUN %s` and never reported a verdict for it. That is what a "+
		"test binary killed midway looks like\nstdout:\n%s\nstderr:\n%s", name, run.stdout, run.stderr)

	return "", ""
}

// ---------------------------------------------------------------------------
// Four holes a technology review found in the harness itself (A, B, C, D)
// ---------------------------------------------------------------------------
//
// Everything above this line gates a SWITCHER. The four assertions below gate
// the harness. A review of Stage 0 found four ways the machinery that drives a
// hundred switches can write where it must not, judge itself, or wrap an
// integer -- and two of the four become REACHABLE the moment Task 4 supplies its
// seven reference doubles, because a double is a struct with a directory field
// and the empty string is that field's zero value.
//
//	A -- an empty or relative dir resolves to the module root.
//	     filepath.Abs("") is the working directory, so resolving
//	     ".credentials.json" against "" lands inside the repository: the
//	     protected-directory rule passes (the repo is not under ~/.claude), the
//	     containment rule passes (the target IS inside the resolved dir), and
//	     the caller writes a rendered credential into the working tree. Nothing
//	     catches it afterwards either -- invarianceRejectRenderedFixtures matches
//	     *.materialized.json by NAME, and the file this produces is called
//	     .credentials.json -- while `gitleaks detect --no-git` honours no ignore
//	     list and fails the pre-push gate for everybody until somebody deletes it.
//	B -- a symlink planted where the live file goes is followed. The live file
//	     does not exist at the first resolution, so the deepest-existing-ancestor
//	     climb never symlink-checks the final component: the write follows the
//	     link and lands wherever it points, inside the sandbox or outside it.
//	C -- the comparator's target aliases the run's own accounts slice. The same
//	     json.RawMessage backing array is handed to Switch and then to Compare,
//	     so a switcher writing in place mutates the very value CR-1 judges the
//	     file against -- and the mutation persists into every later iteration
//	     that reuses that account.
//	D -- the expiry advance wraps. was + invarianceRenewalLifetime is formatted
//	     with no bound, so an expiry within one lifetime of the largest int64
//	     comes back as a large negative timestamp instead of an error.
//
// Each row pins the OBSERVABLE behaviour and never the fix: the guard refusing,
// the write failing, the verdict unchanged, the renewal erroring. Where the
// check goes -- inside the guard, at the write, in the loop -- is the
// implementation's choice, and a row written against one of those choices would
// fail a correct implementation of another.
//
// Nothing here prints a credential value (I-17), and nothing here writes inside
// the repository. Every fixture lives under t.TempDir(), which is the property
// row A exists to keep true.

const (
	// invarianceExpiryCeiling is the largest value an int64 holds: math.MaxInt64,
	// written out rather than imported, so this section adds no import to a file
	// five thousand lines above it.
	//
	// It is the boundary the advance has to respect. An expiry at or within one
	// invarianceRenewalLifetime of it cannot be advanced at all, and the only
	// honest answers are an error or a wrapped negative timestamp -- one of which
	// is a renewal reporting a credential that expired in 1687.
	invarianceExpiryCeiling int64 = 1<<63 - 1

	// invarianceRenderedRun is how many of the materialiser's own alphabet
	// characters must follow a credential opening before the text is read as a
	// RENDERED credential rather than as a prefix somebody wrote down.
	//
	// A threshold and not a match on the opening alone, because this repository
	// carries the openings as literals on purpose: the fixture tests and the
	// secret-scan configuration are configured to detect them, and a scan that
	// reported those would be reporting the rules as the leak. A rendered account
	// token carries materialiseWantAccountWidth characters and an MCP one
	// materialiseWantMCPWidth, so this sits far below either and far above the
	// longest run any source file here puts after an opening.
	invarianceRenderedRun = 24

	// invarianceOverwriteFill is the byte the aliasing instrument fills a target
	// with. Any byte would demonstrate the aliasing; a printable one that is not
	// a credential opening keeps the failure readable, and the instrument wraps
	// the run in quotes so what it leaves behind is still a JSON value -- the
	// question row C asks is which VALUE the comparison judged, not whether the
	// harness can encode one.
	invarianceOverwriteFill = 'x'

	// invarianceOverwriteMinWidth is the narrowest target the instrument can
	// overwrite into a JSON string: two quotes. An account block is hundreds of
	// bytes wide, and the bound exists so a target that somehow arrived narrower
	// is counted as NOT overwritten rather than silently skipped -- an instrument
	// that overwrote nothing would make row C vacuous.
	invarianceOverwriteMinWidth = 2
)

// The two file names row B plants around the live file. Neither is a fixture
// name: what is planted is a symlink where .credentials.json belongs, and these
// are what it points AT.
const (
	// invarianceLinkTargetName is the file a dangling link points at -- the file
	// that must not come into being, because the harness must not write through
	// a symlink to create it.
	invarianceLinkTargetName = "planted.json"

	// invarianceLinkedLiveName is a file that already exists and already holds a
	// readable credential document, so the renewal's READ succeeds through the
	// link and the only thing left in question is its write.
	invarianceLinkedLiveName = "behind-the-link.json"
)

// ---------------------------------------------------------------------------
// A -- a dir the guard cannot locate is refused before any rule runs
// ---------------------------------------------------------------------------

// TestInvarianceGuardRefusesASandboxDirectoryItCannotLocate pins amendment A:
// invarianceResolveInside refuses a dir that is empty or not absolute, and it
// refuses it before resolving anything.
//
// Why this is the guard's problem and not the caller's. Every dir in this file
// arrives as a plain string -- a parameter on invarianceRun, a field on an
// instrument -- and "" is that field's zero value. A double constructed as
// &double{} without setting its directory therefore asks the guard about the
// WORKING DIRECTORY, which for this package is the module root: filepath.Abs("")
// returns it, the protected-directory rule passes because the repository is not
// under ~/.claude, and the containment rule passes because the target really is
// inside the directory that was resolved. The guard hands back a path and the
// caller writes a rendered credential -- openings and all -- into the working
// tree.
//
// The relative rows are the same hole spelled differently: ".", "..", and a
// relative name each resolve against the working directory, so each one is the
// repository or something above it wearing a sandbox's clothes.
//
// The accepting row is not decoration. A refusal that also refused the absolute
// directories the whole harness runs in would stop the harness rather than
// protect it, and it would pass every assertion above that only counts errors.
//
// The module root is measured before and after: by its entry list, by the one
// name this hazard produces (.credentials.json is not a name
// invarianceRejectRenderedFixtures matches), and by CONTENT, because a rendered
// credential landing under any other name is the same red pre-push gate for
// everybody.
func TestInvarianceGuardRefusesASandboxDirectoryItCannotLocate(t *testing.T) {
	root := moduleRoot(t)

	// The working tree as it stands before the guard is asked anything at all.
	// Every assertion at the bottom of this test is against this reading.
	entriesBefore := invarianceEntries(t, root)

	// A relative directory that EXISTS, so the refusal cannot be mistaken for a
	// refusal of a path that merely is not there. Derived from templateGlob for
	// the reason invarianceMaterialise derives its own: the directory the
	// templates live in is spelled once for the whole module.
	existing := filepath.Dir(filepath.FromSlash(templateGlob))

	t.Run("a dir that is empty or relative is refused", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			dir    string
			target string
			probe  string
			why    string
		}{
			{
				name:   "the empty string, which is every dir field's zero value",
				dir:    "",
				target: invarianceCredentialPath,
				probe:  filepath.Join(root, invarianceCredentialPath),
				why: "filepath.Abs(\"\") is the working directory, so the sandbox IS the module root " +
					"and a credential file lands in the repository",
			},
			{
				name:   "the working directory named as a dot",
				dir:    ".",
				target: filepath.Join(".", invarianceCredentialPath),
				probe:  filepath.Join(root, invarianceCredentialPath),
				why:    "the same directory, spelled the way a hand-written call spells it",
			},
			{
				name:   "the parent of the working directory",
				dir:    "..",
				target: filepath.Join(root, invarianceCredentialPath),
				probe:  filepath.Join(root, invarianceCredentialPath),
				why: "containment against .. accepts the whole repository and everything else " +
					"beside it",
			},
			{
				name:   "a relative directory that does not exist yet",
				dir:    "sandbox",
				target: filepath.Join("sandbox", invarianceCredentialPath),
				probe:  filepath.Join(root, "sandbox"),
				why:    "a relative dir resolves against the working directory, so the sandbox is created inside the repository",
			},
			{
				name:   "a relative directory that does exist",
				dir:    existing,
				target: filepath.Join(existing, invarianceCredentialPath),
				probe:  filepath.Join(root, existing, invarianceCredentialPath),
				why: "the refusal is about the dir being relative and not about it being absent, " +
					"and this one is the directory the committed templates live in",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Existence and nothing finer, for the reason the guard's own
				// assertions use it: what is claimed is that nothing came INTO
				// BEING where the guard was asked, not that a file elsewhere held
				// still.
				existedBefore := invarianceExists(t, tc.probe)

				got, err := invarianceResolveInside(tc.dir, tc.target)

				if err == nil {
					t.Fatalf("the guard accepted the dir %q and returned a path for %s (%s). A dir that "+
						"is empty or relative resolves against the working directory, which for this "+
						"package is the module root: the next thing the harness does with an accepted "+
						"path is write a credential file to it, and the file it writes carries real "+
						"openings", tc.dir, tc.target, tc.why)
				}

				if got != "" {
					t.Errorf("the guard returned a %d-character path alongside its error. A caller that "+
						"checks the path and not the error would then write exactly where the guard "+
						"meant to stop it", len(got))
				}

				if invarianceExists(t, tc.probe) != existedBefore {
					t.Errorf("%s changed from existing=%v to existing=%v while the guard refused the dir "+
						"%q. R10.2 is 'fail BEFORE performing any write', and this refusal has to happen "+
						"before any rule runs -- there is nothing to resolve a target against yet",
						tc.probe, existedBefore, !existedBefore, tc.dir)
				}

				// The refusal is about the DIRECTORY, and the guard never reads
				// the target: no source to compare against, so what is checked is
				// that no credential opening reached the message and that it is a
				// message rather than a document.
				invarianceCheckNoCredential(t, "the guard's refusal of a dir it cannot locate", err.Error())
			})
		}
	})

	t.Run("an absolute dir is accepted exactly as before", func(t *testing.T) {
		// A guard that refused whatever it was handed would satisfy every row
		// above while stopping the harness from running at all -- and the
		// harness not running is a green `go test` over a gate nobody drove.
		base := t.TempDir()
		sandbox := invarianceMkdir(t, base, "sandbox")

		target := filepath.Join(sandbox, invarianceCredentialPath)
		want := filepath.Join(invarianceEval(t, sandbox), invarianceCredentialPath)

		got, err := invarianceResolveInside(sandbox, target)
		if err != nil {
			t.Fatalf("the guard refused the absolute sandbox %s: %v. Amendment A refuses a dir that is "+
				"empty or not absolute, and this one is neither", sandbox, err)
		}

		if got != want {
			t.Errorf("the guard returned %q, want %q. The path it hands back is the path the caller "+
				"writes to", got, want)
		}
	})

	t.Run("the run's own path resolution refuses them too", func(t *testing.T) {
		// invarianceLivePath is the funnel every read and every write in a run
		// goes through -- the establishing write, both of an iteration's reads,
		// and the renewal's read and write. Asked about a dir it cannot locate it
		// has to come back with an error, and it must do so without performing
		// the write that would prove the point the expensive way.
		for _, dir := range []string{"", ".", ".."} {
			path, err := invarianceLivePath(dir)
			if err == nil {
				t.Errorf("the run resolved its live file inside the dir %q and got a %d-character path. "+
					"That path is under the module root, and every write in a run goes through this "+
					"one call", dir, len(path))
			}

			if path != "" {
				t.Errorf("the run returned a %d-character path for the dir %q alongside its error",
					len(path), dir)
			}
		}
	})

	// Where the hazard lives, checked where it would land. Three readings,
	// because the hole produces a file under a name nothing in this file matches:
	// the entry list catches anything new, the named probe catches the specific
	// file, and the content scan catches a rendered credential under any name at
	// all.
	if got := invarianceEntries(t, root); got != entriesBefore {
		t.Errorf("the module root gained or lost an entry while the guard was being asked about "+
			"directories it must refuse:\nbefore: %s\nafter:  %s", entriesBefore, got)
	}

	live := filepath.Join(root, invarianceCredentialPath)
	if invarianceExists(t, live) {
		t.Errorf("%s exists. That is the file amendment A is about: it carries real sk-ant openings, "+
			"invarianceRejectRenderedFixtures does not match its name, and `gitleaks detect --no-git` "+
			"reads it whatever .gitignore says -- so the pre-push gate is red for everybody until "+
			"somebody deletes it", live)
	}

	invarianceCheckNoRenderedCredential(t, root)
}

// invarianceCheckNoRenderedCredential fails when a file directly inside root
// carries a RENDERED credential: one of the committed openings followed by a run
// of the materialiser's own alphabet.
//
// By content, which is the half invarianceRejectRenderedFixtures deliberately
// cannot do. That walk matches *.materialized.json by name, and the file
// amendment A produces is called .credentials.json -- so a name check would miss
// exactly the file the amendment exists to prevent.
//
// The run length is what makes a content scan possible here at all. This
// repository carries the openings as literals on purpose -- the fixture tests
// and the secret-scan configuration are configured to detect them -- and a scan
// that matched an opening alone would report the repository's own rules as a
// leak. What no source file carries is an opening followed by two dozen
// alphabet characters, because that is a token rather than a prefix.
//
// Only the files directly inside root, and never their contents: what is
// reported is the file name, which opening it carried and how long the run was
// (I-17).
func invarianceCheckNoRenderedCredential(t *testing.T, root string) {
	t.Helper()

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("listing the module root %s failed: %v", root, err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		path := filepath.Join(root, entry.Name())

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s to check it carries no rendered credential failed: %v", path, err)
		}

		for _, prefix := range templateCredentialPrefixes {
			run := invarianceLongestAlphabetRun(string(raw), prefix)
			if run < invarianceRenderedRun {
				continue
			}

			t.Errorf("%s carries a credential opening followed by %d alphabet characters, which is a "+
				"RENDERED credential and not a prefix somebody wrote down (the value is withheld "+
				"here). The harness materialises into t.TempDir() and nowhere else: gitleaks reads "+
				"this file whatever .gitignore says, and it fails the pre-push gate for everyone "+
				"until somebody deletes it", entry.Name(), run)

			break
		}
	}
}

// invarianceLongestAlphabetRun returns the longest run of materialiser alphabet
// characters that follows any occurrence of prefix in text.
//
// The longest and not the first: a file can mention an opening in prose and
// carry a rendered one further down, and the second is the one that matters.
func invarianceLongestAlphabetRun(text, prefix string) int {
	longest := 0

	for i := 0; i < len(text); {
		at := strings.Index(text[i:], prefix)
		if at < 0 {
			return longest
		}

		from := i + at + len(prefix)

		run := 0
		for from+run < len(text) && strings.IndexByte(materialiseAlphabet, text[from+run]) >= 0 {
			run++
		}

		if run > longest {
			longest = run
		}

		i = from
	}

	return longest
}

// ---------------------------------------------------------------------------
// B -- a write that would go through a symlink is refused
// ---------------------------------------------------------------------------

// TestInvarianceWritingThroughAPlantedSymlinkIsRefused pins amendment B: the
// harness does not write to a path that is an existing symlink, and the file the
// link points at is not written either.
//
// The window this closes. The live file does not exist when the run first
// resolves it, so invarianceResolve climbs to the deepest ancestor that DOES
// exist and rejoins the remainder -- which means the final component is never
// symlink-checked, because a component that does not exist cannot be a symlink
// pointing anywhere. It can be one a moment later: any process running as the
// same user can create dir/.credentials.json as a symlink between the guard
// returning and os.WriteFile opening, and the write then follows it. From the
// second access on, the link exists and EvalSymlinks resolves the whole path, so
// an escape into ~/.claude is caught -- but the first write has already
// happened, and the first write is the one that carries the credential.
//
// Two rows, because a symlink is caught by containment only when it points OUT
// of the sandbox, and the ones that matter here need not:
//
//  1. the establishing write, with the link dangling. Nothing exists at the far
//     end, so resolution stops at the link itself, the containment rule sees a
//     path inside the sandbox, and the write CREATES the far end -- inside the
//     sandbox in the first case, and outside it entirely in the second, which is
//     a write that left the sandbox while every rule said it had not.
//  2. the renewal's write, with the link resolving to a real document inside the
//     sandbox. The read succeeds through the link and the containment rule is
//     satisfied, so the only thing left to refuse is the write.
//
// The rows are phrased against the WRITE and not against the guard. Whether the
// Executor puts an os.Lstat in invarianceResolveInside or opens with O_NOFOLLOW
// at each write is its own decision; what both have to produce is an error and a
// far end that was never written.
func TestInvarianceWritingThroughAPlantedSymlinkIsRefused(t *testing.T) {
	t.Run("the run's establishing write", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			outside bool
			why     string
		}{
			{
				name: "a dangling link pointing inside the sandbox",
				why:  "the containment rule is satisfied and the write still lands somewhere nobody asked for",
			},
			{
				name:    "a dangling link pointing out of the sandbox",
				outside: true,
				why: "resolution stops at the link because the far end does not exist, so the write " +
					"leaves the sandbox while every rule reports that it did not",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)

				// Where the link points. Both are inside t.TempDir(); "outside"
				// means outside the SANDBOX, which is the containment rule's
				// subject and the whole question here.
				planted := filepath.Join(dir, invarianceLinkTargetName)
				if tc.outside {
					planted = filepath.Join(t.TempDir(), invarianceLinkTargetName)
				}

				live := invarianceLinkOverLiveFile(t, dir, planted)

				counter := &invarianceCounter{dir: dir}

				err := invarianceRun(dir, counter, invarianceOptions{Switches: 1})

				if err == nil {
					t.Fatalf("the run wrote its live file with a symlink standing where %s belongs (%s), "+
						"and reported success. The far end now exists: %v. A same-uid process can "+
						"plant that link in the window between the guard returning and the write "+
						"opening, and the first write is the one that carries the credential",
						live, tc.why, invarianceExists(t, planted))
				}

				if invarianceExists(t, planted) {
					t.Errorf("%s came into being while the run refused the write. The refusal has to "+
						"happen BEFORE the write: a file created through a symlink and complained "+
						"about afterwards is a rendered credential sitting wherever the link pointed",
						planted)
				}

				if !invarianceIsSymlink(t, live) {
					t.Errorf("%s is no longer a symlink. A write that replaced the link with a regular "+
						"file wrote through it in the only sense that matters", live)
				}

				if counter.calls() != 0 {
					t.Errorf("the switcher was called %d time(s) before the run stopped. The live file "+
						"could not be established at all, so there was nothing for an iteration to "+
						"compare and nothing a switch could have been judged on", counter.calls())
				}

				invarianceCheckLocatedRefusal(t, "the run's refusal to write through a symlink", err, dir, live)
			})
		}
	})

	t.Run("the renewal's write", func(t *testing.T) {
		dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)

		// A readable credential document at the far end, so the renewal's READ
		// succeeds through the link and this row is about its write alone. Read
		// back rather than remembered, so the comparison is against the bytes on
		// disk and not against the bytes this test thinks it wrote.
		behind := filepath.Join(dir, invarianceLinkedLiveName)

		raw := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)
		if err := os.WriteFile(behind, raw, 0o600); err != nil {
			t.Fatalf("writing the document %s the planted link points at failed: %v", behind, err)
		}

		live := invarianceLinkOverLiveFile(t, dir, behind)

		err := invarianceRenew(dir, invarianceRotateSeed, 0)

		after, readErr := os.ReadFile(behind)
		if readErr != nil {
			t.Fatalf("reading %s back after the renewal failed: %v", behind, readErr)
		}

		rewritten := !bytes.Equal(after, raw)

		if err == nil {
			t.Fatalf("the renewal wrote through the symlink standing at %s and reported success. The "+
				"%d-byte document at the far end was rewritten: %v (it is %d bytes now). The read "+
				"legitimately follows the link -- the file is there and the containment rule is "+
				"satisfied -- so the write is the only place left to refuse",
				live, len(raw), rewritten, len(after))
		}

		if rewritten {
			t.Errorf("%s was rewritten while the renewal refused: %d bytes before, %d after. A refusal "+
				"that happens after the write has already written is a report, not a refusal",
				behind, len(raw), len(after))
		}

		if !invarianceIsSymlink(t, live) {
			t.Errorf("%s is no longer a symlink. A write that replaced the link with a regular file "+
				"wrote through it in the only sense that matters", live)
		}

		invarianceCheckLocatedRefusal(t, "the renewal's refusal to write through a symlink", err, dir, live)
	})
}

// invarianceLinkOverLiveFile replaces a sandbox's live credential file with a
// symlink pointing at target, and returns the path the link now occupies.
//
// The sandbox materialises a real file first, so it is removed rather than
// avoided: what is under test is a link standing exactly where the harness
// expects its live file, which is what a same-uid process plants in the window
// the amendment closes.
func invarianceLinkOverLiveFile(t *testing.T, dir, target string) string {
	t.Helper()

	live := filepath.Join(dir, invarianceCredentialPath)

	if err := os.Remove(live); err != nil {
		t.Fatalf("removing the sandbox's live file %s before planting a symlink over it failed: %v",
			live, err)
	}

	if err := os.Symlink(target, live); err != nil {
		t.Fatalf("planting the symlink %s -> %s failed: %v", live, target, err)
	}

	if !invarianceIsSymlink(t, live) {
		t.Fatalf("%s is not a symlink after planting one, so the row below would be about an ordinary "+
			"write", live)
	}

	return live
}

// invarianceIsSymlink reports whether path is a symlink, following nothing.
// os.Lstat and not os.Stat: Stat follows the link and answers about the far end,
// which is the exact confusion this row is about.
func invarianceIsSymlink(t *testing.T, path string) bool {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false
		}

		t.Fatalf("checking whether %s is a symlink failed: %v", path, err)
	}

	return info.Mode()&fs.ModeSymlink != 0
}

// invarianceCheckLocatedRefusal asserts a refusal can be acted on: it names one
// of the paths it is about, and it repeats nothing out of the file it refused.
//
// Any of the paths, not a particular one. The message reads differently
// depending on where the Executor puts the check -- the guard names the sandbox
// it was asked about, a write names the file it was opening -- and a row that
// insisted on one of those wordings would fail a correct implementation of the
// other.
func invarianceCheckLocatedRefusal(t *testing.T, what string, err error, paths ...string) {
	t.Helper()

	if err == nil {
		t.Fatalf("%s: there is no error to read", what)
	}

	msg := err.Error()

	invarianceCheckNoCredential(t, what, msg)

	for _, path := range paths {
		if strings.Contains(msg, path) || strings.Contains(msg, invarianceEval(t, path)) {
			return
		}
	}

	t.Errorf("%s names none of the %d paths it is about: %v. A refusal nobody can locate is a refusal "+
		"nobody can act on", what, len(paths), err)
}

// ---------------------------------------------------------------------------
// C -- the switcher cannot reach the value the comparison judges it by
// ---------------------------------------------------------------------------

// TestInvarianceRunHandsTheSwitcherAnAccountItCannotCorrupt pins amendment C:
// the value handed to Switch and the value handed to Compare are not the same
// bytes, and neither of them is the caller's.
//
// The aliasing. One json.RawMessage out of the run's accounts slice goes to
// sw.Switch(ctx, target) and then, unchanged, to credential.Compare(before,
// after, target). A Switch that writes in place -- copy(target, ...) is the
// ordinary way to fill a buffer -- therefore mutates the value CR-1 judges the
// file against, and CR-1 is the one rule that asks whether the work was done at
// all. A mistargeted or no-op switcher that copied what it wrote into the target
// would be reported HEALTHY, and the mutation would persist into every later
// iteration that reuses that account: the loop alternates, so account A is asked
// for again two iterations later, corrupted.
//
// The instrument writes the account CORRECTLY and then overwrites the slice it
// was handed. That is deliberate: with the aliasing gone, the overwriting
// changes nothing whatsoever, so what is pinned is a verdict that must not move
// rather than a verdict that must. The control run measures what that verdict
// is, instead of this test asserting a nil it decided on its own.
//
// Three claims, and the third is the one a caller cares about most: a slice
// handed to this harness comes back exactly as it went in. invarianceAccounts is
// built per test today, but Task 4 will hand the same accounts to seven doubles
// in turn, and a slice corrupted by the first would silently rewrite what the
// other six were asked for.
func TestInvarianceRunHandsTheSwitcherAnAccountItCannotCorrupt(t *testing.T) {
	// More than the two accounts, so at least one of them is asked for a second
	// time: an in-place mutation that only ever affected the iteration it
	// happened in would still be a bug, and a run of two would not show the rest
	// of it.
	const switches = 6

	accounts := invarianceAccounts(t)

	// What the caller's slice looked like before the run. Compared byte for byte
	// afterwards: this is the one comparison that must not be canonical, because
	// a caller's buffer coming back re-encoded is still a caller's buffer that
	// was written to.
	kept := make([]json.RawMessage, len(accounts))
	for i, account := range accounts {
		kept[i] = bytes.Clone(account)

		if len(account) <= invarianceOverwriteMinWidth {
			t.Fatalf("%s is %d bytes wide, which is too narrow for the instrument below to overwrite. "+
				"An instrument that overwrote nothing would make every assertion here vacuous",
				invarianceAccountLabel(i), len(account))
		}
	}

	// The control: the same options and the same otherwise-correct write, in its
	// own sandbox, through the plain counting instrument. Its verdict is what the
	// overwriting run has to earn too.
	control := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)

	controlErr := invarianceRun(control, &invarianceCounter{dir: control}, invarianceOptions{
		Switches: switches,
		Accounts: accounts,
	})
	if controlErr != nil {
		t.Fatalf("the control run failed: %v. It drives the counting instrument, which writes the "+
			"requested block and touches nothing else, so a healthy comparator has nothing to report "+
			"-- this failure is the loop's or the comparator's, and every assertion below would be "+
			"measuring it", controlErr)
	}

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	sw := &invarianceOverwriter{invarianceCounter: invarianceCounter{dir: dir}}

	err := invarianceRun(dir, sw, invarianceOptions{
		Switches: switches,
		Accounts: accounts,
	})

	if sw.overwritten != sw.calls() {
		t.Errorf("the instrument overwrote %d of the %d targets it was handed. It has to overwrite "+
			"every one of them, or this test is asserting that an aliasing bug nobody triggered "+
			"changed nothing", sw.overwritten, sw.calls())
	}

	if err != nil {
		t.Errorf("the run reported a failure while the control run -- same options, same correct write, "+
			"no overwriting -- reported %v. The only difference is that this switcher wrote over the "+
			"target slice it was handed, and a switcher must not be able to move the verdict by "+
			"writing to a value the comparison also reads:\n%v", controlErr, err)
	}

	if sw.calls() != switches {
		t.Errorf("the run performed %d of the %d switches it was asked for. An iteration that stopped "+
			"early stopped because the switcher reached the comparison's own copy of the account",
			sw.calls(), switches)
	}

	// What each call actually received. The instrument clones the target before
	// it overwrites anything, so these are the accounts as they ARRIVED -- and a
	// later iteration receiving a corrupted one is the aliasing outliving the
	// iteration that caused it.
	for i, got := range sw.targets {
		want := kept[i%len(kept)]

		if !invarianceEqualJSON(t, fmt.Sprintf("the target of call %d", i), got, want) {
			t.Errorf("call %d received %d bytes that are not %s (%d bytes). The loop alternates, so an "+
				"account written over in place comes back around: this call was asked to switch to "+
				"an account an earlier iteration corrupted",
				i, len(got), invarianceAccountLabel(i%len(kept)), len(want))
		}
	}

	// The caller's slice. invarianceAccounts hands over the blocks it built, and
	// a harness that lets a switcher write into them is a harness that changes
	// what its own caller asked for.
	for i := range accounts {
		if !bytes.Equal(accounts[i], kept[i]) {
			t.Errorf("%s changed during the run: %d bytes before, %d after (both withheld). The run "+
				"handed the switcher the caller's own bytes, and the switcher wrote to them",
				invarianceAccountLabel(i), len(kept[i]), len(accounts[i]))
		}
	}
}

// invarianceOverwriter is the correct writer with one addition: once the switch
// is done it overwrites EVERY BYTE of the target slice it was handed.
//
// It is not one of Task 4's reference doubles and must not be read as one. It
// performs a correct switch -- the requested block under claudeAiOauth, every
// other key exactly as it was read -- and the overwriting is the single
// behaviour amendment C is about: a switcher writing into the buffer it was
// given, which is the ordinary shape of copy(target, ...) and not damage.
type invarianceOverwriter struct {
	invarianceCounter

	// overwritten counts the targets it really did overwrite. Without it a
	// target too narrow to write into would be skipped silently, and the whole
	// test would be asserting that a bug nobody triggered changed nothing.
	overwritten int
}

// Switch writes the requested account and then overwrites the caller's slice.
//
// The write goes through the CLONE the counter recorded, never through the slice
// this method is about to overwrite. An instrument that wrote out of a buffer it
// then corrupted would be two bugs at once, and the assertions could not say
// which of them a failure was about.
func (o *invarianceOverwriter) Switch(ctx context.Context, target json.RawMessage) error {
	before, err := o.record(ctx, target)
	if err != nil {
		return err
	}

	requested := o.targets[o.calls()-1]

	if err := o.writeAccount(before, requested); err != nil {
		return err
	}

	if invarianceOverwriteInPlace(target) {
		o.overwritten++
	}

	return nil
}

// invarianceOverwriteInPlace fills raw with a JSON string of exactly its own
// width, reporting whether it could.
//
// In place and through the slice header it was handed, which is the whole point:
// a copy would demonstrate nothing. It stays a valid JSON value so that a run
// which does hand this slice on to the comparator fails on the VERDICT rather
// than on an encoder refusing invalid bytes -- the question is which value was
// judged, not whether the harness can marshal one.
func invarianceOverwriteInPlace(raw json.RawMessage) bool {
	if len(raw) < invarianceOverwriteMinWidth {
		return false
	}

	raw[0] = '"'
	for i := 1; i < len(raw)-1; i++ {
		raw[i] = invarianceOverwriteFill
	}
	raw[len(raw)-1] = '"'

	return true
}

// ---------------------------------------------------------------------------
// D -- an advance that would overflow is an error, not a wrapped timestamp
// ---------------------------------------------------------------------------

// TestInvarianceRotateRefusesAnExpiryItCannotAdvance pins amendment D:
// invarianceRotate refuses an expiry it cannot advance, rather than formatting
// was + invarianceRenewalLifetime and letting int64 wrap.
//
// Why it matters in a harness that plants absurd expiries on purpose.
// invarianceWithProbeExpiry already writes a timestamp from 1970 into every
// authorized entry so the no-clock assertion can watch where the renewal lands;
// the same door opens the other way. An expiry within one lifetime of the
// largest int64 wraps to a large NEGATIVE number, and the renewal writes it back
// as a perfectly valid JSON number -- a credential that expired several
// centuries before the epoch, produced by the injector, judged by the comparator
// as health, and reproducible only by whoever planted the value.
//
// The boundary is pinned from both sides, which is the row that keeps the fix
// honest. An implementation that refused anything merely large would pass every
// refusing row here and break the ordinary advance; one that refused nothing
// would pass the accepting rows and wrap. The accepting row at exactly one
// lifetime below the ceiling lands ON the ceiling, which is the largest advance
// that is not an overflow.
//
// The expiry is planted in ONE entry, and the sorted-first authorized one, so
// that "the refusal names the entry" is a claim about an entry this test chose
// rather than about whichever key a randomised map walk reached first.
func TestInvarianceRotateRefusesAnExpiryItCannotAdvance(t *testing.T) {
	const label = "the live file with one planted expiry"

	whole := invarianceFixture(t, materialiseMixedName, invarianceRotateSeed)
	key := invarianceFirstAuthorizedKey(t, label, whole)

	for _, tc := range []struct {
		name   string
		expiry int64
		refuse bool
		want   int64
		why    string
	}{
		{
			name:   "the largest timestamp an int64 holds",
			expiry: invarianceExpiryCeiling,
			refuse: true,
			why:    "every advance from here overflows, by a whole lifetime",
		},
		{
			name:   "one millisecond inside the last lifetime",
			expiry: invarianceExpiryCeiling - invarianceRenewalLifetime + 1,
			refuse: true,
			why:    "the narrowest overflow there is, and the one an off-by-one bound lets through",
		},
		{
			name:   "exactly one lifetime below the ceiling",
			expiry: invarianceExpiryCeiling - invarianceRenewalLifetime,
			refuse: false,
			want:   invarianceExpiryCeiling,
			why:    "the largest advance that is not an overflow: it lands on the ceiling itself",
		},
		{
			name:   "the ordinary probe expiry",
			expiry: invarianceProbeExpiry,
			refuse: false,
			want:   invarianceProbeExpiry + invarianceRenewalLifetime,
			why:    "the advance every iteration performs, which a bound must leave alone",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			planted := invarianceWithEntryExpiry(t, whole, key, tc.expiry)

			out, err := invarianceRotate(planted, invarianceRotateSeed, 0)

			if !tc.refuse {
				if err != nil {
					t.Fatalf("the injector refused an expiry it can advance (%s): %v. A bound that "+
						"refuses ordinary documents stops the loop rather than protecting it",
						tc.why, err)
				}

				got := invarianceExpiryOf(t, label+", renewed", out, key)
				if got != tc.want {
					t.Errorf("%s.%s advanced to %d, want %d: one lifetime of %d past what the document "+
						"carried", invarianceEntryPath(key), invarianceExpiryField, got, tc.want,
						invarianceRenewalLifetime)
				}

				return
			}

			if err == nil {
				t.Fatalf("the injector advanced %s.%s past what an int64 holds (%s) and returned %d "+
					"bytes with no error. The sum wraps to a large negative timestamp, and the "+
					"renewal writes it back as a valid JSON number nobody planted",
					invarianceEntryPath(key), invarianceExpiryField, tc.why, len(out))
			}

			if len(out) != 0 {
				t.Errorf("the injector returned %d bytes alongside its error. A caller that checks the "+
					"bytes and not the error would write them straight back over the live file",
					len(out))
			}

			msg := err.Error()

			invarianceCheckNoCredential(t, "the injector's refusal to advance an expiry", msg, planted)

			if !strings.Contains(msg, invarianceExpiryField) {
				t.Errorf("the refusal does not name the %s field: %v. An entry carries seven fields and "+
					"only one of them is a timestamp", invarianceExpiryField, err)
			}

			if !strings.Contains(msg, key) {
				t.Errorf("the refusal does not name the entry it is about: %v. The document carries "+
					"several authorized entries, and a refusal that says only 'an expiry' sends the "+
					"reader through all of them", err)
			}

			// The wrapped sum, computed here the way the injector would compute
			// it. A message carrying it is a message reporting a timestamp that
			// does not exist -- and it is the fingerprint of an implementation
			// that formatted the value first and checked afterwards.
			wrapped := fmt.Sprintf("%d", tc.expiry+invarianceRenewalLifetime)
			if strings.Contains(msg, wrapped) {
				t.Errorf("the refusal carries the wrapped sum. It is the value the advance must never "+
					"produce, and printing it says the injector computed it before deciding: %v", err)
			}
		})
	}
}

// invarianceFirstAuthorizedKey returns the sorted-first authorized entry of a
// document.
//
// Sorted-first because invarianceRotateServers walks its keys in sorted order
// and returns only the FIRST failure: planting in any later entry would leave the
// refusal describing whichever entry the walk happened to reach, and the
// assertion that names it would be about the wrong one.
func invarianceFirstAuthorizedKey(t *testing.T, label string, raw []byte) string {
	t.Helper()

	keys, servers := invarianceServers(t, label, raw)

	authorized, _ := invarianceSplitServers(t, label, keys, servers)
	if len(authorized) == 0 {
		t.Fatalf("%s carries no authorized entry, so there is nothing a renewal would advance and every "+
			"assertion about an advance would be about nothing", label)
	}

	return authorized[0]
}

// invarianceWithEntryExpiry returns the document with ONE named entry's expiry
// replaced by the given value.
//
// One entry and not every authorized one, unlike invarianceWithProbeExpiry: the
// assertions below read the refusal for the entry's key, and a probe planted
// everywhere would satisfy them whichever entry the injector was describing.
//
// The entry must already carry an expiry. Adding one would be planting a field
// the document never described -- CR-4's R4.2 damage -- and it would make the
// row a claim about an entry the renewal is not even asked to advance.
func invarianceWithEntryExpiry(t *testing.T, raw []byte, key string, expiry int64) []byte {
	t.Helper()

	const label = "the document one expiry is planted in"

	top := templateObject(t, label, raw)
	block := templateObjectField(t, label+"."+invarianceMCPKey, top, invarianceMCPKey)

	entry, held := block[key]
	if !held {
		t.Fatalf("%s carries no %s, so there is no entry to plant an expiry in", label,
			invarianceEntryPath(key))
	}

	fields := templateObject(t, label+"."+invarianceEntryPath(key), entry)

	if _, carried := fields[invarianceExpiryField]; !carried {
		t.Fatalf("%s carries no %s.%s. A renewal leaves an entry without one exactly as it found it, "+
			"so the assertion would be about an entry nobody advances", label,
			invarianceEntryPath(key), invarianceExpiryField)
	}

	fields[invarianceExpiryField] = json.RawMessage(fmt.Sprintf("%d", expiry))

	rewrittenEntry, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encoding %s with the planted expiry failed: %v", invarianceEntryPath(key), err)
	}

	block[key] = rewrittenEntry

	rewrittenBlock, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("encoding the %s block with the planted expiry failed: %v", invarianceMCPKey, err)
	}

	top[invarianceMCPKey] = rewrittenBlock

	out, err := json.Marshal(top)
	if err != nil {
		t.Fatalf("encoding the document with the planted expiry failed: %v", err)
	}

	return out
}

// invarianceExpiryOf reads one entry's expiry as a whole number of milliseconds.
//
// json.Number and never the float64 invarianceNumberField returns. A float64
// carries 53 bits of mantissa, so the largest timestamps this row is about --
// the ones at and just below the int64 ceiling -- all round to the same value
// through it, and an assertion built on that would agree with an implementation
// that landed a thousand milliseconds away.
func invarianceExpiryOf(t *testing.T, label string, raw []byte, key string) int64 {
	t.Helper()

	top := templateObject(t, label, raw)
	block := templateObjectField(t, label+"."+invarianceMCPKey, top, invarianceMCPKey)

	entry, held := block[key]
	if !held {
		t.Fatalf("%s carries no %s after the renewal", label, invarianceEntryPath(key))
	}

	fields := templateObject(t, label+"."+invarianceEntryPath(key), entry)

	rawExpiry, carried := fields[invarianceExpiryField]
	if !carried {
		t.Fatalf("%s carries no %s.%s after the renewal: the advance dropped the field rather than "+
			"moving it", label, invarianceEntryPath(key), invarianceExpiryField)
	}

	var number json.Number
	if err := json.Unmarshal(rawExpiry, &number); err != nil {
		t.Fatalf("reading %s.%s as a JSON number out of %d characters failed: %v", label,
			invarianceExpiryField, len(rawExpiry), err)
	}

	value, err := number.Int64()
	if err != nil {
		t.Fatalf("reading %s.%s as a whole number of milliseconds out of %d characters failed: %v. A "+
			"renewal that wrote a float, or a number too wide for an int64, wrote a timestamp no "+
			"reader of this file can use", label, invarianceExpiryField, len(rawExpiry), err)
	}

	return value
}

// ---------------------------------------------------------------------------
// The five reference doubles that must go red (R9.1-R9.5)
// ---------------------------------------------------------------------------
//
// Everything above this line passes just as well against a comparator that
// finds nothing. The sandbox is isolated, the loop counts, the renewal is
// deterministic and the report is safe to paste -- and a Compare that returned
// an empty report for every pair would leave every one of those assertions
// green. These five doubles are the only thing in the story that says
// otherwise, which is why the assertions here are written the long way round.
//
// Each double is a switcher shaped to break exactly one rule, and each row
// asserts three things about the failure rather than the one thing that is easy
// to assert:
//
//  1. WHICH FINDINGS. The rule, the kind and the path, read off the report the
//     run carries back -- never a substring search over rendered text. A
//     substring match for "CR-4" passes against a report that named the wrong
//     entry, and a check for `err != nil` passes against a harness that failed
//     because the sandbox was missing.
//  2. WHICH ITERATION. noop, wholeFile, emptying and dropRefresh fail at 0;
//     wrongTarget fails at 1, the first iteration that asks for account B. A
//     wrongTarget red at iteration 0 is a broken writer wearing the right
//     verdict, and TestInvarianceWrongTargetIsHealthyWhileItsAccountIsTheOneAsked
//     below closes that door from the other side by requiring a green run of
//     one iteration.
//  3. WHAT THE DOUBLE ACTUALLY DID. A no-op that could not open the file, or an
//     emptying double that emptied nothing, produces a red for a reason nobody
//     asserted -- and a red for the wrong reason is a passing test hiding a
//     broken rule. Every row therefore reads the file the double was handed and
//     the file it left, and states the damage it is supposed to have done.
//
// # Why the run's damage error has to be a type
//
// Point 1 is unreachable through text. Report.String renders paths and counts
// for an operator, and asserting over that string is asserting over a rendering
// choice: it cannot tell CR-4 emptied at mcpOAuth.<entry> from CR-4 emptied at
// mcpOAuth.<entry>.accessToken without reproducing the renderer's spacing, and
// it says nothing at all about the iteration. invarianceRun therefore returns
// its damage as *invarianceDamage, carrying the iteration and the report
// itself, and these rows recover it with errors.As.
//
// The type is ADDITIVE and its Error() renders exactly what the message
// rendered before it existed: invarianceCheckDamageRendering below re-states
// the four properties sub-task 3.3 already pins -- the iteration index, the
// damaged header, no healthy verdict, and the rendered report carried whole --
// so a typed error that quietly changed the text fails here as well as there.
//
// # The set of findings is asserted as "contains, and nothing unaccounted for"
//
// Three of these doubles legitimately produce more than the finding their
// requirement names, because one bug is visible to more than one clause: a
// no-op leaves a block that is both unchanged and not the account that was
// asked for, and wrongTarget at iteration 1 rewrites the block it already
// wrote. Requiring an exact set would therefore pin the accident rather than
// the rule.
//
// So each row names the findings it REQUIRES, and then says what else it
// tolerates and why. Anything outside the two lists fails the row -- a double
// that reached its rule by damaging more than it claims is red for a reason
// nobody asserted. Two rows (wholeFile, emptying, dropRefresh) tolerate nothing
// at all, which makes them equality assertions, and they say so.
//
// Nothing here prints a credential value. Rules, kinds, paths, key names,
// widths and iteration indices only (I-17), and the one message most likely to
// be pasted into an issue -- the run's own error -- is run through
// invarianceCheckNoCredential with the live document among its sources.

// invarianceRedSwitches is how many iterations each red row is allowed to
// perform.
//
// More than the iteration every double is expected to fail at, and deliberately
// so: "it stopped at iteration N" is only an assertion when the loop had
// somewhere further to go. A run of exactly N+1 would report the same index for
// a harness that stopped because it ran out of iterations.
const invarianceRedSwitches = 5

// The rule identifiers these rows assert against, written out here rather than
// taken from internal/credential.
//
// They are unexported there, and that is the right place for them: a test in
// another package that imported the constant would assert that the comparator
// agrees with itself. R9.1 to R9.5 name CR-1, CR-2 and CR-4 as text, and this
// is that text.
const (
	invarianceRuleAccount = "CR-1"
	invarianceRuleKeySet  = "CR-2"
	invarianceRuleMCP     = "CR-4"
)

// The finding kinds these rows assert against, for the same reason and with one
// more: kind is what tells two findings at one path apart. A key that vanished
// and a value that was blanked share a rule, a path and both widths, and they
// are two different switcher bugs -- dropRefresh below fails its row if the
// comparator reports one where it must report the other.
const (
	invarianceKindMissing     = "missing"
	invarianceKindEmptied     = "emptied"
	invarianceKindUnswitched  = "unswitched"
	invarianceKindMistargeted = "mistargeted"
)

// invarianceRedDouble is what each of the five answers beyond
// credential.Switcher: how many times it was called, and the live file as its
// FIRST call found it.
//
// Both are what makes point 3 above assertable. A switcher can be watched only
// through the seam it drives, so a double that records nothing can be asserted
// to have failed the run and nothing else -- and "the run failed" is exactly
// the assertion this group exists to be stronger than. The two methods come
// from invarianceCounter, which every double embeds, so the recording is one
// implementation rather than five.
type invarianceRedDouble interface {
	credential.Switcher

	calls() int
	startedFrom(t *testing.T) []byte
}

// The five doubles and the typed damage error, declared here so that a change
// to any of their shapes is a compile failure in the file that asserts on them
// rather than a row that quietly stops being about what it says.
var (
	_ invarianceRedDouble = (*invarianceNoop)(nil)
	_ invarianceRedDouble = (*invarianceWrongTarget)(nil)
	_ invarianceRedDouble = (*invarianceWholeFile)(nil)
	_ invarianceRedDouble = (*invarianceEmptying)(nil)
	_ invarianceRedDouble = (*invarianceDropRefresh)(nil)

	_ error = (*invarianceDamage)(nil)
)

// invarianceFindingSpec is one finding a row requires, in the three fields an
// operator acts on: which rule fired, where, and what shape the damage took.
//
// The widths are deliberately not part of it. They are character counts of
// values this file may not know and must never print, and a spec carrying them
// would pin the fixture's token widths into an assertion about a rule.
type invarianceFindingSpec struct {
	rule string
	path string
	kind string
}

// String renders a spec the way a report renders the finding it describes,
// minus the counts, so a failure message reads in the same shape as the text
// the reader will compare it against.
func (s invarianceFindingSpec) String() string {
	return fmt.Sprintf("%s %s %s", s.rule, s.path, s.kind)
}

// matches reports whether a finding is the one the spec describes.
func (s invarianceFindingSpec) matches(finding credential.Finding) bool {
	return finding.Rule == s.rule && finding.Path == s.path && finding.Kind == s.kind
}

// invarianceToleration is what a row accepts BEYOND the findings it requires,
// and the reason it accepts it.
//
// The reason is a field rather than a comment because it is printed: a row that
// fails on an unaccounted-for finding hands the reader both lists, and a
// toleration nobody can justify in one sentence is a row that should have been
// an equality.
//
// A nil ok is an equality assertion -- the required findings are the whole
// report -- and it is the default on purpose. Widening a row is then an edit
// somebody has to write a justification into.
type invarianceToleration struct {
	why string
	ok  func(finding credential.Finding) bool
}

// invarianceRedChecks is everything a row asserts about its own double, past
// the iteration and the call count every row shares.
type invarianceRedChecks struct {
	// want is the findings the report must carry. It is a function of t rather
	// than a slice because two of the doubles CHOOSE the entry they damage out
	// of the live file, so the path a finding must name is not known until the
	// run is over.
	want func(t *testing.T) []invarianceFindingSpec

	// tolerated is what else the report may carry.
	tolerated invarianceToleration

	// did asserts the double really performed the damage its name claims,
	// against the file it was handed and the file it left behind.
	did func(t *testing.T, dir string)
}

// TestInvarianceRedDoublesNameTheRuleTheyBreak drives each of the five doubles
// through the harness and asserts the failure names the rule, the kind and the
// path that double exists to reach (R9.1, R9.2, R9.3, R9.4, R9.5).
//
// One table and not five tests, because the five share every structural
// assertion -- the run failed, the error is recoverable, the loop stopped at
// the named iteration, the switcher was called that many times and no more, the
// report leaks nothing -- and a row that opted out of one of them by being
// written separately is the vacuous row this group cannot afford.
func TestInvarianceRedDoublesNameTheRuleTheyBreak(t *testing.T) {
	accounts := invarianceRequireAccounts(t)

	for _, tc := range []struct {
		name        string
		requirement string

		// iteration is the index the run must stop at, and it is as much of
		// the assertion as the rule is. A double that fails somewhere else
		// fails for a reason its requirement does not describe.
		iteration int

		// build makes the double and the checks that read it. The checks close
		// over the concrete double, so a row can ask it which entry it damaged
		// without widening the interface every row shares.
		build func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks)
	}{
		{
			name:        "noop writes nothing at all",
			requirement: "R9.1",
			iteration:   0,
			build: func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks) {
				double := &invarianceNoop{invarianceCounter: invarianceCounter{dir: dir}}

				return double, invarianceRedChecks{
					// R2.1 through CR-1: the block after the operation is the
					// block that was there before it, so nothing happened.
					// This is the finding that keeps the whole gate from being
					// vacuous -- a switcher that does nothing preserves every
					// other key perfectly, and every rule but this one says so.
					want: func(t *testing.T) []invarianceFindingSpec {
						return []invarianceFindingSpec{{
							rule: invarianceRuleAccount,
							path: invarianceAccountKey,
							kind: invarianceKindUnswitched,
						}}
					},
					tolerated: invarianceToleration{
						why: "CR-1 mistargeted at the same path: the run establishes the live file " +
							"from the sandbox seed, so the block a no-op leaves standing is also not " +
							"the account iteration 0 asked for. It is tolerated rather than required " +
							"because R9.1 is about the unswitched finding, and a harness that " +
							"happened to establish the file from account A would produce that one " +
							"alone",
						ok: func(finding credential.Finding) bool {
							return finding.Rule == invarianceRuleAccount &&
								finding.Path == invarianceAccountKey &&
								finding.Kind == invarianceKindMistargeted
						},
					},
					did: func(t *testing.T, dir string) {
						started := double.startedFrom(t)
						live := invarianceReadCredential(t, dir)

						// startedFrom fails the test when the double was never
						// called, so reading it here is also the assertion
						// that the double got as far as opening the file: a
						// no-op that could not read it would be red because
						// the harness broke, not because nothing was written.
						if !bytes.Equal(live, started) {
							t.Errorf("the live file is %d bytes and the file the no-op double was "+
								"handed was %d, and they are not the same bytes. This double is "+
								"asserted to write NOTHING -- one that wrote something reached "+
								"CR-1 by a route R9.1 does not describe", len(live), len(started))
						}
					},
				}
			},
		},
		{
			name:        "wrongTarget always writes account A",
			requirement: "R9.2",
			// The first iteration that asks for account B, and the whole point
			// of the row. Iteration 0 asks for A and this double writes A, so a
			// red there would be a broken writer rather than a wrong target --
			// which is why the green half of this claim is asserted separately
			// below.
			iteration: 1,
			build: func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks) {
				double := &invarianceWrongTarget{invarianceCounter: invarianceCounter{dir: dir}}

				return double, invarianceRedChecks{
					// R2.2 through CR-1: the block after the operation is not
					// the account that was requested. Preserving everything is
					// not enough if the account is wrong.
					want: func(t *testing.T) []invarianceFindingSpec {
						return []invarianceFindingSpec{{
							rule: invarianceRuleAccount,
							path: invarianceAccountKey,
							kind: invarianceKindMistargeted,
						}}
					},
					tolerated: invarianceToleration{
						why: "CR-1 unswitched at the same path: iteration 0 already left account A " +
							"in the file, so writing account A again at iteration 1 is also 'nothing " +
							"happened'. R9.2 is about the target, and requiring the second finding " +
							"would make the row depend on what the previous iteration wrote",
						ok: func(finding credential.Finding) bool {
							return finding.Rule == invarianceRuleAccount &&
								finding.Path == invarianceAccountKey &&
								finding.Kind == invarianceKindUnswitched
						},
					},
					did: func(t *testing.T, dir string) {
						const label = "the live file the wrongTarget double left"

						live := invarianceReadCredential(t, dir)
						block := invarianceAccountBlock(t, label, live)

						if !invarianceEqualJSON(t, label+" against account A", block, accounts[0]) {
							t.Errorf("%s does not hold %s. The double is asserted to write account A "+
								"whatever it is asked for, and one that wrote something else reached "+
								"CR-1 mistargeted without being off TARGET",
								label, invarianceAccountLabel(0))
						}

						if invarianceEqualJSON(t, label+" against account B", block, accounts[1]) {
							t.Errorf("%s holds %s, the account iteration %d asked for. The mistargeted "+
								"finding then describes a switch that landed where it was told, and "+
								"the row is about the comparator rather than about the double",
								label, invarianceAccountLabel(1), 1)
						}
					},
				}
			},
		},
		{
			name:        "wholeFile writes the account block and nothing else",
			requirement: "R9.3",
			iteration:   0,
			build: func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks) {
				double := &invarianceWholeFile{invarianceCounter: invarianceCounter{dir: dir}}

				return double, invarianceRedChecks{
					// R3.1 through CR-2, twice. I-1's headline damage is that
					// the MCP block and the organization identifier go with the
					// file that was replaced, and the PAIR is the assertion: a
					// comparator that reported one of them would leave an
					// operator reconnecting seven servers they were never told
					// about.
					want: func(t *testing.T) []invarianceFindingSpec {
						return []invarianceFindingSpec{
							{
								rule: invarianceRuleKeySet,
								path: invarianceMCPKey,
								kind: invarianceKindMissing,
							},
							{
								rule: invarianceRuleKeySet,
								path: invarianceOrganizationKey,
								kind: invarianceKindMissing,
							},
						}
					},
					// Nothing, which makes this row an equality: the fixture
					// carries three top-level keys, this double writes one of
					// them, and the two it drops are the whole report. CR-1 is
					// silent because the account block IS the requested one,
					// CR-3 says nothing about a key that is on one side only,
					// and CR-4 has no block left to walk.
					tolerated: invarianceToleration{},
					did: func(t *testing.T, dir string) {
						const label = "the live file the wholeFile double left"

						live := invarianceReadCredential(t, dir)
						top := templateObject(t, label, live)

						if len(top) != 1 {
							t.Errorf("%s carries the top-level keys %v, want exactly [%s]. This double "+
								"is asserted to write the account block AND NOTHING ELSE, and one "+
								"that left another key standing is not the whole-file replacement "+
								"R9.3 is about", label, invarianceFieldNames(top), invarianceAccountKey)
						}

						if _, held := top[invarianceAccountKey]; !held {
							t.Fatalf("%s carries no %s at all. The double wrote a file with no account "+
								"block in it, which is CR-1's missing finding and a different bug "+
								"from the one this row asserts", label, invarianceAccountKey)
						}

						invarianceCheckAccountIs(t, label, live, accounts[0], 0)
					},
				}
			},
		},
		{
			name:        "emptying blanks one authorized entry's access token",
			requirement: "R9.4",
			iteration:   0,
			build: func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks) {
				double := &invarianceEmptying{invarianceCounter: invarianceCounter{dir: dir}}

				return double, invarianceRedChecks{
					// R4.3 through CR-4, at the FIELD's own path. This is the
					// row a key-set comparison misses entirely: the keys are
					// identical on both sides and the entry is damaged.
					want: func(t *testing.T) []invarianceFindingSpec {
						return []invarianceFindingSpec{{
							rule: invarianceRuleMCP,
							path: invarianceFindingFieldPath(t, double.damaged(t), invarianceRenewalAccessKey),
							kind: invarianceKindEmptied,
						}}
					},
					// Nothing: an access token blanked in place changes no key
					// set, touches no other top-level key and leaves the entry
					// able to renew itself, so one finding is the whole report.
					// An extra one means the double damaged more than it says
					// -- or that CR-4 reported the same damage twice.
					tolerated: invarianceToleration{},
					did: func(t *testing.T, dir string) {
						const (
							startedLabel = "the file the emptying double was handed"
							liveLabel    = "the live file the emptying double left"
						)

						started := double.startedFrom(t)
						live := invarianceReadCredential(t, dir)
						key := double.damaged(t)

						// An entry that was never authorized carries an empty
						// access token in a healthy file -- three of the seven
						// servers on the reference machine do. Blanking one of
						// those damages nothing, and the row would then be
						// asserting that a rule fired on health.
						invarianceCheckAuthorizedEntry(t, startedLabel, started, key)

						was, held := templateStringField(t, startedLabel+"."+invarianceEntryPath(key),
							invarianceEntryFields(t, startedLabel, started, key),
							invarianceRenewalAccessKey)
						if !held || strings.TrimSpace(was) == "" {
							t.Fatalf("%s already carried no usable %s.%s, so there was nothing for this "+
								"double to empty and the red belongs to something else", startedLabel,
								invarianceEntryPath(key), invarianceRenewalAccessKey)
						}

						fields := invarianceEntryFields(t, liveLabel, live, key)

						now, present := templateStringField(t, liveLabel+"."+invarianceEntryPath(key),
							fields, invarianceRenewalAccessKey)

						switch {
						case !present:
							t.Errorf("%s no longer carries %s.%s at all. This double BLANKS the field "+
								"and keeps the key: a deletion is R4.2's damage, and it reaches CR-4 "+
								"by a route R9.4 does not describe", liveLabel,
								invarianceEntryPath(key), invarianceRenewalAccessKey)

						case strings.TrimSpace(now) != "":
							t.Errorf("%s still holds a %d-character %s.%s (withheld here on purpose). "+
								"A double asserted to empty a field and observed not to have emptied "+
								"it produced its red for a reason nobody asserted", liveLabel,
								len(now), invarianceEntryPath(key), invarianceRenewalAccessKey)
						}

						// The switch itself still has to have happened. If the
						// double also failed to write the account block, CR-1
						// would fire as well and the single-finding equality
						// above would already have failed -- this states the
						// same requirement where a reader will look for it.
						invarianceCheckAccountIs(t, liveLabel, live, accounts[0], 0)
					},
				}
			},
		},
		{
			name:        "dropRefresh deletes one authorized entry's refresh token",
			requirement: "R9.5",
			iteration:   0,
			build: func(t *testing.T, dir string) (invarianceRedDouble, invarianceRedChecks) {
				double := &invarianceDropRefresh{invarianceCounter: invarianceCounter{dir: dir}}

				return double, invarianceRedChecks{
					// Two findings, and they are two different facts about one
					// deletion. R4.2 at the FIELD -- the key is gone -- and
					// R4.4 at the ENTRY: this server can no longer renew itself
					// without a browser round trip. Requiring only the first
					// would let a comparator that never asks the renewability
					// question pass, and that question is the one ROADMAP 0.1.2
					// writes as "no entry lost its refreshToken".
					want: func(t *testing.T) []invarianceFindingSpec {
						key := double.damaged(t)

						return []invarianceFindingSpec{
							{
								rule: invarianceRuleMCP,
								path: invarianceFindingFieldPath(t, key, invarianceRefreshField),
								kind: invarianceKindMissing,
							},
							{
								rule: invarianceRuleMCP,
								path: invarianceFindingEntryPath(t, key),
								kind: invarianceKindEmptied,
							},
						}
					},
					// Nothing: one deleted key is one field-set finding and one
					// lost-renewability finding, and no third rule has anything
					// to say about it. Tolerating an extra here would hide the
					// mistake this row is most exposed to -- CR-4 reporting the
					// entry-level finding at the field's path, or the reverse,
					// which would collapse two facts into one path reported
					// twice.
					tolerated: invarianceToleration{},
					did: func(t *testing.T, dir string) {
						const (
							startedLabel = "the file the dropRefresh double was handed"
							liveLabel    = "the live file the dropRefresh double left"
						)

						started := double.startedFrom(t)
						live := invarianceReadCredential(t, dir)
						key := double.damaged(t)

						// This also settles the before side of R4.4: an entry
						// is authorized here exactly when it carried a
						// non-empty refresh token, which is the capability the
						// deletion is asserted to have taken away. A registered
						// entry has none to lose, and deleting nothing would
						// leave the row asserting a finding about health.
						invarianceCheckAuthorizedEntry(t, startedLabel, started, key)

						fields := invarianceEntryFields(t, liveLabel, live, key)

						if _, still := fields[invarianceRefreshField]; still {
							t.Errorf("%s still carries %s.%s. This double is asserted to DELETE the "+
								"key, and a red produced without deleting it is a red for another "+
								"reason", liveLabel, invarianceEntryPath(key), invarianceRefreshField)
						}

						invarianceCheckAccountIs(t, liveLabel, live, accounts[0], 0)
					},
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)

			double, checks := tc.build(t, dir)

			err := invarianceRun(dir, double, invarianceOptions{Switches: invarianceRedSwitches})
			if err == nil {
				t.Fatalf("%s: the run reported success over %d iterations against a switcher that %s. "+
					"A comparator that cannot fail here reports health on damage, and every green run "+
					"in this file above is then evidence of nothing",
					tc.requirement, invarianceRedSwitches, tc.name)
			}

			// errors.As and never a substring search. The findings are what
			// this group asserts, and rendered text cannot be asked which rule
			// fired at which path -- see the section banner.
			var damage *invarianceDamage
			if !errors.As(err, &damage) {
				t.Fatalf("%s: the run failed with an error no caller can read the findings out of: %v. "+
					"A damaged verdict has to arrive as *invarianceDamage carrying the iteration and "+
					"the report, or the only assertion available is that something went wrong",
					tc.requirement, err)
			}

			if damage.Iteration != tc.iteration {
				t.Errorf("%s: the run stopped at iteration %d, want %d. The index is as much of the "+
					"requirement as the rule is: a double that fails somewhere else fails for a "+
					"reason its requirement does not describe", tc.requirement, damage.Iteration,
					tc.iteration)
			}

			if got := double.calls(); got != tc.iteration+1 {
				t.Errorf("%s: the switcher was called %d times, want %d -- every call up to the damaged "+
					"one and none after it. A loop that runs on past damage overwrites the evidence "+
					"with the next iteration's file", tc.requirement, got, tc.iteration+1)
			}

			invarianceCheckFindings(t, tc.requirement, damage.Report, checks.want(t), checks.tolerated)

			invarianceCheckDamageRendering(t, tc.requirement, err, damage)

			// I-17, on the text an operator pastes into an issue. The live
			// document is a source as well as the one the double started from:
			// the file the run leaves behind is the one the report is ABOUT,
			// and for wholeFile it is the only place the account block sits.
			invarianceCheckNoCredential(t, "the damage report from the "+tc.name+" double", err.Error(),
				double.startedFrom(t), invarianceReadCredential(t, dir), accounts[0], accounts[1])

			checks.did(t, dir)
		})
	}
}

// TestInvarianceWrongTargetIsHealthyWhileItsAccountIsTheOneAsked is the other
// half of R9.2, and without it the red row above is satisfied by a switcher
// that is simply broken.
//
// "It fails at the first B iteration" is two claims: it fails there, and it did
// NOT fail before there. The second one is what makes the failure about the
// target -- a double that cannot write a credential file at all would be red at
// iteration 0 and red at iteration 1, and the red row alone cannot tell the two
// apart because it never sees a healthy verdict out of this double.
//
// One iteration, and one exactly. Iteration 0 asks for account A, this double
// writes account A, and every other key is written back as it was read: there
// is nothing for any of the four rules to report, so a failure here is the
// double's own and never the comparator's.
func TestInvarianceWrongTargetIsHealthyWhileItsAccountIsTheOneAsked(t *testing.T) {
	const label = "the live file the wrongTarget double left after one iteration"

	accounts := invarianceRequireAccounts(t)

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	double := &invarianceWrongTarget{invarianceCounter: invarianceCounter{dir: dir}}

	if err := invarianceRun(dir, double, invarianceOptions{Switches: 1}); err != nil {
		t.Fatalf("the single-iteration run failed: %v. Iteration 0 asks for %s and this double writes "+
			"%s while preserving every other key, so the verdict has to be healthy. A double that is "+
			"red here is red because it cannot write the file, and its red at iteration 1 would say "+
			"nothing about the account it wrote", err, invarianceAccountLabel(0), invarianceAccountLabel(0))
	}

	if got := double.calls(); got != 1 {
		t.Errorf("the switcher was called %d times, want 1. A run that performed nothing reports "+
			"success too, and the healthy verdict this test is about would then be a verdict on an "+
			"operation nobody performed", got)
	}

	invarianceCheckAccountIs(t, label, invarianceReadCredential(t, dir), accounts[0], 0)
}

// invarianceCheckFindings asserts a report carries every finding a row requires
// and nothing the row has not accounted for.
//
// Rule, path and kind, compared field by field against the report the run
// carried back. Not a substring of the rendered text: "CR-4" appears in a
// report that named the wrong entry, "mcpOAuth" appears in every path CR-4
// produces, and neither says which finding the comparator actually made.
//
// The second loop is what stops this from being a "contains" check that grows
// weaker as doubles grow more damaging. A double that reached its rule while
// breaking two others is red for reasons nobody asserted, and one of those
// reasons will be the one that survives a bug in the rule this row is about.
//
// Nothing printed here is a value: the report renders paths and counts by
// construction, and the specs carry key names.
func invarianceCheckFindings(t *testing.T, requirement string, report credential.Report,
	want []invarianceFindingSpec, tolerated invarianceToleration) {
	t.Helper()

	if report.Healthy() {
		t.Fatalf("%s: the run stopped with a damage error carrying a report of no findings. Something "+
			"failed the run and it was not the comparison, so the rule this row is about was never "+
			"observed to fire", requirement)
	}

	for _, spec := range want {
		found := false

		for _, finding := range report.Findings {
			if spec.matches(finding) {
				found = true
				break
			}
		}

		if !found {
			t.Errorf("%s: the report names no %q finding. What it names is:\n%s\nA double that failed "+
				"for the wrong reason is a passing test hiding a broken rule, which is why the row "+
				"asserts the rule, the kind AND the path rather than that the run failed",
				requirement, spec, report)
		}
	}

	for _, finding := range report.Findings {
		if invarianceSpecified(want, finding) {
			continue
		}

		if tolerated.ok != nil && tolerated.ok(finding) {
			continue
		}

		t.Errorf("%s: the report also carries %q, which this row does not account for. It requires %s, "+
			"and tolerates beyond them: %s. Either the double damaged more than it claims -- in which "+
			"case its red is not the one the requirement names -- or a rule fired where it should "+
			"not", requirement,
			invarianceFindingSpec{rule: finding.Rule, path: finding.Path, kind: finding.Kind},
			invarianceRenderSpecs(want), invarianceRenderToleration(tolerated))
	}
}

// invarianceSpecified reports whether a finding is one of the required ones.
func invarianceSpecified(want []invarianceFindingSpec, finding credential.Finding) bool {
	for _, spec := range want {
		if spec.matches(finding) {
			return true
		}
	}

	return false
}

// invarianceRenderSpecs lists required findings for a failure message.
func invarianceRenderSpecs(want []invarianceFindingSpec) string {
	rendered := make([]string, 0, len(want))
	for _, spec := range want {
		rendered = append(rendered, spec.String())
	}

	return "[" + strings.Join(rendered, "; ") + "]"
}

// invarianceRenderToleration says what a row tolerates, including when the
// answer is nothing.
//
// "nothing" is spelled out rather than left blank, because a blank there reads
// as a message that lost a field: a row whose required findings are the whole
// report is making a stronger claim than one that tolerates something, and the
// reader has to be able to tell which they are looking at.
func invarianceRenderToleration(tolerated invarianceToleration) string {
	if tolerated.ok == nil {
		return "nothing -- the required findings are the whole report"
	}

	return tolerated.why
}

// invarianceCheckDamageRendering re-states, against the typed error, the four
// properties sub-task 3.3 already pins about the run's damage message.
//
// The type is additive: Error() has to render exactly what the message rendered
// before *invarianceDamage existed. Asserting it here rather than trusting the
// older tests is what makes that a property of the TYPE -- those tests drive
// the measuring instruments, and a typed error that changed the text for the
// doubles alone would leave them green.
//
// The rendered report is asserted as a whole substring rather than field by
// field. That is the strong form: it says the message carries Report.String's
// own output, so a hand-written summary that happened to mention the right rule
// would fail, and the reader of a failing run gets every finding rather than
// the first.
func invarianceCheckDamageRendering(t *testing.T, requirement string, err error, damage *invarianceDamage) {
	t.Helper()

	msg := err.Error()

	if !strings.Contains(msg, fmt.Sprintf("%d", damage.Iteration)) {
		t.Errorf("%s: the error does not name the iteration %d the damage was found at: %v. R8.2 is "+
			"'stop AT that iteration and report the index', and the typed error may not take that out "+
			"of the text", requirement, damage.Iteration, err)
	}

	if !strings.Contains(msg, damage.Report.String()) {
		t.Errorf("%s: the error does not carry the rendered report it is holding: %v. The type is "+
			"additive -- it adds a way to READ the findings, and Error() still renders the full "+
			"report R8.2 asks for", requirement, err)
	}

	if !strings.Contains(msg, invarianceDamagedHeader) {
		t.Errorf("%s: the error does not carry the damaged header %q: %v. Anything reading this by "+
			"line has to be able to tell a verdict from a note about one",
			requirement, invarianceDamagedHeader, err)
	}

	if strings.Contains(msg, invarianceHealthyVerdict) {
		t.Errorf("%s: the error carries the healthy verdict %q as well as the damage: %v. Anything "+
			"reading this by line can then be handed either answer",
			requirement, invarianceHealthyVerdict, err)
	}
}

// invarianceFindingEntryPath is the path CR-4 reports one server entry at: the
// block, a dot, and the key the block holds the entry under.
//
// Built here rather than read off the comparator, because a test that asked the
// comparator where it reports damage would agree with it whatever it answered.
//
// The key is checked for the characters that would make the comparator quote it
// instead of splicing it in bare. Every key in the committed fixtures is
// letters, digits and hyphens, so the two renderings agree today -- and a
// fixture that later carried a key with a dot or a space in it would make this
// helper silently wrong rather than loudly wrong, which is what the check is
// for.
func invarianceFindingEntryPath(t *testing.T, key string) string {
	t.Helper()

	if key == "" {
		t.Fatalf("a server entry with an empty key cannot be named in a path, so there is no finding " +
			"to assert against")
	}

	if strings.ContainsAny(key, ". \"\\") {
		t.Fatalf("the server key of width %d carries a path or line separator, a quote or a backslash "+
			"(withheld here), so the comparator renders it quoted and this helper's bare path would "+
			"assert against text no rule produces", len(key))
	}

	for _, r := range key {
		if r < 0x20 || r > 0x7e {
			t.Fatalf("the server key of width %d carries a rune the comparator escapes rather than "+
				"splices, so this helper's bare path would assert against text no rule produces",
				len(key))
		}
	}

	return invarianceMCPKey + "." + key
}

// invarianceFindingFieldPath is the path CR-4 reports one field of one entry
// at. It composes through the entry path above, so the two levels cannot start
// disagreeing about how a key is rendered.
func invarianceFindingFieldPath(t *testing.T, key, field string) string {
	t.Helper()

	return invarianceFindingEntryPath(t, key) + "." + field
}

// invarianceAccountBlock lifts the account block out of a document, failing the
// test when there is none: every caller is about to compare it against the
// account that was requested, and "there was no block" is a different finding
// from "the block was the wrong one".
func invarianceAccountBlock(t *testing.T, label string, raw []byte) json.RawMessage {
	t.Helper()

	top := templateObject(t, label, raw)

	block, held := top[invarianceAccountKey]
	if !held {
		t.Fatalf("%s carries no %s block", label, invarianceAccountKey)
	}

	return block
}

// invarianceCheckAccountIs asserts a document's account block is the account at
// index, by canonical equality.
//
// It is what makes a red about MCP damage a red about MCP damage: a double that
// also failed to write the account block would trip CR-1 as well, and a row
// asserting one CR-4 finding would then be failing for two reasons and saying
// so for one.
//
// The blocks are compared and counted, never printed (I-17).
func invarianceCheckAccountIs(t *testing.T, label string, raw []byte, want json.RawMessage, index int) {
	t.Helper()

	block := invarianceAccountBlock(t, label, raw)

	if !invarianceEqualJSON(t, label+" against "+invarianceAccountLabel(index), block, want) {
		t.Errorf("%s holds a %d-character account block that is not %s (%d characters). The double is "+
			"asserted to perform the switch and damage one thing beside it, and one that got the "+
			"account wrong too is red for a reason this row does not name",
			label, len(block), invarianceAccountLabel(index), len(want))
	}
}

// invarianceEntryFields returns one server entry's fields, failing the test when
// the entry is not there.
//
// A caller reaching for a field of an entry that vanished is asking a question
// about damage nobody asserted -- an entry that is GONE is CR-4's missing
// finding at the entry, a different bug from the field-level ones these rows are
// about -- so the absence is fatal here rather than an empty map that would read
// as "the field is not there either".
func invarianceEntryFields(t *testing.T, label string, raw []byte, key string) map[string]json.RawMessage {
	t.Helper()

	top := templateObject(t, label, raw)

	block := templateObjectField(t, label+"."+invarianceMCPKey, top, invarianceMCPKey)
	if len(block) == 0 {
		t.Fatalf("%s carries no %s entries at all, so there is no entry to read a field off",
			label, invarianceMCPKey)
	}

	entry, held := block[key]
	if !held {
		t.Fatalf("%s carries no %s", label, invarianceEntryPath(key))
	}

	return templateObject(t, label+"."+invarianceEntryPath(key), entry)
}

// invarianceCheckAuthorizedEntry asserts the entry a double damaged is one that
// had something to lose.
//
// Three of the seven servers in the mixed fixture are registered and never
// authorized: they carry an empty access token, no refresh token, no expiry and
// no scope, and I-1 calls that health. A double that picked one of those would
// blank a token that was already blank, or delete a key that was never there,
// and the comparator would rightly report nothing -- so the row would be
// asserting that a rule fires on a healthy file rather than that it discriminates.
//
// The double's own answer is what is checked, rather than a key written down
// here: it chooses the entry out of the file it was handed, and an assertion
// against a hard-coded key would break the moment the fixture's key order
// changed while proving nothing extra.
func invarianceCheckAuthorizedEntry(t *testing.T, label string, raw []byte, key string) {
	t.Helper()

	if key == "" {
		t.Fatalf("%s: the double reports having damaged no entry at all. A red produced without "+
			"damaging anything is a red for another reason", label)
	}

	keys, servers := invarianceServers(t, label, raw)
	authorized, unauthorized := invarianceSplitServers(t, label, keys, servers)

	for _, candidate := range authorized {
		if candidate == key {
			return
		}
	}

	t.Fatalf("%s: the double damaged %s, which is not one of the %d authorized entries %v -- the %d "+
		"registered-but-never-authorized ones are %v. Those carry an empty access token and no "+
		"refresh token in a HEALTHY file, so damaging one of them damages nothing and the finding "+
		"this row asserts would be a rule firing on health",
		label, invarianceEntryPath(key), len(authorized), authorized, len(unauthorized), unauthorized)
}

// ---------------------------------------------------------------------------
// The five doubles themselves
// ---------------------------------------------------------------------------
//
// Each is invarianceCounter plus ONE deviation, and the deviation is the whole
// of what it is. The counting base is extended rather than reimplemented for
// two reasons the rows above depend on:
//
//   - it already performs the CORRECT key-wise write -- decode the top level,
//     replace claudeAiOauth, re-encode, every other value written back as the
//     bytes it was read as -- so a double's red can only come from its own
//     deviation. A second writer written from scratch would be a second chance
//     to get the correct part of "correct except for one thing" wrong, and a
//     double whose accidental damage reaches its own rule is a red nobody
//     asserted;
//   - it already records the call count and the live file as the FIRST call
//     found it, which is what lets a row assert what the double actually DID
//     rather than only that the run failed.
//
// None of them opens a file. Every read and every write goes through the
// counter's guarded path, which resolves the live file inside the sandbox at
// each access and refuses a directory that is empty, relative or an existing
// symlink. A double that reached around the guard would be the one piece of
// this harness able to leave a materialised credential outside t.TempDir().
//
// Four of the five damage the document. The fifth damages it by leaving it
// exactly as it found it, which is the whole of the requirement it carries.

// invarianceAmendment is what one double does to the decoded top level after the
// correct key-wise switch has been applied to it and before it is written back.
//
// It returns an error because a double that CANNOT perform the damage it is
// named for has to say so rather than write a file it did not damage. The loop
// then stops with a switch failure, which no row can mistake for a verdict: a
// switch failure is not an *invarianceDamage, so errors.As fails loudly instead
// of a row passing against a comparator that never fired.
type invarianceAmendment func(top map[string]json.RawMessage) error

// switchKeywise is the correct key-wise write with one hook in it: record the
// call, read the live file, decode the top level, put the requested block under
// claudeAiOauth, let amend damage whatever it damages, and write the result back
// through the guard.
//
// A nil amendment is the correct switch and nothing else, which is exactly what
// sub-task 4.2's two green doubles are -- this helper with nothing to add, and
// this helper with the sanctioned renewal to add -- so they reuse it as it
// stands.
//
// It is written here rather than beside writeAccount because it is Task 4's
// shape and not the measuring instruments'. Those four damage at ONE chosen
// call and switch correctly at every other; these five deviate on every call by
// construction, and there is no `at` to check.
func (c *invarianceCounter) switchKeywise(ctx context.Context, target json.RawMessage,
	amend invarianceAmendment) error {
	before, err := c.record(ctx, target)
	if err != nil {
		return err
	}

	top, err := c.decode(before)
	if err != nil {
		return err
	}

	// The switch itself, first and always. Everything past this line is the
	// double's deviation, and a row asserting one CR-4 finding would fail twice
	// over against a double that also forgot to switch -- once on the finding
	// it required and once on CR-1, which it does not tolerate.
	top[invarianceAccountKey] = target

	if amend != nil {
		if err := amend(top); err != nil {
			return err
		}
	}

	return c.encode(top)
}

// invarianceNoop reports success and writes nothing at all (R9.1).
//
// The double that keeps this whole gate from being vacuous. It preserves every
// key, every value, every entry and every token perfectly -- CR-2, CR-3 and CR-4
// have nothing whatever to say about it -- and it did not do the one thing it
// was asked to do. Only CR-1 can tell, which is why R9.1 has to be OBSERVED to
// fail rather than assumed: a comparator missing that rule is green on a hundred
// iterations of nothing happening.
//
// It still READS the live file, through the counter's record, and that read is
// not decoration. It is what makes "this double wrote nothing" assertable: the
// row compares the file the double was handed against the file it left, and a
// no-op that could not reach the file would fail the run as a switch error --
// red, and for a reason nobody asserted.
type invarianceNoop struct {
	invarianceCounter
}

// Switch records the call and returns success, having written nothing.
//
// A nil error is a CLAIM that the switch happened, and the loop never takes it
// as one: it re-reads the file and asks CR-1 whether the account block is the
// requested one. This double is that claim at its emptiest.
func (n *invarianceNoop) Switch(ctx context.Context, target json.RawMessage) error {
	_, err := n.record(ctx, target)

	return err
}

// invarianceWrongTarget performs a perfectly correct key-wise switch onto the
// wrong account (R9.2).
//
// Preserving everything is not enough if the account is wrong. Every rule except
// CR-1 reports health here -- the key set is intact, the untouched top-level
// values are untouched, every MCP entry comes through whole -- and the operator
// is left on the account they asked to leave.
//
// # Why it writes the account it was asked for FIRST
//
// Rather than a block written down here. Iteration 0 asks for account A, so this
// writes A and the comparison is healthy; iteration 1 asks for B, it writes A
// again, and CR-1 reports the mistargeting. That green-then-red pair is the
// whole claim, and a double whose account came from anywhere but the run's own
// first target could be red at iteration 0 for a reason that has nothing to do
// with the target -- which would still satisfy "it fails at the first B
// iteration". TestInvarianceWrongTargetIsHealthyWhileItsAccountIsTheOneAsked
// closes that door from the other side; this closes it by construction.
type invarianceWrongTarget struct {
	invarianceCounter
}

// Switch writes the first account it ever saw, key-wise, whatever it was asked
// for.
//
// The block comes out of the counter's own recorded clone and never out of the
// caller's slice. The loop hands over a fresh copy per iteration and owns the
// one it reuses, so a double holding on to the argument would be writing
// whatever that slice later became.
func (w *invarianceWrongTarget) Switch(ctx context.Context, target json.RawMessage) error {
	return w.switchKeywise(ctx, target, func(top map[string]json.RawMessage) error {
		// Over the top of the correct write, which is precisely what this
		// double is: the switch is performed properly and then aimed elsewhere.
		top[invarianceAccountKey] = w.targets[0]

		return nil
	})
}

// invarianceWholeFile writes {"claudeAiOauth": target} and nothing else (R9.3).
//
// I-1's headline damage, and the shape a naive implementation reaches for: the
// switch is performed by serialising the account block over the file, so the MCP
// block and the organization identifier go with the file that was replaced. The
// account itself is perfect -- CR-1 has nothing to report about it -- and the
// operator reconnects seven MCP servers nobody told them about.
//
// TWO findings and not one, which is what R9.3 is about. A comparator that named
// the MCP block and stayed silent about organizationUuid would describe half the
// damage, and half a description of this bug is the half that gets fixed.
type invarianceWholeFile struct {
	invarianceCounter
}

// Switch replaces the whole document with the account block.
//
// It records first, and so reads the file it is about to throw away. A real
// whole-file writer would have no reason to; this one does, because startedFrom
// is what the row measures the damage against.
func (w *invarianceWholeFile) Switch(ctx context.Context, target json.RawMessage) error {
	if _, err := w.record(ctx, target); err != nil {
		return err
	}

	return w.encode(map[string]json.RawMessage{invarianceAccountKey: target})
}

// invarianceDamagedEntry records which server entry a double damaged, for the
// two doubles that CHOOSE one out of the live file.
//
// The choice cannot be written down beside the assertion. Which entries are
// authorized is a fact about the fixture, and a row comparing against a key
// somebody typed would break the moment the fixture's keys changed while proving
// nothing extra. So the double answers, and the row asserts the answer is one of
// the authorized entries of the file the double was handed.
//
// One embedded recorder rather than a field and its methods per double, and it
// carries both halves of the book: damageOneEntry writes the entry down as it
// damages it, and damaged reads it back for the row. Keeping them together is
// what lets "the double damaged nothing" be refused in one place instead of two.
type invarianceDamagedEntry struct {
	entry string
}

// damaged is the entry the double really damaged.
//
// It fails the test when there is none rather than returning the empty string:
// an empty key composes into a path no rule ever reports, so the row would fail
// on a finding it could not find while the actual fault was a double that
// damaged nothing at all.
func (d *invarianceDamagedEntry) damaged(t *testing.T) string {
	t.Helper()

	if d.entry == "" {
		t.Fatalf("the double reports having damaged no %s entry at all. Whatever made its run fail was "+
			"not the damage its requirement names, and a red for the wrong reason is a passing test "+
			"hiding a broken rule", invarianceMCPKey)
	}

	return d.entry
}

// damageOneEntry is the amendment both entry-damaging doubles switch through:
// find the sorted-first entry eligible accepts, damage it, and RECORD which one
// it was.
//
// The recording lives inside the amendment rather than beside each call site,
// which is what makes it structural. "The double really did what it claims" is
// the third thing every row asserts, and a double that damaged an entry and
// forgot to name it would be red with no way left to check the red was its own
// -- so forgetting is made impossible rather than remembered.
func (d *invarianceDamagedEntry) damageOneEntry(wanted string,
	eligible func(fields map[string]json.RawMessage) bool,
	damage func(fields map[string]json.RawMessage)) invarianceAmendment {
	return func(top map[string]json.RawMessage) error {
		key, err := invarianceDamageServerEntry(top, wanted, eligible, damage)
		if err != nil {
			return err
		}

		d.entry = key

		return nil
	}
}

// invarianceEmptying performs a correct key-wise switch and blanks one
// authorized entry's accessToken in place (R9.4).
//
// The partial damage a key list alone misses entirely. The top-level key set is
// intact, the MCP block is there, the entry is there, its field set is
// unchanged -- and the server cannot answer a request. Only a rule that asks
// what a field HELD, on both sides, can tell, which is why CR-4 is written as a
// transition rather than as a shape check.
//
// Authorized, and that is the whole of the choice. Three of the seven entries in
// the mixed fixture are registered and never authorized: their accessToken is
// already the empty string, so blanking one would damage nothing and the row
// would be asserting that a rule fires on health.
type invarianceEmptying struct {
	invarianceCounter
	invarianceDamagedEntry
}

// Switch performs the switch, then blanks one access token.
//
// Blanked and never deleted. The key stays and the string goes, which is R4.3's
// damage; deleting it is R4.2's -- a different kind at the same path -- and a
// double that reached CR-4 by the other route would be red for a rule this
// requirement does not name.
func (e *invarianceEmptying) Switch(ctx context.Context, target json.RawMessage) error {
	return e.switchKeywise(ctx, target, e.damageOneEntry("a usable access token to blank", invarianceEmptyable,
		func(fields map[string]json.RawMessage) {
			fields[invarianceRenewalAccessKey] = json.RawMessage(`""`)
		}))
}

// invarianceDropRefresh performs a correct key-wise switch and deletes one
// authorized entry's refreshToken (R9.5).
//
// ROADMAP 0.1.2 writes the invariant as "no entry lost its refreshToken", and
// this is the double that turns those words into a gate. One deleted key is two
// facts -- the field set changed, and this server can no longer renew itself
// without a browser round trip -- and a comparator that only ever noticed the
// first would pass every key-set check while the operator's next session died at
// a login prompt.
type invarianceDropRefresh struct {
	invarianceCounter
	invarianceDamagedEntry
}

// Switch performs the switch, then deletes one refresh token key.
//
// Deleted and never blanked, for the reason emptying is blanked and never
// deleted: the two are different kinds at the field's path, and the row fails if
// the comparator reports one where it must report the other.
func (d *invarianceDropRefresh) Switch(ctx context.Context, target json.RawMessage) error {
	return d.switchKeywise(ctx, target, d.damageOneEntry("a refresh token to delete", invarianceRenewable,
		func(fields map[string]json.RawMessage) {
			delete(fields, invarianceRenewalRefreshKey)
		}))
}

// invarianceDamageServerEntry applies damage to the sorted-first server entry
// eligible accepts, and returns the key it damaged.
//
// wanted names what the double was looking for, in the shape a refusal reads in:
// "none of the 7 mcpOAuth entries carries a refresh token to delete".
//
// # Everything it did not damage comes through as the bytes it was read as
//
// Only the chosen entry is decoded and re-marshalled; the other six are written
// back untouched, and so is every top-level key the caller did not replace. The
// re-encoding of the one entry legitimately loses the template's indentation and
// the entry's key ORDER, and neither is damage under a canonical comparison --
// but an entry nothing meant to touch has to come through untouched, or the
// double would be damaging more than it claims and every row's "and nothing
// unaccounted for" would be measuring the wrong thing.
//
// # An eligible entry that is not there is an error
//
// Never a quiet success. A double that damaged nothing writes a perfectly
// healthy file, the run comes back green, and the row fails with "the run
// reported success" -- which reads as a broken comparator and is a broken
// double. Returning the error instead stops the loop with a switch failure that
// says which entry it wanted and could not find.
//
// Paths, key names and counts only, never a value (I-17).
func invarianceDamageServerEntry(top map[string]json.RawMessage, wanted string,
	eligible func(fields map[string]json.RawMessage) bool,
	damage func(fields map[string]json.RawMessage)) (string, error) {
	block, carried := top[invarianceMCPKey]
	if !carried {
		return "", fmt.Errorf("the double needed an entry with %s and the document carries no %s block "+
			"at all, so there was nothing for it to damage", wanted, invarianceMCPKey)
	}

	servers, err := invarianceDoubleObject(invarianceMCPKey, block)
	if err != nil {
		return "", err
	}

	key, fields, err := invarianceEligibleEntry(servers, wanted, eligible)
	if err != nil {
		return "", err
	}

	damage(fields)

	entry, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("the double encoding the %d fields of %s back: %w",
			len(fields), invarianceEntryPath(key), err)
	}

	servers[key] = entry

	rewritten, err := json.Marshal(servers)
	if err != nil {
		return "", fmt.Errorf("the double encoding the %s block back with its %d entries: %w",
			invarianceMCPKey, len(servers), err)
	}

	top[invarianceMCPKey] = rewritten

	return key, nil
}

// invarianceEligibleEntry returns the sorted-first server entry eligible
// accepts, with its fields decoded ready to damage.
//
// SORTED, because Go randomises map iteration deliberately. A double that
// damaged whichever entry the runtime reached first would satisfy every row here
// -- they compare against its own answer -- and a failing run would name a
// different entry each time, which is a failure nobody can go back to.
func invarianceEligibleEntry(servers map[string]json.RawMessage, wanted string,
	eligible func(fields map[string]json.RawMessage) bool) (string, map[string]json.RawMessage, error) {
	keys := make([]string, 0, len(servers))
	for key := range servers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		fields, err := invarianceDoubleObject(invarianceEntryPath(key), servers[key])
		if err != nil {
			return "", nil, err
		}

		if eligible(fields) {
			return key, fields, nil
		}
	}

	return "", nil, fmt.Errorf("none of the %d %s entries carries %s, so this double would damage nothing "+
		"and its run would come back healthy", len(servers), invarianceMCPKey, wanted)
}

// invarianceEmptyable reports whether an entry has an access token there is any
// point blanking.
//
// Two questions, and both are needed. AUTHORIZED, because the row asserts the
// damaged entry is one of the four that had something to lose -- damaging a
// registered-but-never-authorized entry would be a rule firing on health. And a
// USABLE accessToken, because that is the value R4.3 is about: an entry whose
// access token was already empty comes through this double unchanged, and the
// comparator would rightly report nothing.
func invarianceEmptyable(fields map[string]json.RawMessage) bool {
	return invarianceRenewable(fields) && invarianceUsableString(fields[invarianceRenewalAccessKey])
}

// invarianceUsableString reports whether a raw JSON value is a string carrying
// something other than whitespace.
//
// The doubles' own copy of the question CR-4 asks on both sides of a transition,
// written here rather than imported: the comparator's predicate is unexported,
// and a double that asked the comparator what counts as empty would agree with
// it whatever it answered. Absent bytes decode to an error and read as unusable,
// which is the answer a caller indexing a field the entry does not carry wants.
func invarianceUsableString(raw json.RawMessage) bool {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return false
	}

	return strings.TrimSpace(text) != ""
}

// invarianceDoubleObject decodes one raw JSON value a double is about to damage
// as an object, saying what it was reading and how much of it there was -- and
// never any of it.
//
// The byte count is the whole diagnostic on purpose: the bytes are a credential
// file, and this message travels out through the loop into a log somebody pastes
// into an issue (I-17).
func invarianceDoubleObject(what string, raw json.RawMessage) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage

	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("the double reading %s as a JSON object out of %d bytes: %w",
			what, len(raw), err)
	}

	return obj, nil
}

// ---------------------------------------------------------------------------
// The two reference doubles that must go green (R9.6, R9.7)
// ---------------------------------------------------------------------------
//
// The five reds above are only half of the evidence, and on their own they are
// the weaker half. A Compare that reported damage on EVERY pair satisfies all
// five of them completely: five doubles fail, five rows pass, and the rules were
// never asked to discriminate between damage and health. These two doubles are
// the other half -- the pairs that must come back with an EMPTY report -- and
// without them nothing in this file distinguishes a comparator that judges from
// one that simply refuses.
//
// # What each of the two is for
//
// keywise is the GREEN BASELINE. It performs the switch the way a correct
// implementation performs it -- decode the top level, replace claudeAiOauth,
// re-encode, every other value written back as the bytes it was read as -- and
// it is the shared key-wise helper used with nothing added. That is deliberate:
// a second correct writer written from scratch would be a second chance to get
// the correct part wrong, and a baseline that was red for a reason of its own
// would prove nothing about the five reds it is meant to make meaningful.
//
// keywiseRotating is CR-5 and CR-6 under load. It is keywise plus a sanctioned
// renewal of every authorized entry, applied INSIDE the switch -- so the pair the
// comparator judges genuinely carries changed token values. That is the whole
// difference from the harness's own between-iteration injector: the loop renews
// AFTER it compares, so the comparator never meets those values as a change. Only
// this double puts "same keys, fresh values" in front of the rules and requires
// them to call it health. Without it, "a renewed token is not damage" is a claim
// this harness makes and never tests.
//
// # Why neither is the merge ROADMAP 0.3 owns
//
// keywise is deliberately naive: no temporary file, no fsync, no rename, no
// locks, and it lives in test code. It is a REFERENCE, and the moment somebody
// mistakes it for the implementation, 0.3 has been quietly consumed by a double
// that survives no crash and races every other writer on the machine.
//
// # Four combinations, and why one fixture would not do
//
// Both doubles are driven against BOTH committed fixtures.
// mixed-four-authorized-three-registered carries this machine's measured split:
// three of its seven entries were registered and never authorized, and such an
// entry -- empty accessToken, no refreshToken -- is shape-identical to one
// damaged in place. uniform-seven-authorized is R6.4 read literally: every entry
// complete, nothing to except. A comparator trained on the uniform file alone
// reports the mixed file's three healthy entries as damage; one trained on the
// mixed file alone can excuse damage anywhere by calling the entry
// unauthorized. Each fixture is the other's blind spot, so a green on one of
// them is not a green on the pair.
//
// # Why a green row is the easiest thing in the world to fake
//
// "It stayed green" passes against a harness that did nothing at all. So past
// "the run returned nil" every row asserts four things:
//
//  1. THE SWITCHES HAPPENED. The double was called the configured number of
//     times. A run of zero iterations that returned nil is indistinguishable,
//     from the outside, from a hundred healthy ones.
//  2. THE FILE REALLY CHANGED. The live file's account block is the one the LAST
//     iteration asked for, and it is not the block the fixture established. A
//     switcher nobody ever reached would otherwise pass by being ignored.
//  3. THE REPORT WAS EMPTY, not merely the error nil. The last pair the run
//     produced is handed back to Compare here and required to be Healthy, so the
//     row rests on a verdict it watched being made rather than on a nil it was
//     handed.
//  4. THE DOCUMENT SURVIVED WHOLE. Three top-level keys, seven entries, and the
//     fixture's own authorized/registered split still standing at the end.
//
// The full configured count, and never a token three. R9.6 and R9.7 say "every
// iteration", the gate's iteration count is the hundred ROADMAP 0.1.2 names, and
// a comparator that starts reporting damage at iteration 40 is green over three.
//
// What each double DID beyond completing the run is asserted separately, below
// the table and outside the loop: one switch, watched directly, with the file it
// was handed and the file it left both in hand. Inside a run those two facts are
// unobservable -- the harness renews the file after every iteration, so the
// document the double wrote is gone by the time the run ends -- and "the renewal
// happened inside the switch" is precisely what R9.7 is about.
//
// Nothing here prints a credential value. Paths, key names, widths, counts and
// iteration indices only (I-17).

// invarianceGreenDouble is what each of the two answers beyond
// credential.Switcher, and it is the same pair the red doubles answer: how many
// times it was called, and the live file as its FIRST call found it.
//
// Both come from the embedded invarianceCounter, so the recording is one
// implementation rather than seven. The interface is declared separately from
// invarianceRedDouble because the two groups assert opposite things and a shared
// name would invite a row to be moved between them without being reread.
type invarianceGreenDouble interface {
	credential.Switcher

	calls() int
	startedFrom(t *testing.T) []byte
}

// The two doubles, declared here so that a change to either shape is a compile
// failure in the file that asserts on them rather than a row that quietly stops
// being about what it says.
var (
	_ invarianceGreenDouble = (*invarianceKeywise)(nil)
	_ invarianceGreenDouble = (*invarianceKeywiseRotating)(nil)
)

// invarianceGreenSwitchesFloor is the fewest switches a green row can be run at
// and still mean what it says.
//
// Two, because the run alternates. At one switch the last iteration IS the
// first, so "the file holds the account the last iteration asked for" would be
// an assertion about iteration 0 wearing the name of the last, and the row would
// go on passing while a switcher that could only ever write account A stood
// behind it.
const invarianceGreenSwitchesFloor = 2

// TestInvarianceGreenDoublesCompleteTheFullCountOnBothFixtures drives keywise and
// keywiseRotating through the full configured count against both committed
// fixtures, and requires every iteration of all four combinations to come back
// with an empty report (R9.6, R9.7).
//
// One table over two doubles and two fixtures rather than four tests, for the
// reason the red group is one table: the four share every structural assertion,
// and a row written separately is a row that can opt out of one of them without
// anybody noticing.
func TestInvarianceGreenDoublesCompleteTheFullCountOnBothFixtures(t *testing.T) {
	accounts := invarianceRequireAccounts(t)
	switches := invarianceFullCount(t)

	for _, double := range []struct {
		name        string
		requirement string

		// build makes the double and hands back its recorder as well. The
		// recorder is what the "the report was empty" assertion reads: the file
		// the last switch was handed, and the account it was asked for.
		build func(dir string) (invarianceGreenDouble, *invarianceCounter)
	}{
		{
			name:        "keywise",
			requirement: "R9.6",
			build: func(dir string) (invarianceGreenDouble, *invarianceCounter) {
				double := &invarianceKeywise{invarianceCounter: invarianceCounter{dir: dir}}

				return double, &double.invarianceCounter
			},
		},
		{
			name:        "keywiseRotating",
			requirement: "R9.7",
			build: func(dir string) (invarianceGreenDouble, *invarianceCounter) {
				double := &invarianceKeywiseRotating{invarianceCounter: invarianceCounter{dir: dir}}

				return double, &double.invarianceCounter
			},
		},
	} {
		for _, fixture := range []struct {
			name           string
			template       string
			wantAuthorized int
		}{
			{
				// The awkward file first. Three of its seven entries are
				// registered and never authorized, which is the shape a
				// comparator trained on the tidy fixture reports as damage.
				name:           "the measured four-authorized, three-registered split",
				template:       materialiseMixedName,
				wantAuthorized: invarianceMixedAuthorized,
			},
			{
				// R6.4 read literally. A comparator that learned to excuse
				// damage by calling an entry unauthorized has nothing to excuse
				// here: every entry is complete on both sides.
				name:           "the uniform file where all seven are authorized",
				template:       materialiseUniformName,
				wantAuthorized: templateMCPServerCount,
			},
		} {
			t.Run(double.name+" over "+fixture.name, func(t *testing.T) {
				label := fmt.Sprintf("the live file the %s double left after %d switches over %s",
					double.name, switches, fixture.template)
				startedLabel := fmt.Sprintf("the file the %s double's first switch was handed, from %s",
					double.name, fixture.template)

				dir := invarianceSandbox(t, fixture.template, invarianceSandboxSeed)
				green, counter := double.build(dir)

				err := invarianceRun(dir, green, invarianceOptions{
					Switches: switches,
					Fixture:  fixture.template,
				})
				invarianceRequireGreenRun(t, double.requirement, double.name, fixture.template, switches, err)

				// (1) The switches really happened.
				if got := green.calls(); got != switches {
					t.Fatalf("%s: the %s double was called %d times over %s, want %d. A loop that "+
						"performed nothing and returned nil is the vacuous pass this story exists to "+
						"rule out -- from the outside it cannot be told apart from %d healthy switches",
						double.requirement, double.name, got, fixture.template, switches, switches)
				}

				if counter.ctxProblems != 0 {
					t.Errorf("%s: %d of the %d calls arrived without a usable context. R7.1 puts a "+
						"context in the seam because ROADMAP 0.4.2 bounds the lock wait with it, and a "+
						"nil or already-cancelled one leaves that deadline with nothing to travel on",
						double.requirement, counter.ctxProblems, green.calls())
				}

				started := green.startedFrom(t)
				live := invarianceReadCredential(t, dir)

				// (2) The file really changed, and changed to the account the
				// LAST iteration asked for. The run alternates, so which account
				// that is depends on the parity of the count rather than on a
				// number written down here.
				last := (switches - 1) % len(accounts)
				invarianceCheckAccountIs(t, label, live, accounts[last], last)

				if invarianceEqualJSON(t, label+" against the block the fixture established",
					invarianceAccountBlock(t, label, live),
					invarianceAccountBlock(t, startedLabel, started)) {
					t.Errorf("%s still holds the account block the fixture established, unchanged after "+
						"%d switches. A double that wrote nothing at all would pass a green row by "+
						"being ignored, and this is the assertion that stops it",
						label, switches)
				}

				// (4) The document survived whole: three top-level keys, seven
				// entries, and the fixture's own split. A run that ended holding
				// the right account inside a file that had lost its MCP block
				// would satisfy everything above.
				invarianceCheckSplit(t, label, live, fixture.wantAuthorized)

				// (3) The report was EMPTY, and observed to be.
				invarianceCheckLastPairHealthy(t, double.requirement, double.name, counter, live)
			})
		}
	}
}

// TestInvarianceKeywiseWritesTheAccountBlockAndTouchesNothingElse watches ONE
// keywise switch from the outside and requires it to be the naive key-wise write
// R9.6 describes: the requested block under claudeAiOauth, every other top-level
// value byte-identical.
//
// One switch and no loop, because the loop cannot answer this question. The
// harness renews the file after every iteration, so by the time a run ends the
// document the double wrote has been overwritten -- and "keywise touched nothing
// else" would be an assertion about the injector's output.
//
// It matters twice over. It is what makes keywise the BASELINE: a green run from
// a double that also renewed tokens would say nothing about a switch that only
// switches. And it is half of what tells the two doubles apart -- without it,
// keywiseRotating could be keywise under another name and all four rows above
// would still be green.
func TestInvarianceKeywiseWritesTheAccountBlockAndTouchesNothingElse(t *testing.T) {
	const (
		beforeLabel = "the file the keywise double was handed"
		afterLabel  = "the file the keywise double left"
	)

	accounts := invarianceRequireAccounts(t)

	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	double := &invarianceKeywise{invarianceCounter: invarianceCounter{dir: dir}}

	before := invarianceReadCredential(t, dir)

	// A clone, for the reason the loop hands over a clone: a switcher that filled
	// the buffer it was given would otherwise be writing into the very value the
	// assertions below judge the file against.
	if err := double.Switch(context.Background(), json.RawMessage(bytes.Clone(accounts[0]))); err != nil {
		t.Fatalf("the keywise double refused a single switch: %v. This double is the green baseline -- "+
			"every red above is only evidence because this one succeeds, and a baseline that cannot "+
			"write the file leaves them all equally consistent with a comparator that fails on "+
			"everything", err)
	}

	if got := double.calls(); got != 1 {
		t.Fatalf("the keywise double recorded %d calls for one Switch, want 1. The recording is what "+
			"every other assertion here reads the file through", got)
	}

	after := invarianceReadCredential(t, dir)

	invarianceCheckAccountIs(t, afterLabel, after, accounts[0], 0)

	beforeTop := templateObject(t, beforeLabel, before)
	afterTop := templateObject(t, afterLabel, after)

	// The top-level key set, before against after. A key-wise write replaces one
	// value and drops none: losing mcpOAuth here is I-1's headline damage, and
	// wholeFile above is the double that exists to prove the comparator sees it.
	templateRequireKeySet(t, afterLabel, afterTop, invarianceFieldNames(beforeTop))

	for _, key := range invarianceFieldNames(beforeTop) {
		if key == invarianceAccountKey {
			continue
		}

		value, carried := afterTop[key]
		if !carried {
			// Already reported by the key-set assertion above; repeating it here
			// would bury it.
			continue
		}

		// Compaction and not canonicalisation. A value written back as the bytes
		// it was read as legitimately loses the template's indentation and
		// nothing else: the key order it was written in, the exact text of every
		// number and every character of every string all survive, and a canonical
		// comparison would accept a document the real file never produced.
		was := invarianceCompactJSON(t, beforeLabel+"."+key, beforeTop[key])
		is := invarianceCompactJSON(t, afterLabel+"."+key, value)

		if was != is {
			t.Errorf("%s.%s changed (%d characters before, %d after; both withheld: I-17). keywise is "+
				"the NAIVE baseline -- it replaces %s and writes every other value back as the bytes "+
				"it read. A double that also renews a token is keywiseRotating, and a green run from "+
				"this one would then say nothing about a switch that only switches",
				afterLabel, key, len(was), len(is), invarianceAccountKey)
		}
	}

	// The comparator's own verdict over the pair this double produced, asserted
	// where the pair is still in hand. R9.6 is "complete every iteration without
	// a finding", and this is the single pair that claim is made of.
	invarianceCheckPairHealthy(t, "R9.6", "a single keywise switch", before, after, accounts[0])
}

// TestInvarianceKeywiseRotatingRenewsEveryAuthorizedEntryInsideTheSwitch watches
// ONE keywiseRotating switch and requires the renewal to have happened where R9.7
// puts it: inside the switch, in the pair the comparator judges.
//
// This is the assertion the whole of R9.7 rests on. The harness renews between
// iterations too, and the comparator never sees those values as a change -- the
// loop renews AFTER it compares. So a keywiseRotating that renewed nothing would
// complete all four rows above exactly as keywise does, and "a renewed token is
// health, not damage" would be a claim this harness makes and never tests.
//
// Both fixtures, because the two halves of the claim live in different files.
// The mixed one carries three registered-but-never-authorized entries the
// renewal must leave alone -- CR-6's health, and the easiest thing in the world
// to "fix" helpfully -- and the uniform one puts all seven through the renewal at
// once.
func TestInvarianceKeywiseRotatingRenewsEveryAuthorizedEntryInsideTheSwitch(t *testing.T) {
	accounts := invarianceRequireAccounts(t)

	for _, tc := range []struct {
		name             string
		fixture          string
		wantAuthorized   int
		wantUnauthorized int
	}{
		{
			name:             "the mixed template, where only four of the seven may move",
			fixture:          materialiseMixedName,
			wantAuthorized:   invarianceMixedAuthorized,
			wantUnauthorized: invarianceMixedUnauthorized,
		},
		{
			name:             "the uniform template, where all seven are authorized",
			fixture:          materialiseUniformName,
			wantAuthorized:   templateMCPServerCount,
			wantUnauthorized: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeLabel := "the file the keywiseRotating double was handed, from " + tc.fixture
			afterLabel := "the file the keywiseRotating double left, from " + tc.fixture

			dir := invarianceSandbox(t, tc.fixture, invarianceSandboxSeed)
			double := &invarianceKeywiseRotating{invarianceCounter: invarianceCounter{dir: dir}}

			before := invarianceReadCredential(t, dir)

			if err := double.Switch(context.Background(), json.RawMessage(bytes.Clone(accounts[0]))); err != nil {
				t.Fatalf("the keywiseRotating double refused a single switch over %s: %v. R9.7 is "+
					"keywise plus a sanctioned renewal, and a double that cannot perform the switch "+
					"proves nothing about the renewal", tc.fixture, err)
			}

			after := invarianceReadCredential(t, dir)

			// The switch itself still has to have happened. A double that renewed
			// beautifully and forgot to switch is CR-1's damage wearing R9.7's
			// name.
			invarianceCheckAccountIs(t, afterLabel, after, accounts[0], 0)

			beforeKeys, beforeServers := invarianceServers(t, beforeLabel, before)
			afterKeys, afterServers := invarianceServers(t, afterLabel, after)

			if strings.Join(beforeKeys, ",") != strings.Join(afterKeys, ",") {
				t.Fatalf("%s carries %d server entries and %s carries %d, and the key sets differ. A "+
					"renewal renews what is there: an entry invented or dropped is CR-4's R4.1 damage, "+
					"and every assertion below would be about the wrong set",
					beforeLabel, len(beforeKeys), afterLabel, len(afterKeys))
			}

			authorized, unauthorized := invarianceSplitServers(t, beforeLabel, beforeKeys, beforeServers)

			if len(authorized) != tc.wantAuthorized || len(unauthorized) != tc.wantUnauthorized {
				t.Fatalf("%s has %d authorized entries and %d registered-but-unauthorized, want %d and "+
					"%d. The split is what this test is about -- with it wrong, 'exactly the authorized "+
					"entries were renewed' is a claim about the wrong set",
					beforeLabel, len(authorized), len(unauthorized), tc.wantAuthorized, tc.wantUnauthorized)
			}

			// Which entries can renew themselves is not something a renewal
			// changes. R4.4 reports the loss of exactly that capability, and a
			// double that authorized a registered entry -- or unauthorized an
			// authorized one -- would be damaging the file it is asserted to keep
			// healthy.
			afterAuthorized, afterUnauthorized := invarianceSplitServers(t, afterLabel, afterKeys, afterServers)

			if strings.Join(afterAuthorized, ",") != strings.Join(authorized, ",") {
				t.Errorf("%s: the authorized entries are %v before the switch and %v after it. A "+
					"sanctioned renewal renews the entries that were already authorized and creates no "+
					"new one: an entry that gained a refresh token it never had is a document no MCP "+
					"server ever wrote", afterLabel, authorized, afterAuthorized)
			}

			for _, key := range authorized {
				invarianceCheckRenewedInPlace(t, beforeLabel, afterLabel, key,
					beforeServers[key], afterServers[key])
			}

			// The registered-but-never-authorized entries, byte for byte. I-1
			// calls an entry with an empty access token and no refresh token
			// HEALTHY, and a double that helpfully filled one in would destroy
			// the only fixture carrying this machine's real shape -- silently,
			// because what it left behind is a perfectly valid credential file.
			for _, key := range unauthorized {
				was := invarianceCompactJSON(t, beforeLabel+"."+invarianceEntryPath(key), beforeServers[key])
				is := invarianceCompactJSON(t, afterLabel+"."+invarianceEntryPath(key), afterServers[key])

				if was != is {
					t.Errorf("%s.%s changed (%d characters before, %d after; both withheld: I-17). It was "+
						"registered and never authorized, which is HEALTH: a renewal that touched it is "+
						"the double damaging the entry CR-6 exists to leave alone",
						afterLabel, invarianceEntryPath(key), len(was), len(is))
				}
			}

			if len(afterUnauthorized) != tc.wantUnauthorized {
				t.Errorf("%s carries %d registered-but-unauthorized entries and %s carries %d. The count "+
					"is the fixture's measured shape, and a renewal does not change it",
					beforeLabel, tc.wantUnauthorized, afterLabel, len(afterUnauthorized))
			}

			// Everything outside the two blocks the double is allowed to touch.
			// organizationUuid is not a token and no server rotates it: rewriting
			// it would be health by I-1's own definition and a document the real
			// file has never produced.
			beforeTop := templateObject(t, beforeLabel, before)
			afterTop := templateObject(t, afterLabel, after)

			templateRequireKeySet(t, afterLabel, afterTop, invarianceFieldNames(beforeTop))

			for _, key := range invarianceFieldNames(beforeTop) {
				if key == invarianceAccountKey || key == invarianceMCPKey {
					continue
				}

				value, carried := afterTop[key]
				if !carried {
					continue
				}

				was := invarianceCompactJSON(t, beforeLabel+"."+key, beforeTop[key])
				is := invarianceCompactJSON(t, afterLabel+"."+key, value)

				if was != is {
					t.Errorf("%s.%s changed (%d characters before, %d after; both withheld: I-17). This "+
						"double is keywise plus a renewal of the MCP entries, and a value it rewrote "+
						"beyond those two is damage no rule reports -- same key, different value is "+
						"health by I-1", afterLabel, key, len(was), len(is))
				}
			}

			// The heart of R9.7: the comparator MEETS the changed tokens here --
			// this pair spans the renewal, which no pair the loop judges ever does
			// -- and is required to call it health.
			invarianceCheckPairHealthy(t, "R9.7", "a single keywiseRotating switch over "+tc.fixture,
				before, after, accounts[0])
		})
	}
}

// invarianceFullCount is the number of switches the four green rows perform: the
// configured count, which is the hundred ROADMAP 0.1.2 names unless somebody
// debugging asked for fewer on the command line.
//
// The flag and never a literal. R9.6 and R9.7 are "complete EVERY iteration
// without a finding", and the iteration count they are about is the gate's own --
// a row that ran three would stay green against a comparator that begins
// reporting damage at iteration 40, which is the drift a hundred iterations exist
// to find. TestInvarianceRunPerformsTheConfiguredCount pins that the default is
// a hundred; this only refuses to run a green row at a count too small to mean
// anything.
//
// Fewer than two is a FAILURE and not a skip. A skip here is a green run over a
// gate nobody ran, and the count comes from a flag somebody chose -- there is
// nothing pending, only a run that cannot make the claim it is about to print.
func invarianceFullCount(t *testing.T) int {
	t.Helper()

	switches := *invarianceSwitches

	if switches < invarianceGreenSwitchesFloor {
		t.Fatalf("-%s is %d and a green row needs at least %d. The run alternates between two accounts: "+
			"below that the last iteration IS the first, and 'the file holds the account the last "+
			"iteration asked for' becomes an assertion about iteration 0 that a switcher able to write "+
			"only account A would pass", invarianceSwitchesFlagName, switches, invarianceGreenSwitchesFloor)
	}

	return switches
}

// invarianceRequireGreenRun fails the test when a run that had to complete did
// not, and reads the verdict out of the error rather than printing it raw.
//
// A green double stopped by a FINDING is the failure this whole group exists to
// catch, and it is a different bug from a run that broke: the first is a rule
// firing on health -- which makes every red above equally consistent with a
// comparator that fails on everything -- and the second is the harness or the
// double. The two get different sentences so nobody goes to read the comparison
// rules for a sandbox that would not build.
//
// The report is rendered whole. A Finding has no field able to hold a value, so
// paths and counts are all it can carry (I-17).
func invarianceRequireGreenRun(t *testing.T, requirement, name, fixture string, switches int, err error) {
	t.Helper()

	if err == nil {
		return
	}

	var damage *invarianceDamage
	if errors.As(err, &damage) {
		t.Fatalf("%s: the %s double was stopped at iteration %d of %d over %s by a report of %d "+
			"finding(s):\n%s\nThis double performs the switch correctly, so a finding here is the "+
			"COMPARATOR reporting damage on a healthy pair. Every red in the group above is evidence "+
			"only for as long as this stays green: a rule that fires on health fails the five doubles "+
			"just as loudly as a rule that discriminates",
			requirement, name, damage.Iteration, switches, fixture, len(damage.Report.Findings),
			damage.Report)
	}

	t.Fatalf("%s: the %s double's run of %d switches over %s failed before any verdict was reached: %v. "+
		"That is the harness, the sandbox or the double itself -- not the comparison -- and until it is "+
		"fixed this row proves nothing either way", requirement, name, switches, fixture, err)
}

// invarianceCheckLastPairHealthy re-compares the last pair a run produced and
// requires the report to be EMPTY.
//
// A nil error out of invarianceRun already means every iteration came back
// healthy, and that is exactly why this is here: the row would otherwise rest on
// a nil it was handed rather than on a verdict it watched being made. The before
// side is the file the LAST switch was handed, straight off the double's own
// recorder, and the after side is the file the run left behind.
//
// That pair spans the harness's closing renewal, which no pair the loop judges
// ever does -- the loop renews after it compares. So this is a second, sharper
// question as well as a re-statement: the renewed tokens are put in front of the
// rules and required to be health (CR-5), on a document the switch has already
// been applied to.
func invarianceCheckLastPairHealthy(t *testing.T, requirement, name string, counter *invarianceCounter, live []byte) {
	t.Helper()

	if len(counter.seen) == 0 || len(counter.targets) == 0 {
		t.Fatalf("%s: the %s double recorded no call, so there is no pair to re-compare. A run that "+
			"performed nothing returns nil too, and this assertion is what stops that nil from reading "+
			"as a hundred empty reports", requirement, name)
	}

	invarianceCheckPairHealthy(t, requirement,
		fmt.Sprintf("the last of the %s double's %d switches", name, counter.calls()),
		counter.seen[len(counter.seen)-1], live, counter.targets[len(counter.targets)-1])
}

// invarianceCheckPairHealthy asserts Compare finds nothing at all in one
// before/after pair.
//
// Healthy() AND the finding count, because they answer two questions. Healthy is
// the verdict a caller acts on; len(Findings) is what makes "an empty report"
// literal, and a Report that answered healthy while carrying findings would be a
// comparator whose verdict and evidence disagree -- the one failure a caller
// reading either alone could never see.
func invarianceCheckPairHealthy(t *testing.T, requirement, what string, before, after []byte, target json.RawMessage) {
	t.Helper()

	report := credential.Compare(
		invarianceParseDocument(t, "the before side of "+what, before),
		invarianceParseDocument(t, "the after side of "+what, after),
		target)

	if !report.Healthy() {
		t.Errorf("%s: the pair %s produced is reported damaged, with %d finding(s):\n%s\nR9.6 and R9.7 "+
			"are 'every iteration without a finding'. A rule that fires here fires on a healthy file, "+
			"and an operator whose switch worked perfectly is told their credentials were damaged",
			requirement, what, len(report.Findings), report)

		return
	}

	if len(report.Findings) != 0 {
		t.Errorf("%s: the pair %s produced is reported HEALTHY while carrying %d finding(s):\n%s\nThe "+
			"verdict and the evidence disagree, and a caller reading either one alone can never see it",
			requirement, what, len(report.Findings), report)
	}
}

// invarianceCheckRenewedInPlace asserts one authorized entry came through a
// sanctioned renewal: the same field set, two fresh tokens of the measured MCP
// width, and every field the renewal does not name byte-identical.
//
// It is written for the green side and it asserts the opposite of what
// invarianceEmptying and invarianceDropRefresh are asserted to produce. The two
// tokens must have CHANGED and must still be usable: a token blanked in place is
// R4.3's damage and a key deleted is R4.2's, and a double reaching either while
// claiming to renew would be handing the comparator damage and calling it health.
//
// The expiry is excluded from the byte-identical sweep because a renewal advances
// it; whether it advanced is invarianceRotate's own assertion, not this one's --
// this test is about what the double did to the tokens the comparator judges.
//
// Widths, field names and counts only. Neither the old value nor the new one is
// ever printed (I-17).
func invarianceCheckRenewedInPlace(t *testing.T, beforeLabel, afterLabel, key string, was, is json.RawMessage) {
	t.Helper()

	beforePath := beforeLabel + "." + invarianceEntryPath(key)
	afterPath := afterLabel + "." + invarianceEntryPath(key)

	wasFields := templateObject(t, beforePath, was)
	isFields := templateObject(t, afterPath, is)

	// The exact field set. A renewal that added a field -- or dropped one it
	// thought empty -- is CR-4's R4.2 damage, and the double is asserted to leave
	// the comparator nothing to report.
	templateRequireKeySet(t, afterPath, isFields, invarianceFieldNames(wasFields))

	for _, field := range invarianceRenewedFields {
		old, hadOld := templateStringField(t, beforePath, wasFields, field)
		fresh, hasFresh := templateStringField(t, afterPath, isFields, field)

		if !hadOld || !hasFresh {
			t.Errorf("%s.%s is missing or is not a string on one side (before: %v, after: %v). An "+
				"authorized entry carries both tokens, and a renewal replaces both",
				afterPath, field, hadOld, hasFresh)

			continue
		}

		switch {
		case fresh == old:
			t.Errorf("%s.%s is the %d-character value it already held (withheld: I-17). The renewal R9.7 "+
				"names happens INSIDE the switch, so the comparison sees the changed value -- that is "+
				"the whole difference from the harness's own between-iteration injector, which the "+
				"comparator never meets as a change. A double that renewed nothing proves only that "+
				"keywise passes twice", afterPath, field, len(old))

		case strings.TrimSpace(fresh) == "":
			t.Errorf("%s.%s came back blank (%d characters, withheld: I-17). A blanked token is CR-4's "+
				"R4.3 damage and not a renewal, and the entry holding it now needs a browser round trip",
				afterPath, field, len(fresh))

		case len(fresh) != materialiseWantMCPWidth:
			t.Errorf("%s.%s came back %d characters, want exactly %d. That is the measured MCP width in "+
				"testdata/README.md -- NOT the %d of the account tokens, and rendering them alike is "+
				"exactly the error the fixtures exist to catch",
				afterPath, field, len(fresh), materialiseWantMCPWidth, materialiseWantAccountWidth)
		}
	}

	// Everything the renewal does not name, byte for byte. Without this, "the
	// entry changed" is satisfied by a double that also rewrote scope, clientId
	// or the server's own URL -- none of which any MCP server rotates, all of
	// which a later stage is asked to trust, and every one of which the
	// comparator would rightly call health.
	for _, field := range invarianceFieldNames(wasFields) {
		if field == invarianceExpiryField || invarianceRenewedField(field) {
			continue
		}

		fresh, carried := isFields[field]
		if !carried {
			// Already reported by the field-set assertion above.
			continue
		}

		wasValue := invarianceCompactJSON(t, beforePath+"."+field, wasFields[field])
		isValue := invarianceCompactJSON(t, afterPath+"."+field, fresh)

		if wasValue != isValue {
			t.Errorf("%s.%s changed (%d characters before, %d after; both withheld: I-17). A sanctioned "+
				"renewal replaces the two tokens and the expiry and nothing else: rewriting a field no "+
				"server rotates makes the harness gate a document the real file never produces",
				afterPath, field, len(wasValue), len(isValue))
		}
	}
}

// ---------------------------------------------------------------------------
// The two green doubles themselves
// ---------------------------------------------------------------------------
//
// invarianceCounter plus nothing, and invarianceCounter plus a renewal. They
// sit below the rows that drive them for the reason the five reds sit below
// theirs: a double is the evidence rather than the fixture, and a reader who
// has just read what a row CLAIMS is one screen away from what the double did.
//
// Neither opens a file. Every read and every write goes through the counter's
// guarded path, which resolves the live file inside the sandbox at each access
// -- a double that reached around the guard would be the one piece of this
// harness able to leave a materialised credential outside t.TempDir().
//
// # Why neither of them is the merge ROADMAP 0.3 owns
//
// switchKeywise is a read, a decode, one map assignment, a marshal and an
// os.WriteFile straight over the live file. No temporary file, no fsync, no
// rename, no lock. A crash halfway through leaves a truncated credential file
// where the operator's tokens were, and any second writer on the machine
// interleaves with it freely -- which is tolerable in a double driven by one
// sequential loop over a disposable sandbox, and is exactly what makes it unfit
// to be lifted anywhere near cmd/. 0.3 owns the merge; the moment this is
// mistaken for it, that task has been consumed by a writer that survives no
// crash.
//
// Nothing here prints a credential value. Paths, key names, counts and switch
// indices only (I-17).

// invarianceKeywise performs the switch a correct implementation performs:
// decode the top level, replace claudeAiOauth, re-encode, every other value
// written back as the bytes it was read as (R9.6).
//
// It is the shared key-wise helper with NOTHING added, and that is the whole of
// it. A second correct writer written from scratch would be a second chance to
// get the correct part wrong, and a baseline red for a reason of its own would
// leave every red above equally consistent with a comparator that reports
// damage on everything.
type invarianceKeywise struct {
	invarianceCounter
}

// Switch performs that write and nothing else.
//
// A nil amendment, which is what makes this the BASELINE rather than a sixth
// writer: the bytes it leaves behind are the bytes switchKeywise leaves behind,
// and each of the five reds is that same write plus one deviation.
func (k *invarianceKeywise) Switch(ctx context.Context, target json.RawMessage) error {
	return k.switchKeywise(ctx, target, nil)
}

// invarianceKeywiseRotatingSeed is the seed the rotating double derives its
// renewed tokens from.
//
// Its OWN chain, and deliberately not the run's. Switch is told the account and
// nothing else, so the double has to bring a seed; bringing the run's would
// derive the very values invarianceRenew is about to write between iterations,
// and the harness's renewal would then re-write what this double had already
// written. R8.3's noise would quietly stop being noise for every run this
// double drives, and the loop would go on reporting that it had renewed.
const invarianceKeywiseRotatingSeed = "invariance-keywise-rotating"

// invarianceKeywiseRotating is invarianceKeywise plus a sanctioned renewal of
// every authorized entry, applied INSIDE the switch (R9.7).
//
// The placement is the requirement. The harness renews between iterations too
// and the comparator never meets those values as a change -- the loop renews
// after it compares -- so only this double puts "same keys, fresh values"
// inside the pair the rules judge and requires them to call it health. That is
// CR-5 and CR-6 asked at every iteration rather than assumed.
//
// Sanctioned means the injector's own definition, reused rather than restated:
// the two token fields and the expiry, on the entries design C7 calls
// authorized, at the measured 82-character MCP width -- with every other field,
// and every registered-but-never-authorized entry, left as the bytes it was
// read as. A double renewing by a rule of its own would be gating a document no
// MCP server ever wrote.
type invarianceKeywiseRotating struct {
	invarianceCounter
}

// Switch performs the key-wise switch and renews every authorized entry before
// the document is written back.
//
// The renewal is indexed by the double's OWN call count, read before the
// counter records this call, so the first switch renews at 0. There is no loop
// index to borrow -- Switch carries the account and nothing else -- and an
// index is what keeps a hundred switches from writing one value a hundred
// times: without it every iteration after the first would renew a document into
// exactly what it already held, and "the renewal changed something" would be
// true once.
func (r *invarianceKeywiseRotating) Switch(ctx context.Context, target json.RawMessage) error {
	at := r.calls()

	return r.switchKeywise(ctx, target, func(top map[string]json.RawMessage) error {
		return invarianceRenewInsideSwitch(top, at)
	})
}

// invarianceRenewInsideSwitch applies one sanctioned renewal to a decoded top
// level, in place, at the rotating double's own seed and the given switch
// index.
//
// It calls invarianceRotateServers exactly as invarianceRotate calls it, so
// what this double writes is the renewal testdata/README.md measured and R8.3
// sanctions rather than a second account of one. Only the plumbing is written
// here, because the two are handed different things: the injector takes a
// document's bytes and hands bytes back, and an amendment is handed the top
// level the switch has already been applied to. Marshalling that map out again
// only to have invarianceRotate decode it would put the account block through a
// round trip for nothing, and CR-1 judges that block.
//
// A document with no mcpOAuth block, or none this renewal could move, is an
// ERROR and never a quiet success. The renewal is the whole of what tells this
// double apart from keywise: one that moved nothing would go green as keywise
// wearing another name, with R9.7's claim resting on it.
//
// Paths, key names, counts and the index only (I-17).
func invarianceRenewInsideSwitch(top map[string]json.RawMessage, at int) error {
	block, carried := top[invarianceMCPKey]
	if !carried {
		return fmt.Errorf("the rotating double found no %s block at switch %d, so there is nothing for "+
			"the renewal R9.7 names to move and the pair the comparator judges would carry no changed "+
			"token at all", invarianceMCPKey, at)
	}

	servers, err := invarianceDoubleObject(invarianceMCPKey, block)
	if err != nil {
		return err
	}

	// The entry it finds is discarded: what is wanted here is the REFUSAL. It
	// walks sorted keys and decodes each entry on the way, so a block this
	// renewal could not move is refused identically on every run.
	wanted := "a non-empty " + invarianceRenewalRefreshKey + " this renewal could move"

	if _, _, err := invarianceEligibleEntry(servers, wanted, invarianceRenewable); err != nil {
		return err
	}

	renewed, err := invarianceRotateServers(servers, invarianceKeywiseRotatingSeed, at)
	if err != nil {
		return err
	}

	rewritten, err := json.Marshal(renewed)
	if err != nil {
		return fmt.Errorf("the rotating double encoding the %s block back with its %d entries: %w",
			invarianceMCPKey, len(renewed), err)
	}

	top[invarianceMCPKey] = rewritten

	return nil
}
