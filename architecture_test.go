package kyomei_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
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

// pkg is one package of the module's import graph, reduced to the fields the
// boundary rules read. It is plain data on purpose, and flat on purpose: the
// rules are pure functions over []pkg, so each of them is table-tested against
// graphs written out by hand before it is ever pointed at the real repository,
// and a nested field would make every one of those literals heavier.
type pkg struct {
	// ImportPath is the package's full import path.
	ImportPath string

	// ModulePath is the path of the module the package belongs to. It is what
	// tells an import that stays inside the module apart from one that leaves
	// it, which is the distinction BR-1 is about.
	ModulePath string

	// Imports are the direct imports of the package's non-test files, standard
	// library included, in the order go list reports them.
	Imports []string

	// Deps is the transitive closure of Imports: every package reachable from
	// this one, at any depth. BR-1 needs both lists, since "reaches" and
	// "imports directly" are different questions.
	Deps []string

	// GoFiles are the bare names of the package's non-test .go files, relative
	// to the package directory, so a platform suffix such as _linux.go is
	// visible in them (BR-4). It is empty for a package that holds only test
	// files, so no caller may assume it is populated.
	GoFiles []string

	// IgnoredGoFiles are the package's .go files that a build constraint kept
	// out of GoFiles, bare names again. Measured on this machine: go list files
	// thing_windows.go and thing_darwin.go here when GOOS is linux, and only
	// thing_linux.go under GoFiles. BR-4 hunts for exactly those three suffixes,
	// so reading GoFiles alone would miss two of them and pass vacuously.
	IgnoredGoFiles []string
}

// TestCollect pins the import-graph collector that the boundary rules of R3.1
// to R3.6 are evaluated against, and R3.7 with it: a rule can only report "no
// violation" honestly if the graph it read was really there. A collector that
// answers a failed `go list` with an empty slice makes every rule pass
// vacuously, so the failure paths below are asserted as hard as the success
// path.
func TestCollect(t *testing.T) {
	// The graph of this very module: the input the rules of 3.2 and 3.3 are
	// finally applied to, and the only place the decode can be checked against
	// output the toolchain really produces.
	t.Run("module-graph", func(t *testing.T) {
		graph, err := collectPkgs(".")
		if err != nil {
			t.Fatalf("collecting the module's import graph: %v", err)
		}
		if len(graph) == 0 {
			t.Fatal("the collector reported an empty import graph for this module")
		}

		// The module path comes from go list rather than from a literal here,
		// so renaming the module cannot leave a stale copy behind.
		modulePath := graph[0].ModulePath
		if modulePath == "" {
			t.Fatalf("package %s reports no module path, so no import path can be "+
				"told apart from one outside the module", graph[0].ImportPath)
		}

		byImportPath := make(map[string]pkg, len(graph))
		for _, collected := range graph {
			byImportPath[collected.ImportPath] = collected
		}

		// The ten internal/ packages are all in the graph. A graph missing
		// packages would let a boundary violation through unseen, which is the
		// vacuous pass R3.7 exists to rule out.
		for _, name := range skeletonPackageNames {
			importPath := modulePath + "/internal/" + name

			collected, ok := byImportPath[importPath]
			if !ok {
				t.Errorf("package %s is missing from the collected graph", importPath)
				continue
			}
			if collected.ModulePath != modulePath {
				t.Errorf("package %s reports module %q, want %q",
					importPath, collected.ModulePath, modulePath)
			}
			// Containment, not equality. Every internal/ package carries a
			// doc.go and the collector must report it, but a package that
			// grows real source alongside it is growth, not a defect --
			// internal/observability was the first, and pinning the exact
			// list here would have made every later package body a test
			// failure. The stricter "names arrive bare, exactly as they sit
			// in the directory" property that BR-4 depends on is pinned
			// below against cmd/kyomei-hook, which will not grow. (cmd/kyomei
			// was the pinned package until the CLI got its commands.)
			if !slices.Contains(collected.GoFiles, "doc.go") {
				t.Errorf("package %s lists GoFiles %v, want doc.go among them",
					importPath, collected.GoFiles)
			}
		}

		// Every field BR-1, BR-3 and BR-4 read must survive the decode.
		// cmd/kyomei-hook is the known package: its source imports fmt and
		// nothing else, and its only non-test file is main.go. It replaced
		// cmd/kyomei here when the CLI grew its commands.
		//
		// The module root package is deliberately not the one checked here: it
		// holds no non-test .go file, so go list omits GoFiles from its record
		// entirely. Not every listed package has GoFiles.
		knownPath := modulePath + "/cmd/kyomei-hook"
		known, ok := byImportPath[knownPath]
		if !ok {
			t.Fatalf("package %s is missing from the collected graph", knownPath)
		}

		// BR-3 and BR-4 read Imports.
		if !slices.Contains(known.Imports, "fmt") {
			t.Errorf("package %s lists imports %v, want fmt among them", knownPath, known.Imports)
		}

		// BR-1 reads Imports and Deps together, so the two have to agree: Deps
		// is the transitive closure and therefore contains every direct import.
		for _, imported := range known.Imports {
			if !slices.Contains(known.Deps, imported) {
				t.Errorf("package %s imports %s, which is missing from its Deps; "+
					"Deps must be a superset of Imports", knownPath, imported)
			}
		}

		// Deps strictly larger than Imports here: fmt alone drags in dozens of
		// packages. This is what catches Deps being wired to the wrong field.
		if len(known.Deps) <= len(known.Imports) {
			t.Errorf("package %s reports %d deps for %d imports; Deps is the transitive "+
				"closure and must be the larger of the two here",
				knownPath, len(known.Deps), len(known.Imports))
		}

		// BR-4 reads GoFiles to spot platform-suffixed filenames, so the names
		// must arrive bare, exactly as they sit in the package directory.
		if want := []string{"main.go"}; !slices.Equal(known.GoFiles, want) {
			t.Errorf("package %s lists GoFiles %v, want %v", knownPath, known.GoFiles, want)
		}
	})

	// The assertion this whole sub-task exists for: a module that cannot be
	// loaded must reach the caller as an error carrying what the toolchain
	// said, never as an empty graph.
	t.Run("load-failure-surfaces-as-an-error", func(t *testing.T) {
		dir := t.TempDir()
		writeModuleFile(t, dir, "go.mod", "module example.com/broken\n\ngo 1.26\n")

		// A broken package clause, not a broken function body: go list parses
		// only the header of each file, so a body it never reads cannot fail
		// it.
		writeModuleFile(t, dir, "broken.go", "packag broken\n")

		graph, err := collectPkgs(dir)
		if err == nil {
			t.Fatalf("collecting from a module that fails to load returned no error and %d packages; "+
				"a silent empty graph makes every boundary rule pass vacuously", len(graph))
		}
		if graph != nil {
			t.Errorf("collecting from a module that fails to load returned %d packages "+
				"alongside the error, want none", len(graph))
		}

		// The toolchain's own diagnosis, verbatim in the error: without it the
		// reader of a failing run learns that something broke but not what.
		const wantStderr = "expected 'package'"
		if !strings.Contains(err.Error(), wantStderr) {
			t.Errorf("error %q does not carry the toolchain's stderr; want it to contain %q",
				err, wantStderr)
		}
	})

	// go list exits 0 on a module holding no package at all, so this one is the
	// collector's own call: zero packages is not a graph.
	t.Run("empty-module-is-an-error", func(t *testing.T) {
		dir := t.TempDir()
		writeModuleFile(t, dir, "go.mod", "module example.com/nopackages\n\ngo 1.26\n")

		graph, err := collectPkgs(dir)
		if err == nil {
			t.Fatalf("collecting from a module holding no package returned no error and %d packages; "+
				"go list exits 0 there, so only the collector can turn it into a failure", len(graph))
		}
		if graph != nil {
			t.Errorf("collecting from a module holding no package returned %d packages "+
				"alongside the error, want none", len(graph))
		}

		// Naming the directory is what lets a human tell "wrong directory" apart
		// from "the module really is empty".
		if !strings.Contains(err.Error(), dir) {
			t.Errorf("error %q does not name the directory %q it was collecting from", err, dir)
		}
	})
}

// writeModuleFile writes one file of a throwaway module built inside a test's
// temporary directory.
func writeModuleFile(t *testing.T, dir, name, content string) {
	t.Helper()

	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", full, err)
	}
}

// listPkg is the shape of a single `go list -json` record, holding only the
// fields pkg carries; go list reports far more. It sits here, next to the sole
// function that decodes it, rather than next to pkg: nothing outside the
// collector should have to know the wire shape. Decoding into it and then
// copying is what lets pkg flatten Module.Path into a top-level string, and
// that flattening is the whole reason a rule test can write a synthetic package
// as a one-line literal.
type listPkg struct {
	ImportPath     string
	Imports        []string
	Deps           []string
	GoFiles        []string
	IgnoredGoFiles []string
	Module         struct{ Path string }
}

// collectPkgs runs `go list -json ./...` in dir and returns every package of
// the main module rooted there. It is the one impure half of the boundary
// check: it shells out, and it is the only thing here that knows go list
// exists. Everything it returns is copied over verbatim, so that deciding what
// the graph means is left entirely to the rules.
//
// dir is a parameter rather than the process's own directory so that the
// failure paths can be exercised against a module built for the occasion.
//
// An error is returned rather than an empty graph whenever the graph could not
// be read, because every boundary rule holds trivially over no packages: a
// collector that swallowed the failure would turn a broken checkout into a
// green run.
func collectPkgs(dir string) ([]pkg, error) {
	// No -e flag. With it, a package that fails to load still arrives as a
	// record, carrying an Error field, and go list exits 0 with nothing on
	// stderr; a broken module would then reach the rules as a graph that merely
	// looks thin. Without it the failure is an exit status plus a message on
	// stderr, which is exactly what this function turns into an error.
	cmd := exec.Command("go", "list", "-json", "./...")
	cmd.Dir = dir

	// CGO_ENABLED=0 is set explicitly rather than inherited: it is not the
	// ambient default on every machine, and cgo changes which files a package
	// reports.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// The real argv and the real directory go into every error below: the exact
	// command is what someone reproduces by hand.
	attempted := "CGO_ENABLED=0 " + strings.Join(cmd.Args, " ") + " in " + dir

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w%s", attempted, err, stderrDetail(stderr.String()))
	}

	// go list -json emits a stream of concatenated objects, not a JSON array,
	// so it is decoded record by record rather than unmarshalled in one go.
	var pkgs []pkg
	dec := json.NewDecoder(&stdout)
	for {
		var listed listPkg
		err := dec.Decode(&listed)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decoding the output of %s: %w", attempted, err)
		}

		// Field for field: nothing dropped, nothing reordered, nothing judged.
		// BR-1 compares Imports against Deps, so both lists have to arrive
		// exactly as go list wrote them.
		pkgs = append(pkgs, pkg{
			ImportPath:     listed.ImportPath,
			ModulePath:     listed.Module.Path,
			Imports:        listed.Imports,
			Deps:           listed.Deps,
			GoFiles:        listed.GoFiles,
			IgnoredGoFiles: listed.IgnoredGoFiles,
		})
	}

	// A pattern that matches nothing is not an error to go list: it warns on
	// stderr and exits 0. Here it is one, for the same reason the run failure
	// above is.
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("%s reported no package at all%s", attempted, stderrDetail(stderr.String()))
	}

	return pkgs, nil
}

// stderrDetail renders what a command wrote to stderr for appending to an error
// message, and renders nothing at all when it wrote nothing.
func stderrDetail(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return ""
	}

	return ": " + stderr
}

// synthModule is the module every synthetic graph below belongs to. It is
// deliberately not this repository's module path: a rule that spelled
// github.com/lucascouts/kyomei out anywhere would pass against the real graph
// and fail here, which is the point of testing the rules against graphs written
// by hand before pointing them at the repository.
const synthModule = "example.test/m"

// foreignModule is a second module. It exists for one assertion: BR-1 walks the
// closure only as far as the module edge, so a package here may import whatever
// it likes without being reported.
const foreignModule = "example.test/foreign"

// inModule renders a module-relative package path as the full import path a
// synthetic in-module package carries.
func inModule(rel string) string {
	return synthModule + "/" + rel
}

// synthPkg builds an in-module package from its module-relative path and its
// direct imports, carrying no source file. Called with no import at all it
// leaves Imports nil, which is the state every internal/ package of the real
// graph is in today: go list omits the key entirely when a package imports
// nothing, so a rule that assumed a non-nil slice would panic on this
// repository.
func synthPkg(rel string, imports ...string) pkg {
	return pkg{
		ImportPath: inModule(rel),
		ModulePath: synthModule,
		Imports:    imports,
	}
}

// synthFilePkg builds an in-module package carrying source filenames. goFiles
// are the files go list reports for the operating system it runs on;
// ignoredGoFiles are the ones it holds back for another one, which on a Linux
// machine is where _windows.go and _darwin.go actually arrive. BR-4 has to read
// both lists or it misses two of the three suffixes it exists to catch.
func synthFilePkg(rel string, goFiles, ignoredGoFiles []string, imports ...string) pkg {
	p := synthPkg(rel, imports...)
	p.GoFiles = goFiles
	p.IgnoredGoFiles = ignoredGoFiles

	return p
}

// withDeps returns p carrying a transitive dependency list. Only BR-1's "Deps
// is not what the denylist reads" case needs one.
func withDeps(p pkg, deps ...string) pkg {
	p.Deps = deps

	return p
}

// boundaryCase is one synthetic graph and the complete list of violations the
// rule under test must report over it. The assertion is on content, never on a
// count: a rule that names the wrong package still finds exactly one violation,
// and a count-only check would call that a pass.
type boundaryCase struct {
	name  string
	graph []pkg
	want  []violation
}

// TestBoundaryGraph pins the three boundary rules an import graph can decide,
// BR-1, BR-3 and BR-4 of design.md C3, against R3.1, R3.3, R3.4, R3.5 and R3.7.
//
// Every rule is table-tested against synthetic graphs before it is run over the
// real one, and every table carries its violating case as well as its compliant
// one. That order matters: over this repository as it stands today all three
// rules report nothing, and so would three functions that returned nil. Only
// the violating cases tell those two apart.
func TestBoundaryGraph(t *testing.T) {
	// BR-1 (R3.1): nothing reachable from internal/credential through the
	// module's own packages may import the network. The closure is walked
	// inside the module; the denylist is applied to the direct imports of every
	// package the walk reaches, wherever those imports lead.
	t.Run("BR-1-credential-knows-no-network", func(t *testing.T) {
		runBoundaryCases(t, checkCredentialNetwork, []boundaryCase{
			{
				name: "compliant-closure",
				graph: []pkg{
					synthPkg("internal/credential", "os", "path/filepath", inModule("internal/vault")),
					synthPkg("internal/vault", "encoding/json", inModule("internal/observability")),
					synthPkg("internal/observability", "log/slog"),
					// Network-capable, and not reachable from credential. BR-1
					// asks what credential reaches, not what the module holds.
					synthPkg("cmd/kyomeid", "net/http"),
				},
			},
			{
				name:  "credential-imports-the-network-directly",
				graph: []pkg{synthPkg("internal/credential", "os", "net/http")},
				want: []violation{
					{Rule: "BR-1", Package: inModule("internal/credential"), Kind: "import", Detail: "net/http"},
				},
			},
			{
				// The case a rule reading only credential's own imports fails.
				// credential itself is clean here; the network is one hop away.
				name: "network-reached-through-one-hop",
				graph: []pkg{
					synthPkg("internal/credential", inModule("internal/vault")),
					synthPkg("internal/vault", "encoding/json", "net/http"),
				},
				want: []violation{
					{Rule: "BR-1", Package: inModule("internal/vault"), Kind: "import", Detail: "net/http"},
				},
			},
			{
				// Go forbids import cycles, but a hand-written graph does not,
				// and a walk that trusted the toolchain here would hang instead
				// of failing.
				name: "network-reached-through-a-cycle",
				graph: []pkg{
					synthPkg("internal/credential", inModule("internal/vault")),
					synthPkg("internal/vault", inModule("internal/refresh")),
					synthPkg("internal/refresh", inModule("internal/vault"), "crypto/tls"),
				},
				want: []violation{
					{Rule: "BR-1", Package: inModule("internal/refresh"), Kind: "import", Detail: "crypto/tls"},
				},
			},
			{
				name: "every-denied-import-named-separately",
				graph: []pkg{
					synthPkg("internal/credential", inModule("internal/mesh")),
					synthPkg("internal/mesh", "net/url", "fmt", "crypto/tls", "net", "golang.org/x/net/proxy"),
				},
				want: []violation{
					{Rule: "BR-1", Package: inModule("internal/mesh"), Kind: "import", Detail: "crypto/tls"},
					{Rule: "BR-1", Package: inModule("internal/mesh"), Kind: "import", Detail: "golang.org/x/net/proxy"},
					{Rule: "BR-1", Package: inModule("internal/mesh"), Kind: "import", Detail: "net"},
					{Rule: "BR-1", Package: inModule("internal/mesh"), Kind: "import", Detail: "net/url"},
				},
			},
			{
				// The negative control on scope: the closure stops at the module
				// edge, exactly as design.md C3 says it does. What a dependency
				// does internally is out of reach of an import graph, and
				// pretending otherwise would report every module that ever
				// touches a socket.
				name: "an-import-outside-the-module-is-not-followed",
				graph: []pkg{
					synthPkg("internal/credential", foreignModule+"/httpclient"),
					{
						ImportPath: foreignModule + "/httpclient",
						ModulePath: foreignModule,
						Imports:    []string{"net/http", "crypto/tls"},
					},
				},
			},
			{
				// Deps is the full transitive closure, standard library and all,
				// and it crosses the module edge. Reading the denylist off it
				// would report a package whose only sin is importing fmt.
				name: "the-transitive-dep-list-is-not-what-the-denylist-reads",
				graph: []pkg{
					withDeps(synthPkg("internal/credential", "fmt"),
						"errors", "fmt", "net", "net/http", "crypto/tls"),
				},
			},
			{
				name: "packages-that-import-nothing-at-all",
				graph: []pkg{
					synthPkg("internal/credential"),
					synthPkg("internal/vault"),
				},
			},
			{
				// Cannot happen inside a module go list loaded successfully, but
				// a walk that indexed blindly would panic instead of skipping.
				name:  "an-in-module-import-missing-from-the-graph",
				graph: []pkg{synthPkg("internal/credential", inModule("internal/ghost"))},
			},
			{
				// No credential package, nothing to walk. Reported here so the
				// silence is a decision on record rather than an accident, and
				// so the real-graph run below knows to check the package is
				// there before believing its zero.
				name:  "a-graph-without-credential-in-it",
				graph: []pkg{synthPkg("internal/vault", "net/http")},
			},
			{
				name: "two-offenders-reported-in-a-stable-order",
				graph: []pkg{
					synthPkg("internal/credential", inModule("internal/vault"), inModule("internal/mesh")),
					synthPkg("internal/vault", "net"),
					synthPkg("internal/mesh", "net/http"),
				},
				want: []violation{
					{Rule: "BR-1", Package: inModule("internal/mesh"), Kind: "import", Detail: "net/http"},
					{Rule: "BR-1", Package: inModule("internal/vault"), Kind: "import", Detail: "net"},
				},
			},
		})
	})

	// BR-3 (R3.3): a package under surface/ reaches internal/ through the
	// application facade or not at all. surface/ does not exist in this
	// repository yet, so the real-graph run below is vacuous and these cases are
	// the entire proof that the rule works.
	t.Run("BR-3-surface-goes-through-the-facade", func(t *testing.T) {
		runBoundaryCases(t, checkSurfaceFacade, []boundaryCase{
			{
				name: "compliant-surfaces",
				graph: []pkg{
					synthPkg("surface/cli", "fmt", inModule(applicationFacadePath), inModule("api/schema")),
					synthPkg("surface/tui", inModule(applicationFacadePath), inModule("surface/cli")),
					// The facade is where the reaching into internal/ is
					// supposed to happen, and it is not under surface/.
					synthPkg(applicationFacadePath, inModule("internal/credential"), inModule("internal/quota")),
					synthPkg("internal/credential", "os"),
				},
			},
			{
				name:  "a-surface-reaching-into-internal",
				graph: []pkg{synthPkg("surface/cli", "fmt", inModule("internal/credential"))},
				want: []violation{
					{Rule: "BR-3", Package: inModule("surface/cli"), Kind: "import",
						Detail: inModule("internal/credential")},
				},
			},
			{
				// The rule is about the whole surface/ subtree, not only its
				// direct children.
				name:  "a-nested-surface-package-reaching-into-internal",
				graph: []pkg{synthPkg("surface/tui/keymap", inModule("internal/strategy"))},
				want: []violation{
					{Rule: "BR-3", Package: inModule("surface/tui/keymap"), Kind: "import",
						Detail: inModule("internal/strategy")},
				},
			},
			{
				// The facade is one package, matched exactly. A surface reaching
				// into a package underneath it is reaching past it.
				name:  "a-surface-reaching-past-the-facade-into-its-subtree",
				graph: []pkg{synthPkg("surface/web", inModule(applicationFacadePath+"/dto"))},
				want: []violation{
					{Rule: "BR-3", Package: inModule("surface/web"), Kind: "import",
						Detail: inModule(applicationFacadePath + "/dto")},
				},
			},
			{
				name:  "internal-importing-internal",
				graph: []pkg{synthPkg("internal/refresh", inModule("internal/credential"))},
			},
			{
				// cmd/ wires the binary together; BR-3 governs surface/ only.
				name:  "a-command-importing-internal",
				graph: []pkg{synthPkg("cmd/kyomei", inModule("internal/credential"))},
			},
			{
				name:  "a-surface-package-that-imports-nothing-at-all",
				graph: []pkg{synthPkg("surface/gui")},
			},
			{
				name: "two-offending-imports-reported-in-a-stable-order",
				graph: []pkg{
					synthPkg("surface/web", inModule("internal/vault"), "net/http", inModule("internal/credential")),
				},
				want: []violation{
					{Rule: "BR-3", Package: inModule("surface/web"), Kind: "import",
						Detail: inModule("internal/credential")},
					{Rule: "BR-3", Package: inModule("surface/web"), Kind: "import",
						Detail: inModule("internal/vault")},
				},
			},
		})
	})

	// BR-4 (R3.4, R3.5): under internal/, only internal/platform may import
	// runtime, and only internal/platform may hold a source file whose name
	// decides which operating system compiles it.
	t.Run("BR-4-only-platform-knows-the-os", func(t *testing.T) {
		runBoundaryCases(t, checkPlatformRuntime, []boundaryCase{
			{
				name: "compliant-layout",
				graph: []pkg{
					// The exempt package, exercising both clauses at once.
					synthFilePkg("internal/platform",
						[]string{"platform.go", "platform_linux.go"},
						[]string{"platform_windows.go", "platform_darwin.go"},
						"os", "runtime"),
					// Its subtree is part of it.
					synthFilePkg("internal/platform/winreg",
						[]string{"winreg.go"}, []string{"winreg_windows.go"}, "runtime"),
					synthFilePkg("internal/credential", []string{"file.go", "merge.go"}, nil, "os"),
					// Outside internal/, so outside BR-4 entirely: R3.5 scopes
					// the filename clause to internal/, and R3.4 the runtime
					// clause with it.
					synthFilePkg("cmd/kyomei", []string{"main.go", "main_linux.go"},
						[]string{"main_windows.go"}, "runtime"),
					synthFilePkg("surface/cli", []string{"cli.go"}, []string{"cli_darwin.go"}, "runtime"),
				},
			},
			{
				name:  "runtime-imported-under-internal",
				graph: []pkg{synthFilePkg("internal/sensor", []string{"sensor.go"}, nil, "os", "runtime")},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/sensor"), Kind: "import", Detail: "runtime"},
				},
			},
			{
				name:  "a-platform-suffix-among-the-files-go-list-compiles",
				graph: []pkg{synthFilePkg("internal/vault", []string{"vault.go", "vault_linux.go"}, nil)},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/vault"), Kind: "file", Detail: "vault_linux.go"},
				},
			},
			{
				// The case the whole IgnoredGoFiles extension exists for. On a
				// Linux machine go list files _windows.go and _darwin.go under
				// IgnoredGoFiles, so a check reading GoFiles alone would pass
				// this graph and miss two of the three suffixes.
				name: "a-platform-suffix-among-the-files-go-list-ignores",
				graph: []pkg{
					synthFilePkg("internal/vault", []string{"vault.go"},
						[]string{"vault_windows.go", "vault_darwin.go"}),
				},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/vault"), Kind: "file", Detail: "vault_darwin.go"},
					{Rule: "BR-4", Package: inModule("internal/vault"), Kind: "file", Detail: "vault_windows.go"},
				},
			},
			{
				// The GOOS+GOARCH form counts. Measured: go list really does
				// constrain quota_linux_amd64.go, and linux_amd64.go too, so
				// letting either through would be a hole rather than a nicety.
				name: "the-goos-and-goarch-form-counts",
				graph: []pkg{
					synthFilePkg("internal/quota",
						[]string{"quota.go", "quota_linux_amd64.go", "linux_amd64.go"}, nil),
				},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/quota"), Kind: "file", Detail: "linux_amd64.go"},
					{Rule: "BR-4", Package: inModule("internal/quota"), Kind: "file", Detail: "quota_linux_amd64.go"},
				},
			},
			{
				// An architecture says nothing about which operating system is
				// running. BR-4 is about the latter.
				name: "an-architecture-suffix-alone-does-not-count",
				graph: []pkg{
					synthFilePkg("internal/quota", []string{"quota.go", "quota_amd64.go", "quota_arm64.go"}, nil),
				},
			},
			{
				// No underscore, no build constraint: linux.go compiles on every
				// operating system, and go list confirms it by listing it under
				// GoFiles on Linux. Reporting it would be over-matching on a
				// name.
				name: "an-os-name-without-a-separator-is-not-a-suffix",
				graph: []pkg{
					synthFilePkg("internal/mesh", []string{"linux.go", "windows.go", "darwin.go"}, nil),
				},
			},
			{
				// Test files are out of scope, on purpose and symmetrically: go
				// list keeps non-test imports in Imports, so the runtime clause
				// never sees a test file either. Reading them here would also
				// make the answer depend on the host, since _linux_test.go lands
				// in TestGoFiles while _windows_test.go lands in IgnoredGoFiles.
				name: "a-platform-suffixed-test-file-is-out-of-scope",
				graph: []pkg{
					synthFilePkg("internal/refresh", []string{"refresh.go"},
						[]string{"refresh_windows_test.go"}),
				},
			},
			{
				name:  "a-package-with-no-files-and-no-imports-at-all",
				graph: []pkg{synthPkg("internal/credential")},
			},
			{
				name: "one-package-breaking-both-clauses",
				graph: []pkg{
					synthFilePkg("internal/sensor", []string{"sensor.go", "sensor_linux.go"}, nil, "runtime"),
				},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/sensor"), Kind: "file", Detail: "sensor_linux.go"},
					{Rule: "BR-4", Package: inModule("internal/sensor"), Kind: "import", Detail: "runtime"},
				},
			},
			{
				name: "two-offenders-reported-in-a-stable-order",
				graph: []pkg{
					synthFilePkg("internal/vault", nil, []string{"vault_windows.go"}),
					synthFilePkg("internal/coordinator", []string{"epoch.go"}, nil, "runtime"),
				},
				want: []violation{
					{Rule: "BR-4", Package: inModule("internal/coordinator"), Kind: "import", Detail: "runtime"},
					{Rule: "BR-4", Package: inModule("internal/vault"), Kind: "file", Detail: "vault_windows.go"},
				},
			},
		})
	})

	// The rules pointed at the repository they were written for. R3.7 in its
	// plainest form: this module complies, so every rule reports nothing.
	t.Run("module-graph", func(t *testing.T) {
		graph, err := collectPkgs(".")
		if err != nil {
			t.Fatalf("collecting the module's import graph: %v", err)
		}

		// A rule reports nothing over a graph that does not hold the packages it
		// is about, so the two packages that turn BR-1 and BR-4 on are checked
		// to be present first. Without this, deleting internal/credential would
		// read as compliance.
		byImportPath := make(map[string]pkg, len(graph))
		for _, collected := range graph {
			byImportPath[collected.ImportPath] = collected
		}
		modulePath := graph[0].ModulePath
		for _, rel := range []string{"internal/credential", "internal/platform"} {
			if _, ok := byImportPath[modulePath+"/"+rel]; !ok {
				t.Fatalf("package %s/%s is missing from the module graph, so a rule about it "+
					"would report nothing whatever the repository looked like", modulePath, rel)
			}
		}

		rules := []struct {
			id    string
			check func([]pkg) []violation
		}{
			{"BR-1", checkCredentialNetwork},
			{"BR-3", checkSurfaceFacade},
			{"BR-4", checkPlatformRuntime},
		}

		for _, rule := range rules {
			t.Run(rule.id, func(t *testing.T) {
				// BR-3 is armed and vacuous today: surface/ does not exist yet,
				// so nothing here can violate it. Its synthetic table above is
				// what proves it works.
				if got := rule.check(graph); len(got) > 0 {
					t.Errorf("this repository violates %s:\n%s", rule.id, formatViolations(got))
				}
			})
		}
	})
}

// runBoundaryCases applies one rule to every case of its table and compares the
// violations it reports against the ones the case names, in full.
func runBoundaryCases(t *testing.T, rule func([]pkg) []violation, cases []boundaryCase) {
	t.Helper()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rule(tc.graph)
			if !slices.Equal(got, tc.want) {
				t.Errorf("the rule reported %d violation(s):\n%s\nwant %d:\n%s",
					len(got), formatViolations(got), len(tc.want), formatViolations(tc.want))
			}
		})
	}
}

// formatViolations renders a list of violations one per line for a failure
// message, and says so plainly when the list is empty.
func formatViolations(violations []violation) string {
	if len(violations) == 0 {
		return "\t(none)"
	}

	var out strings.Builder
	for i, v := range violations {
		if i > 0 {
			out.WriteString("\n")
		}
		out.WriteString("\t")
		out.WriteString(v.String())
	}

	return out.String()
}

// The rule identifiers of design.md C3. The first three are decided by the
// import graph, the last two by the parsed source.
const (
	ruleCredentialNetwork = "BR-1"
	ruleTokenEndpoint     = "BR-2"
	ruleSurfaceFacade     = "BR-3"
	rulePlatformRuntime   = "BR-4"
	ruleInternalStdout    = "BR-5"
)

// The four things a violation can point at. A rule that reported only which
// boundary broke would cost more time than it saved, so every one of them names
// a package and then one of these: the import that crossed the line, the file
// that should not be there, the expression that was evaluated, or the string
// literal that was written. The last two also carry a source position, since a
// package and a name are not enough to find an expression inside a file.
const (
	detailImport  = "import"
	detailFile    = "file"
	detailExpr    = "expression"
	detailLiteral = "literal"
)

// sourcePos is where in a file a violation sits: the file, and the line and
// column inside it. It is deliberately not token.Position, which also carries a
// byte offset: a table that had to write the offset of every violation by hand
// would be unreadable, and would break on any edit to the source above it.
//
// The zero value means "this rule has no position to give", which is the state
// every violation the import-graph rules report is in: an import and a filename
// are facts about a package, not about a place in a file.
type sourcePos struct {
	File string
	Line int
	Col  int
}

// String renders a position the way a compiler does, so it can be pasted into
// an editor, and renders nothing at all when there is no position.
func (p sourcePos) String() string {
	if p.File == "" {
		return ""
	}

	return p.File + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Col)
}

// violation is one boundary rule failing on one package. It is comparable on
// purpose: a table test can then compare a whole slice of them at once, which is
// what makes "the rule found one violation, in the wrong package" a failure.
type violation struct {
	// Rule is the identifier of the boundary that broke, BR-1 and so on.
	Rule string

	// Package is the import path of the package that broke it.
	Package string

	// Kind says what Detail is: detailImport, detailFile, detailExpr or
	// detailLiteral.
	Kind string

	// Detail is the offending import path, filename, qualified identifier or
	// string value. Without it the reader of a failing run learns that a
	// boundary broke but not where, which is the failure message this project
	// refuses to ship.
	Detail string

	// Pos is the position in the source, for the rules that read source. R3.2
	// and R3.6 both require the file and the position by name, and the zero
	// value is what the rules that read only the import graph leave here.
	Pos sourcePos
}

// String renders a violation as the one line a failing test prints.
func (v violation) String() string {
	crossing, detail := "imports", v.Detail
	switch v.Kind {
	case detailFile:
		crossing = "holds file"
	case detailExpr:
		crossing = "evaluates"
	case detailLiteral:
		crossing, detail = "holds the string literal", strconv.Quote(v.Detail)
	}

	line := v.Rule + ": " + v.Package + " " + crossing + " " + detail
	if pos := v.Pos.String(); pos != "" {
		line += " at " + pos
	}

	return line
}

// Module-relative package paths the rules are written in terms of. Relative on
// purpose: each package carries the path of its own module, so a rule reads the
// module path off the graph instead of spelling it out, and renaming the module
// cannot leave a stale copy behind here.
const (
	credentialPkgPath = "internal/credential"
	platformPkgPath   = "internal/platform"
	refreshPkgPath    = "internal/refresh"
	internalTree      = "internal"
	surfaceTree       = "surface"
)

// applicationFacadePath is the single package under internal/ that a package
// under surface/ is allowed to import (BR-3): the application facade of section
// 2 of docs/overview/04-estrutura.md, which exists so that four surfaces do not
// each reimplement the same decision.
//
// PLACEHOLDER. No direction document names the facade's import path yet and
// surface/ does not exist, so BR-3 is armed and vacuous: it can only be proven
// against the synthetic graphs of TestBoundaryGraph until then. Point this
// constant at the real facade when surface/ lands. It is the one place the path
// appears, so that is a one-line change.
const applicationFacadePath = "internal/app"

// networkImports are the import paths that hand a package the network, matched
// exactly (BR-1). This is design.md C3's denylist, verbatim.
//
// Exact, not by subtree: net/netip parses addresses without opening anything,
// and refusing the whole net/ tree would refuse it too. The cost is that a
// sibling nobody listed, net/http/httptest say, is not refused; adding it is one
// entry here.
var networkImports = []string{"net", "net/http", "net/url", "crypto/tls"}

// networkImportTrees are denied along with everything underneath them. x/net is
// a tree rather than a package: its leaves are what get imported.
var networkImportTrees = []string{"golang.org/x/net"}

// runtimeImport is the import BR-4 refuses under internal/ outside the exempt
// subtrees. Deliberately stricter than the rule as written in section 2 of
// 04-estrutura.md, which is about runtime.GOOS: go list reports imports, not
// identifiers, so runtime.NumCPU is refused too. The choice is on record in
// design.md C3, and it is the cheap direction to be wrong in, since a false
// positive costs one line in platformExemptions and a false negative costs the
// boundary.
const runtimeImport = "runtime"

// platformExemptions are the subtrees under internal/ allowed to import runtime
// and to carry platform-suffixed filenames: internal/platform is the package
// whose whole job is knowing which operating system this is. One line per
// exemption, and there is exactly one.
var platformExemptions = []string{platformPkgPath}

// platformGOOS are the operating system names BR-4 looks for in a filename.
// The three the project builds for; adding one is a line here.
var platformGOOS = []string{"linux", "windows", "darwin"}

// checkCredentialNetwork evaluates BR-1 (R3.1): no package reachable from
// internal/credential through the module's own packages may import the network.
//
// The walk is a breadth-first traversal of the import graph that follows only
// edges landing inside credential's own module, and the denylist is applied to
// the direct imports of every package it reaches, wherever those imports lead.
// That asymmetry is design.md C3's, and it is what an import graph can honestly
// answer: whether a dependency of another module opens a socket somewhere in its
// own internals is not visible here, while a direct import of one is.
//
// Deps is deliberately not read. It is the full transitive closure, standard
// library included, and it crosses the module edge, so a package whose only
// import is fmt would carry half the network stack in it.
func checkCredentialNetwork(graph []pkg) []violation {
	byImportPath := make(map[string]pkg, len(graph))
	for _, p := range graph {
		byImportPath[p.ImportPath] = p
	}

	root, found := findPkg(graph, credentialPkgPath)
	if !found {
		// Nothing to walk. The real-graph run of TestBoundaryGraph checks the
		// package is there before believing a zero from this rule.
		return nil
	}

	var violations []violation

	visited := map[string]bool{root.ImportPath: true}
	queue := []pkg{root}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		for _, imported := range current.Imports {
			if isNetworkImport(imported) {
				violations = append(violations, violation{
					Rule:    ruleCredentialNetwork,
					Package: current.ImportPath,
					Kind:    detailImport,
					Detail:  imported,
				})
			}

			// The module edge, and the cycle guard. Marking before enqueueing
			// is what keeps a graph that loops back on itself from looping here
			// too: Go forbids import cycles, a hand-written graph does not.
			if !hasPathPrefix(imported, root.ModulePath) || visited[imported] {
				continue
			}
			visited[imported] = true

			// In the module by its path, yet absent from the graph. It cannot
			// happen in output go list produced; on a hand-written graph where
			// it does, a blind index would enqueue a zero-valued package rather
			// than skip it, and the walk would go on as if it had read one.
			next, ok := byImportPath[imported]
			if !ok {
				continue
			}
			queue = append(queue, next)
		}
	}

	sortViolations(violations)

	return violations
}

// checkSurfaceFacade evaluates BR-3 (R3.3): a package under surface/ reaches
// internal/ through the application facade, or not at all.
func checkSurfaceFacade(graph []pkg) []violation {
	var violations []violation

	for _, p := range graph {
		rel, insideModule := relImportPath(p.ModulePath, p.ImportPath)
		if !insideModule || !hasPathPrefix(rel, surfaceTree) {
			continue
		}

		for _, imported := range p.Imports {
			importedRel, importedInsideModule := relImportPath(p.ModulePath, imported)
			if !importedInsideModule || !hasPathPrefix(importedRel, internalTree) {
				// Outside the module, or inside it but not under internal/.
				// A surface may import the standard library and api/schema
				// freely; the boundary is internal/.
				continue
			}
			if importedRel == applicationFacadePath {
				// The one way through. Matched exactly rather than by subtree:
				// the facade is a single package, and reaching into something
				// underneath it is reaching past it.
				continue
			}

			violations = append(violations, violation{
				Rule:    ruleSurfaceFacade,
				Package: p.ImportPath,
				Kind:    detailImport,
				Detail:  imported,
			})
		}
	}

	sortViolations(violations)

	return violations
}

// checkPlatformRuntime evaluates BR-4 (R3.4 and R3.5): under internal/, only
// internal/platform may import runtime, and only internal/platform may hold a
// source file whose name decides which operating system compiles it.
//
// Both clauses are scoped to internal/, per R3.5. cmd/main_linux.go is a command
// choosing how to start on a given system, which is not the boundary this rule
// defends: the boundary is that the rest of internal/ does not know what it is
// running on.
func checkPlatformRuntime(graph []pkg) []violation {
	var violations []violation

	for _, p := range graph {
		rel, insideModule := relImportPath(p.ModulePath, p.ImportPath)
		if !insideModule || !hasPathPrefix(rel, internalTree) || isPlatformExempt(rel) {
			continue
		}

		for _, imported := range p.Imports {
			if imported == runtimeImport {
				violations = append(violations, violation{
					Rule:    rulePlatformRuntime,
					Package: p.ImportPath,
					Kind:    detailImport,
					Detail:  imported,
				})
			}
		}

		// Both file lists, and slices.Concat because either can be nil. go list
		// files a source built for another operating system under
		// IgnoredGoFiles, so on a Linux machine _windows.go and _darwin.go never
		// reach GoFiles: reading GoFiles alone would leave two of the three
		// suffixes this clause exists to catch entirely unchecked.
		for _, file := range slices.Concat(p.GoFiles, p.IgnoredGoFiles) {
			if platformSuffixed(file) {
				violations = append(violations, violation{
					Rule:    rulePlatformRuntime,
					Package: p.ImportPath,
					Kind:    detailFile,
					Detail:  file,
				})
			}
		}
	}

	sortViolations(violations)

	return violations
}

// findPkg returns the package of graph whose path relative to its own module is
// rel.
func findPkg(graph []pkg, rel string) (pkg, bool) {
	for _, p := range graph {
		if got, ok := relImportPath(p.ModulePath, p.ImportPath); ok && got == rel {
			return p, true
		}
	}

	return pkg{}, false
}

// relImportPath returns importPath relative to modulePath, and false when the
// import leaves that module. It is how every rule here asks "is this ours, and
// where does it sit" without a module path ever appearing as a literal.
func relImportPath(modulePath, importPath string) (string, bool) {
	if modulePath == "" || !hasPathPrefix(importPath, modulePath) {
		return "", false
	}

	return strings.TrimPrefix(strings.TrimPrefix(importPath, modulePath), "/"), true
}

// hasPathPrefix reports whether p is prefix itself or sits underneath it. Plain
// strings.HasPrefix would not do: it reads internal/platformish as part of
// internal/platform, which would hand an exemption to a package that never
// earned one.
func hasPathPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// isNetworkImport reports whether an import path is on BR-1's denylist.
func isNetworkImport(importPath string) bool {
	if slices.Contains(networkImports, importPath) {
		return true
	}

	return slices.ContainsFunc(networkImportTrees, func(tree string) bool {
		return hasPathPrefix(importPath, tree)
	})
}

// isPlatformExempt reports whether a module-relative package path is inside one
// of BR-4's exempt subtrees.
func isPlatformExempt(rel string) bool {
	return slices.ContainsFunc(platformExemptions, func(exempt string) bool {
		return hasPathPrefix(rel, exempt)
	})
}

// platformSuffixed reports whether a bare filename carries an operating system
// name where the Go toolchain reads it as a build constraint: as the last
// underscore-separated token of name_GOOS.go, or as the second to last of
// name_GOOS_GOARCH.go. Both count. A file whose name alone decides which system
// compiles it is platform knowledge wherever it sits, and linux_amd64.go is as
// constrained as thing_linux.go is; measured, not assumed.
//
// A name with no underscore is never constrained: linux.go compiles everywhere,
// go list confirms it by keeping it in GoFiles on Linux, and reporting it would
// be over-matching on a word. That is the toolchain's own rule rather than a
// convention chosen here.
//
// Two known imprecisions, both in the direction design.md C3 chose for this
// rule. The check does not carry a list of architectures, so darwin_helpers.go
// is reported although Go does not constrain it, which costs one exemption; and
// a constraint written in the file body as a //go:build line is invisible to a
// check that reads names, which no rule over filenames can fix.
func platformSuffixed(file string) bool {
	base, isGo := strings.CutSuffix(file, ".go")
	if !isGo {
		return false
	}

	// Test files are out of scope, symmetrically with the runtime clause above:
	// go list keeps non-test imports in Imports, so that clause never sees a
	// test file either. Reading them here would also make the answer depend on
	// the host, since _linux_test.go arrives in TestGoFiles while
	// _windows_test.go arrives in IgnoredGoFiles.
	if strings.HasSuffix(base, "_test") {
		return false
	}

	tokens := strings.Split(base, "_")
	if len(tokens) < 2 {
		return false
	}

	return slices.Contains(platformGOOS, tokens[len(tokens)-1]) ||
		slices.Contains(platformGOOS, tokens[len(tokens)-2])
}

// astSource is one synthetic source file: the name a position renders it
// under, and the Go source itself. Parsing from text rather than from disk is
// what lets these tables exist today, before surface/ or the token endpoint do.
type astSource struct {
	name string
	src  string
}

// astPkgSource is one synthetic package: its path relative to the module it
// belongs to, and the files it holds.
type astPkgSource struct {
	rel   string
	files []astSource
}

// oneASTPkg is the shorthand for a case whose whole input is a single file in a
// single package, which most of them are.
func oneASTPkg(rel, name, src string) []astPkgSource {
	return []astPkgSource{{rel: rel, files: []astSource{{name: name, src: src}}}}
}

// astCase is one synthetic package set together with either the complete list
// of violations the rule must report over it, or the fragments the error must
// carry when the sources are not Go at all.
type astCase struct {
	name string
	pkgs []astPkgSource
	want []violation

	// wantParseErr, when set, says this case's sources do not parse and names
	// what the resulting error has to contain. A file the check cannot read has
	// to fail it: reporting "no violation" over a file that was never parsed is
	// exactly the vacuous pass this group of rules exists to prevent, and it is
	// the failure mode a checker that skipped unreadable files would have.
	wantParseErr []string
}

// TestBoundaryAST pins the two boundary rules an import graph cannot decide,
// BR-2 and BR-5 of design.md C3, against R3.2, R3.6, R3.7 and R3.8.
//
// Both read the parsed source rather than its text, and that is the point: a
// grep for os.Stdout reports the comment that says "never write to os.Stdout"
// and the string literal that documents the rule, while a walk over an AST
// parsed without comments cannot see either. Every table below therefore
// carries its comment case and its string-literal case next to its violating
// one, since a rule that reported nothing at all would pass the violating case
// only.
func TestBoundaryAST(t *testing.T) {
	// BR-5 (R3.6): nothing under internal/ writes to standard output. The
	// selectors are resolved through each file's own imports, so f.Println
	// after `import f "fmt"` is caught and a local value named fmt is not.
	t.Run("BR-5-nothing-under-internal-writes-to-stdout", func(t *testing.T) {
		runASTCases(t, checkInternalStdout, []astCase{
			{
				// Formatting a string is not writing one, and stderr is the
				// channel diagnostics are supposed to take. A rule that refused
				// the whole fmt package would report both.
				name: "formatting-and-the-diagnostic-channel-are-not-stdout",
				pkgs: oneASTPkg("internal/credential", "credential.go", `package credential

import (
	"fmt"
	"os"
)

// Describe formats a value; Warn writes to the diagnostic channel. Neither
// one touches the command's data channel.
func Describe(id int) string {
	return fmt.Sprintf("account %d", id)
}

func Warn(id int) {
	fmt.Fprintln(os.Stderr, "account", id)
}
`),
			},
			{
				name: "os-stdout-written-to-under-internal",
				pkgs: oneASTPkg("internal/vault", "vault.go", `package vault

import "os"

func Dump(text string) {
	os.Stdout.WriteString(text)
}
`),
				want: []violation{{
					Rule: ruleInternalStdout, Package: inModule("internal/vault"), Kind: detailExpr,
					Detail: "os.Stdout", Pos: srcPos("internal/vault/vault.go", 6, 2),
				}},
			},
			{
				// R3.8, the case a grep fails. The file names os.Stdout three
				// times and writes to it never.
				name: "os-stdout-named-only-in-comments",
				pkgs: oneASTPkg("internal/vault", "vault.go", `package vault

// Dump once wrote to os.Stdout. It does not any more: os.Stdout is the
// command's own data channel.
func Dump(text string) {
	// Not here either: os.Stdout.
	_ = text
}
`),
			},
			{
				// R3.8 again, the other half: the text inside a string literal
				// that is not a token-endpoint value.
				name: "os-stdout-inside-an-unrelated-string-literal",
				pkgs: oneASTPkg("internal/observability", "advice.go", `package observability

// Advice is what this check prints when it catches one.
const Advice = "nothing under internal/ writes to os.Stdout"
`),
			},
			{
				name: "the-three-fmt-functions-that-write-to-stdout",
				pkgs: oneASTPkg("internal/quota", "quota.go", `package quota

import "fmt"

func Report(used int) {
	fmt.Print(used)
	fmt.Printf("%d\n", used)
	fmt.Println(used)
}
`),
				want: []violation{
					{
						Rule: ruleInternalStdout, Package: inModule("internal/quota"), Kind: detailExpr,
						Detail: "fmt.Print", Pos: srcPos("internal/quota/quota.go", 6, 2),
					},
					{
						Rule: ruleInternalStdout, Package: inModule("internal/quota"), Kind: detailExpr,
						Detail: "fmt.Printf", Pos: srcPos("internal/quota/quota.go", 7, 2),
					},
					{
						Rule: ruleInternalStdout, Package: inModule("internal/quota"), Kind: detailExpr,
						Detail: "fmt.Println", Pos: srcPos("internal/quota/quota.go", 8, 2),
					},
				},
			},
			{
				// The two that need no import at all, and would therefore be
				// invisible to any rule reading the import list.
				name: "the-two-builtins-that-print",
				pkgs: oneASTPkg("internal/sensor", "sensor.go", `package sensor

func trace(note string) {
	print(note)
	println(note)
}
`),
				want: []violation{
					{
						Rule: ruleInternalStdout, Package: inModule("internal/sensor"), Kind: detailExpr,
						Detail: "print", Pos: srcPos("internal/sensor/sensor.go", 4, 2),
					},
					{
						Rule: ruleInternalStdout, Package: inModule("internal/sensor"), Kind: detailExpr,
						Detail: "println", Pos: srcPos("internal/sensor/sensor.go", 5, 2),
					},
				},
			},
			{
				// A package may declare a println of its own, and then the call
				// is to that one. The declaration sits in the other file of the
				// package on purpose: the check has to read the whole package,
				// not the file the call is in.
				name: "a-package-declaring-a-println-of-its-own",
				pkgs: []astPkgSource{{
					rel: "internal/observability",
					files: []astSource{
						{name: "trace.go", src: `package observability

func Trace(note string) {
	println(note)
}
`},
						{name: "log.go", src: `package observability

// println shadows the builtin for every file of this package: routing a line
// through the logger is what internal/ is supposed to do instead of printing.
func println(note string) {
	_ = note
}
`},
					},
				}},
			},
			{
				// The case text matching cannot do. The real fmt arrives under
				// another name, so the selector has to be resolved through the
				// file's own import declarations. The violation names the
				// function that was really called, not the alias it was spelled
				// with; the position points at the alias.
				name: "an-aliased-fmt-import",
				pkgs: oneASTPkg("internal/strategy", "strategy.go", `package strategy

import f "fmt"

func Report(choice string) {
	f.Println(choice)
}
`),
				want: []violation{{
					Rule: ruleInternalStdout, Package: inModule("internal/strategy"), Kind: detailExpr,
					Detail: "fmt.Println", Pos: srcPos("internal/strategy/strategy.go", 6, 2),
				}},
			},
			{
				// The mirror image, and the reason resolution is worth doing:
				// this file never imports fmt, so its fmt.Println is a method on
				// a value of its own. Text matching would report it.
				name: "a-value-named-fmt-that-is-not-the-package",
				pkgs: oneASTPkg("internal/mesh", "mesh.go", `package mesh

type printer struct{}

func (printer) Println(a ...any) {}

func Report(peer string) {
	fmt := printer{}
	fmt.Println(peer)
}
`),
			},
			{
				// The limitation of resolving through imports alone, pinned so
				// it cannot change unnoticed: this file does import fmt, and
				// shadows it inside one function. Telling the two apart needs
				// scope resolution, which is type checking rather than parsing.
				// The false positive is accepted; it costs whoever hits it one
				// rename, and the opposite choice would cost the boundary.
				name: "a-local-shadow-of-an-imported-fmt-is-a-known-false-positive",
				pkgs: oneASTPkg("internal/mesh", "mesh.go", `package mesh

import "fmt"

type printer struct{}

func (printer) Println(a ...any) {}

// Label uses the package; Report shadows it with a value of its own. Nothing
// short of a type checker tells the second one apart from the first.
func Label(id int) string {
	return fmt.Sprintf("peer-%d", id)
}

func Report(peer string) {
	fmt := printer{}
	fmt.Println(peer)
}
`),
				want: []violation{{
					Rule: ruleInternalStdout, Package: inModule("internal/mesh"), Kind: detailExpr,
					Detail: "fmt.Println", Pos: srcPos("internal/mesh/mesh.go", 17, 2),
				}},
			},
			{
				// Writing to stdout is what a command is for. R3.6 scopes the
				// rule to internal/, and this is that scope earning its keep:
				// the file is read, matched, and then found to be out of scope.
				name: "a-command-outside-internal-may-write-to-stdout",
				pkgs: oneASTPkg("cmd/kyomei", "main.go", `package main

import "fmt"

func main() {
	fmt.Println("v0.0.0")
}
`),
			},
			{
				name: "two-packages-offending-reported-in-a-stable-order",
				pkgs: []astPkgSource{
					{rel: "internal/vault", files: []astSource{{name: "vault.go", src: `package vault

import "os"

func Dump(text string) {
	os.Stdout.WriteString(text)
}
`}}},
					{rel: "internal/quota", files: []astSource{{name: "quota.go", src: `package quota

import "fmt"

func Report(used int) {
	fmt.Println(used)
}
`}}},
				},
				want: []violation{
					{
						Rule: ruleInternalStdout, Package: inModule("internal/quota"), Kind: detailExpr,
						Detail: "fmt.Println", Pos: srcPos("internal/quota/quota.go", 6, 2),
					},
					{
						Rule: ruleInternalStdout, Package: inModule("internal/vault"), Kind: detailExpr,
						Detail: "os.Stdout", Pos: srcPos("internal/vault/vault.go", 6, 2),
					},
				},
			},
			{
				// Two files of one package, handed over in the other order: the
				// result is sorted by file and then by position, so neither the
				// order go list reports files in nor the order a table writes
				// them in can reach the caller.
				name: "two-files-of-one-package-reported-in-file-order",
				pkgs: []astPkgSource{{
					rel: "internal/coordinator",
					files: []astSource{
						{name: "epoch.go", src: `package coordinator

import "fmt"

func Epoch(n int) {
	fmt.Print(n)
}
`},
						{name: "badge.go", src: `package coordinator

func Badge(id int) {
	println(id)
}
`},
					},
				}},
				want: []violation{
					{
						Rule: ruleInternalStdout, Package: inModule("internal/coordinator"), Kind: detailExpr,
						Detail: "println", Pos: srcPos("internal/coordinator/badge.go", 4, 2),
					},
					{
						Rule: ruleInternalStdout, Package: inModule("internal/coordinator"), Kind: detailExpr,
						Detail: "fmt.Print", Pos: srcPos("internal/coordinator/epoch.go", 6, 2),
					},
				},
			},
			{
				name: "a-file-that-does-not-parse-fails-the-rule",
				pkgs: oneASTPkg("internal/vault", "vault.go", `package vault

func Dump() {
	os.Stdout
`),
				wantParseErr: []string{"internal/vault/vault.go:4:", "expected '}', found 'EOF'"},
			},
		})
	})

	// BR-2 (R3.2): the token endpoint belongs to internal/refresh, and to
	// nothing else. It appears nowhere in this repository yet, so these cases
	// are the whole proof the rule works; it arms itself the day Stage 1
	// declares the constant.
	t.Run("BR-2-only-refresh-calls-the-token-endpoint", func(t *testing.T) {
		runASTCases(t, checkTokenEndpoint, []astCase{
			{
				name: "the-endpoint-inside-refresh",
				pkgs: oneASTPkg("internal/refresh", "refresh.go", `package refresh

// tokenEndpoint is the one URL in the system that spends a refresh token.
const tokenEndpoint = "https://platform.claude.com/v1/oauth/token"
`),
			},
			{
				// The exemption is the subtree, not the single package: a
				// package underneath refresh is part of refresh.
				name: "a-subpackage-of-refresh",
				pkgs: oneASTPkg("internal/refresh/oauth", "oauth.go", `package oauth

const endpoint = "https://platform.claude.com/v1/oauth/token"
`),
			},
			{
				name: "the-endpoint-passed-to-a-call-outside-refresh",
				pkgs: oneASTPkg("internal/quota", "quota.go", `package quota

import "net/http"

func renew() (*http.Response, error) {
	return http.Post("https://platform.claude.com/v1/oauth/token", "", nil)
}
`),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("internal/quota"), Kind: detailLiteral,
					Detail: "https://platform.claude.com/v1/oauth/token",
					Pos:    srcPos("internal/quota/quota.go", 6, 19),
				}},
			},
			{
				// The arming case design.md C3 describes: the constant declared
				// somewhere it does not belong.
				name: "the-endpoint-declared-as-a-const-outside-refresh",
				pkgs: oneASTPkg("internal/credential", "token.go", `package credential

const tokenURL = "https://platform.claude.com/v1/oauth/token"
`),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("internal/credential"), Kind: detailLiteral,
					Detail: "https://platform.claude.com/v1/oauth/token",
					Pos:    srcPos("internal/credential/token.go", 3, 18),
				}},
			},
			{
				// "Anywhere outside internal/refresh" is the whole module, not
				// only internal/. A surface calling the endpoint would be the
				// same irreversible operation with a second owner.
				name: "the-endpoint-outside-internal-entirely",
				pkgs: oneASTPkg("surface/cli", "renew.go", `package cli

const endpoint = "https://platform.claude.com/v1/oauth/token"
`),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("surface/cli"), Kind: detailLiteral,
					Detail: "https://platform.claude.com/v1/oauth/token",
					Pos:    srcPos("surface/cli/renew.go", 3, 18),
				}},
			},
			{
				// A base URL held without its scheme is the same endpoint.
				name: "the-endpoint-without-its-scheme",
				pkgs: oneASTPkg("internal/vault", "vault.go", `package vault

const host = "platform.claude.com/v1/oauth/token"
`),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("internal/vault"), Kind: detailLiteral,
					Detail: "platform.claude.com/v1/oauth/token",
					Pos:    srcPos("internal/vault/vault.go", 3, 14),
				}},
			},
			{
				// A raw literal carries its backticks in the source text, so
				// comparing that text against the endpoint would miss it.
				name: "the-endpoint-in-a-raw-string-literal",
				pkgs: oneASTPkg("internal/sensor", "sensor.go",
					"package sensor\n\nconst endpoint = `"+tokenEndpoint+"`\n"),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("internal/sensor"), Kind: detailLiteral,
					Detail: tokenEndpoint,
					Pos:    srcPos("internal/sensor/sensor.go", 3, 18),
				}},
			},
			{
				// And an escaped one carries \x2f where the slash goes. The
				// comparison is against the value the literal denotes, which is
				// what the compiler would see.
				name: "the-endpoint-written-with-an-escape",
				pkgs: oneASTPkg("internal/coordinator", "epoch.go", `package coordinator

const endpoint = "platform.claude.com\x2fv1/oauth/token"
`),
				want: []violation{{
					Rule: ruleTokenEndpoint, Package: inModule("internal/coordinator"), Kind: detailLiteral,
					Detail: tokenEndpoint,
					Pos:    srcPos("internal/coordinator/epoch.go", 3, 18),
				}},
			},
			{
				// R3.8: naming the endpoint is not calling it.
				name: "the-endpoint-named-only-in-a-comment",
				pkgs: oneASTPkg("internal/strategy", "strategy.go", `package strategy

// Choose never posts to https://platform.claude.com/v1/oauth/token. Only
// internal/refresh does, and only under the lock.
func Choose() {}
`),
			},
			{
				// R3.8: a string literal that is not a token-endpoint value.
				name: "an-unrelated-url",
				pkgs: oneASTPkg("internal/mesh", "mesh.go", `package mesh

const authorizeURL = "https://claude.ai/oauth/authorize"
`),
			},
			{
				// Known blind spot, pinned so it cannot drift: the rule matches
				// a literal equal to the endpoint, as R3.2 words it, not one
				// that merely contains it. Prose that quotes the URL is the
				// common case, and reporting it would put the rule back where a
				// grep is.
				name: "a-string-that-merely-embeds-the-endpoint-is-a-known-blind-spot",
				pkgs: oneASTPkg("internal/observability", "doc.go", `package observability

// Note is prose, not a URL anybody dials.
const Note = "POST https://platform.claude.com/v1/oauth/token renews a token"
`),
			},
			{
				// The other blind spot: an endpoint assembled from pieces is
				// not a literal equal to it. Constant folding is type checking,
				// not parsing.
				name: "an-endpoint-assembled-from-two-literals-is-a-known-blind-spot",
				pkgs: oneASTPkg("internal/quota", "quota.go", `package quota

const (
	host     = "https://platform.claude.com"
	endpoint = host + "/v1/oauth/token"
)
`),
			},
			{
				name: "a-package-holding-no-string-literal-at-all",
				pkgs: oneASTPkg("internal/platform", "doc.go", `// Package platform is the only package that knows which operating system
// this is.
package platform
`),
			},
			{
				name: "two-packages-offending-reported-in-a-stable-order",
				pkgs: []astPkgSource{
					{rel: "internal/vault", files: []astSource{{name: "vault.go", src: `package vault

const endpoint = "https://platform.claude.com/v1/oauth/token"
`}}},
					{rel: "internal/credential", files: []astSource{{name: "token.go", src: `package credential

const endpoint = "https://platform.claude.com/v1/oauth/token"
`}}},
				},
				want: []violation{
					{
						Rule: ruleTokenEndpoint, Package: inModule("internal/credential"), Kind: detailLiteral,
						Detail: "https://platform.claude.com/v1/oauth/token",
						Pos:    srcPos("internal/credential/token.go", 3, 18),
					},
					{
						Rule: ruleTokenEndpoint, Package: inModule("internal/vault"), Kind: detailLiteral,
						Detail: "https://platform.claude.com/v1/oauth/token",
						Pos:    srcPos("internal/vault/vault.go", 3, 18),
					},
				},
			},
			{
				// The file that cannot be parsed is the one that would have
				// violated the rule. Skipping it would report compliance.
				name: "a-file-that-does-not-parse-fails-the-rule",
				pkgs: oneASTPkg("internal/quota", "quota.go", `package quota

const endpoint = "https://platform.claude.com/v1/oauth/token
`),
				wantParseErr: []string{"internal/quota/quota.go:3:18", "string literal not terminated"},
			},
		})
	})

	// The loader is the impure half, the way collectPkgs is for the graph
	// rules: it is the only thing here that touches the disk, and the only
	// thing that decides which files a rule ever gets to see.
	t.Run("loader", func(t *testing.T) {
		t.Run("a-file-a-build-constraint-holds-back-is-parsed-all-the-same", func(t *testing.T) {
			// The whole reason the loader reads IgnoredGoFiles as well as
			// GoFiles. On this Linux machine go list files vault_windows.go
			// under IgnoredGoFiles, so a loader reading GoFiles alone would be
			// blind to every non-Linux source in the repository. go/parser
			// applies no build constraint of its own, which is what makes
			// reading them possible at all.
			root := t.TempDir()
			writeSourceFile(t, root, "internal/vault", "vault.go", `package vault

func Open() {}
`)
			windows := writeSourceFile(t, root, "internal/vault", "vault_windows.go", `//go:build windows

package vault

import "os"

func banner() {
	os.Stdout.WriteString("kyomei")
}
`)

			fset := token.NewFileSet()
			loaded, err := loadASTPkgs(fset, root, []pkg{{
				ImportPath:     inModule("internal/vault"),
				ModulePath:     synthModule,
				GoFiles:        []string{"vault.go"},
				IgnoredGoFiles: []string{"vault_windows.go"},
			}})
			if err != nil {
				t.Fatalf("loading the package's source: %v", err)
			}

			want := []violation{{
				Rule: ruleInternalStdout, Package: inModule("internal/vault"), Kind: detailExpr,
				Detail: "os.Stdout", Pos: sourcePos{File: windows, Line: 8, Col: 2},
			}}
			if got := checkInternalStdout(fset, loaded); !slices.Equal(got, want) {
				t.Errorf("BR-5 reported %d violation(s):\n%s\nwant %d:\n%s",
					len(got), formatViolations(got), len(want), formatViolations(want))
			}
		})

		t.Run("a-file-that-does-not-parse-fails-the-load", func(t *testing.T) {
			root := t.TempDir()
			broken := writeSourceFile(t, root, "internal/quota", "quota.go", `package quota

const endpoint = "https://platform.claude.com/v1/oauth/token
`)

			loaded, err := loadASTPkgs(token.NewFileSet(), root, []pkg{{
				ImportPath: inModule("internal/quota"),
				ModulePath: synthModule,
				GoFiles:    []string{"quota.go"},
			}})
			if err == nil {
				t.Fatalf("loading a package holding a file that does not parse returned no error "+
					"and %d package(s); an unread file must fail the check, not pass it", len(loaded))
			}
			if loaded != nil {
				t.Errorf("loading returned %d package(s) alongside the error, want none", len(loaded))
			}
			for _, want := range []string{broken + ":3:18", "string literal not terminated"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q; a parse failure has to name the file "+
						"and the position it failed at", err, want)
				}
			}
		})

		t.Run("a-file-go-list-named-and-the-disk-does-not-hold-fails-the-load", func(t *testing.T) {
			root := t.TempDir()
			writeSourceFile(t, root, "internal/vault", "vault.go", `package vault

func Open() {}
`)

			loaded, err := loadASTPkgs(token.NewFileSet(), root, []pkg{{
				ImportPath: inModule("internal/vault"),
				ModulePath: synthModule,
				GoFiles:    []string{"vault.go", "ghost.go"},
			}})
			if err == nil {
				t.Fatalf("loading a package naming a file that is not there returned no error "+
					"and %d package(s)", len(loaded))
			}
			if want := filepath.Join(root, "internal", "vault", "ghost.go"); !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name the missing file %q", err, want)
			}
		})

		t.Run("a-graph-that-yields-no-source-at-all-is-an-error", func(t *testing.T) {
			// Every rule holds trivially over no source, so a load that read
			// nothing is a failure rather than a green run. A graph of packages
			// that all turn out to hold no file has read exactly as much as an
			// empty graph has, so both count as nothing.
			for _, graph := range [][]pkg{
				nil,
				{{ImportPath: inModule("internal/vault"), ModulePath: synthModule}},
			} {
				loaded, err := loadASTPkgs(token.NewFileSet(), t.TempDir(), graph)
				if err == nil {
					t.Fatalf("loading a graph of %d package(s) that holds no source returned no "+
						"error and %d package(s); a rule over no source passes vacuously",
						len(graph), len(loaded))
				}
				if loaded != nil {
					t.Errorf("loading returned %d package(s) alongside the error, want none", len(loaded))
				}
			}
		})
	})

	// The rules pointed at the repository they were written for (R3.7). Both
	// report nothing today, and the assertions above the rules are what stop
	// that zero from being the zero of a checker that read no file.
	t.Run("module-source", func(t *testing.T) {
		graph, err := collectPkgs(".")
		if err != nil {
			t.Fatalf("collecting the module's import graph: %v", err)
		}

		fset := token.NewFileSet()
		loaded, err := loadASTPkgs(fset, ".", graph)
		if err != nil {
			t.Fatalf("parsing the module's source: %v", err)
		}

		modulePath := graph[0].ModulePath
		byImportPath := make(map[string]astPkg, len(loaded))
		for _, p := range loaded {
			byImportPath[p.ImportPath] = p
		}

		// A rule reports nothing over a package set that does not hold the
		// packages it is about. internal/refresh is BR-2's exemption and the
		// ten are BR-5's whole scope: if any were missing, both zeros below
		// would mean nothing.
		for _, name := range skeletonPackageNames {
			if _, ok := byImportPath[modulePath+"/internal/"+name]; !ok {
				t.Fatalf("package %s/internal/%s was not loaded, so a rule about internal/ "+
					"would report nothing whatever the repository looked like", modulePath, name)
			}
		}

		parsed := astFileNames(fset, loaded)

		// cmd/kyomei/main.go calls fmt.Println. It has to be among the files
		// that were really parsed, or BR-5's silence would be the silence of a
		// file nobody opened rather than of a scope decision.
		for _, want := range []string{
			filepath.Join("cmd", "kyomei", "main.go"),
			filepath.Join("internal", "refresh", "doc.go"),
		} {
			if !slices.Contains(parsed, want) {
				t.Errorf("%s was not parsed; the files that were: %v", want, parsed)
			}
		}

		// The scope decision that resolves this file's own self-reference: the
		// check reads a package's non-test source, GoFiles and IgnoredGoFiles,
		// and go list files a _test.go in neither. architecture_test.go holds
		// the token endpoint as a literal several times over and is out of
		// scope by the same rule that keeps BR-4 off _test.go filenames, not by
		// a special case naming it. What that leaves uncovered is on record
		// next to checkTokenEndpoint.
		for _, unwanted := range []string{"architecture_test.go", "cmd_test.go"} {
			if slices.Contains(parsed, unwanted) {
				t.Errorf("%s was parsed; the check reads non-test source only", unwanted)
			}
		}

		t.Run(ruleInternalStdout, func(t *testing.T) {
			if got := checkInternalStdout(fset, loaded); len(got) > 0 {
				t.Errorf("this repository violates %s:\n%s", ruleInternalStdout, formatViolations(got))
			}
		})

		// BR-2 is armed and vacuous over this repository, the way BR-3 is: the
		// token endpoint appears in no package here, so its synthetic table is
		// the entire proof that it works. It starts deciding something the day
		// Stage 1 declares the constant.
		t.Run(ruleTokenEndpoint, func(t *testing.T) {
			if got := checkTokenEndpoint(fset, loaded); len(got) > 0 {
				t.Errorf("this repository violates %s:\n%s", ruleTokenEndpoint, formatViolations(got))
			}
		})

		// The scope check earning its keep, and the only way to tell "read the
		// file and found it out of scope" apart from "never read the file":
		// the very package that BR-5 just passed over, relabelled as one under
		// internal/, must go red on the source that is already parsed.
		t.Run("BR-5-fires-on-that-same-source-when-it-sits-under-internal", func(t *testing.T) {
			command, ok := byImportPath[modulePath+"/cmd/kyomei-hook"]
			if !ok {
				t.Fatalf("package %s/cmd/kyomei-hook was not loaded", modulePath)
			}

			relabelled := astPkg{
				ImportPath: modulePath + "/internal/relabelled",
				ModulePath: modulePath,
				Files:      command.Files,
			}

			got := checkInternalStdout(fset, []astPkg{relabelled})
			if len(got) != 1 {
				t.Fatalf("BR-5 reported %d violation(s) over cmd/kyomei-hook's own source relabelled "+
					"under internal/, want exactly 1:\n%s", len(got), formatViolations(got))
			}
			if want := "fmt.Println"; got[0].Detail != want {
				t.Errorf("BR-5 reported %q, want %q", got[0].Detail, want)
			}
			if want := filepath.Join("cmd", "kyomei-hook", "main.go"); got[0].Pos.File != want {
				t.Errorf("BR-5 reported file %q, want %q", got[0].Pos.File, want)
			}
			if got[0].Pos.Line <= 0 || got[0].Pos.Col <= 0 {
				t.Errorf("BR-5 reported position %q, want a real line and column", got[0].Pos)
			}
		})
	})
}

// runASTCases parses each case's sources and applies one rule to the result,
// comparing the violations it reports against the ones the case names, in full.
// Parsing is part of the case: a case that says its sources do not parse is
// asserting that the failure reaches the caller instead of being skipped.
func runASTCases(t *testing.T, rule astRule, cases []astCase) {
	t.Helper()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			pkgs, err := parseASTSources(fset, tc.pkgs)

			if len(tc.wantParseErr) > 0 {
				if err == nil {
					t.Fatalf("parsing the case's sources returned no error and %d package(s); "+
						"a file that cannot be parsed must fail the rule, since reporting "+
						"no violation over a file nobody read is a vacuous pass", len(pkgs))
				}
				for _, want := range tc.wantParseErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("parse error %q does not contain %q", err, want)
					}
				}

				return
			}

			if err != nil {
				t.Fatalf("parsing the case's sources: %v", err)
			}

			if got := rule(fset, pkgs); !slices.Equal(got, tc.want) {
				t.Errorf("the rule reported %d violation(s):\n%s\nwant %d:\n%s",
					len(got), formatViolations(got), len(tc.want), formatViolations(tc.want))
			}
		})
	}
}

// parseASTSources parses a case's synthetic packages from text. It is the
// counterpart of loadASTPkgs for input that has no directory behind it, which
// is what lets a rule be proven against source for packages this repository
// does not have yet. Each file is named by its package-relative path, so a
// position reads the way one over the real tree does.
func parseASTSources(fset *token.FileSet, sources []astPkgSource) ([]astPkg, error) {
	var pkgs []astPkg
	for _, source := range sources {
		parsed := astPkg{ImportPath: inModule(source.rel), ModulePath: synthModule}
		for _, held := range source.files {
			file, err := parseASTFile(fset, source.rel+"/"+held.name, held.src)
			if err != nil {
				return nil, err
			}
			parsed.Files = append(parsed.Files, file)
		}
		pkgs = append(pkgs, parsed)
	}

	return pkgs, nil
}

// srcPos is the shorthand a table uses to write the position it expects.
func srcPos(file string, line, col int) sourcePos {
	return sourcePos{File: file, Line: line, Col: col}
}

// astFileNames lists every file a load really parsed, sorted. It is what lets a
// test tell a rule that read a file and cleared it apart from a rule that never
// opened it, which look identical from the violation list alone.
func astFileNames(fset *token.FileSet, pkgs []astPkg) []string {
	var names []string
	for _, p := range pkgs {
		for _, file := range p.Files {
			names = append(names, fset.Position(file.FileStart).Filename)
		}
	}
	slices.Sort(names)

	return names
}

// writeSourceFile writes one source file of a throwaway package tree, creating
// the directory the package sits in and returning the full path. writeModuleFile
// writes flat into a module root; the loader has to be pointed at a real
// directory layout, since it finds a package's directory from its import path.
func writeSourceFile(t *testing.T, root, rel, name, content string) string {
	t.Helper()

	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}

	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", full, err)
	}

	return full
}

// astPkg is one package's parsed source: the input the two rules an import
// graph cannot decide read. It is the AST counterpart of pkg, and it exists for
// the same reason: the rules are pure functions over it, so each one is
// table-tested against source written by hand, for packages this repository
// does not have yet, before it is ever pointed at the real tree.
type astPkg struct {
	// ImportPath is the package's full import path, and ModulePath the path of
	// the module it belongs to. Both rules are scoped by where a package sits
	// inside its own module, so both are needed, and neither rule spells this
	// repository's module path out anywhere.
	ImportPath string
	ModulePath string

	// Files are the package's parsed non-test source files. The token.FileSet
	// they were parsed with travels beside them, as a rule's first argument:
	// positions are meaningless without it.
	Files []*ast.File
}

// astRule is the shape of a boundary rule decided by the parsed source.
type astRule func(*token.FileSet, []astPkg) []violation

// astParseMode is how every file here is parsed.
//
// Comments are deliberately NOT requested. Measured: without
// parser.ParseComments the tree holds no comment node at all, File.Comments is
// empty and every Doc field is nil, so R3.8's "a match inside a comment is not
// a violation" holds structurally, with nothing to filter and therefore no
// filter to get wrong. With parser.ParseComments it would not hold by itself:
// ast.Inspect really does visit the doc comment group of a declaration, also
// measured, and the rules would then be relying on a matcher that happens never
// to look at one. This is the whole reason the rules read an AST instead of the
// file's text.
//
// parser.SkipObjectResolution turns off the deprecated ast.Object wiring, which
// nothing here reads.
const astParseMode = parser.SkipObjectResolution

// parseASTFile parses one file, from disk when src is nil and from src
// otherwise, and turns any failure into an error naming the file.
//
// The error is never dropped and the partial tree parser.ParseFile returns
// alongside it is never used. Measured: a file cut off mid-body comes back as a
// non-nil *ast.File plus an error, so a caller that ignored the error would
// walk a truncated tree and report the violations of the part that survived,
// which is the same vacuous pass as skipping the file, only harder to notice.
func parseASTFile(fset *token.FileSet, filename string, src any) (*ast.File, error) {
	file, err := parser.ParseFile(fset, filename, src, astParseMode)
	if err != nil {
		// The parser's own message already carries file:line:column; the prefix
		// keeps the file named on the paths that do not, a missing file above
		// all.
		return nil, fmt.Errorf("parsing %s: %w", filename, err)
	}

	return file, nil
}

// loadASTPkgs parses the source of every package of graph that belongs to its
// own module, rooted at dir root. It is the impure half of the AST check, the
// way collectPkgs is for the graph rules: the only thing here that touches the
// disk, and the only thing that decides which files a rule ever sees.
//
// Both file lists are read. go list files a source built for another operating
// system under IgnoredGoFiles, so on this Linux machine a loader reading
// GoFiles alone would never see internal/vault/vault_windows.go writing to
// stdout. go/parser applies no build constraint of its own, which is exactly
// what makes reading the held-back files possible.
//
// Test files are read by neither list, and that is the scope of this check:
// pkg carries a package's non-test source only, because go list keeps _test.go
// files in fields the collector does not decode. It is the same scope decision
// that keeps BR-4 off _test.go filenames, and what it leaves uncovered is on
// record next to checkTokenEndpoint.
//
// A parse failure is returned rather than skipped, and a load that read no
// package at all is an error too: every rule here holds trivially over no
// source.
func loadASTPkgs(fset *token.FileSet, root string, graph []pkg) ([]astPkg, error) {
	var loaded []astPkg

	for _, p := range graph {
		// A package's directory is its path relative to its own module. Reading
		// it off the import path rather than out of go list keeps the collector
		// of sub-task 3.2 untouched, and it is exact inside a module: the Go
		// toolchain requires the two to agree.
		rel, insideModule := relImportPath(p.ModulePath, p.ImportPath)
		if !insideModule {
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(rel))

		parsed := astPkg{ImportPath: p.ImportPath, ModulePath: p.ModulePath}
		for _, name := range slices.Concat(p.GoFiles, p.IgnoredGoFiles) {
			file, err := parseASTFile(fset, filepath.Join(dir, name), nil)
			if err != nil {
				return nil, err
			}
			parsed.Files = append(parsed.Files, file)
		}

		loaded = append(loaded, parsed)
	}

	// A load that parsed no file at all is a failure rather than a green run,
	// the same call collectPkgs makes on an empty package list: every rule here
	// holds trivially over no source. The count that matters is files and not
	// packages, since a graph of packages that all turn out to hold no source
	// has read exactly as much as an empty one.
	if !slices.ContainsFunc(loaded, func(p astPkg) bool { return len(p.Files) > 0 }) {
		return nil, fmt.Errorf("no source file was parsed under %s, over the %d package(s) "+
			"of a graph of %d; every boundary rule holds trivially over no source",
			root, len(loaded), len(graph))
	}

	return loaded, nil
}

// tokenEndpoint is the one URL in the system that spends a refresh token, minus
// its scheme (BR-2). Located in docs/briefing/01-comparativo-inicial.md, which
// is the only document that names it; the direction documents say "o endpoint
// de token" and leave it at that.
//
// PLACEHOLDER, in the same sense as applicationFacadePath: no package declares
// it yet, so BR-2 is armed and vacuous over this repository and its synthetic
// table is the whole proof that it works. It starts deciding something the day
// internal/refresh declares the constant. This is the one place the value
// appears, so correcting it is a one-line change.
const tokenEndpoint = "platform.claude.com/v1/oauth/token"

// tokenEndpointSchemes are the prefixes stripped before comparing a literal
// against tokenEndpoint. A base URL is as often held without its scheme as with
// one, and both spellings dial the same endpoint.
var tokenEndpointSchemes = []string{"https://", "http://"}

// qualifiedIdent is a name reached through a package: an import path and the
// identifier selected from it.
type qualifiedIdent struct {
	Path string
	Name string
}

// String renders a qualified name the way source spells it when the import
// carries no alias.
func (q qualifiedIdent) String() string {
	return q.Path + "." + q.Name
}

// stdoutSelectors are the qualified names BR-5 refuses under internal/: the
// standard output stream itself, and the three fmt functions that write to it
// without being told where. Adding one is a line here.
//
// fmt.Fprint and its siblings are deliberately absent: they write wherever they
// are handed, and what gives them away is the os.Stdout they would have to be
// handed, which is the first entry. fmt.Sprintf formats without writing.
var stdoutSelectors = []qualifiedIdent{
	{Path: "os", Name: "Stdout"},
	{Path: "fmt", Name: "Print"},
	{Path: "fmt", Name: "Printf"},
	{Path: "fmt", Name: "Println"},
}

// stdoutBuiltins are the two builtins that print without importing anything, so
// no import list can catch them. Strictly they are not stdout at all: the gc
// compiler sends them to stderr, and the language leaves the destination
// unspecified. They are refused under internal/ for the reason section 2 of
// 04-estrutura.md gives for the rule, which is that stdout carries the command's
// data while diagnostics go to stderr, rather than for its letter: both builtins
// are debugging output that bypasses observability entirely, and neither
// survives a release.
var stdoutBuiltins = []string{"print", "println"}

// checkInternalStdout evaluates BR-5 (R3.6): nothing under internal/ writes to
// standard output. It reports the qualified name that was reached and the
// position it was reached at.
//
// The selector base is resolved through the file's own import declarations
// rather than matched as text, which is what tells the fmt of `import f "fmt"`
// apart from a local value that happens to be called fmt. Two things that costs,
// both accepted and both pinned by a case in the table: a file that imports fmt
// and then shadows it inside a function is reported anyway, and a dot import
// puts names in the file scope where no selector marks them at all. Telling
// either apart from the real thing is scope resolution, which is type checking
// rather than parsing, and would mean building the whole package.
func checkInternalStdout(fset *token.FileSet, pkgs []astPkg) []violation {
	var violations []violation

	for _, p := range pkgs {
		if !isUnderInternal(p) {
			continue
		}

		// Package scope, gathered over every file first: a package may declare
		// a println of its own, and the declaration need not be in the file the
		// call is in.
		declared := packageLevelNames(p)

		report := func(detail string, node ast.Node) {
			violations = append(violations, violation{
				Rule:    ruleInternalStdout,
				Package: p.ImportPath,
				Kind:    detailExpr,
				Detail:  detail,
				Pos:     nodePos(fset, node),
			})
		}

		for _, file := range p.Files {
			imports := fileImports(file)

			ast.Inspect(file, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.SelectorExpr:
					// The qualified name is reported rather than the source
					// text, so an aliased import names the function that was
					// really called; the position points at the alias.
					if reached, ok := selectedFrom(n, imports); ok && slices.Contains(stdoutSelectors, reached) {
						report(reached.String(), n)
					}

				case *ast.CallExpr:
					callee, isBareName := n.Fun.(*ast.Ident)
					if isBareName && slices.Contains(stdoutBuiltins, callee.Name) && !declared[callee.Name] {
						report(callee.Name, n)
					}
				}

				return true
			})
		}
	}

	sortViolations(violations)

	return violations
}

// checkTokenEndpoint evaluates BR-2 (R3.2): a string literal equal to the token
// endpoint outside internal/refresh is a violation, wherever it sits. It reports
// the value that was found and the position it was found at.
//
// The comparison is against the value the literal denotes, not the text it is
// written with, so a raw literal and an escaped one are both caught. Two things
// it does not catch, both pinned by a case in the table: a literal that merely
// contains the endpoint, since R3.2 is about a literal equal to it and prose
// quoting the URL is the common case; and an endpoint assembled from two
// literals, since folding constants is type checking rather than parsing.
//
// And one the scope leaves out: this reads a package's non-test source, so a
// token endpoint inside a _test.go file outside internal/refresh goes
// unreported. That is the same scope that keeps this very file, which holds the
// endpoint as a literal a dozen times over, from accusing itself: a decision
// about what the check reads, not an exemption bolted on to hide one file.
// Closing it means reading TestGoFiles and XTestGoFiles too, and then answering
// the self-reference honestly rather than by scope.
func checkTokenEndpoint(fset *token.FileSet, pkgs []astPkg) []violation {
	var violations []violation

	for _, p := range pkgs {
		if isRefreshExempt(p) {
			continue
		}

		for _, file := range p.Files {
			ast.Inspect(file, func(node ast.Node) bool {
				lit, isLiteral := node.(*ast.BasicLit)
				if !isLiteral || lit.Kind != token.STRING {
					return true
				}

				// Unquote is what turns source text into the value a compiler
				// would see: `raw` loses its backticks, and \x2f becomes a
				// slash. A literal the parser accepted always unquotes, so a
				// failure here can only mean a tree that was never parsed.
				value, err := strconv.Unquote(lit.Value)
				if err != nil || !isTokenEndpoint(value) {
					return true
				}

				violations = append(violations, violation{
					Rule:    ruleTokenEndpoint,
					Package: p.ImportPath,
					Kind:    detailLiteral,
					Detail:  value,
					Pos:     nodePos(fset, lit),
				})

				return true
			})
		}
	}

	sortViolations(violations)

	return violations
}

// isUnderInternal reports whether a parsed package sits under internal/ in its
// own module, which is the whole scope of BR-5 (R3.5, R3.6). Writing to stdout
// is what a command is for, and the CLI surface exists to do it.
func isUnderInternal(p astPkg) bool {
	rel, insideModule := relImportPath(p.ModulePath, p.ImportPath)

	return insideModule && hasPathPrefix(rel, internalTree)
}

// isRefreshExempt reports whether a parsed package is internal/refresh or sits
// underneath it, which is the one place BR-2 allows the token endpoint. The
// exemption is the subtree because a package underneath refresh is part of
// refresh; everything else in the module is in scope, internal/ and surface/
// and cmd/ alike, since section 2 of 04-estrutura.md saying nobody else calls
// the token endpoint has no second reading.
func isRefreshExempt(p astPkg) bool {
	rel, insideModule := relImportPath(p.ModulePath, p.ImportPath)

	return insideModule && hasPathPrefix(rel, refreshPkgPath)
}

// isTokenEndpoint reports whether a string value is the token endpoint, with or
// without a scheme and with or without a trailing slash.
func isTokenEndpoint(value string) bool {
	for _, scheme := range tokenEndpointSchemes {
		if rest, found := strings.CutPrefix(value, scheme); found {
			value = rest

			break
		}
	}

	return strings.TrimSuffix(value, "/") == tokenEndpoint
}

// selectedFrom resolves a selector expression against the imports of the file
// it sits in, and reports the qualified name it reaches. It reports false when
// the base is not a plain identifier, which is what os.Stdout.WriteString is,
// or when the file imports nothing under that name, which is what a local value
// named fmt is.
func selectedFrom(sel *ast.SelectorExpr, imports map[string]string) (qualifiedIdent, bool) {
	base, isBareName := sel.X.(*ast.Ident)
	if !isBareName {
		return qualifiedIdent{}, false
	}

	importPath, imported := imports[base.Name]
	if !imported {
		return qualifiedIdent{}, false
	}

	return qualifiedIdent{Path: importPath, Name: sel.Sel.Name}, true
}

// fileImports maps the identifier each of a file's imports is reachable through
// to the path it names. An alias wins, and without one the name is the last
// element of the path, which is what it is for every package this check watches.
//
// A blank import is reachable by no name, and a dot import scatters its names
// into the file scope where no selector marks them: neither can be resolved
// here, so both are left out and a dot import of fmt is a known blind spot.
func fileImports(file *ast.File) map[string]string {
	imports := make(map[string]string, len(file.Imports))

	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}

		name := path.Base(importPath)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == "_" || name == "." {
			continue
		}

		imports[name] = importPath
	}

	return imports
}

// packageLevelNames is every name a package declares at its top level, gathered
// over all of its files. It is how a call to the builtin println is told apart
// from a call to a println the package declares itself: the builtins are the
// names nothing in the package binds.
//
// A local binding is not seen, so a variable named println inside a function
// would still be reported. The opposite direction would be worse: a rule that
// gave up on any shadowing would miss the plain println this exists to catch.
func packageLevelNames(p astPkg) map[string]bool {
	names := make(map[string]bool)

	for _, file := range p.Files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				// A method is bound to its receiver's type, not to the package.
				if d.Recv == nil {
					names[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						for _, name := range s.Names {
							names[name.Name] = true
						}
					case *ast.TypeSpec:
						names[s.Name.Name] = true
					}
				}
			}
		}
	}

	return names
}

// nodePos is where a node starts, as a violation records it. The FileSet is the
// caller's, which is what lets a file parsed from a string carry a position as
// usable as one parsed from disk: the name handed to the parser is the name that
// comes back here.
func nodePos(fset *token.FileSet, node ast.Node) sourcePos {
	position := fset.Position(node.Pos())

	return sourcePos{File: position.Filename, Line: position.Line, Col: position.Column}
}

// sortViolations puts a rule's findings in a fixed order. Neither go list's
// output order nor the order of a hand-written graph is something a rule should
// leak into its result, and a table comparing whole slices would go flaky on the
// first rule that reported two of them.
//
// File then line then column, numerically: two violations in one package are
// told apart by where they sit, and comparing "line 10" against "line 2" as
// text would order them the wrong way round. The rules that report no position
// leave those three comparisons at zero and fall through to the rest, so their
// order is the one sub-task 3.2 fixed.
func sortViolations(violations []violation) {
	slices.SortFunc(violations, func(a, b violation) int {
		return cmp.Or(
			strings.Compare(a.Rule, b.Rule),
			strings.Compare(a.Package, b.Package),
			strings.Compare(a.Pos.File, b.Pos.File),
			cmp.Compare(a.Pos.Line, b.Pos.Line),
			cmp.Compare(a.Pos.Col, b.Pos.Col),
			strings.Compare(a.Kind, b.Kind),
			strings.Compare(a.Detail, b.Detail),
		)
	})
}
