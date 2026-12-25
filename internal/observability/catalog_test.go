// This test file is in package observability, not observability_test, on
// purpose -- and it is the only one in this directory that is.
//
// R8.3 needs the KEYS of the descriptor table, and the table is an unexported
// map. Go has no reflection over constants, which is why the constants are read
// from source below; but the table is an ordinary runtime value, so reading it
// costs nothing more than being inside the package. The alternative -- exporting
// an Events() enumerator so an external test could walk it -- would widen the
// public surface of design.md C8, which lists exactly three exported names
// (Event, Descriptor, Describe), for the benefit of a test. A directory may hold
// both internal and external test files, so redact_test.go stays in
// observability_test and this one comes inside.
package observability

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// What section 7 asks for
// ---------------------------------------------------------------------------

// sectionSevenEvents are the fifteen events docs/overview/03-technology.md
// section 7 says MUST exist, in the order the document lists them (R8.4).
//
// Written out here rather than derived from the catalog: a list that came from
// the thing it is checking would agree with any catalog at all, including one
// that dropped an event.
var sectionSevenEvents = []Event{
	"switch",
	"renew",
	"renew-skipped-cas",
	"renew-skipped-cooldown",
	"quarantine",
	"coordinator-start",
	"epoch-bump",
	"stale-epoch-rejected",
	"startup-guard-blocked",
	"badge-issued",
	"badge-denied",
	"vault-backup",
	"vault-restore-drill",
	"poll",
	"poll-throttled",
}

// laterEvents are the events added after section 7 was written, each for a
// reason recorded beside it. The catalog declares section 7's fifteen plus
// these, and no others.
var laterEvents = []Event{
	// 2026-12-02: a renewal that failed for a reason that may pass (network,
	// 5xx, rate limit) used to leave no trace but a stderr line; quarantine
	// covers only the refusals that cannot pass.
	"renew-failed",
	// 2026-12-02: the team coordinator (docs/TEAM-COORDINATOR-PROPOSAL.md)
	// lets other machines in; joining, approval and revocation are its audit
	// trail.
	"member-join-requested",
	"member-approved",
	"member-revoked",
	// 2026-12-03: the automatic swap (hub docs/KYOMEI-QUOTA-SWAP-PROPOSAL.md)
	// moves a folder between accounts on its own; each move and each
	// "nowhere to go" must leave a trace.
	"quota-swap",
	"quota-exhausted",
	// 2026-12-19: an account leaving the rotation on its own, and its return
	// (ROADMAP 4.1), explain every later swap that skips it.
	"account-paused",
	"account-resumed",
	// 2026-12-24: a plan that ended moves folders on its own too, and an hour
	// after it is renewed they may come back.
	"plan-ended",
	"plan-resumed",
	// 2026-12-07: the one-year token (ROADMAP 3.13) is an account with no renewal history;
	// the day it was added is the only record of where its year started.
	"setup-token-added",
	// 2026-12-17: `restore --host` hands a refresh token out of the vault on
	// purpose, and `move-dir` re-keys a folder's records (hub
	// docs/SPIKE-6.79-6.82.md); both change what kyomei serves.
	"host-restored",
	"dir-moved",
	// 2026-12-20: `prune` drops choices the operator made, for folders that
	// are gone; the line is what says when they went.
	"records-pruned",
	// 2026-12-24: a turn that ended because of its account (ROADMAP 4.1.1)
	// explains the read and the swap that follow it.
	"session-failure",
	// 2026-12-24: a banked limit reset is used up by hand and cannot be given
	// back; the line is what says whose, when, and what came of it.
	"limit-reset",
	// 2026-12-24: a successor renewed the team's logins in the coordinator's
	// place (docs/TEAM-MEMBER-PROPOSAL.md §10.7); each change of hands explains
	// whose token was in use when.
	"succession",
}

// permittedLevels are the four levels section 7 gives a meaning to: ERROR = a
// human must act, WARN = degraded but recovered on its own, INFO = a business
// event, DEBUG = off in production. A descriptor carrying anything else --
// slog.Level(3), a custom level from some other scheme -- carries a severity
// nobody has agreed on.
var permittedLevels = []slog.Level{
	slog.LevelDebug,
	slog.LevelInfo,
	slog.LevelWarn,
	slog.LevelError,
}

// ---------------------------------------------------------------------------
// Reading the constants out of source
// ---------------------------------------------------------------------------

// eventTypeName is the Go identifier of the catalog's event type, as it is
// spelled in source. The scanner below recognises a constant as an event by
// this name, so renaming the type means renaming it here.
const eventTypeName = "Event"

// catalogSourceFile is where the catalog lives. A test binary runs with its
// package directory as the working directory, so the bare name is enough.
//
// Locating the file BY NAME is the whole reason the "was it found" assertion
// below has to be separate and fatal: rename catalog.go and a lenient test would
// read nothing, find no constant, and pass -- the exhaustiveness check would
// stop existing without anybody deleting it.
const catalogSourceFile = "catalog.go"

// eventConst is one constant of type Event as it appears in source: the Go
// identifier a failure message must name, the string it denotes -- which is
// what keys the descriptor table -- and where it was declared.
type eventConst struct {
	Ident string
	Value Event
	Pos   token.Position
}

// String renders a constant the way a failure message wants it: the identifier,
// the value it carries, and the line to go and look at.
func (c eventConst) String() string {
	return fmt.Sprintf("%s (%q) at %s", c.Ident, string(c.Value), c.Pos)
}

// specClass is what the scanner managed to work out about one const spec.
type specClass int

const (
	// classNotEvent: the spec provably declares something that is not an Event.
	classNotEvent specClass = iota
	// classEvent: the spec provably declares constants of type Event.
	classEvent
	// classUndecidable: the spec declares constants whose type cannot be
	// settled by parsing alone. Never skipped -- see scanEventConstants.
	classUndecidable
)

// scanEventConstants parses one Go source and returns every package-level
// constant of type Event it declares. src follows go/parser's own convention:
// nil reads the file named by filename, otherwise it is the source text.
//
// # Why source, and not reflection
//
// Go exposes no reflection over constants. A constant that is declared and never
// given a descriptor -- exactly the failure R8.2 exists to catch -- leaves no
// runtime trace at all, so the declaration itself has to be read.
//
// # The three shapes a const spec comes in, and the blind spot in the middle
//
// Measured against go/parser, not recalled:
//
//	A Event = "a"   ->  Type=*ast.Ident("Event")  len(Values)=1
//	B               ->  Type=nil                  len(Values)=0
//	C = "c"         ->  Type=nil                  len(Values)=1
//
// The middle one is the trap. In a parenthesized const declaration a spec with
// no type AND no expression list repeats the preceding one, type included, so B
// really is an Event -- and a scanner that collected only specs carrying an
// explicit Event type would not see it. The third is the inverse trap: C is an
// untyped string constant whose default type is the predeclared string, not
// Event, and counting it would invent a failure.
//
// So the carry is tracked the way the language defines it, and the classes are
// three rather than two: what cannot be settled is reported, never skipped.
//
// # What stays undecidable, and what happens to it
//
// A spec with no type whose value is not a plain literal -- a conversion like
// Event("x"), a reference to another constant, an expression -- has a type that
// only a type checker knows. Rather than guess in either direction, the scanner
// returns an error naming the spec and its position. A loud failure that says
// "write the type out" is strictly better than a silent skip that would put the
// constant beyond the reach of R8.2.
//
// That reporting is scoped to const blocks that declare at least one Event: an
// unrelated block of untyped constants elsewhere in the file is not this rule's
// business, and failing on it would make the rule unusable.
//
// Two more things it does not do, both deliberate. It reads package-level
// declarations only, so a const inside a function body is out of scope -- a
// function-local constant is not a catalog entry. And the blank identifier is
// skipped, because `_ Event = "x"` declares nothing that could ever be logged.
func scanEventConstants(filename string, src any) ([]eventConst, error) {
	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", filename, err)
	}

	var (
		collected []eventConst
		problems  []error
	)

	for _, decl := range file.Decls {
		gen, isGeneric := decl.(*ast.GenDecl)
		if !isGeneric || gen.Tok != token.CONST {
			continue
		}

		specs := resolveConstSpecs(gen)

		// Nothing in this block is an Event, so nothing in it -- including
		// whatever could not be classified -- is this rule's business.
		if !slices.ContainsFunc(specs, func(s constSpec) bool { return s.Class == classEvent }) {
			continue
		}

		for _, spec := range specs {
			switch spec.Class {
			case classEvent:
				consts, errs := spec.eventConsts(fset)
				collected = append(collected, consts...)
				problems = append(problems, errs...)

			case classUndecidable:
				problems = append(problems, fmt.Errorf(
					"%s: constant(s) %s sit in a const block that declares %s constants, "+
						"and parsing alone cannot tell whether they are %s: write the type out",
					fset.Position(spec.Spec.Pos()), strings.Join(spec.names(), ", "),
					eventTypeName, eventTypeName))

			case classNotEvent:
			}
		}
	}

	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	return collected, nil
}

// constSpec is one spec of a const block after the language's implicit
// repetition has been resolved: the effective values, which may have come from
// an earlier spec, and what could be worked out about the type.
//
// The type itself is not kept. Everything downstream needs is the class, and a
// second copy of the type expression would be a second thing to keep in step
// with it.
type constSpec struct {
	Spec   *ast.ValueSpec
	Values []ast.Expr
	Class  specClass
}

// names lists the identifiers a spec declares, for a failure message.
func (s constSpec) names() []string {
	out := make([]string, 0, len(s.Spec.Names))
	for _, name := range s.Spec.Names {
		out = append(out, name.Name)
	}

	return out
}

// eventConsts turns one Event-typed spec into its constants, pairing each name
// with the value at the same position.
//
// A value that is not a plain string literal is reported rather than dropped:
// the identifier is known to be an Event, but which descriptor key it
// corresponds to is not, and a constant whose key nobody knows cannot be
// checked for coverage.
func (s constSpec) eventConsts(fset *token.FileSet) ([]eventConst, []error) {
	var (
		consts   []eventConst
		problems []error
	)

	for i, name := range s.Spec.Names {
		pos := fset.Position(name.Pos())

		// `_ Event = "x"` declares nothing that can ever be logged.
		if name.Name == "_" {
			continue
		}

		if i >= len(s.Values) {
			problems = append(problems, fmt.Errorf(
				"%s: %s is declared as %s with no value", pos, name.Name, eventTypeName))

			continue
		}

		lit, isLiteral := ast.Unparen(s.Values[i]).(*ast.BasicLit)
		if !isLiteral || lit.Kind != token.STRING {
			problems = append(problems, fmt.Errorf(
				"%s: %s is an %s whose value is not a string literal, so its key cannot be read "+
					"from source", pos, name.Name, eventTypeName))

			continue
		}

		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			problems = append(problems, fmt.Errorf(
				"%s: unquoting the value of %s: %w", pos, name.Name, err))

			continue
		}

		consts = append(consts, eventConst{Ident: name.Name, Value: Event(value), Pos: pos})
	}

	return consts, problems
}

// resolveConstSpecs walks a const block applying the language's repetition rule:
// an omitted expression list stands in for the last non-empty one, and for its
// type if it had one. That is what makes the bare `B` after `A Event = "a"` an
// Event, and it is the whole reason this function exists.
func resolveConstSpecs(gen *ast.GenDecl) []constSpec {
	var (
		out        []constSpec
		lastType   ast.Expr
		lastValues []ast.Expr
	)

	for _, spec := range gen.Specs {
		value, isValueSpec := spec.(*ast.ValueSpec)
		if !isValueSpec {
			continue
		}

		effectiveType, effectiveValues := value.Type, value.Values
		if value.Type == nil && len(value.Values) == 0 {
			effectiveType, effectiveValues = lastType, lastValues
		} else {
			lastType, lastValues = value.Type, value.Values
		}

		out = append(out, constSpec{
			Spec:   value,
			Values: effectiveValues,
			Class:  classifyConstSpec(effectiveType, effectiveValues),
		})
	}

	return out
}

// classifyConstSpec decides what a spec declares, from its effective type and
// values.
//
// An explicit type settles it either way. With no type, the constant takes the
// default type of its value, and an untyped literal's default type is always a
// predeclared one -- never Event -- so a literal settles it too. Anything else
// needs a type checker, and says so.
func classifyConstSpec(typeExpr ast.Expr, values []ast.Expr) specClass {
	if typeExpr != nil {
		named, isName := ast.Unparen(typeExpr).(*ast.Ident)
		if isName && named.Name == eventTypeName {
			return classEvent
		}

		// Any other name, or a qualified name like other.Event, is a different
		// type: this package's Event is reachable here only as a bare ident.
		return classNotEvent
	}

	if len(values) == 0 {
		return classUndecidable
	}

	for _, value := range values {
		if _, isLiteral := ast.Unparen(value).(*ast.BasicLit); !isLiteral {
			return classUndecidable
		}
	}

	return classNotEvent
}

// readCatalogConstants is the rule the catalog source has to pass, in the three
// stages that can fail independently: the file is found, it parses, and it
// yields at least one Event constant.
//
// The third stage is not pedantry. Without it, every bidirectional check below
// holds trivially over an empty set, and the day the file is renamed or emptied
// the suite goes green while checking nothing.
func readCatalogConstants(filename string, src any) ([]eventConst, error) {
	if src == nil {
		if _, err := os.Stat(filename); err != nil {
			return nil, fmt.Errorf("catalog source not found: %w", err)
		}
	}

	consts, err := scanEventConstants(filename, src)
	if err != nil {
		return nil, err
	}

	if len(consts) == 0 {
		return nil, fmt.Errorf("%s declares no constant of type %s", filename, eventTypeName)
	}

	return consts, nil
}

// ---------------------------------------------------------------------------
// The test
// ---------------------------------------------------------------------------

// TestCatalog checks the event catalog of design.md C8 against R8.1 to R8.5.
func TestCatalog(t *testing.T) {
	t.Parallel()

	// ------------------------------------------------------------------
	// The source has to be readable before anything else means anything
	// ------------------------------------------------------------------

	// Three assertions, three messages, all fatal: a rename, a syntax error and
	// an empty catalog are three different accidents, and a test that lumped
	// them together would report the wrong one.
	if _, err := os.Stat(catalogSourceFile); err != nil {
		cwd, _ := os.Getwd()
		t.Fatalf("the catalog source %s was not found in %s: %v\n"+
			"the exhaustiveness check reads the catalog's own source, so a renamed or moved "+
			"file would make every check below pass over an empty set",
			catalogSourceFile, cwd, err)
	}

	declared, err := scanEventConstants(catalogSourceFile, nil)
	if err != nil {
		t.Fatalf("the catalog source %s could not be read: %v", catalogSourceFile, err)
	}

	if len(declared) == 0 {
		t.Fatalf("%s declared no constant of type %s; every check below would hold "+
			"trivially over an empty catalog", catalogSourceFile, eventTypeName)
	}

	// ------------------------------------------------------------------
	// R8.2 and R8.3: the two directions
	// ------------------------------------------------------------------

	t.Run("every-declared-constant-has-a-descriptor", func(t *testing.T) {
		t.Parallel()

		var untreated []string
		for _, c := range declared {
			if _, known := Describe(c.Value); !known {
				untreated = append(untreated, c.String())
			}
		}

		if len(untreated) > 0 {
			t.Errorf("R8.2: %d constant(s) of type %s have no descriptor:\n  %s\n"+
				"every declared event needs a level and a description, or it is an event "+
				"nobody can read in a log", len(untreated), eventTypeName,
				strings.Join(untreated, "\n  "))
		}
	})

	t.Run("every-descriptor-is-a-declared-constant", func(t *testing.T) {
		t.Parallel()

		declaredValues := valuesOf(declared)

		var orphans []string
		for event := range eventDescriptors {
			if _, isDeclared := declaredValues[event]; !isDeclared {
				orphans = append(orphans, strconv.Quote(string(event)))
			}
		}
		slices.Sort(orphans)

		if len(orphans) > 0 {
			t.Errorf("R8.3: %d descriptor(s) key off a value that no %s constant declares:\n  %s\n"+
				"a descriptor with no constant is a typo or a leftover, and nothing will "+
				"ever look it up", len(orphans), eventTypeName, strings.Join(orphans, "\n  "))
		}
	})

	t.Run("the-two-sides-have-the-same-size", func(t *testing.T) {
		t.Parallel()

		if len(declared) != len(eventDescriptors) {
			t.Errorf("%d constant(s) of type %s, %d descriptor(s): the catalog is not closed",
				len(declared), eventTypeName, len(eventDescriptors))
		}
	})

	t.Run("no-two-constants-share-a-value", func(t *testing.T) {
		t.Parallel()

		// The failure this catches is the repetition shape: a constant added as
		// a bare name under the previous one silently repeats its value, so both
		// resolve to the same descriptor and coverage alone would not notice.
		seen := make(map[Event]eventConst, len(declared))
		for _, c := range declared {
			if first, duplicate := seen[c.Value]; duplicate {
				t.Errorf("%s and %s both denote %q; two identifiers for one event mean one "+
					"of them was declared without a value and repeated the line above it",
					first.Ident, c.Ident, string(c.Value))

				continue
			}
			seen[c.Value] = c
		}
	})

	// ------------------------------------------------------------------
	// R8.4 and R8.1: the fifteen, and what each of them resolves to
	// ------------------------------------------------------------------

	t.Run("the-fifteen-of-section-7-are-all-present", func(t *testing.T) {
		t.Parallel()

		if len(sectionSevenEvents) != 15 {
			t.Fatalf("this test's own list holds %d events, and section 7 lists 15",
				len(sectionSevenEvents))
		}

		declaredValues := valuesOf(declared)

		for _, event := range sectionSevenEvents {
			if _, isDeclared := declaredValues[event]; !isDeclared {
				t.Errorf("R8.4: section 7 requires the event %q and no constant declares it",
					string(event))
			}

			if _, known := Describe(event); !known {
				t.Errorf("R8.4: section 7 requires the event %q and Describe does not know it",
					string(event))
			}
		}

		for _, event := range laterEvents {
			if _, isDeclared := declaredValues[event]; !isDeclared {
				t.Errorf("the later event %q is listed and no constant declares it", string(event))
			}
		}

		if len(declared) != len(sectionSevenEvents)+len(laterEvents) {
			t.Errorf("R8.4: the catalog declares %d constant(s); section 7 lists %d and %d came later",
				len(declared), len(sectionSevenEvents), len(laterEvents))
		}
	})

	t.Run("every-descriptor-carries-a-level-and-a-description", func(t *testing.T) {
		t.Parallel()

		descriptions := make(map[string]Event, len(sectionSevenEvents)+len(laterEvents))

		for _, event := range slices.Concat(sectionSevenEvents, laterEvents) {
			descriptor, known := Describe(event)
			if !known {
				continue // already reported above
			}

			if !slices.Contains(permittedLevels, descriptor.Level) {
				t.Errorf("R8.1: %q carries the level %v, which is none of the four section 7 "+
					"gives a meaning to (%v)", string(event), descriptor.Level, permittedLevels)
			}

			switch {
			case descriptor.Description == "":
				t.Errorf("R8.1: %q has an empty description", string(event))
			case strings.ContainsAny(descriptor.Description, "\n\r"):
				t.Errorf("R8.1: the description of %q spans more than one line: %q",
					string(event), descriptor.Description)
			case strings.TrimSpace(descriptor.Description) != descriptor.Description:
				t.Errorf("R8.1: the description of %q is not trimmed: %q",
					string(event), descriptor.Description)
			}

			if first, repeated := descriptions[descriptor.Description]; repeated {
				t.Errorf("R8.1: %q and %q share the description %q; one of them was copied "+
					"and not edited", string(first), string(event), descriptor.Description)
			}
			descriptions[descriptor.Description] = event
		}
	})

	// ------------------------------------------------------------------
	// R8.5: two skips, two names
	// ------------------------------------------------------------------

	t.Run("the-cas-skip-and-the-cooldown-skip-are-two-events", func(t *testing.T) {
		t.Parallel()

		const (
			cas      = Event("renew-skipped-cas")
			cooldown = Event("renew-skipped-cooldown")
		)

		if EventRenewSkippedCAS != cas {
			t.Errorf("R8.5: EventRenewSkippedCAS is %q, want %q",
				string(EventRenewSkippedCAS), string(cas))
		}
		if EventRenewSkippedCooldown != cooldown {
			t.Errorf("R8.5: EventRenewSkippedCooldown is %q, want %q",
				string(EventRenewSkippedCooldown), string(cooldown))
		}

		if EventRenewSkippedCAS == EventRenewSkippedCooldown {
			t.Fatal("R8.5: the CAS skip and the cooldown skip are the same event; the phase 1 " +
				"gate counts the CAS branch specifically, and one shared name cannot tell " +
				"'the CAS worked' from 'the CAS never ran'")
		}

		// Neither may collapse into the other by prefix: an event named
		// "renew-skipped" with the branch bolted on as a suffix would let a
		// prefix-matching log query count both as one.
		casName, cooldownName := string(EventRenewSkippedCAS), string(EventRenewSkippedCooldown)
		if strings.HasPrefix(casName, cooldownName) || strings.HasPrefix(cooldownName, casName) {
			t.Errorf("R8.5: %q and %q, and one is a prefix of the other", casName, cooldownName)
		}

		// Both must also differ from the renewal that DID happen, or counting
		// rotations and counting skips would read the same lines.
		for _, skip := range []Event{EventRenewSkippedCAS, EventRenewSkippedCooldown} {
			if skip == EventRenew {
				t.Errorf("R8.5: the skip %q is the same event as the renewal itself", string(skip))
			}
		}

		casDescriptor, casKnown := Describe(EventRenewSkippedCAS)
		cooldownDescriptor, cooldownKnown := Describe(EventRenewSkippedCooldown)
		if !casKnown || !cooldownKnown {
			t.Fatalf("R8.5: both skips need their own descriptor; cas known=%v cooldown known=%v",
				casKnown, cooldownKnown)
		}

		// The severities differ, and that difference is itself an argument for
		// two events: the CAS follower got the leader's fresh token and lost
		// nothing, while the cooldown caller was refused and got a soft error.
		// One shared event would have to pick one level for both.
		if cooldownDescriptor.Level <= casDescriptor.Level {
			t.Errorf("R8.5: the cooldown skip is at %v and the CAS skip at %v; the refused "+
				"caller is the degraded one and belongs at the higher level",
				cooldownDescriptor.Level, casDescriptor.Level)
		}
	})

	// ------------------------------------------------------------------
	// Describe on something the catalog never declared
	// ------------------------------------------------------------------

	t.Run("describe-refuses-an-undeclared-event", func(t *testing.T) {
		t.Parallel()

		for _, unknown := range []Event{"", "switched", "renew-skipped", "not-an-event"} {
			descriptor, known := Describe(unknown)
			if known {
				t.Errorf("Describe(%q) reported the event as known", string(unknown))
			}
			if descriptor != (Descriptor{}) {
				t.Errorf("Describe(%q) returned %+v, want the zero Descriptor",
					string(unknown), descriptor)
			}
		}
	})

	// ------------------------------------------------------------------
	// The scanner itself, over sources built for the purpose
	// ------------------------------------------------------------------

	t.Run("the-scanner-reads-all-three-const-spec-shapes", func(t *testing.T) {
		t.Parallel()

		// Alpha is explicitly typed. Beta has neither type nor value, so it
		// repeats Alpha -- type AND value -- and really is an Event. Gamma has a
		// value and no type, so it is an untyped string constant and is not.
		const src = `package p

type Event string

const (
	Alpha Event = "alpha"
	Beta
	Gamma = "gamma"
	Delta Event = "delta"
)
`

		got, err := scanEventConstants("three_shapes.go", src)
		if err != nil {
			t.Fatalf("scanning the three shapes: %v", err)
		}

		want := []eventConst{
			{Ident: "Alpha", Value: "alpha"},
			{Ident: "Beta", Value: "alpha"},
			{Ident: "Delta", Value: "delta"},
		}

		if len(got) != len(want) {
			t.Fatalf("collected %d constant(s) %v, want %d %v",
				len(got), identsOf(got), len(want), identsOf(want))
		}
		for i, w := range want {
			if got[i].Ident != w.Ident || got[i].Value != w.Value {
				t.Errorf("constant %d is %s (%q), want %s (%q)",
					i, got[i].Ident, string(got[i].Value), w.Ident, string(w.Value))
			}
		}
	})

	t.Run("the-scanner-fails-loudly-on-what-it-cannot-decide", func(t *testing.T) {
		t.Parallel()

		// Zeta's type comes from a conversion, which only a type checker
		// resolves. Eta repeats Zeta, so it inherits the same doubt.
		const src = `package p

type Event string

const (
	Alpha Event = "alpha"
	Zeta        = Event("zeta")
	Eta
)
`

		got, err := scanEventConstants("undecidable.go", src)
		if err == nil {
			t.Fatalf("the scanner accepted a spec it cannot classify and returned %v",
				identsOf(got))
		}

		for _, name := range []string{"Zeta", "Eta"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("the failure does not name %s:\n%v", name, err)
			}
		}
	})

	t.Run("the-scanner-ignores-a-block-that-declares-no-event", func(t *testing.T) {
		t.Parallel()

		// Undecidable specs are everywhere in ordinary code. Reporting them
		// outside a block that declares an Event would make the rule unusable.
		const src = `package p

type Event string

const notAnEvent = other("x")

const (
	alsoNot = compute()
	andNot
)
`

		got, err := scanEventConstants("unrelated.go", src)
		if err != nil {
			t.Fatalf("a block with no %s constant was reported: %v", eventTypeName, err)
		}
		if len(got) != 0 {
			t.Errorf("collected %v from a source that declares no %s constant",
				identsOf(got), eventTypeName)
		}
	})

	t.Run("the-rule-rejects-a-source-it-cannot-read", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name     string
			filename string
			src      any
			want     string
		}{
			{
				name:     "missing",
				filename: "catalog_that_was_renamed.go",
				src:      nil,
				want:     "not found",
			},
			{
				name:     "unparseable",
				filename: "broken.go",
				src:      "package p\n\ntype Event string\n\nconst (\n\tAlpha Event = \n",
				want:     "parsing broken.go",
			},
			{
				name:     "empty",
				filename: "empty.go",
				src:      "package p\n",
				want:     "declares no constant",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				got, err := readCatalogConstants(tc.filename, tc.src)
				if err == nil {
					t.Fatalf("the rule accepted a %s source and returned %v",
						tc.name, identsOf(got))
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("the failure does not say %q:\n%v", tc.want, err)
				}
			})
		}
	})

	t.Run("the-catalog-file-is-the-only-home-of-an-event-constant", func(t *testing.T) {
		t.Parallel()

		// The rule above reads one file by name. A constant declared in a
		// sibling file would be an Event nothing checks, so the siblings are
		// swept too -- the check is about the catalog, not about a filename.
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("reading the package directory: %v", err)
		}

		swept := 0
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || filepath.Ext(name) != ".go" ||
				strings.HasSuffix(name, "_test.go") || name == catalogSourceFile {
				continue
			}
			swept++

			got, err := scanEventConstants(name, nil)
			if err != nil {
				t.Errorf("scanning %s: %v", name, err)

				continue
			}
			if len(got) > 0 {
				t.Errorf("%s declares %v; every %s constant belongs in %s, which is the file "+
					"the exhaustiveness check reads", name, identsOf(got), eventTypeName,
					catalogSourceFile)
			}
		}

		if swept == 0 {
			t.Errorf("no sibling source was swept; doc.go and redact.go are both expected here")
		}
	})
}

// valuesOf indexes a set of constants by the string each one denotes, which is
// the key the descriptor table is written against.
func valuesOf(consts []eventConst) map[Event]struct{} {
	out := make(map[Event]struct{}, len(consts))
	for _, c := range consts {
		out[c.Value] = struct{}{}
	}

	return out
}

// identsOf lists the identifiers of a set of constants, for a failure message.
func identsOf(consts []eventConst) []string {
	out := make([]string, 0, len(consts))
	for _, c := range consts {
		out = append(out, c.Ident)
	}

	return out
}
