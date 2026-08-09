package kyomei_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
)

// skeletonPackageNames is the internal/ layout fixed by section 1 of
// docs/overview/04-estrutura.md (R2.1). The order follows the document, so a
// diff against it stays readable.
var skeletonPackageNames = []string{
	"credential",
	"vault",
	"refresh",
	"quota",
	"strategy",
	"coordinator",
	"mesh",
	"sensor",
	"platform",
	"observability",
}

// discardedPackageName is the package the layout deliberately does NOT have
// (R2.3). The coordinator shrank when the lease election was discarded, so
// there is nothing left to reach consensus about; its absence is a decision,
// not an omission (04-estrutura.md section 1, note on vault and coordinator).
const discardedPackageName = "consensus"

// skeletonPkg is the slice of `go list -json` output this check needs. go list
// reports far more; decoding only these fields keeps the check independent of
// the rest of that schema.
type skeletonPkg struct {
	ImportPath string
	Name       string

	// Doc is the synopsis of the package doc comment: its first sentence, or
	// "" when the package carries no doc comment at all. It is the
	// machine-readable form of "does `go doc` print anything here?".
	Doc string

	// Module.Path is the main module's path. Reading it from go list keeps the
	// module path out of this file as a literal, so a rename cannot leave a
	// stale copy behind.
	Module struct{ Path string }
}

// TestPackageSkeleton pins R2.1, R2.2 and R2.3: the ten internal/ packages
// exist, each states its single responsibility in a package doc comment, and no
// package named consensus exists anywhere in the module.
func TestPackageSkeleton(t *testing.T) {
	pkgs := skeletonPkgList(t)

	modulePath := skeletonModulePath(t, pkgs)

	byImportPath := make(map[string]skeletonPkg, len(pkgs))
	for _, pkg := range pkgs {
		byImportPath[pkg.ImportPath] = pkg
	}

	for _, name := range skeletonPackageNames {
		t.Run(name, func(t *testing.T) {
			importPath := modulePath + "/internal/" + name

			// R2.1 : the package is in the module's package list. A directory
			// holding no .go file is invisible to go list, which is exactly why
			// each package carries a doc.go.
			pkg, ok := byImportPath[importPath]
			if !ok {
				t.Fatalf("package %s is not in the module's package list; "+
					"internal/%s/doc.go is missing or declares no package", importPath, name)
			}

			if pkg.Name != name {
				t.Errorf("package %s declares package %q, want %q", importPath, pkg.Name, name)
			}

			// R2.2 : the package states its single responsibility.
			if pkg.Doc == "" {
				t.Fatalf("package %s exposes no doc comment; "+
					"internal/%s/doc.go must state that package's single responsibility", importPath, name)
			}

			// The "Package <name> " opening is the Go convention, and it is what
			// makes `go doc` render the comment as package documentation.
			if want := "Package " + name + " "; !strings.HasPrefix(pkg.Doc, want) {
				t.Errorf("doc comment of %s starts %q, want it to start %q", importPath, pkg.Doc, want)
			}
		})
	}

	t.Run("no-"+discardedPackageName, func(t *testing.T) {
		// R2.3 : enumerating the module's package list must report no package
		// named consensus, under any import path. The scope is the package
		// list, which is the right one: a directory holding no .go file is not
		// a package, and Git does not track it either.
		for _, pkg := range pkgs {
			if pkg.Name == discardedPackageName || path.Base(pkg.ImportPath) == discardedPackageName {
				t.Errorf("package %s is named %q; the layout has no consensus package, "+
					"and that absence is deliberate", pkg.ImportPath, discardedPackageName)
			}
		}
	})
}

// skeletonModulePath returns the main module's path as go list reports it, and
// fails if the packages disagree about it.
func skeletonModulePath(t *testing.T, pkgs []skeletonPkg) string {
	t.Helper()

	var modulePath string
	for _, pkg := range pkgs {
		switch {
		case pkg.Module.Path == "":
			t.Fatalf("package %s reports no module path", pkg.ImportPath)
		case modulePath == "":
			modulePath = pkg.Module.Path
		case pkg.Module.Path != modulePath:
			t.Fatalf("package %s belongs to module %q, want %q",
				pkg.ImportPath, pkg.Module.Path, modulePath)
		}
	}

	if modulePath == "" {
		t.Fatal("go list reported no packages at all")
	}

	return modulePath
}

// skeletonPkgList runs go list over every package in the main module and
// returns the handful of fields the skeleton check reads. It is deliberately
// not a general import-graph collector.
func skeletonPkgList(t *testing.T) []skeletonPkg {
	t.Helper()

	// ./... rather than ./internal/...: the absence check has to see every
	// package in the module, and ./internal/... does not even resolve while
	// internal/ is still missing. No -e flag, so a package that fails to load
	// fails this test loudly instead of arriving as an empty record.
	cmd := exec.Command("go", "list", "-json", "./...")

	// CGO_ENABLED=0 is set explicitly rather than inherited: it is not the
	// ambient default on every machine, and the project builds with cgo off.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// Report the real argv on failure: the exact command is what someone
	// reproduces by hand.
	if err := cmd.Run(); err != nil {
		t.Fatalf("CGO_ENABLED=0 %s failed: %v\n%s", strings.Join(cmd.Args, " "), err, stderr.String())
	}

	// go list -json emits a stream of concatenated objects, not a JSON array.
	var pkgs []skeletonPkg
	dec := json.NewDecoder(&stdout)
	for {
		var pkg skeletonPkg
		err := dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("decoding go list -json output: %v", err)
		}
		pkgs = append(pkgs, pkg)
	}

	return pkgs
}
