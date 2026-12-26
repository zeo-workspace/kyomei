package kyomei_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The version under test, the one before it, and two whose names contain it.
const (
	releaseVersion = "1.2.3"
	olderRelease   = "1.2.2"
)

var lookalikeReleases = []string{"1.2.30", "11.2.3"}

const releaseKeyRelPath = "packaging/release-key.pub"

// verifierTools is everything a person checking a download is asked to have.
var verifierTools = []string{"bash", "openssl", "sha256sum"}

// releaseArtefacts is what a release of version carries, in the manifest's order.
func releaseArtefacts(version string) []string {
	var names []string
	for _, name := range []string{
		"kyomei-" + version + "-linux-amd64.tar.gz",
		"kyomei_" + version + "-1_amd64.deb",
		"kyomei-" + version + "-1.x86_64.rpm",
		"kyomei-" + version + "-deps.tar.xz",
	} {
		names = append(names, name, name+".sha256")
	}
	return names
}

func manifestName(version string) string  { return "kyomei-" + version + "-SHA256SUMS" }
func signatureName(version string) string { return manifestName(version) + ".sig" }

// TestReleaseVerifyAcceptsASignedRelease pins what is accepted, with nothing but
// verifierTools on PATH: that is the claim that a user does not need cosign.
func TestReleaseVerifyAcceptsASignedRelease(t *testing.T) {
	key := newReleaseKey(t)
	root := releaseCheckout(t, key.public)

	t.Run("every file", func(t *testing.T) {
		dir := key.release(t, releaseVersion)
		// A directory for several downloads: neither neighbour is this release.
		for _, other := range lookalikeReleases {
			writeArtefacts(t, dir, other)
		}
		got := verifyRelease(t, root, dir)
		assertVerified(t, got, dir, releaseArtefacts(releaseVersion))
	})

	t.Run("only the package somebody wanted", func(t *testing.T) {
		dir := key.release(t, releaseVersion)
		wanted := releaseArtefacts(releaseVersion)[2]
		for _, name := range releaseArtefacts(releaseVersion) {
			if name != wanted {
				removeFile(t, filepath.Join(dir, name))
			}
		}
		got := verifyRelease(t, root, dir)
		assertVerified(t, got, dir, []string{wanted})
		if absent := releaseArtefacts(releaseVersion)[0]; !strings.Contains(got.stderr, absent) {
			t.Errorf("stderr does not say that %s was not checked\nstderr: %s", absent, got.stderr)
		}
	})
}

// TestReleaseVerifyRefuses pins I-16: whatever is missing or changed, the answer
// is a refusal. Each case starts from a release the script has just accepted, so
// the one thing it changes is the one thing that was refused.
func TestReleaseVerifyRefuses(t *testing.T) {
	archive := releaseArtefacts(releaseVersion)[0]
	manifest, signature := manifestName(releaseVersion), signatureName(releaseVersion)

	cases := []struct {
		name string
		// change breaks the release in dir, or the checkout at root.
		change func(t *testing.T, key releaseKey, root, dir string)
		want   string
	}{
		{"one byte of an artefact", func(t *testing.T, _ releaseKey, _, dir string) {
			flipByte(t, filepath.Join(dir, archive), 0)
		}, archive + " is not the file that was signed"},
		{"one byte of the manifest", func(t *testing.T, _ releaseKey, _, dir string) {
			flipByte(t, filepath.Join(dir, manifest), 0)
		}, "does not verify"},
		{"one byte of the signature", func(t *testing.T, _ releaseKey, _, dir string) {
			flipByte(t, filepath.Join(dir, signature), -1)
		}, "does not verify"},
		{"an artefact and its line in the manifest", func(t *testing.T, _ releaseKey, _, dir string) {
			flipByte(t, filepath.Join(dir, archive), 0)
			writeFile(t, filepath.Join(dir, manifest), manifestOf(t, dir, releaseVersion))
		}, "does not verify"},
		{"a whole release signed by another key, which it brings along", func(t *testing.T, _ releaseKey, _, dir string) {
			other := newReleaseKey(t)
			writeFile(t, filepath.Join(dir, signature), other.sign(t, readFile(t, filepath.Join(dir, manifest))))
			writeFile(t, filepath.Join(dir, "release-key.pub"), other.public)
			writeFile(t, filepath.Join(dir, filepath.FromSlash(releaseKeyRelPath)), other.public)
		}, "does not verify"},
		{"another key in the checkout", func(t *testing.T, _ releaseKey, root, _ string) {
			writeFile(t, filepath.Join(root, filepath.FromSlash(releaseKeyRelPath)), newReleaseKey(t).public)
		}, "does not verify"},
		{"a missing manifest", func(t *testing.T, _ releaseKey, _, dir string) {
			removeFile(t, filepath.Join(dir, manifest))
		}, manifest + " is missing"},
		{"a missing signature", func(t *testing.T, _ releaseKey, _, dir string) {
			removeFile(t, filepath.Join(dir, signature))
		}, signature + " is missing"},
		{"an empty signature", func(t *testing.T, _ releaseKey, _, dir string) {
			writeFile(t, filepath.Join(dir, signature), nil)
		}, "does not verify"},
		{"an empty manifest, signed", func(t *testing.T, key releaseKey, _, dir string) {
			key.signManifest(t, dir, releaseVersion, nil)
		}, "lists no file"},
		{"a file the manifest does not list", func(t *testing.T, _ releaseKey, _, dir string) {
			writeFile(t, filepath.Join(dir, "kyomei_"+releaseVersion+"-1_arm64.deb"), []byte("planted"))
		}, "arm64.deb is not in the signed manifest"},
		{"an unlisted name that spells two listed ones", func(t *testing.T, _ releaseKey, _, dir string) {
			listed := releaseArtefacts(releaseVersion)
			writeFile(t, filepath.Join(dir, listed[0]+"\n"+listed[1]), []byte("planted"))
		}, "is not in the signed manifest"},
		// Signed for real, once: the way to pass an old hole off as today's release.
		{"an older release under this version's names", func(t *testing.T, key releaseKey, _, dir string) {
			old := key.release(t, olderRelease)
			for _, name := range append(releaseArtefacts(olderRelease), manifestName(olderRelease), signatureName(olderRelease)) {
				writeFile(t, filepath.Join(dir, strings.Replace(name, olderRelease, releaseVersion, 1)),
					readFile(t, filepath.Join(old, name)))
			}
		}, "does not name a file of " + releaseVersion},
		{"a signed line that leaves the directory", func(t *testing.T, key releaseKey, _, dir string) {
			line := fmt.Sprintf("%064x  kyomei-%s-x/../../elsewhere\n", 1, releaseVersion)
			key.signManifest(t, dir, releaseVersion, append(readFile(t, filepath.Join(dir, manifest)), line...))
		}, "does not name a file of " + releaseVersion},
		{"nothing but the manifest", func(t *testing.T, _ releaseKey, _, dir string) {
			for _, name := range releaseArtefacts(releaseVersion) {
				removeFile(t, filepath.Join(dir, name))
			}
		}, "none of the files"},
		{"a checkout with no public key yet", func(t *testing.T, _ releaseKey, root, _ string) {
			removeFile(t, filepath.Join(root, filepath.FromSlash(releaseKeyRelPath)))
		}, "no public key"},
		{"a public key that is not one", func(t *testing.T, _ releaseKey, root, _ string) {
			writeFile(t, filepath.Join(root, filepath.FromSlash(releaseKeyRelPath)), []byte("not a key\n"))
		}, "is not a public key"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := newReleaseKey(t)
			root, dir := releaseCheckout(t, key.public), key.release(t, releaseVersion)
			if got := verifyRelease(t, root, dir); got.code != 0 {
				t.Fatalf("the untouched release is refused already\nstderr: %s", got.stderr)
			}

			tc.change(t, key, root, dir)

			assertRefused(t, verifyRelease(t, root, dir), tc.want)
		})
	}
}

// TestReleaseVerifyRefusesWithoutItsTools pins the rule scripts/check.sh states:
// a check that cannot run has not passed.
func TestReleaseVerifyRefusesWithoutItsTools(t *testing.T) {
	key := newReleaseKey(t)
	root, dir := releaseCheckout(t, key.public), key.release(t, releaseVersion)

	for _, missing := range []string{"openssl", "sha256sum"} {
		t.Run(missing, func(t *testing.T) {
			tools := slices.DeleteFunc(slices.Clone(verifierTools), func(s string) bool { return s == missing })
			got := runReleaseScript(t, root, "verify-release.sh", []string{"PATH=" + onlyTools(t, tools)}, dir, releaseVersion)
			assertRefused(t, got, missing)
		})
	}
}

// releaseKey is a throwaway signing key. It is made with the standard library, so
// the verifier's tests need nothing that signs releases.
type releaseKey struct {
	private *ecdsa.PrivateKey
	public  []byte // PEM, as cosign writes it
}

func newReleaseKey(t *testing.T) releaseKey {
	t.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		t.Fatalf("generating a throwaway key failed: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("encoding the throwaway public key failed: %v", err)
	}
	return releaseKey{private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})}
}

func (k releaseKey) sign(t *testing.T, content []byte) []byte {
	t.Helper()

	digest := sha256.Sum256(content)
	signature, err := ecdsa.SignASN1(crand.Reader, k.private, digest[:])
	if err != nil {
		t.Fatalf("signing with the throwaway key failed: %v", err)
	}
	return signature
}

// signManifest puts content in dir as version's manifest, with its signature.
func (k releaseKey) signManifest(t *testing.T, dir, version string, content []byte) {
	t.Helper()

	writeFile(t, filepath.Join(dir, manifestName(version)), content)
	writeFile(t, filepath.Join(dir, signatureName(version)), k.sign(t, content))
}

// release returns a new directory holding a signed release of version.
func (k releaseKey) release(t *testing.T, version string) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "a download")
	writeArtefacts(t, dir, version)
	k.signManifest(t, dir, version, manifestOf(t, dir, version))
	return dir
}

// writeArtefacts stands in for build-release.sh and build-packages.sh.
func writeArtefacts(t *testing.T, dir, version string) {
	t.Helper()

	for _, name := range releaseArtefacts(version) {
		artefact, isDigest := strings.CutSuffix(name, ".sha256")
		content := []byte("the bytes of " + name + "\n")
		if isDigest {
			content = sha256Line(artefact, readFile(t, filepath.Join(dir, artefact)))
		}
		writeFile(t, filepath.Join(dir, name), content)
	}
}

func manifestOf(t *testing.T, dir, version string) []byte {
	t.Helper()

	var manifest []byte
	for _, name := range releaseArtefacts(version) {
		manifest = append(manifest, sha256Line(name, readFile(t, filepath.Join(dir, name)))...)
	}
	return manifest
}

func sha256Line(name string, content []byte) []byte {
	return fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(content), name)
}

// releaseCheckout copies the two scripts into a directory of their own: they take
// the public key from the checkout they belong to, and this one's is the real one.
func releaseCheckout(t *testing.T, public []byte) string {
	t.Helper()

	// The space is deliberate, as in freshClone.
	root := filepath.Join(t.TempDir(), "a checkout")
	for _, name := range []string{"sign-release.sh", "verify-release.sh"} {
		to := filepath.Join(root, "scripts", name)
		writeFile(t, to, readFile(t, filepath.Join(moduleRoot(t), "scripts", name)))
		if err := os.Chmod(to, 0o755); err != nil {
			t.Fatalf("making %s executable failed: %v", to, err)
		}
	}
	if public != nil {
		writeFile(t, filepath.Join(root, filepath.FromSlash(releaseKeyRelPath)), public)
	}
	return root
}

func verifyRelease(t *testing.T, root, dir string) gateRunnerResult {
	t.Helper()

	return runReleaseScript(t, root, "verify-release.sh", []string{"PATH=" + onlyTools(t, verifierTools)}, dir, releaseVersion)
}

// runReleaseScript runs one of root's scripts with env as its whole environment.
func runReleaseScript(t *testing.T, root, script string, env []string, args ...string) gateRunnerResult {
	t.Helper()

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(filepath.Join(root, "scripts", script), args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(env, "HOME="+t.TempDir())
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	var exitErr *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("could not start %s: %v", script, err)
	}
	return gateRunnerResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// onlyTools returns a PATH that holds these tools and no other.
func onlyTools(t *testing.T, tools []string) string {
	t.Helper()

	dir := t.TempDir()
	for _, tool := range tools {
		if err := os.Symlink(requireTool(t, tool), filepath.Join(dir, tool)); err != nil {
			t.Fatalf("linking %s failed: %v", tool, err)
		}
	}
	return dir
}

// requireTool fails, and does not skip, when tool is absent: these tests are what
// stage 4 of scripts/check.sh runs, and its rule is that a missing tool fails.
func requireTool(t *testing.T, tool string) string {
	t.Helper()

	path, err := exec.LookPath(tool)
	if err != nil {
		t.Fatalf("%s is not on PATH, and the release signature cannot be tested without it: %v", tool, err)
	}
	return path
}

func assertVerified(t *testing.T, got gateRunnerResult, dir string, names []string) {
	t.Helper()

	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0\nstderr: %s", got.code, got.stderr)
	}
	var want strings.Builder
	for _, name := range names {
		fmt.Fprintln(&want, filepath.Join(dir, name))
	}
	if got.stdout != want.String() {
		t.Errorf("stdout = %q, want exactly the files that were checked, %q", got.stdout, want.String())
	}
}

// assertRefused also wants stdout empty: it lists files that were checked, and a
// script reading it must not find one next to a refusal.
func assertRefused(t *testing.T, got gateRunnerResult, reason string) {
	t.Helper()

	if got.code == 0 {
		t.Errorf("exit code = 0, want a refusal\nstdout: %s\nstderr: %s", got.stdout, got.stderr)
	}
	if !strings.Contains(got.stderr, reason) {
		t.Errorf("stderr does not say %q\nstderr: %s", reason, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q beside a refusal, want nothing", got.stdout)
	}
}

// flipByte changes one bit of the byte at offset, counted from the end when it is
// negative.
func flipByte(t *testing.T, path string, offset int) {
	t.Helper()

	content := readFile(t, path)
	if offset < 0 {
		offset += len(content)
	}
	content[offset] ^= 1
	writeFile(t, path, content)
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading a release file failed: %v", err)
	}
	return content
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating a release directory failed: %v", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("writing a release file failed: %v", err)
	}
}

func removeFile(t *testing.T, path string) {
	t.Helper()

	if err := os.Remove(path); err != nil {
		t.Fatalf("removing a release file failed: %v", err)
	}
}
