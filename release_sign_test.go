package kyomei_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// throwawayPassphrase opens keys that live for one test. It is written out so a
// test can look for it in everything the script prints.
const throwawayPassphrase = "a passphrase for one test"

// TestReleaseSignMakesWhatTheVerifierAccepts follows a release from dist/ to a
// user: signed by the real cosign, checked by openssl alone, then by the script,
// and refused by it after one changed byte.
func TestReleaseSignMakesWhatTheVerifierAccepts(t *testing.T) {
	r := newSigningRig(t)
	dist := filepath.Join(r.root, "dist")
	writeArtefacts(t, dist, releaseVersion)
	// Neither the previous release nor the directory build-release.sh leaves
	// beside its archive belongs to this one.
	writeArtefacts(t, dist, olderRelease)
	writeFile(t, filepath.Join(dist, "kyomei-"+releaseVersion+"-linux-amd64", "kyomei"), []byte("unpacked"))

	got := r.sign(t)

	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0\nstderr: %s", got.code, got.stderr)
	}
	manifest := filepath.Join(dist, manifestName(releaseVersion))
	signature := filepath.Join(dist, signatureName(releaseVersion))
	if want := manifest + "\n" + signature + "\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
	if got, want := string(readFile(t, manifest)), string(manifestOf(t, dist, releaseVersion)); got != want {
		t.Errorf("manifest:\n%s\nwant:\n%s", got, want)
	}

	out, err := exec.Command(requireTool(t, "openssl"), "dgst", "-sha256",
		"-verify", filepath.Join(r.root, filepath.FromSlash(releaseKeyRelPath)),
		"-signature", signature, manifest).CombinedOutput()
	if err != nil || string(out) != "Verified OK\n" {
		t.Errorf("openssl alone does not accept the signature: %v\n%s", err, out)
	}

	assertVerified(t, verifyRelease(t, r.root, dist), dist, releaseArtefacts(releaseVersion))

	for _, name := range []string{releaseArtefacts(releaseVersion)[0], filepath.Base(manifest), filepath.Base(signature)} {
		path := filepath.Join(dist, name)
		flipByte(t, path, -1)
		assertRefused(t, verifyRelease(t, r.root, dist), "REFUSED")
		flipByte(t, path, -1)
	}
}

// TestReleaseSignRefuses pins what must never be signed, or never with that key.
func TestReleaseSignRefuses(t *testing.T) {
	r := newSigningRig(t)
	archive := releaseArtefacts(releaseVersion)[0]

	cases := []struct {
		name string
		// change breaks one thing in the rig, or in its dist directory.
		change func(t *testing.T, r *signingRig, dist string)
		want   string
	}{
		{"an artefact changed after its .sha256", func(t *testing.T, _ *signingRig, dist string) {
			flipByte(t, filepath.Join(dist, archive), 0)
		}, archive + " does not match its .sha256"},
		{"a file no build script makes", func(t *testing.T, _ *signingRig, dist string) {
			writeFile(t, filepath.Join(dist, archive+".orig"), []byte("left over"))
		}, archive + ".orig is not an artefact"},
		{"a version that is signed already", func(t *testing.T, _ *signingRig, dist string) {
			writeFile(t, filepath.Join(dist, signatureName(releaseVersion)), []byte("the published one"))
		}, "signed already"},
		{"no private key named", func(_ *testing.T, r *signingRig, _ string) {
			r.privateKey = ""
		}, "KYOMEI_RELEASE_KEY"},
		{"a private key that is not there", func(_ *testing.T, r *signingRig, _ string) {
			r.privateKey += ".gone"
		}, "KYOMEI_RELEASE_KEY"},
		{"a private key inside the repository", func(t *testing.T, r *signingRig, _ string) {
			r.moveKeyTo(t, filepath.Join(r.root, "packaging", "release.key"))
		}, "inside a repository"},
		{"a link to a private key inside the repository", func(t *testing.T, r *signingRig, _ string) {
			r.moveKeyTo(t, filepath.Join(r.root, "packaging", "release.key"))
			link := filepath.Join(t.TempDir(), "release.key")
			if err := os.Symlink(r.privateKey, link); err != nil {
				t.Fatalf("linking the throwaway key failed: %v", err)
			}
			r.privateKey = link
		}, "inside a repository"},
		{"a private key inside another repository", func(t *testing.T, r *signingRig, _ string) {
			other := t.TempDir()
			writeFile(t, filepath.Join(other, ".git"), []byte("gitdir: elsewhere\n"))
			r.moveKeyTo(t, filepath.Join(other, "keys", "release.key"))
		}, "inside a repository"},
		{"a private key that is not the committed key's", func(t *testing.T, r *signingRig, _ string) {
			r.commitKey(t, newReleaseKey(t).public)
		}, "not the private half"},
		{"a public key that is there and not committed", func(t *testing.T, r *signingRig, _ string) {
			public := readFile(t, filepath.Join(r.root, filepath.FromSlash(releaseKeyRelPath)))
			r.commitKey(t, nil)
			writeFile(t, filepath.Join(r.root, filepath.FromSlash(releaseKeyRelPath)), public)
		}, "is not committed"},
		{"a wrong passphrase", func(_ *testing.T, r *signingRig, _ string) {
			r.passphrase = "another " + throwawayPassphrase
		}, "cosign did not sign"},
	}
	for _, name := range releaseArtefacts(releaseVersion) {
		cases = append(cases, struct {
			name   string
			change func(t *testing.T, r *signingRig, dist string)
			want   string
		}{"without " + name, func(t *testing.T, _ *signingRig, dist string) {
			removeFile(t, filepath.Join(dist, name))
		}, name + " is missing"})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := r.fresh(t)
			dist := filepath.Join(r.root, "dist")
			writeArtefacts(t, dist, releaseVersion)
			tc.change(t, r, dist)
			before := listDir(t, dist)

			assertRefused(t, r.sign(t), tc.want)

			if after := listDir(t, dist); !slices.Equal(after, before) {
				t.Errorf("a refusal changed dist/: %q, want %q", after, before)
			}
		})
	}
}

// signingRig is a checkout with a committed throwaway public key, the private half
// outside it, and a proxy that notices any attempt to leave the machine.
type signingRig struct {
	root       string
	privateKey string
	passphrase string
	proxy      string
	// connections counts what reached the proxy.
	connections *atomic.Int32
}

func newSigningRig(t *testing.T) *signingRig {
	t.Helper()

	r := &signingRig{passphrase: throwawayPassphrase, connections: new(atomic.Int32)}

	// cosign 3 fetches Sigstore's trust root and publishes signatures unless told
	// not to. Pointing its proxy here makes such a regression a failed test, and
	// keeps it from ever reaching the network. Measured 2026-12-24 with cosign
	// 3.1.3: without the script's --trusted-root it connects here.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening on the loopback failed: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			r.connections.Add(1)
			conn.Close()
		}
	}()
	r.proxy = "http://" + listener.Addr().String()

	keys := t.TempDir()
	cmd := exec.Command(requireTool(t, "cosign"), "generate-key-pair", "--output-key-prefix", "throwaway")
	cmd.Dir = keys
	cmd.Env = append(r.env(), "HOME="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cosign could not make a throwaway key pair: %v\n%s", err, out)
	}
	r.privateKey = filepath.Join(keys, "throwaway.key")

	r.root = releaseCheckout(t, readFile(t, filepath.Join(keys, "throwaway.pub")))
	r.git(t, "init", "--quiet")
	r.git(t, "add", ".")
	r.git(t, "commit", "--quiet", "--message", "a checkout")
	return r
}

// fresh returns a rig with a checkout and a private key file of its own. The pair
// is the same: making one costs more than the rest of a case.
func (r *signingRig) fresh(t *testing.T) *signingRig {
	t.Helper()

	own := *r
	own.root = filepath.Join(t.TempDir(), "a checkout")
	if err := os.CopyFS(own.root, os.DirFS(r.root)); err != nil {
		t.Fatalf("copying the checkout failed: %v", err)
	}
	own.privateKey = filepath.Join(t.TempDir(), "release.key")
	writeFile(t, own.privateKey, readFile(t, r.privateKey))
	return &own
}

func (r *signingRig) moveKeyTo(t *testing.T, path string) {
	t.Helper()

	writeFile(t, path, readFile(t, r.privateKey))
	r.privateKey = path
}

// commitKey replaces the committed public key, or removes it when public is nil.
func (r *signingRig) commitKey(t *testing.T, public []byte) {
	t.Helper()

	path := filepath.Join(r.root, filepath.FromSlash(releaseKeyRelPath))
	if public == nil {
		removeFile(t, path)
	} else {
		writeFile(t, path, public)
	}
	r.git(t, "commit", "--quiet", "--all", "--message", "another key")
}

// env is built from nothing: the pre-push hook runs these tests with git's own
// variables set, and they would send the script to the wrong repository.
func (r *signingRig) env() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"COSIGN_PASSWORD=" + r.passphrase,
		"HTTPS_PROXY=" + r.proxy, "HTTP_PROXY=" + r.proxy,
		"GIT_CONFIG_NOSYSTEM=1",
	}
}

func (r *signingRig) git(t *testing.T, args ...string) {
	t.Helper()

	identity := []string{"-c", "user.name=kyomei test", "-c", "user.email=test@example.invalid"}
	cmd := exec.Command(requireTool(t, "git"), append(identity, args...)...)
	cmd.Dir = r.root
	cmd.Env = append(r.env(), "HOME="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

// sign runs the script and checks what has to hold on every run, refused or not:
// nothing left the machine and the passphrase is in nothing it printed.
func (r *signingRig) sign(t *testing.T) gateRunnerResult {
	t.Helper()

	env := r.env()
	if r.privateKey != "" {
		env = append(env, "KYOMEI_RELEASE_KEY="+r.privateKey)
	}
	got := runReleaseScript(t, r.root, "sign-release.sh", env, releaseVersion)

	if n := r.connections.Swap(0); n != 0 {
		t.Errorf("signing tried to connect to the network %d time(s)\nstderr: %s", n, got.stderr)
	}
	if strings.Contains(got.combined(), r.passphrase) {
		t.Error("the passphrase is in the output")
	}
	return got
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("listing %s failed: %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}
