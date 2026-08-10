package credential

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// The reporting shape: Finding, Report, and a rendering that cannot leak
// (R6.1, R6.2, R6.3, R6.4)
// ---------------------------------------------------------------------------
//
// This file covers the shape every comparison rule reports through. Compare()
// itself does not exist yet -- it arrives in 2.2 -- and nothing here calls it:
// the Report values below are built by hand, which is the only way to test the
// reporting shape before there is anything producing it. The later rule
// sub-tasks extend this same file with their own tables.
//
// Two properties are pinned, and the second is the reason this sub-task is
// worth a file of its own.
//
// The first is behavioural (R6.2): a report built over documents whose values
// are known sentinel strings renders text containing none of them. That is the
// assertion the design names verbatim in its security section.
//
// The second is structural, and it is what makes I-17 -- metadata, never
// content -- a property of the type rather than a habit of its callers. A
// behavioural assertion only says that TODAY'S String() does not print the
// value it was handed. If a Finding had a field capable of holding one, the
// leak would be one edit to String() away, and it would arrive through a
// component that six rules and an integration harness already report through.
// So the test also asserts, by reflection, that no field of Finding can carry
// a credential value at all: three identifier-ish strings whose contents this
// module writes itself, and two integer widths. A new string field fails that
// assertion, which is the point -- adding one has to be a deliberate act with
// this comment in front of it, not a convenience someone reaches for while
// debugging a rule.
//
// The sentinels are deliberately not token-shaped. Nothing that would trip a
// secret scanner is written into this repository (testdata/ and internal/ have
// no gitleaks exception by design), and a sentinel that reads as an obvious
// English phrase makes "the report contains it" unambiguous.
//
// I-9 governs every failure message here, and one message in particular: the
// leak assertion reports WHERE a value was found and how long it was, never
// the value. A failure message that quoted the leaked token would be the
// second copy of the leak, printed into whatever log recorded the run.
//
// While this package does not build, the 1.1/1.2 tests in document_test.go
// cannot run either. That is expected of a test written before its subject and
// is not a reason to touch that file.

// ---------------------------------------------------------------------------
// Sentinel documents
// ---------------------------------------------------------------------------
//
// Each value is long, is a phrase no report would ever compose by accident,
// and carries a distinct head word and a distinct tail word. The head and tail
// matter: compareRequireNoTraceOf checks for them separately, so a rendering
// that "redacts" by keeping a prefix or a suffix is caught as well as one that
// prints the whole value. I-17 forbids the redacted form too -- a Finding
// never carries the value, not even partially.
//
// No hyphen-free run inside a sentinel reaches compareTraceWindow characters,
// so no window taken from one of them can collide with an ordinary word in the
// rendered report -- "organization" is 12 characters and a 14-character window
// containing it must also contain a hyphen.
const (
	compareSentinelBeforeAccount = "alfa-account-value-that-no-report-may-echo-alfa"
	compareSentinelAfterAccount  = "bravo-account-value-that-no-report-may-echo-bravo"

	compareSentinelBeforeServerAccess = "charlie-server-value-that-no-report-may-echo-charlie"
	compareSentinelAfterServerAccess  = "delta-server-value-that-no-report-may-echo-delta"

	compareSentinelBeforeServerRefresh = "foxtrot-refresh-value-that-no-report-may-echo-foxtrot"

	compareSentinelBeforeOrganization = "golf-organization-value-that-no-report-may-echo-golf"
	compareSentinelAfterOrganization  = "hotel-organization-value-that-no-report-may-echo-hotel"
)

// compareSentinelServer is the MCP server key both documents carry. It is
// deliberately NOT one of the sentinel phrases: a server key appears inside
// every path a CR-4 finding reports, so a key that looked like a value would
// make the leak assertion fail on correct behaviour.
const compareSentinelServer = "example-registry"

// compareSentinelBefore is the "before" side of the pair. Every string in it is
// a sentinel; the only non-string leaf is a timestamp. That is what lets the
// leak assertion collect EVERY string value in the document and demand that
// none of them appears, rather than naming four values by hand and missing the
// fifth.
//
// serverName is absent on purpose, even though real entries carry one: its
// value equals the server key, which the report prints inside every path, so
// including it would put a legitimate substring of the rendering into the list
// of things that must not appear.
const compareSentinelBefore = `{
  "organizationUuid": "` + compareSentinelBeforeOrganization + `",
  "claudeAiOauth": {
    "accessToken": "` + compareSentinelBeforeAccount + `",
    "expiresAt": 1816536000000
  },
  "mcpOAuth": {
    "` + compareSentinelServer + `": {
      "accessToken": "` + compareSentinelBeforeServerAccess + `",
      "refreshToken": "` + compareSentinelBeforeServerRefresh + `"
    }
  }
}`

// compareSentinelAfter is the same document after a switch that went wrong in
// three different ways at once: the account block changed, the organization
// identifier changed, and one server's refresh token was emptied. The shapes
// are what the CR rules will eventually detect; here they exist to give the
// findings below realistic paths and realistic widths -- including a width of
// zero, which is the case an implementation is most likely to render by
// printing the (empty) value "because it is harmless".
const compareSentinelAfter = `{
  "organizationUuid": "` + compareSentinelAfterOrganization + `",
  "claudeAiOauth": {
    "accessToken": "` + compareSentinelAfterAccount + `",
    "expiresAt": 1816536000001
  },
  "mcpOAuth": {
    "` + compareSentinelServer + `": {
      "accessToken": "` + compareSentinelAfterServerAccess + `",
      "refreshToken": ""
    }
  }
}`

// compareTraceWindow is the length of the substring window the leak assertion
// slides over each sentinel. Fourteen characters is long enough that no window
// can occur in ordinary report prose and short enough to catch a rendering
// that printed a fragment of a value rather than all of it.
const compareTraceWindow = 14

// compareTraceAffix is how many leading and trailing characters of a sentinel
// are checked on their own, to catch the redaction shapes a well-meaning
// implementation reaches for first: "alfa-acc…" or "…cho-alfa".
const compareTraceAffix = 8

// TestReportRendersNoValueFromEitherDocument pins R6.2: the rendered report
// excludes every value present in either input document.
//
// The findings are derived from the two documents by hand -- paths written out,
// widths measured from the values the documents actually carry -- because
// Compare() does not exist until 2.2. That is not a weaker test of R6.2: the
// requirement is about what the RENDERING does with a finding, and a finding
// built by hand from a sentinel document exercises exactly that.
//
// The rule and path assertions at the end are not decoration. Without them a
// String() that returned the empty string would satisfy every leak assertion in
// this test, which is the classic way a "does not contain" test passes while
// testing nothing.
func TestReportRendersNoValueFromEitherDocument(t *testing.T) {
	before, err := Parse([]byte(compareSentinelBefore))
	if err != nil {
		t.Fatalf("parsing the %d-byte before fixture failed: %v", len(compareSentinelBefore), err)
	}

	after, err := Parse([]byte(compareSentinelAfter))
	if err != nil {
		t.Fatalf("parsing the %d-byte after fixture failed: %v", len(compareSentinelAfter), err)
	}

	// The widths come out of the documents rather than off the constants, so a
	// finding here is built the way a rule will build one: measure the value,
	// keep the number, drop the value.
	accountBefore := compareStringAt(t, before, "claudeAiOauth", "accessToken")
	accountAfter := compareStringAt(t, after, "claudeAiOauth", "accessToken")
	organizationBefore := compareStringAt(t, before, "organizationUuid")
	organizationAfter := compareStringAt(t, after, "organizationUuid")
	serverAccessBefore := compareStringAt(t, before, "mcpOAuth", compareSentinelServer, "accessToken")
	serverAccessAfter := compareStringAt(t, after, "mcpOAuth", compareSentinelServer, "accessToken")
	serverRefreshBefore := compareStringAt(t, before, "mcpOAuth", compareSentinelServer, "refreshToken")
	serverRefreshAfter := compareStringAt(t, after, "mcpOAuth", compareSentinelServer, "refreshToken")

	if serverRefreshAfter != "" {
		t.Fatalf("the after fixture is supposed to carry an emptied refreshToken and carries %d "+
			"characters instead; the emptied case is the one a rendering is most tempted to print",
			len([]rune(serverRefreshAfter)))
	}

	report := Report{
		Findings: []Finding{
			{
				Rule:        "CR-1",
				Path:        "claudeAiOauth.accessToken",
				Kind:        "changed",
				WidthBefore: len([]rune(accountBefore)),
				WidthAfter:  len([]rune(accountAfter)),
			},
			{
				Rule:        "CR-3",
				Path:        "organizationUuid",
				Kind:        "changed",
				WidthBefore: len([]rune(organizationBefore)),
				WidthAfter:  len([]rune(organizationAfter)),
			},
			{
				Rule:        "CR-4",
				Path:        "mcpOAuth." + compareSentinelServer + ".accessToken",
				Kind:        "changed",
				WidthBefore: len([]rune(serverAccessBefore)),
				WidthAfter:  len([]rune(serverAccessAfter)),
			},
			{
				Rule:        "CR-4",
				Path:        "mcpOAuth." + compareSentinelServer + ".refreshToken",
				Kind:        "emptied",
				WidthBefore: len([]rune(serverRefreshBefore)),
				WidthAfter:  0,
			},
		},
	}

	rendered := report.String()

	// Every string value in either document, collected from the documents
	// themselves rather than listed by hand. A hand-written list is a list
	// somebody has to remember to extend when a fixture grows a field.
	values := map[string]string{}
	compareCollectStringValues(t, values, "before", before)
	compareCollectStringValues(t, values, "after", after)

	for _, path := range slices.Sorted(maps.Keys(values)) {
		value := values[path]

		if value == "" {
			// The emptied refreshToken. There is no content to leak, and
			// strings.Contains(x, "") is true for every x.
			continue
		}

		if len(value) < compareTraceWindow*2 {
			t.Fatalf("the value at %s is only %d characters long, which is too short to tell a leak "+
				"apart from a coincidence; the fixture, not the report, is the mistake here",
				path, len(value))
		}

		compareRequireNoTraceOf(t, path, value, rendered)
	}

	// Non-vacuity, and R6.1's other half: a report that says nothing leaks
	// nothing. What the rendering must carry is the metadata.
	if strings.TrimSpace(rendered) == "" {
		t.Fatal("String() rendered nothing at all for a report holding 4 findings. An empty rendering " +
			"passes every leak assertion above and tells an operator nothing about what broke")
	}

	for _, finding := range report.Findings {
		if !strings.Contains(rendered, finding.Path) {
			t.Errorf("the rendering does not name the path %q (R6.1). The path is the only thing that "+
				"tells an operator which entry was damaged, and it is safe to print precisely "+
				"because it is not the value", finding.Path)
		}

		if !strings.Contains(rendered, finding.Rule) {
			t.Errorf("the rendering does not name the rule %q for path %q (R6.1)", finding.Rule, finding.Path)
		}
	}
}

// ---------------------------------------------------------------------------
// The structural half of I-17
// ---------------------------------------------------------------------------

// compareFindingField is one field the Finding contract allows, and the reason
// it is allowed to exist.
type compareFindingField struct {
	name string
	kind reflect.Kind
	why  string
}

// compareFindingContract is the whole of Finding: three strings this module
// writes itself and two integers.
//
// The three strings are not an exception to "no values". Each is drawn from a
// closed set this package controls -- a rule identifier it defines, a path it
// composes from key names, a kind it names -- and none of them is ever built
// from a value read out of a credential file. A fourth string field would not
// have that property by construction, which is why the test below rejects one
// on sight rather than asking whether it happens to be safe.
var compareFindingContract = []compareFindingField{
	{
		name: "Rule",
		kind: reflect.String,
		why:  "the rule identifier CR-1 … CR-6, a constant of this package (R6.1)",
	},
	{
		name: "Path",
		kind: reflect.String,
		why:  "the JSON path, composed from key names, which is the metadata that makes a finding actionable (R6.1)",
	},
	{
		name: "Kind",
		kind: reflect.String,
		why:  "one of missing/added/emptied/changed/unswitched/mistargeted, so the text distinguishes 'nothing happened' from 'went to the wrong account'",
	},
	{
		name: "WidthBefore",
		kind: reflect.Int,
		why:  "the character count of the value before, which is what replaces the value (R6.1, I-17)",
	},
	{
		name: "WidthAfter",
		kind: reflect.Int,
		why:  "the character count of the value after (R6.1, I-17)",
	},
}

// TestFindingCannotCarryACredentialValue is the structural half of I-17, and it
// exists because the behavioural half is not enough.
//
// TestReportRendersNoValueFromEitherDocument proves that the rendering written
// today does not print the values it was handed. It cannot prove that the
// rendering written next month will not, and it says nothing at all about the
// other consumers of a Finding: the integration harness at module root reads
// these fields directly, and a t.Fatalf there would print whatever they hold. A
// field capable of carrying a value is a leak waiting for the next String()
// edit or the next failure message, whichever comes first.
//
// So the type itself is the assertion. Every field of Finding must be one of
// the identifier-ish strings the contract names or an integer width; anything
// else -- a new string field, a []byte, a json.RawMessage, an `any` -- fails
// here, before it can be filled in somewhere else.
//
// The fields must also be EXPORTED: sub-task 4.1's harness lives in package
// kyomei_test at module root and asserts that a failing run named the expected
// rule and path, which it cannot do through unexported fields.
func TestFindingCannotCarryACredentialValue(t *testing.T) {
	findingType := reflect.TypeOf(Finding{})

	if findingType.Kind() != reflect.Struct {
		t.Fatalf("Finding is a %s, not a struct; the field-level guarantee below cannot be stated "+
			"about it", findingType.Kind())
	}

	// Direction one: every field the contract names is present, exported and of
	// the stated kind.
	for _, want := range compareFindingContract {
		field, ok := findingType.FieldByName(want.name)
		if !ok {
			t.Errorf("Finding has no field %q, which the contract requires: %s", want.name, want.why)
			continue
		}

		if !field.IsExported() {
			t.Errorf("Finding.%s is unexported. Sub-task 4.1's harness is in another package "+
				"(kyomei_test) and asserts on the rule and the path of a failing run; it cannot "+
				"reach a field it cannot name", want.name)
		}

		if got := field.Type.Kind(); got != want.kind {
			t.Errorf("Finding.%s is a %s, want %s. %s", want.name, got, want.kind, want.why)
		}
	}

	// Direction two, and the one that actually holds the line: NOTHING ELSE is
	// on this type. The check above would pass happily on a Finding that also
	// carried a ValueBefore string.
	allowed := make(map[string]compareFindingField, len(compareFindingContract))
	for _, want := range compareFindingContract {
		allowed[want.name] = want
	}

	for i := range findingType.NumField() {
		field := findingType.Field(i)

		if _, ok := allowed[field.Name]; ok {
			continue
		}

		t.Errorf("Finding carries a field the contract does not name: %s %s. I-17 says a finding is "+
			"metadata and never content, and it is stated as a property of this type rather than "+
			"as a habit of its callers: six rules and an integration harness report through "+
			"Finding, so a field able to hold a credential value makes every leak downstream a "+
			"matter of discipline at each call site. If this field is genuinely needed, it has to "+
			"be added to compareFindingContract with a reason, deliberately",
			field.Name, field.Type)
	}

	if got, want := findingType.NumField(), len(compareFindingContract); got != want {
		t.Errorf("Finding has %d fields, want exactly %d; the contract in this file is the whole of "+
			"the type, not a subset of it", got, want)
	}
}

// ---------------------------------------------------------------------------
// What a finding renders (R6.1)
// ---------------------------------------------------------------------------

// compareRenderCase is one finding and the metadata its rendering must carry.
//
// The widths are chosen to be three digits and mutually distinct, plus the
// zero that an emptied or absent value produces. Distinctness is what makes
// compareContainsStandaloneNumber meaningful: a rendering that printed only one
// of the two widths cannot satisfy both checks by accident, and no width shares
// its digits with a rule identifier.
type compareRenderCase struct {
	name    string
	finding Finding
	why     string
}

var compareRenderCases = []compareRenderCase{
	{
		name: "an-account-block-that-never-changed",
		finding: Finding{
			Rule:        "CR-1",
			Path:        "claudeAiOauth",
			Kind:        "unswitched",
			WidthBefore: 148,
			WidthAfter:  148,
		},
		why: "the two widths are equal here, so an implementation that printed one and reused it for the other would look correct on this row alone -- which is why every other row differs",
	},
	{
		name: "an-organization-identifier-that-changed",
		finding: Finding{
			Rule:        "CR-3",
			Path:        "organizationUuid",
			Kind:        "changed",
			WidthBefore: 361,
			WidthAfter:  362,
		},
		why: "the widths differ by one; a rendering that dropped either would hide the direction of the change",
	},
	{
		name: "a-server-token-emptied",
		finding: Finding{
			Rule:        "CR-4",
			Path:        "mcpOAuth.alpha-registry.accessToken",
			Kind:        "emptied",
			WidthBefore: 274,
			WidthAfter:  0,
		},
		why: "a width of zero is the case a rendering is most likely to omit as uninteresting, and it is exactly the damage CR-4 exists to report",
	},
	{
		name: "a-server-refresh-token-removed",
		finding: Finding{
			Rule:        "CR-4",
			Path:        "mcpOAuth.alpha-registry.refreshToken",
			Kind:        "missing",
			WidthBefore: 293,
			WidthAfter:  0,
		},
		why: "same shape as the row above with a different kind, so a rendering that omitted the kind would make the two indistinguishable in a report",
	},
	{
		name: "a-whole-block-that-appeared",
		finding: Finding{
			Rule:        "CR-2",
			Path:        "mcpOAuth",
			Kind:        "added",
			WidthBefore: 0,
			WidthAfter:  512,
		},
		why: "the zero on the other side; an implementation that treated WidthBefore as 'the' width answers 0 for a block that is 512 characters long",
	},
}

// TestReportRendersRulePathKindAndBothWidths pins R6.1: a rendered finding
// carries the rule identifier, the JSON path and the character count of the
// value before and after.
//
// Each row is rendered on its own AND all rows are rendered together, because
// the two catch different mistakes: a per-finding format string that forgets a
// width fails the first, while a rendering that only ever prints its first
// finding fails the second.
//
// Nothing here pins the LAYOUT -- no line count, no separator, no column
// order. The widths are located with a standalone-number search rather than a
// substring search so that "148" cannot be satisfied by the "148" inside a
// longer number, which is the only part of the format that could make a
// presence check dishonest.
func TestReportRendersRulePathKindAndBothWidths(t *testing.T) {
	for _, tc := range compareRenderCases {
		t.Run(tc.name, func(t *testing.T) {
			rendered := Report{Findings: []Finding{tc.finding}}.String()

			if strings.TrimSpace(rendered) == "" {
				t.Fatalf("String() rendered nothing for a report holding one finding. %s", tc.why)
			}

			compareRequireRendersFinding(t, rendered, tc.finding, tc.why)
		})
	}

	t.Run("all-findings-in-one-report", func(t *testing.T) {
		findings := make([]Finding, 0, len(compareRenderCases))
		for _, tc := range compareRenderCases {
			findings = append(findings, tc.finding)
		}

		rendered := Report{Findings: findings}.String()

		for _, tc := range compareRenderCases {
			compareRequireRendersFinding(t, rendered, tc.finding,
				"a damaged verdict names every finding, not the first: one switcher bug usually "+
					"produces several, and reporting them one run at a time turns a single fix "+
					"into several runs")
		}
	})
}

// ---------------------------------------------------------------------------
// Deterministic order (R6.3)
// ---------------------------------------------------------------------------

// compareOrderingSorted is four findings in the order the design specifies:
// rule first, then path. Written out by hand rather than produced by sorting,
// because a want list built with the same comparison the implementation uses
// restates the implementation instead of asserting anything about it.
//
// The set is chosen so that the three plausible wrong orderings are each
// distinguishable:
//
//   - sorting by path alone puts mcpOAuth.* before organizationUuid;
//   - sorting by rule alone leaves the two CR-4 rows tied, so their order
//     follows whatever the caller happened to supply;
//   - not sorting at all reproduces the caller's order outright.
//
// Paths are byte-wise comparable without surprises: "…accessToken" precedes
// "…refreshToken" because 'a' precedes 'r'.
var compareOrderingSorted = []Finding{
	{Rule: "CR-1", Path: "claudeAiOauth", Kind: "unswitched", WidthBefore: 148, WidthAfter: 148},
	{Rule: "CR-3", Path: "organizationUuid", Kind: "changed", WidthBefore: 361, WidthAfter: 362},
	{Rule: "CR-4", Path: "mcpOAuth.alpha-registry.accessToken", Kind: "emptied", WidthBefore: 274, WidthAfter: 0},
	{Rule: "CR-4", Path: "mcpOAuth.alpha-registry.refreshToken", Kind: "missing", WidthBefore: 293, WidthAfter: 0},
}

// TestReportRendersFindingsInAStableOrder pins R6.3: two comparisons that
// produced the same findings render identical text, whatever order the findings
// arrived in.
//
// Every one of the 24 orderings of the four findings above is rendered and
// compared against the rendering of the sorted one. Exhaustive rather than
// sampled because 24 is nothing, and because a sort that is merely stable --
// preserving the caller's order among equal rules -- fails on a specific pair
// of permutations rather than on average.
//
// Why this matters beyond tidiness: the harness pastes this text into a test
// failure. Text that shuffles between runs cannot be diffed, and a reader
// comparing two failing runs would be reading noise as signal.
func TestReportRendersFindingsInAStableOrder(t *testing.T) {
	reference := Report{Findings: slices.Clone(compareOrderingSorted)}.String()

	if strings.TrimSpace(reference) == "" {
		t.Fatal("String() rendered nothing for a report holding 4 findings; every ordering below would " +
			"then be trivially identical to every other")
	}

	// The order the rendering actually put them in. Asserted before the
	// permutations, because "all 24 renderings agree" is also true of an
	// implementation that renders the same wrong order every time.
	t.Run("sorted-by-rule-then-path", func(t *testing.T) {
		previous := -1
		previousPath := ""

		for _, finding := range compareOrderingSorted {
			at := strings.Index(reference, finding.Path)
			if at < 0 {
				t.Fatalf("the rendering does not contain the path %q at all, so the order it puts the "+
					"findings in cannot be measured", finding.Path)
			}

			if at <= previous {
				t.Errorf("%s (%s) is rendered at offset %d, at or before %q at offset %d. Findings "+
					"render sorted by rule and then by path (R6.3); sorting by path alone puts the "+
					"mcpOAuth entries ahead of organizationUuid, which is this exact failure",
					finding.Path, finding.Rule, at, previousPath, previous)
			}

			previous = at
			previousPath = finding.Path
		}
	})

	t.Run("every-supplied-order-renders-the-same-text", func(t *testing.T) {
		orderings := comparePermutations(compareOrderingSorted)

		if want := 24; len(orderings) != want {
			t.Fatalf("the permutation helper produced %d orderings of 4 findings, want %d; the mistake "+
				"is in this test file", len(orderings), want)
		}

		for i, ordering := range orderings {
			got := Report{Findings: ordering}.String()

			if got == reference {
				continue
			}

			// The findings are identical in every ordering, so the difference is
			// the order alone. Both renderings are printed: every value in them
			// is a constant of this file, and the diff is the whole point.
			t.Fatalf("ordering %d of 24 renders different text from the sorted ordering (R6.3). Two "+
				"comparisons that found the same damage must produce the same report, or the "+
				"harness output cannot be diffed between runs.\n--- sorted ---\n%s\n--- ordering "+
				"%d ---\n%s", i, reference, i, got)
		}
	})

	t.Run("rendering-does-not-reorder-the-caller-s-findings", func(t *testing.T) {
		// A String() that sorts r.Findings in place mutates the slice its caller
		// still holds -- the receiver is a value, the backing array is not. The
		// harness reads report.Findings to name the rule and path that failed,
		// and a rendering that rearranged them underneath it would be a
		// side effect nobody would look for. Sort a copy.
		supplied := []Finding{
			compareOrderingSorted[3],
			compareOrderingSorted[1],
			compareOrderingSorted[2],
			compareOrderingSorted[0],
		}
		asSupplied := slices.Clone(supplied)

		_ = Report{Findings: supplied}.String()

		for i := range asSupplied {
			if supplied[i] == asSupplied[i] {
				continue
			}

			t.Fatalf("rendering the report reordered the caller's slice: index %d held %s %s before "+
				"String() was called and holds %s %s after. Sorting in place mutates state the "+
				"caller still owns; render from a copy",
				i, asSupplied[i].Rule, asSupplied[i].Path, supplied[i].Rule, supplied[i].Path)
		}
	})
}

// ---------------------------------------------------------------------------
// Healthy (R6.4)
// ---------------------------------------------------------------------------

// TestAnEmptyReportIsHealthy pins R6.4: a comparison that produced no finding
// reports the pair as healthy -- and, just as importantly, one that produced a
// finding does not.
//
// The second half is not padding. Healthy() is the predicate the harness turns
// into a pass or a fail, so a Healthy() that answered true unconditionally
// would turn the entire invariance gate green while the credential file was
// being destroyed.
func TestAnEmptyReportIsHealthy(t *testing.T) {
	t.Run("the-zero-value", func(t *testing.T) {
		// A Report nobody added anything to. Its Findings slice is nil rather
		// than empty, and an implementation that reached for len() on it is
		// fine while one that dereferenced something is not.
		if !(Report{}).Healthy() {
			t.Error("the zero Report is not Healthy(). A comparison that found nothing is the definition " +
				"of a healthy pair (R6.4), and a nil slice is what 'found nothing' looks like when " +
				"no finding was ever appended")
		}
	})

	t.Run("an-explicitly-empty-slice", func(t *testing.T) {
		if !(Report{Findings: []Finding{}}).Healthy() {
			t.Error("a Report holding an allocated but empty Findings slice is not Healthy(); an " +
				"implementation that tested Findings == nil rather than its length answers this way")
		}
	})

	t.Run("one-finding-is-not-healthy", func(t *testing.T) {
		report := Report{Findings: []Finding{compareOrderingSorted[0]}}

		if report.Healthy() {
			t.Errorf("a Report holding one finding (%s at %s) reports Healthy(). This is the verdict the "+
				"whole harness exists to make impossible: a Healthy() that answers true regardless "+
				"turns every red double green", report.Findings[0].Rule, report.Findings[0].Path)
		}
	})

	t.Run("a-zero-value-finding-still-counts", func(t *testing.T) {
		// A finding with nothing filled in is still a finding. An implementation
		// that filtered out findings it considered empty -- no rule, no path --
		// would drop a real one written by a rule that forgot to set a field,
		// and silently answer healthy.
		if (Report{Findings: []Finding{{}}}).Healthy() {
			t.Error("a Report holding a zero-value Finding reports Healthy(). Healthy() counts findings; " +
				"it does not judge them")
		}
	})

	t.Run("several-findings-are-not-healthy", func(t *testing.T) {
		if (Report{Findings: slices.Clone(compareOrderingSorted)}).Healthy() {
			t.Errorf("a Report holding %d findings reports Healthy()", len(compareOrderingSorted))
		}
	})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// compareRequireRendersFinding fails when a rendering does not name a finding's
// rule, path, kind and both widths.
//
// The kind is required alongside the three things R6.1 names because the
// design's error-handling strategy leans on it: "missing" and "emptied" produce
// the same path and the same pair of widths, and an operator reading a report
// that dropped the kind cannot tell a key that vanished from a key that was
// blanked -- two different switcher bugs with two different fixes.
func compareRequireRendersFinding(t *testing.T, rendered string, finding Finding, why string) {
	t.Helper()

	if !strings.Contains(rendered, finding.Rule) {
		t.Errorf("the rendering does not name the rule %q (R6.1). %s", finding.Rule, why)
	}

	if !strings.Contains(rendered, finding.Path) {
		t.Errorf("the rendering does not name the path %q (R6.1). Without it a report says that "+
			"something broke and not where. %s", finding.Path, why)
	}

	if !strings.Contains(rendered, finding.Kind) {
		t.Errorf("the rendering does not name the kind %q for %q. Two findings can share a path and "+
			"both widths and still be different damage -- a key that vanished versus a value that "+
			"was blanked -- and the kind is what separates them", finding.Kind, finding.Path)
	}

	if !compareContainsStandaloneNumber(rendered, finding.WidthBefore) {
		t.Errorf("the rendering does not carry the before width %d for %q as a number of its own "+
			"(R6.1). The width is what stands in for the value: it is how a reader tells 'the token "+
			"was replaced by another token' from 'the token was blanked'. %s",
			finding.WidthBefore, finding.Path, why)
	}

	if !compareContainsStandaloneNumber(rendered, finding.WidthAfter) {
		t.Errorf("the rendering does not carry the after width %d for %q as a number of its own "+
			"(R6.1). %s", finding.WidthAfter, finding.Path, why)
	}
}

// compareRequireNoTraceOf fails when a rendered report reproduces any part of a
// value taken from an input document.
//
// Three checks, because there are three shapes a leak takes: the whole value,
// a window from the middle of it, and a redacted head or tail. I-17 forbids all
// three -- a Finding never carries the value, "not even redacted, and not even
// for a value that turned out to be empty".
//
// No message here prints the value or the fragment that matched. It reports the
// path it came from, its length and the offset where it surfaced, which is
// everything needed to find the offending format string; printing the fragment
// would copy the leak into the test log, and a test log is the text that gets
// pasted into an issue.
func compareRequireNoTraceOf(t *testing.T, where, value, rendered string) {
	t.Helper()

	runes := []rune(value)

	if at := strings.Index(rendered, value); at >= 0 {
		t.Errorf("the rendered report reproduces the %d-character value held at %s, in full, at byte "+
			"offset %d. The value is withheld from this message on purpose (I-9): a failure "+
			"message that quoted it would be the second copy of the leak. A finding carries a "+
			"path and two widths and never the value (I-17, R6.2)", len(runes), where, at)
		return
	}

	if len(runes) > compareTraceAffix {
		head := string(runes[:compareTraceAffix])
		tail := string(runes[len(runes)-compareTraceAffix:])

		if at := strings.Index(rendered, head); at >= 0 {
			t.Errorf("the rendered report reproduces the first %d characters of the %d-character value "+
				"held at %s, at byte offset %d. A truncated or redacted value is still the value: "+
				"I-17 forbids it explicitly, and a prefix is enough to confirm which credential a "+
				"log line belongs to", compareTraceAffix, len(runes), where, at)
			return
		}

		if at := strings.Index(rendered, tail); at >= 0 {
			t.Errorf("the rendered report reproduces the last %d characters of the %d-character value "+
				"held at %s, at byte offset %d. Redacting the front of a token and printing its "+
				"tail is the most common way a value ends up in a report", compareTraceAffix,
				len(runes), where, at)
			return
		}
	}

	for start := 0; start+compareTraceWindow <= len(runes); start++ {
		window := string(runes[start : start+compareTraceWindow])

		if at := strings.Index(rendered, window); at >= 0 {
			t.Errorf("the rendered report reproduces %d consecutive characters of the %d-character "+
				"value held at %s: characters %d-%d of the value, found at byte offset %d in the "+
				"report. The fragment is withheld from this message (I-9)", compareTraceWindow,
				len(runes), where, start, start+compareTraceWindow, at)
			return
		}
	}
}

// compareStringAt reads one string value out of a document, following a path of
// object keys. It is how the leak test measures a value's width without
// hard-coding it: the width has to come from the document the finding claims to
// describe, exactly as a rule will compute it.
func compareStringAt(t *testing.T, doc Document, path ...string) string {
	t.Helper()

	if len(path) == 0 {
		t.Fatal("compareStringAt was called with no path; the mistake is in this test file")
	}

	label := strings.Join(path, ".")

	raw, ok := doc.Get(path[0])
	if !ok {
		t.Fatalf("the fixture has no top-level key %q (asked for %s)", path[0], label)
	}

	for _, key := range path[1:] {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			t.Fatalf("the value on the way to %s is not a JSON object: %v", label, err)
		}

		next, ok := object[key]
		if !ok {
			t.Fatalf("the fixture has no key %q on the way to %s", key, label)
		}

		raw = next
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("the value at %s is not a JSON string: %v", label, err)
	}

	return value
}

// compareCollectStringValues walks a document and records every string leaf it
// holds, keyed by the path it was found at.
//
// Collecting rather than listing is deliberate. The values a report must not
// contain are "every value present in either input document" (R6.2), and a
// hand-written list quietly stops covering that the moment a fixture grows a
// field.
func compareCollectStringValues(t *testing.T, into map[string]string, prefix string, doc Document) {
	t.Helper()

	for _, key := range doc.Keys() {
		raw, ok := doc.Get(key)
		if !ok {
			t.Fatalf("Keys() reports %q but Get(%q) says it is absent", key, key)
		}

		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatalf("the value at %s.%s is not valid JSON: %v", prefix, key, err)
		}

		compareWalkStrings(into, prefix+"."+key, value)
	}
}

// compareWalkStrings is compareCollectStringValues' recursion over a decoded
// JSON value.
func compareWalkStrings(into map[string]string, path string, value any) {
	switch typed := value.(type) {
	case string:
		into[path] = typed
	case map[string]any:
		for key, child := range typed {
			compareWalkStrings(into, path+"."+key, child)
		}
	case []any:
		for i, child := range typed {
			compareWalkStrings(into, path+"["+strconv.Itoa(i)+"]", child)
		}
	}
}

// compareContainsStandaloneNumber reports whether a rendering carries the given
// number as a number of its own, rather than as digits inside a longer one.
//
// The distinction is what keeps the width assertions honest: a plain substring
// check for "48" would be satisfied by a rendering that printed 148 and nothing
// else, and the whole content of R6.1's width requirement is that BOTH counts
// reach the reader.
func compareContainsStandaloneNumber(rendered string, number int) bool {
	needle := strconv.Itoa(number)

	for offset := 0; offset+len(needle) <= len(rendered); {
		found := strings.Index(rendered[offset:], needle)
		if found < 0 {
			return false
		}

		start := offset + found
		end := start + len(needle)

		beforeOK := start == 0 || !compareIsASCIIDigit(rendered[start-1])
		afterOK := end == len(rendered) || !compareIsASCIIDigit(rendered[end])

		if beforeOK && afterOK {
			return true
		}

		offset = start + 1
	}

	return false
}

// compareIsASCIIDigit reports whether a byte is one of 0-9.
func compareIsASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// comparePermutations returns every ordering of the given findings.
//
// Exhaustive rather than randomised, because R6.3 is a claim about all
// orderings and because a seeded shuffle would make a failure depend on the
// seed -- which is the same defect the requirement exists to rule out.
func comparePermutations(findings []Finding) [][]Finding {
	if len(findings) <= 1 {
		return [][]Finding{slices.Clone(findings)}
	}

	var out [][]Finding

	for i := range findings {
		rest := slices.Concat(findings[:i], findings[i+1:])

		for _, tail := range comparePermutations(rest) {
			out = append(out, append([]Finding{findings[i]}, tail...))
		}
	}

	return out
}

// ---------------------------------------------------------------------------
// CR-1: the account block is the one that was requested (R2.1 - R2.4)
// ---------------------------------------------------------------------------
//
// This is the rule the whole gate rests on, and the reason is worth stating
// before the table: every other rule asks whether something was PRESERVED, and
// a switcher that does nothing preserves everything perfectly. Without CR-1 a
// harness of a hundred iterations over a no-op is a hundred greens.
//
// Three kinds, and the difference between them is the difference between two
// bugs an operator has to fix differently:
//
//   - missing      the account block is not there after the operation;
//   - unswitched   it is there, and it is the block that was there before --
//                  nothing happened;
//   - mistargeted  it is there, and it is not the account that was requested --
//                  something happened, to the wrong account.
//
// Precedence is pinned by the rows below rather than described in prose. An
// absent block yields exactly ONE finding: unswitched and mistargeted would be
// noise about a block that is not there. A block that is present yields each of
// the other two independently, because they answer different questions and a
// damaged verdict names every finding, not the first -- a no-op switcher run
// while account B was requested is BOTH "nothing happened" and "the account is
// not B", and an operator reading only the first would not learn the second.
//
// Equality is canonical throughout (equalJSON), never byte-level. Any real
// switcher re-encodes what it writes, so a byte comparison would report a
// correct switch as a change and -- worse for this rule -- would report a no-op
// that re-indented the file as a successful switch. Two rows exist purely to
// hold that line: one where a re-encoded no-op must still read as unswitched,
// and one where a re-encoded correct switch must still read as healthy.
//
// # Why every fixture below is damaged in exactly one way
//
// Compare is built up rule by rule: this sub-task adds CR-1, and 2.3, 2.4 and
// 2.5 add CR-2/CR-3, CR-4 and CR-5/CR-6 to the same function. A fixture that
// happened to violate a rule that does not exist yet would pass today and start
// failing the moment that rule lands, and a test that quietly breaks a later
// sub-task is worse than no test.
//
// So every pair here is clean under all six: the same top-level key set, an
// identical organizationUuid, and an identical mcpOAuth carrying one authorized
// entry and one registered-but-never-authorized entry (accessToken "", and no
// refreshToken, expiresAt or scope at all -- the shape testdata/README.md
// records for three of the seven real servers, which is health and not damage).
// compareRequireOnlyTheAccountDiffers re-checks that mechanically on every row,
// so the promise is enforced rather than remembered.
//
// The two rows where the account block is absent are the unavoidable exception:
// a missing top-level key is also a CR-2 violation by construction, and there
// is no way to test "the account block is gone" without the key set changing.
// That is why every violating row asserts on the CR-1 findings SPECIFICALLY --
// filtered by rule, compared as a set -- and never on the total number of
// findings, which later rules are expected to grow.
//
// Widths are deliberately not asserted. What CR-1 judges is a whole JSON object
// rather than a single string value, and no requirement says what the character
// count of a block should be; pinning a number nobody specified would be this
// test inventing a contract for the implementer to guess at. Rule, path and
// kind are the contract, and they are pinned exactly.

// compareAccountPath is where the account block lives, and the path every CR-1
// finding names.
const compareAccountPath = "claudeAiOauth"

// The three accounts. Each is a distinct account in the sense that matters to
// this rule -- canonically different from the other two -- and none of the
// values is token-shaped: they are readable placeholders, because nothing that
// could be mistaken for a credential is written into this repository.
const (
	compareAccountAlfa = `{
    "accessToken": "account-alfa-access-placeholder",
    "refreshToken": "account-alfa-refresh-placeholder",
    "expiresAt": 1816536000000,
    "scopes": ["user:inference", "user:profile"],
    "subscriptionType": "max"
  }`

	compareAccountBravo = `{
    "accessToken": "account-bravo-access-placeholder",
    "refreshToken": "account-bravo-refresh-placeholder",
    "expiresAt": 1816536000001,
    "scopes": ["user:inference", "user:profile"],
    "subscriptionType": "pro"
  }`

	compareAccountCharlie = `{
    "accessToken": "account-charlie-access-placeholder",
    "refreshToken": "account-charlie-refresh-placeholder",
    "expiresAt": 1816536000002,
    "scopes": ["user:inference", "user:profile"],
    "subscriptionType": "max"
  }`
)

// The same two accounts as a program would actually write them back: keys in
// whatever order the writer's map produced, no indentation. Canonically these
// are compareAccountAlfa and compareAccountBravo; byte-wise they share almost
// nothing with them.
//
// The scopes arrays keep their element order, and that is not laziness. An
// array's order is part of its value -- canonical() decodes it to a slice --
// so reordering the elements would make these different accounts and the rows
// using them would be asserting something else entirely.
const (
	compareAccountAlfaReencoded = `{"subscriptionType":"max","scopes":["user:inference","user:profile"],` +
		`"expiresAt":1816536000000,"refreshToken":"account-alfa-refresh-placeholder",` +
		`"accessToken":"account-alfa-access-placeholder"}`

	compareAccountBravoReencoded = `{"subscriptionType":"pro","scopes":["user:inference","user:profile"],` +
		`"expiresAt":1816536000001,"refreshToken":"account-bravo-refresh-placeholder",` +
		`"accessToken":"account-bravo-access-placeholder"}`
)

// compareMCPBlock is the part of the document CR-1 must not touch, and it is
// realistic on purpose: one authorized entry with the full field set, and one
// entry that is registered but was never authorized -- accessToken present and
// empty, with refreshToken, expiresAt and scope absent entirely.
//
// That second entry is shape-identical to a row of I-1's damage table, and it
// is exactly the state three of the seven servers on the real file are in. It
// sits here so that no CR-1 fixture is quietly resting on a document a later
// rule would have to call damaged.
const compareMCPBlock = `{
    "example-alpha-search": {
      "serverName": "example-alpha-search",
      "accessToken": "mcp-alpha-access-placeholder",
      "refreshToken": "mcp-alpha-refresh-placeholder",
      "expiresAt": 1816536000000,
      "scope": "offline_access dataset_read"
    },
    "example-bravo-registry": {
      "serverName": "example-bravo-registry",
      "clientId": "client-identifier-0001",
      "redirectUri": "http://localhost:44551/callback",
      "accessToken": ""
    }
  }`

// compareOrganizationUUID is the third top-level key. One constant, shared by
// both sides of every pair, so CR-3 has nothing to say about any fixture here.
const compareOrganizationUUID = "0d4f1c62-8e2a-4b31-9a77-3c5be0d1f284"

// compareDocumentWithAccount builds a whole credential document around one
// account block: the three top-level keys the real file carries, in the shape
// testdata/README.md records.
func compareDocumentWithAccount(account string) string {
	return `{
  "claudeAiOauth": ` + account + `,
  "mcpOAuth": ` + compareMCPBlock + `,
  "organizationUuid": "` + compareOrganizationUUID + `"
}`
}

// compareDocumentWithoutAccount is the same document with the account block
// gone -- what a switcher that wrote a partial file leaves behind, and the only
// way to state "the block is absent" as an input.
const compareDocumentWithoutAccount = `{
  "mcpOAuth": ` + compareMCPBlock + `,
  "organizationUuid": "` + compareOrganizationUUID + `"
}`

// compareFindingIdentity is a finding stripped to what CR-1's contract fixes:
// which rule saw it, where, and what shape the damage took.
//
// Comparing identities rather than whole Findings is what keeps this table
// honest in both directions. It is strict about everything the requirements
// state -- a row asserting "reports a finding" pins the KIND, so an
// implementation that answered one wrong finding for every input fails here --
// and silent about the two widths, which no requirement fixes for a whole
// block.
type compareFindingIdentity struct {
	rule string
	path string
	kind string
}

// compareAccountCase is one before/after pair, the account that was requested,
// and the CR-1 findings it must produce.
//
// An empty want means the pair is compliant, and a compliant row is asserted
// with Healthy() -- the strong form, which says no rule found anything at all.
// That is safe here precisely because the fixtures are clean under all six
// rules; it is also the assertion that would catch a comparator reporting
// damage on everything, which otherwise satisfies every violating row in the
// table.
type compareAccountCase struct {
	name   string
	before string
	after  string
	target string
	want   []compareFindingIdentity
	why    string
}

var compareAccountCases = []compareAccountCase{
	{
		name:   "nothing-happened-while-another-account-was-requested",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountAlfa),
		target: compareAccountBravo,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "mistargeted"},
			{rule: "CR-1", path: compareAccountPath, kind: "unswitched"},
		},
		why: "R2.1, and the reason CR-1 exists: this document is byte-identical on both sides, so every other rule in the story reports it as perfectly healthy. Both kinds are reported because both are true and they are different facts -- nothing happened, and the account is not the one that was asked for",
	},
	{
		name:   "nothing-happened-while-the-same-account-was-requested",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountAlfa),
		target: compareAccountAlfa,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "unswitched"},
		},
		why: "R2.1 on its own, with R2.4's other half: the block still equals the one before it, so the operation did nothing and unswitched is reported -- but it does equal the requested account, so mistargeted is not. An implementation that only compared against the target answers healthy here",
	},
	{
		name:   "nothing-happened-but-the-writer-re-encoded-the-block",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountAlfaReencoded),
		target: compareAccountBravo,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "mistargeted"},
			{rule: "CR-1", path: compareAccountPath, kind: "unswitched"},
		},
		why: "R2.1 through canonical equality. The after block is the same account written with its keys in another order and no indentation, which is what any real writer produces. A bytes.Equal comparison calls this a change and lets the no-op through -- the exact false negative the gate cannot afford",
	},
	{
		name:   "switched-to-an-account-nobody-requested",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountBravo),
		target: compareAccountCharlie,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "mistargeted"},
		},
		why: "R2.2: something happened, to the wrong account. Only mistargeted, because the block did change -- an implementation that reported unswitched too would be saying the operation did nothing, which is the opposite diagnosis and the wrong thing to hand an operator",
	},
	{
		name:   "the-account-block-is-gone-after-the-operation",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithoutAccount,
		target: compareAccountBravo,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "missing"},
		},
		why: "R2.3, and the precedence clause with it: exactly one CR-1 finding. The absent block is neither equal to the one before it nor equal to the target, so an implementation that ran the other two comparisons unconditionally reports three findings about a block that is not there",
	},
	{
		name:   "the-account-block-is-absent-from-both-documents",
		before: compareDocumentWithoutAccount,
		after:  compareDocumentWithoutAccount,
		target: compareAccountBravo,
		want: []compareFindingIdentity{
			{rule: "CR-1", path: compareAccountPath, kind: "missing"},
		},
		why: "R2.3 where there was nothing to lose. Still exactly one finding: unswitched asks whether the block equals the one before it, and equality against a block that was never there is not a question with an answer -- an implementation that treated 'absent equals absent' as unchanged reports two",
	},
	{
		name:   "switched-to-the-requested-account",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountBravo),
		target: compareAccountBravo,
		want:   nil,
		why:    "R2.4: the block after the operation is the requested account and differs from the previous one, so CR-1 has nothing to report. Asserted through Healthy(), which also rules out the comparator that reports damage on everything -- that one passes every violating row above",
	},
	{
		name:   "switched-to-the-requested-account-written-another-way",
		before: compareDocumentWithAccount(compareAccountAlfa),
		after:  compareDocumentWithAccount(compareAccountBravoReencoded),
		target: compareAccountBravo,
		want:   nil,
		why:    "R2.4 through canonical equality, from the other side. The switcher wrote the requested account with reordered keys and no indentation, exactly as Go would re-encode it; under a byte comparison this correct switch is a mistargeted finding, and an alarm that fires on correct behaviour is one nobody can act on",
	},
}

// TestCompareJudgesTheAccountBlockAgainstBeforeAndTarget pins CR-1: whether the
// account block after the operation is the one that was requested (R2.1, R2.2,
// R2.3, R2.4).
//
// Each row is judged on the CR-1 findings alone, compared as a complete set --
// not on their number, and not on the report's total, which 2.3, 2.4 and 2.5
// will grow. "Reports a finding" is never asserted as "reported something": the
// kind is pinned on every row, because a comparator that answered one wrong
// finding for every input would satisfy a non-emptiness check and diagnose
// nothing.
func TestCompareJudgesTheAccountBlockAgainstBeforeAndTarget(t *testing.T) {
	for _, tc := range compareAccountCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before", tc.before)
			after := compareParseFixture(t, "after", tc.after)

			// The fixture's own guarantee, checked rather than promised: the
			// account block is the only thing that differs. Without this a row
			// could quietly start violating CR-2, CR-3 or CR-4 as those rules
			// land and fail for a reason that has nothing to do with CR-1.
			compareRequireOnlyTheAccountDiffers(t, before, after)

			report := Compare(before, after, json.RawMessage(tc.target))

			if len(tc.want) == 0 {
				if !report.Healthy() {
					t.Fatalf("Compare reports damage on a pair that is compliant under every rule this "+
						"story defines. %s\n--- report ---\n%s", tc.why, report.String())
				}

				return
			}

			got := compareFindingIdentitiesFor(report, "CR-1")

			if !slices.Equal(got, tc.want) {
				t.Errorf("Compare reported the CR-1 findings [%s], want exactly [%s]. %s\n"+
					"--- whole report ---\n%s",
					compareFormatIdentities(got), compareFormatIdentities(tc.want), tc.why, report.String())
			}

			// Belt and braces, and not redundant: a report can carry the right
			// CR-1 findings and still answer Healthy() if Healthy() were ever
			// written to judge findings rather than count them. Healthy() is
			// what the harness turns into a pass or a fail, so a damaged pair
			// that reads healthy is the whole gate turning green.
			if report.Healthy() {
				t.Errorf("Compare reports the pair as Healthy() while CR-1 found [%s]. %s",
					compareFormatIdentities(got), tc.why)
			}
		})
	}
}

// TestCompareLeavesItsInputsUntouched pins the part of C3's contract that is
// easy to lose and invisible when it breaks: Compare is pure.
//
// The harness calls Compare inside a loop of a hundred iterations and keeps
// reading the documents afterwards -- the "after" of one iteration is the
// "before" of the next. A Compare that normalised a block in place, or sorted
// something it was handed, would corrupt the next iteration's input and produce
// a finding about damage it caused itself. Documents are maps and the target is
// a byte slice, so nothing in the signature prevents it; only this does.
func TestCompareLeavesItsInputsUntouched(t *testing.T) {
	before := compareParseFixture(t, "before", compareDocumentWithAccount(compareAccountAlfa))
	after := compareParseFixture(t, "after", compareDocumentWithAccount(compareAccountBravo))
	target := []byte(compareAccountCharlie)

	beforeSnapshot := compareSnapshot(before)
	afterSnapshot := compareSnapshot(after)
	targetSnapshot := string(target)

	_ = Compare(before, after, json.RawMessage(target))

	compareRequireDocumentUnchanged(t, "before", beforeSnapshot, before)
	compareRequireDocumentUnchanged(t, "after", afterSnapshot, after)

	if string(target) != targetSnapshot {
		t.Errorf("Compare wrote into the %d-byte target block it was handed. The caller owns those "+
			"bytes -- the harness reuses the same account for every iteration -- and the contents "+
			"are withheld from this message because a target block is an account's credentials (I-9)",
			len(target))
	}
}

// ---------------------------------------------------------------------------
// R6.2 against the real comparator
// ---------------------------------------------------------------------------

// compareSentinelTargetAccount is the account the sentinel comparison requests:
// a third value, different from both sides of the pair, so the rendering has a
// value it could leak from the ARGUMENT as well as from the documents. It is
// built like the other sentinels -- distinct head word, distinct tail word, no
// hyphen-free run as long as compareTraceWindow.
const compareSentinelTargetAccount = "india-target-value-that-no-report-may-echo-india"

// compareSentinelTarget is that value in the shape Compare expects a target in:
// an account block, not a whole document.
const compareSentinelTarget = `{
  "accessToken": "` + compareSentinelTargetAccount + `",
  "expiresAt": 1816536000002
}`

// TestCompareRendersNoValueFromEitherDocumentOrTheTarget pins R6.2 against the
// thing that will actually produce findings in production.
//
// TestReportRendersNoValueFromEitherDocument makes the same claim about
// findings built by hand, which was the only way to make it before Compare
// existed. The difference now is worth a second test: those findings were
// written by this file, and a rule that put a value into a Finding would never
// have been caught by them. Here the findings come from Compare itself, over
// documents whose every string is a sentinel, and the claim is end to end --
// nothing that entered the comparator comes out of the rendering.
//
// Deliberately independent of which rules exist. The pair is damaged under CR-1
// alone -- the account block differs from the requested one -- so the report is
// non-empty today, and 2.3, 2.4 and 2.5 can only add findings to it. Nothing
// here counts findings, so none of those sub-tasks needs to touch this test.
//
// No message below prints a sentinel or any fragment of one: a failure message
// that quoted the leak would be the second copy of it, in whatever log recorded
// the run.
func TestCompareRendersNoValueFromEitherDocumentOrTheTarget(t *testing.T) {
	before := compareParseFixture(t, "before", compareSentinelBefore)
	after := compareParseFixture(t, "after", compareSentinelAfter)
	target := json.RawMessage(compareSentinelTarget)

	report := Compare(before, after, target)

	// Non-vacuity first. Every assertion below is of the form "the rendering
	// does not contain X", and an empty rendering satisfies all of them --
	// which is how a leak test passes while testing nothing.
	if report.Healthy() {
		t.Fatal("Compare reports the sentinel pair as healthy. The account block after the operation " +
			"is neither the block before it nor the requested one, so CR-1 alone must report it; " +
			"a healthy verdict here means the leak assertions below are checking an empty report")
	}

	rendered := report.String()

	if strings.TrimSpace(rendered) == "" {
		t.Fatal("String() rendered nothing for a report Compare filled with findings")
	}

	if !strings.Contains(rendered, "CR-1") || !strings.Contains(rendered, compareAccountPath) {
		t.Errorf("the rendering does not name CR-1 at %s (R6.1). What a report must carry is exactly "+
			"the metadata -- the rule and the path -- and it is safe to print precisely because it "+
			"is not the value", compareAccountPath)
	}

	// Every string that entered the comparator: both documents and the target
	// block. Collected rather than listed, so a fixture that grows a field
	// cannot quietly fall out of the claim.
	values := map[string]string{}
	compareCollectStringValues(t, values, "before", before)
	compareCollectStringValues(t, values, "after", after)
	compareCollectTargetStringValues(t, values, "target", target)

	if _, ok := values["target.accessToken"]; !ok {
		t.Fatal("the target block contributed no string value at target.accessToken, so the argument " +
			"side of this test is checking nothing; the mistake is in this test file")
	}

	for _, path := range slices.Sorted(maps.Keys(values)) {
		value := values[path]

		if value == "" {
			// The emptied refreshToken: no content to leak, and every string
			// contains the empty one.
			continue
		}

		if len(value) < compareTraceWindow*2 {
			t.Fatalf("the value at %s is only %d characters long, which is too short to tell a leak "+
				"apart from a coincidence; the fixture, not the comparator, is the mistake here",
				path, len(value))
		}

		compareRequireNoTraceOf(t, path, value, rendered)
	}
}

// ---------------------------------------------------------------------------
// Helpers for the CR-1 table
// ---------------------------------------------------------------------------

// compareParseFixture parses a fixture and fails the test if it will not parse.
//
// A fixture that does not parse is a mistake in this file, and the message says
// so: reading it as a failure of the code under test would send whoever hit it
// looking in the wrong place. Parse's own error carries no byte of the input
// (I-9), so forwarding it is safe.
func compareParseFixture(t *testing.T, label, raw string) Document {
	t.Helper()

	doc, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parsing the %d-byte %s fixture failed: %v. The fixture, not the code under test, "+
			"is the mistake here", len(raw), label, err)
	}

	return doc
}

// compareRequireOnlyTheAccountDiffers fails when a CR-1 fixture pair differs
// anywhere except the account block.
//
// This is the guard that keeps this table from breaking sub-tasks 2.3 to 2.5.
// Every row here is meant to be clean under CR-2, CR-3, CR-4, CR-5 and CR-6,
// and "meant to be" is not a property -- so it is checked: the same top-level
// keys on both sides once the account block is set aside, and every one of them
// canonically unchanged.
//
// The account key is excluded rather than compared because two rows delete it
// on purpose, and a missing top-level key is a CR-2 violation by construction:
// there is no way to state "the account block is gone" without the key set
// changing. That is exactly why the violating rows assert on CR-1 findings
// specifically and never on the report's total.
//
// Failures name keys and widths only, never a value.
func compareRequireOnlyTheAccountDiffers(t *testing.T, before, after Document) {
	t.Helper()

	isAccount := func(key string) bool { return key == compareAccountPath }

	beforeKeys := slices.DeleteFunc(before.Keys(), isAccount)
	afterKeys := slices.DeleteFunc(after.Keys(), isAccount)

	if !slices.Equal(beforeKeys, afterKeys) {
		t.Fatalf("the fixture's top-level keys differ outside the account block: before carries %v and "+
			"after carries %v. Every pair in this table must be clean under every rule except CR-1, "+
			"or the row starts failing when CR-2 lands. The fixture is the mistake here",
			beforeKeys, afterKeys)
	}

	for _, key := range beforeKeys {
		beforeValue, ok := before.Get(key)
		if !ok {
			t.Fatalf("Keys() reports %q on the before fixture but Get(%q) says it is absent", key, key)
		}

		afterValue, ok := after.Get(key)
		if !ok {
			t.Fatalf("Keys() reports %q on the after fixture but Get(%q) says it is absent", key, key)
		}

		if !equalJSON(beforeValue, afterValue) {
			t.Fatalf("the fixture's %q differs between before (%d bytes) and after (%d bytes). Only the "+
				"account block may differ in this table; a change here is damage under CR-3 or CR-4 "+
				"and would make the row fail for the wrong reason. The fixture is the mistake here",
				key, len(beforeValue), len(afterValue))
		}
	}
}

// compareFindingIdentitiesFor returns the rule, path and kind of every finding
// a report holds for one rule, in an order this file fixes.
//
// Filtering by rule is what lets a row assert a complete set without asserting
// a total: the two absent-account rows will also produce a CR-2 finding once
// 2.3 lands, and that is correct behaviour rather than a regression.
//
// The sort is here so that a row does not depend on the order the
// implementation happens to append its findings in. Report.String has its own
// ordering requirement (R6.3) and its own test; the order of the Findings slice
// is not part of CR-1's contract, and pinning it here would invent one.
func compareFindingIdentitiesFor(report Report, rule string) []compareFindingIdentity {
	var out []compareFindingIdentity

	for _, finding := range report.Findings {
		if finding.Rule != rule {
			continue
		}

		out = append(out, compareFindingIdentity{
			rule: finding.Rule,
			path: finding.Path,
			kind: finding.Kind,
		})
	}

	slices.SortFunc(out, func(a, b compareFindingIdentity) int {
		if a.kind != b.kind {
			return strings.Compare(a.kind, b.kind)
		}

		return strings.Compare(a.path, b.path)
	})

	return out
}

// compareFormatIdentities renders a set of finding identities for a failure
// message. Rules, paths and kinds only -- all three are written by this package
// and none of them is ever built from a value.
func compareFormatIdentities(identities []compareFindingIdentity) string {
	if len(identities) == 0 {
		return "no CR-1 findings"
	}

	parts := make([]string, 0, len(identities))
	for _, identity := range identities {
		parts = append(parts, identity.rule+" "+identity.path+" "+identity.kind)
	}

	return strings.Join(parts, "; ")
}

// compareSnapshot records a document's raw bytes, key by key, so a later
// comparison can tell whether anything moved.
func compareSnapshot(doc Document) map[string]string {
	out := make(map[string]string, len(doc))

	for key, raw := range doc {
		// string(raw) copies, which is the whole point: the snapshot must not
		// alias the bytes it is meant to detect a change in.
		out[key] = string(raw)
	}

	return out
}

// compareRequireDocumentUnchanged fails when a document differs from a snapshot
// taken of it earlier.
//
// Every message reports key names and byte counts. The values here are
// constants of this file, but the discipline is the point: this helper is the
// kind a later test reaches for with a real fixture, and a helper that printed
// values would carry that habit into it.
func compareRequireDocumentUnchanged(t *testing.T, label string, snapshot map[string]string, doc Document) {
	t.Helper()

	for _, key := range doc.Keys() {
		raw, ok := doc.Get(key)
		if !ok {
			t.Fatalf("Keys() reports %q on the %s document but Get(%q) says it is absent", key, label, key)
		}

		was, existed := snapshot[key]
		if !existed {
			t.Errorf("Compare added the top-level key %q to the %s document (%d bytes). It compares "+
				"documents; it does not write to them", key, label, len(raw))

			continue
		}

		if string(raw) != was {
			t.Errorf("Compare rewrote %q in the %s document: %d bytes before the call, %d after. The "+
				"harness feeds one iteration's after document into the next as its before, so a "+
				"comparator that normalises in place corrupts the input it is about to judge",
				key, label, len(was), len(raw))
		}
	}

	for key := range snapshot {
		if _, ok := doc.Get(key); !ok {
			t.Errorf("Compare deleted the top-level key %q from the %s document", key, label)
		}
	}
}

// compareCollectTargetStringValues records every string leaf of a target
// account block, the way compareCollectStringValues does for a document.
//
// The target needs its own collector because it is a bare JSON value rather
// than a document, and it needs collecting at all because it is a credential
// the comparator was handed directly: a rule that reported "expected the
// requested account" by printing it would leak a value that never appeared in
// either file.
func compareCollectTargetStringValues(t *testing.T, into map[string]string, prefix string, raw json.RawMessage) {
	t.Helper()

	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("the %d-byte target fixture is not valid JSON: %v. The fixture, not the code under "+
			"test, is the mistake here", len(raw), err)
	}

	compareWalkStrings(into, prefix, value)
}

// ---------------------------------------------------------------------------
// CR-2 and CR-3: every other top-level key survives (R3.1, R3.2, R3.3, R3.4)
// ---------------------------------------------------------------------------
//
// Two rules, one table, because they are two halves of one question -- did the
// file come back with the same keys, holding the same values -- and a fixture
// that answers one of them almost always has something to say about the other.
//
//	CR-2  every top-level key, claudeAiOauth and mcpOAuth included:
//	      present before and absent after  -> missing, at the key's own name
//	      absent before and present after  -> added,   at the key's own name
//
//	CR-3  every top-level key EXCEPT claudeAiOauth and mcpOAuth:
//	      present on both sides and canonically different -> changed
//
// # No allowlist, which is the whole of R3.4
//
// The rule this table exists to defend is that an unmodelled key is treated
// exactly like a known one. Every row that damages organizationUuid has a twin
// that damages a key this project has never seen -- compareUnmodelledPath below
// -- and the twin is not decoration: an implementation that walked a fixed list
// of three known keys, or that decoded the document into a struct, passes every
// organizationUuid row here and fails every twin. That implementation is also
// precisely I-1's damage, since the allowlist is what lets the NEXT unknown key
// disappear in silence.
//
// # The two exclusions, and why only CR-3 has them
//
// claudeAiOauth is excluded from CR-3 because CR-1 already judges it, against
// the requested account rather than against its previous value -- a correct
// switch changes that block on purpose, and a CR-3 that judged it would report
// every successful switch as damage. mcpOAuth is excluded because CR-4 judges
// it entry by entry, and a sanctioned renewal changes it without damaging it.
//
// Neither key is excluded from CR-2. That asymmetry is the point of two rows
// below -- an implementation that skipped both keys entirely would let the
// account block and the MCP block vanish without a word, which is exactly the
// file a whole-file write leaves behind.
//
// # Filtering, and the overlaps that are correct
//
// Every row asserts on the CR-2 and CR-3 findings SPECIFICALLY: filtered by
// rule, compared as a complete set, never as a total. Two rows produce findings
// under rules this sub-task does not own and must not be "fixed":
//
//   - the row that loses claudeAiOauth is also CR-1 missing, because there is
//     no way to state "the account block is gone" without the key set changing;
//   - the row that loses mcpOAuth is also CR-4 damage once 2.4 lands, for the
//     same reason.
//
// The design's error-handling strategy is that a damaged verdict names every
// finding rather than the first, so two rules answering their own questions
// about one piece of damage is the specified behaviour and not a duplicate.
//
// # Fixtures stay clean under the rules that do not exist yet
//
// Every pair here switches the account from alfa to bravo with bravo requested,
// so CR-1 is silent by construction rather than by luck, and every pair carries
// the mixed MCP block unchanged -- same servers, same field sets, no non-empty
// string blanked, no refresh token lost -- so CR-4, CR-5 and CR-6 will have
// nothing to say about it when they land. compareRequireOnlyTheseKeysDiffer
// checks that mechanically on every row from the row's own declaration of what
// it damages, so the promise is enforced rather than remembered, in both
// directions: a key the row claims to damage must really differ, and every key
// it does not claim must really be untouched.
//
// # Widths: the zeroes are pinned, the counts are not
//
// A finding carries the character count of the value on each side (R6.1), and
// what the design fixes for these two rules is which side has nothing to
// measure: a lost key reports a count before and zero after, a gained key zero
// before and a count after, a changed key a count on both. Those zeroes are
// asserted, because a rule that reported a width for a value that is not there
// invented it.
//
// The counts themselves are deliberately left free. A top-level value can be an
// object, where the only character count that exists is that of its raw JSON
// text, or a string, where the raw text and the decoded value differ by the
// quotes; no requirement chooses between them for these rules, and pinning a
// number nobody specified would be this test inventing a contract for the
// implementer to guess at.

// The top-level keys this table judges.
//
// compareAccountPath, declared with the CR-1 table above, is the fourth and is
// reused rather than restated -- one constant per key name, so a path this test
// asserts and a path the comparator reports can never drift apart.
const (
	// compareMCPPath is where the MCP block lives. It is excluded from CR-3
	// (CR-4 judges it) and NOT from CR-2: mcpOAuth vanishing is I-1's headline
	// damage and the reason this story exists.
	compareMCPPath = "mcpOAuth"

	// compareOrganizationPath is the key CR-3 judges with nothing excluded.
	compareOrganizationPath = "organizationUuid"

	// compareUnmodelledPath is a top-level key this module has never heard of
	// and models nowhere -- no constant outside this table, no struct field, no
	// mention in the design. That is its entire job: R3.4 says the rules apply
	// to it unchanged, and a key the implementer could have thought about while
	// writing the rule would not test that.
	compareUnmodelledPath = "futureFeatureFlags"
)

// The organization identifier as raw JSON, on both sides of a pair that changes
// it. compareOrganizationUUID is the value every other fixture in this file
// carries, so a row that leaves the key alone leaves it at the same value the
// CR-1 table uses.
//
// Both are non-empty, and that matters for the changed row: a value that went
// to "" would be damage of a different shape, and the row would then be pinning
// a zero width that R3.3 does not ask for.
const (
	compareOrganizationRaw      = `"` + compareOrganizationUUID + `"`
	compareOrganizationRawOther = `"7c9a4d15-2f60-4e88-b3d2-5a1e7f04c9b6"`
)

// The unmodelled key's value, in three forms.
//
// It is an object rather than a scalar on purpose: only an object can be
// rewritten into different bytes that are the same value, which is what the
// re-encoded form below is for. Nothing in it is credential-shaped -- an
// unmodelled key is unmodelled precisely because nobody knows what a future
// release would put there, and inventing a token for it would put a
// token-shaped string in this repository for no gain.
const (
	compareUnmodelledRaw = `{
    "telemetry": false,
    "rolloutStage": "beta",
    "seenReleases": ["2026.4", "2026.5"]
  }`

	// The same value as a program would write it back: keys in whatever order
	// its own map produced, no indentation. Canonically identical to the form
	// above and byte-wise sharing almost nothing with it, so a CR-3 built on
	// bytes.Equal reports a finding here -- on a file that was merely
	// re-serialised, which every real writer does to every key it copies.
	compareUnmodelledRawReencoded = `{"seenReleases":["2026.4","2026.5"],` +
		`"rolloutStage":"beta","telemetry":false}`

	// A genuinely different value: one field moved on. Same field set, so the
	// difference is in a value and not in a shape, which is the change R3.3
	// describes.
	compareUnmodelledRawOther = `{
    "telemetry": false,
    "rolloutStage": "stable",
    "seenReleases": ["2026.4", "2026.5"]
  }`
)

// compareMCPBlockRenewed is compareMCPBlock after a sanctioned renewal: the
// authorized entry's accessToken, refreshToken and expiresAt all hold new
// non-empty values, its field set is untouched, and the registered-but-
// unauthorized entry is identical.
//
// It exists for one row, which is a claim about CR-3 rather than about MCP: the
// MCP block is excluded from CR-3, so a pair that differs here must produce no
// CR-3 finding even though a top-level key plainly changed value. A CR-3 that
// forgot the exclusion reports this correct renewal as damage, and 2.5 would
// then have to weaken a rule to get its own tests green.
const compareMCPBlockRenewed = `{
    "example-alpha-search": {
      "serverName": "example-alpha-search",
      "accessToken": "mcp-alpha-access-renewed-placeholder",
      "refreshToken": "mcp-alpha-refresh-renewed-placeholder",
      "expiresAt": 1816539600000,
      "scope": "offline_access dataset_read"
    },
    "example-bravo-registry": {
      "serverName": "example-bravo-registry",
      "clientId": "client-identifier-0001",
      "redirectUri": "http://localhost:44551/callback",
      "accessToken": ""
    }
  }`

// compareKeyDoc is one side of a pair described by the top-level keys it
// carries: for each, the raw JSON text of its value, or the empty string for a
// key this side does not carry at all.
//
// compareDocumentWithAccount cannot express these fixtures -- it always writes
// the same three keys -- and absence is the input half of both R3.1 and R3.2,
// so it has to be sayable. The empty string is that statement, and it is
// unambiguous because "" is not valid JSON for any value: a key written as the
// null literal would be `null`, four bytes, which this builder emits like any
// other value.
type compareKeyDoc struct {
	account      string
	mcp          string
	organization string
	unmodelled   string
}

// json renders the side as a credential file's top level.
//
// The keys are written in a fixed order, which is not the order any of them
// need be read in: Document is a map and equalJSON is canonical, so the order
// is for whoever reads this file.
func (d compareKeyDoc) json() string {
	pairs := []struct{ key, raw string }{
		{compareAccountPath, d.account},
		{compareMCPPath, d.mcp},
		{compareOrganizationPath, d.organization},
		{compareUnmodelledPath, d.unmodelled},
	}

	written := make([]string, 0, len(pairs))

	for _, pair := range pairs {
		if pair.raw == "" {
			continue
		}

		written = append(written, `  "`+pair.key+`": `+pair.raw)
	}

	return "{\n" + strings.Join(written, ",\n") + "\n}"
}

// compareWidthShape is what a row claims about a finding's two widths, and it
// is deliberately a shape rather than a pair of numbers. See the section
// comment: which side has nothing to measure is fixed by the design, the counts
// are not.
type compareWidthShape int

const (
	// compareWidthFree pins nothing.
	compareWidthFree compareWidthShape = iota

	// compareWidthLost is a value that was there and is not: a count before,
	// zero after.
	compareWidthLost

	// compareWidthGained is the mirror: zero before, a count after.
	compareWidthGained

	// compareWidthKept is a value that is on both sides and differs, so both
	// counts are of something real.
	compareWidthKept
)

// compareKeyFinding is one finding a row expects, stripped to what R3.1 to R3.4
// and the design fix: which rule saw it, which key it names, what shape the
// damage took, and which of its widths must be zero.
//
// The path is a bare key name for both rules. A report that named
// "top-level.organizationUuid", or the rule that found it, would not be naming
// the key the requirement says to name.
type compareKeyFinding struct {
	rule  string
	path  string
	kind  string
	width compareWidthShape
}

// compareKeyCase is one before/after pair and the CR-2 and CR-3 findings it
// must produce.
type compareKeyCase struct {
	name   string
	before compareKeyDoc
	after  compareKeyDoc

	// touched names the top-level keys this row deliberately damages. Every
	// other key must be present on both sides and canonically unchanged, and
	// every key named here must genuinely differ -- both halves are checked, so
	// the declaration cannot quietly become a comment.
	//
	// compareAccountPath appears on every row: the pair switches accounts,
	// which is the healthy background that keeps CR-1 silent.
	touched []string

	// want is the complete set of CR-2 and CR-3 findings, in any order. Nil
	// means neither rule may say anything about this pair.
	want []compareKeyFinding

	// requireHealthy additionally demands that NO rule found anything. It is
	// set on the one row that is clean under all six, and it is what catches
	// the comparator that reports damage on every input -- that one satisfies
	// every violating row in this table.
	requireHealthy bool

	why string
}

// compareKeyPairBefore is the shape every row starts from: the three keys the
// real file carries, plus one this module has never heard of.
var compareKeyPairBefore = compareKeyDoc{
	account:      compareAccountAlfa,
	mcp:          compareMCPBlock,
	organization: compareOrganizationRaw,
	unmodelled:   compareUnmodelledRaw,
}

// compareKeyPairAfter is that document after a switch that went right: the
// account is now the requested one and nothing else moved. Rows damage a copy
// of it, so what a row changes is the whole of what it tests.
var compareKeyPairAfter = compareKeyDoc{
	account:      compareAccountBravo,
	mcp:          compareMCPBlock,
	organization: compareOrganizationRaw,
	unmodelled:   compareUnmodelledRaw,
}

// compareKeyDamaged returns the healthy after-document with one field replaced,
// so each row below reads as the single edit it is.
func compareKeyDamaged(edit func(*compareKeyDoc)) compareKeyDoc {
	doc := compareKeyPairAfter
	edit(&doc)

	return doc
}

var compareKeyCases = []compareKeyCase{
	{
		name:   "the-organization-identifier-is-gone-after-the-operation",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.organization = ""
		}),
		touched: []string{compareAccountPath, compareOrganizationPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareOrganizationPath, kind: "missing", width: compareWidthLost},
		},
		why: "R3.1 on a key the module knows. Exactly one finding: the key is not on both sides, so CR-3 has no two values to compare and must stay silent -- an implementation that reported a change as well would be describing a value that is not there",
	},
	{
		name:   "an-unmodelled-key-is-gone-after-the-operation",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.unmodelled = ""
		}),
		touched: []string{compareAccountPath, compareUnmodelledPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareUnmodelledPath, kind: "missing", width: compareWidthLost},
		},
		why: "R3.1 through R3.4: the same loss on a key nothing in this module models. This is the row an allowlist fails and the row a struct-based comparator fails, and it is the one that matters most -- the key that disappears in production is by definition the one nobody thought to list",
	},
	{
		name:   "the-mcp-block-is-gone-after-the-operation",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.mcp = ""
		}),
		touched: []string{compareAccountPath, compareMCPPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareMCPPath, kind: "missing", width: compareWidthLost},
		},
		why: "R3.1 on the key CR-3 excludes. The exclusion belongs to CR-3 alone -- CR-4 judges the block's contents, and a block that is not there has no contents to judge -- so a CR-2 that skipped mcpOAuth would let I-1's headline damage through without a word. CR-4 will report this pair as well once it lands, which is why this row is judged on CR-2 and CR-3 only",
	},
	{
		name:   "the-account-block-is-gone-after-the-operation",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.account = ""
		}),
		touched: []string{compareAccountPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareAccountPath, kind: "missing", width: compareWidthLost},
		},
		why: "R3.1 on the other excluded key. CR-1 reports this pair too, and that overlap is the design's own answer to two rules asking different questions -- 'the switch did not happen' and 'the file lost a key'. Judged on CR-2 and CR-3 only, so CR-1's finding neither satisfies nor breaks the row; CR-3 must stay silent because claudeAiOauth is outside it",
	},
	{
		name: "a-key-appeared-that-was-not-there-before",
		before: compareKeyDoc{
			account:      compareAccountAlfa,
			mcp:          compareMCPBlock,
			unmodelled:   compareUnmodelledRaw,
			organization: "",
		},
		after:   compareKeyPairAfter,
		touched: []string{compareAccountPath, compareOrganizationPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareOrganizationPath, kind: "added", width: compareWidthGained},
		},
		why: "R3.2. A key the operation invented is damage even though nothing was lost: the switcher wrote a file the one before it did not describe, and the next operation will preserve whatever it made up. The width before must be zero -- there was no value to measure",
	},
	{
		name: "an-unmodelled-key-appeared-that-was-not-there-before",
		before: compareKeyDoc{
			account:      compareAccountAlfa,
			mcp:          compareMCPBlock,
			organization: compareOrganizationRaw,
			unmodelled:   "",
		},
		after:   compareKeyPairAfter,
		touched: []string{compareAccountPath, compareUnmodelledPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareUnmodelledPath, kind: "added", width: compareWidthGained},
		},
		why: "R3.2 through R3.4, and the direction an allowlist is likeliest to get wrong: a comparator that only walked the keys it knows never visits a key that exists on neither of its lists, so the appearance goes unreported",
	},
	{
		name:   "the-organization-identifier-changed-value",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.organization = compareOrganizationRawOther
		}),
		touched: []string{compareAccountPath, compareOrganizationPath},
		want: []compareKeyFinding{
			{rule: "CR-3", path: compareOrganizationPath, kind: "changed", width: compareWidthKept},
		},
		why: "R3.3. The key set is intact, so CR-2 must say nothing and CR-3 must say everything -- a comparator that only checked the key set calls this file healthy while it points at another organization. Both widths are of a value that exists, so neither may be zero",
	},
	{
		name:   "an-unmodelled-key-changed-value",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.unmodelled = compareUnmodelledRawOther
		}),
		touched: []string{compareAccountPath, compareUnmodelledPath},
		want: []compareKeyFinding{
			{rule: "CR-3", path: compareUnmodelledPath, kind: "changed", width: compareWidthKept},
		},
		why: "R3.3 through R3.4. CR-3's exclusions are two named keys and nothing else, so a key nobody modelled is judged like organizationUuid -- an implementation that inverted the test and only judged the keys it knows reports nothing here",
	},
	{
		name:   "the-writer-replaced-the-whole-file-with-the-account-block",
		before: compareKeyPairBefore,
		after: compareKeyDoc{
			account:      compareAccountBravo,
			mcp:          "",
			organization: "",
			unmodelled:   "",
		},
		touched: []string{compareAccountPath, compareMCPPath, compareOrganizationPath, compareUnmodelledPath},
		want: []compareKeyFinding{
			{rule: "CR-2", path: compareMCPPath, kind: "missing", width: compareWidthLost},
			{rule: "CR-2", path: compareOrganizationPath, kind: "missing", width: compareWidthLost},
			{rule: "CR-2", path: compareUnmodelledPath, kind: "missing", width: compareWidthLost},
		},
		why: "I-1's damage exactly as the design's wholeFile double produces it: the switch itself is perfect and everything around it is gone. Three findings, not one -- a report that stopped at the first loss would send an operator to fix one key and rerun a hundred-iteration harness to discover the next",
	},
	{
		name:   "the-writer-re-encoded-an-unmodelled-key-it-copied",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.unmodelled = compareUnmodelledRawReencoded
		}),
		touched: []string{compareAccountPath},
		want:    nil,
		why:     "R1.2 applied to CR-3: the unmodelled key came back with its object keys in another order and no indentation, which is what copying a value through any JSON writer does to it. Canonically it is the same value, so there is nothing to report -- and a CR-3 built on bytes.Equal fires on every correct implementation, which is an alarm nobody can act on. This row is green today and stays green only if the comparison is canonical",
	},
	{
		name:   "the-mcp-block-changed-because-a-token-was-renewed",
		before: compareKeyPairBefore,
		after: compareKeyDamaged(func(doc *compareKeyDoc) {
			doc.mcp = compareMCPBlockRenewed
		}),
		touched: []string{compareAccountPath, compareMCPPath},
		want:    nil,
		why:     "CR-3's second exclusion, stated as behaviour: a top-level key changed value and CR-3 must still say nothing, because CR-4 and CR-5 judge this block entry by entry and a sanctioned renewal is health. A CR-3 without the exclusion reports every renewal as damage. CR-2 is silent too -- the key set did not move",
	},
	{
		name:           "the-switch-touched-nothing-but-the-account-block",
		before:         compareKeyPairBefore,
		after:          compareKeyPairAfter,
		touched:        []string{compareAccountPath},
		want:           nil,
		requireHealthy: true,
		why:            "R3's healthy case: same keys, same values, only the account block moved and it moved to the account that was requested. Asserted through Healthy() rather than through an empty finding set, because this pair is clean under all six rules -- and that is the assertion that rules out the comparator which reports damage on everything, the one that satisfies every violating row above",
	},
}

// TestCompareReportsEveryTopLevelKeyLostGainedOrChanged pins CR-2 and CR-3: the
// top-level key set is preserved, and every key outside the account block and
// the MCP block keeps its value (R3.1, R3.2, R3.3, R3.4).
//
// Each row is judged on the CR-2 and CR-3 findings alone, compared as a
// complete set -- never on the report's total, which CR-1 already contributes
// to and CR-4 to CR-6 will grow. "Reports a finding naming that key" is pinned
// as rule, path and kind together: a comparator that answered one wrong finding
// for every input satisfies a non-emptiness check and diagnoses nothing.
func TestCompareReportsEveryTopLevelKeyLostGainedOrChanged(t *testing.T) {
	for _, tc := range compareKeyCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before", tc.before.json())
			after := compareParseFixture(t, "after", tc.after.json())

			// The row's own declaration, checked rather than trusted: what it
			// says it damages really differs, and everything else really does
			// not. Without this a row could drift into violating CR-4 or CR-5
			// and start failing, once those land, for a reason that has nothing
			// to do with the key it is about.
			compareRequireOnlyTheseKeysDiffer(t, before, after, tc.touched)

			report := Compare(before, after, json.RawMessage(compareAccountBravo))

			if tc.requireHealthy && !report.Healthy() {
				t.Fatalf("Compare reports damage on a pair that is compliant under every rule this "+
					"story defines. %s\n--- report ---\n%s", tc.why, report.String())
			}

			got := compareKeyFindingsOf(report)

			want := slices.Clone(tc.want)
			slices.SortFunc(want, compareKeyFindingOrder)

			// Fatal rather than an error: the width checks below read the two
			// lists in step, and comparing widths across findings that do not
			// describe the same damage would report a second failure that is
			// only an artefact of the first.
			if !compareKeyIdentitiesMatch(got, want) {
				t.Fatalf("Compare reported the CR-2 and CR-3 findings [%s], want exactly [%s]. %s\n"+
					"--- whole report ---\n%s",
					compareFormatKeyFindings(got), compareFormatKeyWants(want), tc.why, report.String())
			}

			for i, finding := range got {
				compareRequireWidthShape(t, finding, want[i].width)
			}

			// A report carrying findings must not answer Healthy(). Healthy()
			// is what the harness turns into a pass or a fail, so a damaged
			// pair that reads healthy is the whole gate turning green.
			if len(want) > 0 && report.Healthy() {
				t.Errorf("Compare reports the pair as Healthy() while CR-2 and CR-3 found [%s]. %s",
					compareFormatKeyFindings(got), tc.why)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers for the CR-2 and CR-3 table
// ---------------------------------------------------------------------------

// compareKeyRules are the two rules this table judges. Findings from any other
// rule are filtered out rather than counted: CR-1 reports on some of these
// pairs today and CR-4 to CR-6 will report on others, and both are correct.
var compareKeyRules = []string{"CR-2", "CR-3"}

// compareRequireOnlyTheseKeysDiffer fails when a fixture pair does not damage
// exactly the top-level keys the row declared.
//
// Both directions are checked, and the second is the one that keeps this table
// from breaking sub-tasks 2.4 and 2.5:
//
//   - a key the row named must genuinely differ, or the row is asserting a
//     finding about damage it never inflicted;
//   - every other key must be present on both sides and canonically unchanged,
//     so no row quietly carries damage under a rule that does not exist yet.
//
// Failures name keys and byte counts only, never a value.
func compareRequireOnlyTheseKeysDiffer(t *testing.T, before, after Document, touched []string) {
	t.Helper()

	for _, key := range touched {
		beforeValue, hadBefore := before.Get(key)
		afterValue, hasAfter := after.Get(key)

		if hadBefore && hasAfter && equalJSON(beforeValue, afterValue) {
			t.Fatalf("the row declares that it damages %q, but both sides carry the same value "+
				"(%d and %d bytes). A row that does not do what it says asserts nothing. The "+
				"fixture, not the code under test, is the mistake here",
				key, len(beforeValue), len(afterValue))
		}
	}

	for _, key := range compareKeyUnion(before, after) {
		if slices.Contains(touched, key) {
			continue
		}

		beforeValue, hadBefore := before.Get(key)
		afterValue, hasAfter := after.Get(key)

		if !hadBefore || !hasAfter {
			t.Fatalf("the fixture carries the top-level key %q on one side only while the row does "+
				"not declare it damaged. Every key a row leaves undeclared must survive the pair, "+
				"or the row starts failing under a rule it was never about. The fixture is the "+
				"mistake here", key)
		}

		if !equalJSON(beforeValue, afterValue) {
			t.Fatalf("the fixture's %q differs between before (%d bytes) and after (%d bytes) while "+
				"the row does not declare it damaged. That is damage under CR-3, CR-4 or CR-5 and "+
				"would make the row fail for the wrong reason. The fixture is the mistake here",
				key, len(beforeValue), len(afterValue))
		}
	}
}

// compareKeyUnion returns every top-level key either side of a pair carries,
// sorted and without repeats. Ranging over one side alone would miss exactly
// the keys R3.1 and R3.2 are about.
func compareKeyUnion(before, after Document) []string {
	seen := make(map[string]struct{}, len(before)+len(after))

	for _, key := range before.Keys() {
		seen[key] = struct{}{}
	}

	for _, key := range after.Keys() {
		seen[key] = struct{}{}
	}

	return slices.Sorted(maps.Keys(seen))
}

// compareKeyFindingsOf returns the CR-2 and CR-3 findings a report holds, in an
// order this file fixes.
//
// The sort is here so a row does not depend on the order the implementation
// happens to append its findings in. Report.String has its own ordering
// requirement (R6.3) and its own test; the order of the Findings slice is not
// part of either rule's contract, and pinning it here would invent one.
func compareKeyFindingsOf(report Report) []Finding {
	var out []Finding

	for _, finding := range report.Findings {
		if !slices.Contains(compareKeyRules, finding.Rule) {
			continue
		}

		out = append(out, finding)
	}

	slices.SortFunc(out, func(a, b Finding) int {
		if a.Rule != b.Rule {
			return strings.Compare(a.Rule, b.Rule)
		}

		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}

		return strings.Compare(a.Kind, b.Kind)
	})

	return out
}

// compareKeyFindingOrder sorts expectations the way compareKeyFindingsOf sorts
// findings, so a row may list what it wants in whatever order reads best.
func compareKeyFindingOrder(a, b compareKeyFinding) int {
	if a.rule != b.rule {
		return strings.Compare(a.rule, b.rule)
	}

	if a.path != b.path {
		return strings.Compare(a.path, b.path)
	}

	return strings.Compare(a.kind, b.kind)
}

// compareKeyIdentitiesMatch reports whether the findings a report produced name
// the same rule, path and kind as the ones a row expects, element by element.
//
// Widths are not compared here: they are checked separately, as shapes, for the
// reason the section comment gives.
func compareKeyIdentitiesMatch(got []Finding, want []compareKeyFinding) bool {
	if len(got) != len(want) {
		return false
	}

	for i, finding := range got {
		if finding.Rule != want[i].rule || finding.Path != want[i].path || finding.Kind != want[i].kind {
			return false
		}
	}

	return true
}

// compareRequireWidthShape fails when a finding's widths contradict what the
// design fixes for its kind: a value that is not there has nothing to measure,
// and a value that is there has something.
//
// Only the zeroes and non-zeroes are judged. The counts themselves are the
// implementation's to choose, since no requirement says whether a string value
// is measured as its raw JSON text or as its decoded contents.
func compareRequireWidthShape(t *testing.T, finding Finding, shape compareWidthShape) {
	t.Helper()

	switch shape {
	case compareWidthFree:
		return

	case compareWidthLost:
		if finding.WidthBefore <= 0 {
			t.Errorf("the %s finding at %q reports a before width of %d for a value the before "+
				"document carried (R6.1). A count of zero says there was nothing there, which is "+
				"the opposite of what this finding means",
				finding.Kind, finding.Path, finding.WidthBefore)
		}

		if finding.WidthAfter != 0 {
			t.Errorf("the %s finding at %q reports an after width of %d, but the key is not in the "+
				"after document at all. A width measured from a value that does not exist was "+
				"invented", finding.Kind, finding.Path, finding.WidthAfter)
		}

	case compareWidthGained:
		if finding.WidthBefore != 0 {
			t.Errorf("the %s finding at %q reports a before width of %d, but the key is not in the "+
				"before document at all. A width measured from a value that does not exist was "+
				"invented", finding.Kind, finding.Path, finding.WidthBefore)
		}

		if finding.WidthAfter <= 0 {
			t.Errorf("the %s finding at %q reports an after width of %d for a value the after "+
				"document carries (R6.1). A count of zero says there is nothing there, which is "+
				"the opposite of what this finding means",
				finding.Kind, finding.Path, finding.WidthAfter)
		}

	case compareWidthKept:
		if finding.WidthBefore <= 0 || finding.WidthAfter <= 0 {
			t.Errorf("the %s finding at %q reports widths %d -> %d, and both sides carry a "+
				"non-empty value. A zero here would tell an operator the key was blanked or "+
				"invented rather than changed, which is a different bug with a different fix",
				finding.Kind, finding.Path, finding.WidthBefore, finding.WidthAfter)
		}

	default:
		t.Fatalf("this test names a width shape it does not implement (%d); the mistake is in this "+
			"test file", int(shape))
	}
}

// compareFormatKeyFindings renders findings for a failure message: rule, path,
// kind and both counts. Every one of those is written by this package and none
// of them is ever built from a value, so the message is safe to print (I-17).
func compareFormatKeyFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "no CR-2 or CR-3 findings"
	}

	parts := make([]string, 0, len(findings))
	for _, finding := range findings {
		parts = append(parts, finding.Rule+" "+finding.Path+" "+finding.Kind+
			" "+strconv.Itoa(finding.WidthBefore)+"->"+strconv.Itoa(finding.WidthAfter))
	}

	return strings.Join(parts, "; ")
}

// compareFormatKeyWants renders a row's expectations in the same shape, minus
// the widths, which a row states as a constraint rather than as a number.
func compareFormatKeyWants(want []compareKeyFinding) string {
	if len(want) == 0 {
		return "no CR-2 or CR-3 findings"
	}

	parts := make([]string, 0, len(want))
	for _, finding := range want {
		parts = append(parts, finding.rule+" "+finding.path+" "+finding.kind)
	}

	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------------------
// CR-2 and CR-3, amended: a TOP-LEVEL key must not forge a report line either
// (R3.1, R3.2, R3.3, R6.1, R6.3, R6.4)
// ---------------------------------------------------------------------------
//
// The CR-4 table below closes this hole one level down. A map key is the ONLY
// piece of a finding that comes out of the FILE rather than out of this
// package -- the rule, the kind and both widths are written here, and so is
// every segment of a path except the key spliced into it -- and Report.String
// writes one finding per line and quotes nothing. A key that decodes with a
// newline in it therefore renders a line of its own, and a key decoding to
// "x\ncredential: healthy, no findings" renders the exact text an operator, or
// a grep, reads as the healthy verdict.
//
// A TOP-LEVEL key is the same piece of data one level up, and CR-2 and CR-3
// report at the key's own name. Nothing makes a server key more dangerous than
// a document key: the file is written back by another program, and a top-level
// key that program invents is as unconstrained as a server key it copies. So
// the same two shapes are pinned here, on the same two grounds:
//
//   - a key that decodes to two lines, the second of which is the healthy
//     verdict verbatim -- composed bare it states a verdict the comparator
//     never reached, and the report then says both at once;
//   - a key containing a dot -- it forges nothing and is ambiguous instead,
//     because a path is keys joined by dots and future.feature.flags does not
//     say how many keys it holds or where the first one ends.
//
// Both are expected at the strconv.Quote'd path, which is the form childPath
// already composes for a server key that is not plain. Nothing new has to be
// designed for this: the quoting exists, and this is the same one-line decision
// taken at the sites that report a top-level key.
//
// Three rows for the forged key and two for the dotted one, because there are
// THREE report sites and a fix applied to one of them is not a fix: CR-2
// reports missing and added, CR-3 reports changed, and an amendment that
// reached only the loss branch leaves the other two forging lines.
//
// # Reused rather than restated
//
// compareRequireNoForgedReportLine is declared with the CR-4 helpers further
// down this file. It is an ordinary package-level function rather than
// something scoped to that table, and what it asserts is a property of the
// RENDERING -- one verdict line plus one line per finding, and no line of a
// damaged report reading as the healthy verdict -- so it applies here unchanged
// and is called rather than copied. compareKeyFindingsOf, compareWidthShape and
// compareRequireWidthShape come from the CR-2 and CR-3 table above for the same
// reason.
//
// What is NOT reused is compareKeyDoc: it writes a fixed set of four named
// keys, and a key that has to be spliced in through strconv.Quote cannot be one
// of them. The values are compareUnmodelledRaw and compareUnmodelledRawOther,
// because an unmodelled key's value is an object nobody models and its contents
// are beside the point here -- the KEY is the subject.

// The two top-level keys that cannot be spliced into a path as they are.
//
// Both are legal JSON object keys: nothing forbids a control character or a dot
// inside a JSON string. Neither is token-shaped, and neither is a value -- they
// are KEYS, which is exactly what makes them dangerous, since a Finding's path
// is the one place data out of the file reaches a rendered report.
//
// compareForgedTopLevelKey ends in compareMCPHealthyVerdictLine, declared with
// the CR-4 table, so the text this key forges and the text the assertion looks
// for cannot drift apart.
const (
	compareForgedTopLevelKey = "futureFeatureFlags\n" + compareMCPHealthyVerdictLine
	compareDottedTopLevelKey = "future.feature.flags"
)

// The three top-level keys this section's amendment adds, one per way a key
// that passes plainKey TODAY still misleads whoever reads the line.
//
// compareSpacedVerdictTopLevelKey is the hole a dot-only amendment leaves
// behind. strconv.IsPrint is true of the ASCII space -- Go's definition is "L,
// M, N, P, S and the ASCII space" -- so a key of printable characters and
// spaces is judged plain and spliced in bare, and this one ends in the healthy
// verdict verbatim. Composed bare the finding renders as ONE line, so the line
// count is right and no line EQUALS the verdict: every guard this file had
// before the amendment passes, while a grep for the verdict over a damaged
// report matches. The code's own justification for quoting names an operator, a
// grep and a log scraper as the readers to protect, and two of the three are
// handed a verdict the comparator never reached.
//
// compareFindingShapedTopLevelKey is the same clause with the other harm. It is
// shaped like a rendered finding -- a path, a kind and two counts, separated by
// single spaces, which is exactly the format Report.String writes -- so composed
// bare the one line reads, field by whitespace-delimited field, as a finding
// about a key that lost 108 characters. Anything reading the report by fields
// takes the fabrication and never reaches the real finding on the same line.
//
// compareBackslashTopLevelKey is the clause plainKey's comment argues against,
// and the argument does not survive contact with strconv.Quote: Quote escapes by
// IsPrint PLUS two unconditional characters, the delimiter " -- which plainKey
// already excludes -- and the backslash, which it does not. "Plain means quoting
// would only have wrapped it" is false for exactly this key.
//
// All three are legal JSON object keys, none is token-shaped, and none is a
// value: they are KEYS, which is what makes them dangerous, since a Finding's
// path is the one place data out of the file reaches a rendered report.
const (
	compareSpacedVerdictTopLevelKey = "flags " + compareMCPHealthyVerdictLine
	compareFindingShapedTopLevelKey = "a missing 108 -> 0 chars"
	compareBackslashTopLevelKey     = `future\flags`
)

// compareExoticKeyDocument builds a credential document carrying the three
// top-level keys the real file has, plus one more written under a key this
// table supplies.
//
// The extra key goes through strconv.Quote rather than a bare pair of quotes,
// for the reason compareMCPServers.json quotes its keys: one of the two keys
// here carries a newline, which is not legal inside a JSON string unescaped, so
// a fixture that spliced it in raw would not parse at all.
//
// An empty raw means the document does not carry the extra key, which is the
// input half of both R3.1 and R3.2 and cannot be said any other way.
func compareExoticKeyDocument(account, key, raw string) string {
	written := []string{
		`  "` + compareAccountPath + `": ` + account,
		`  "` + compareMCPPath + `": ` + compareMCPBlock,
		`  "` + compareOrganizationPath + `": "` + compareOrganizationUUID + `"`,
	}

	if raw != "" {
		written = append(written, `  `+strconv.Quote(key)+`: `+raw)
	}

	return "{\n" + strings.Join(written, ",\n") + "\n}"
}

// compareExoticKeyCase is one before/after pair differing only in a top-level
// key that is not plain, and the single CR-2 or CR-3 finding it must produce.
type compareExoticKeyCase struct {
	name string

	// key is the top-level key under test. Every row's expected path is
	// strconv.Quote of it, written out in the row rather than derived, so the
	// expectation says the quoting out loud instead of routing through a
	// predicate this file also implements.
	key string

	// before and after are the raw JSON text of that key's value on each side.
	// The empty string means the document does not carry the key at all.
	before string
	after  string

	want []compareKeyFinding
	why  string
}

var compareExoticKeyCases = []compareExoticKeyCase{
	{
		name:   "a-key-that-decodes-to-two-lines-is-gone-after-the-operation",
		key:    compareForgedTopLevelKey,
		before: compareUnmodelledRaw,
		after:  "",
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareForgedTopLevelKey),
				kind:  "missing",
				width: compareWidthLost,
			},
		},
		why: "R3.1 with the one piece of data in a finding that comes out of the FILE. Composed bare, this key turns one finding into two rendered lines, and its second line is the healthy verdict verbatim -- so a report of one loss also states that the file came through undamaged, and anything reading it by line can be handed either answer. The path must delimit the key with strconv.Quote, whole and uncapped: the key's identity is what tells an operator WHICH key vanished, and a name cut in half is a dead end",
	},
	{
		name:   "a-key-that-decodes-to-two-lines-appeared",
		key:    compareForgedTopLevelKey,
		before: "",
		after:  compareUnmodelledRaw,
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareForgedTopLevelKey),
				kind:  "added",
				width: compareWidthGained,
			},
		},
		why: "R3.2, and the report site an amendment is likeliest to miss: the same key composed at the OTHER of CR-2's two branches. A writer that invents a key invents its name too, so this is the direction where a forged key is least surprising and most likely -- and a quoting fix applied only to the loss branch passes the row above and fails this one",
	},
	{
		name:   "a-key-that-decodes-to-two-lines-changed-value",
		key:    compareForgedTopLevelKey,
		before: compareUnmodelledRaw,
		after:  compareUnmodelledRawOther,
		want: []compareKeyFinding{
			{
				rule:  "CR-3",
				path:  strconv.Quote(compareForgedTopLevelKey),
				kind:  "changed",
				width: compareWidthKept,
			},
		},
		why: "R3.3, and CR-3's own report site. The key set is intact, so CR-2 says nothing and CR-3 says everything -- which means this is the one shape where the forged line is the ONLY line about the key. Both widths are of a value that exists, so neither may be zero",
	},
	{
		name:   "a-key-containing-a-dot-is-gone-after-the-operation",
		key:    compareDottedTopLevelKey,
		before: compareUnmodelledRaw,
		after:  "",
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareDottedTopLevelKey),
				kind:  "missing",
				width: compareWidthLost,
			},
		},
		why: "The quieter half of the same hole: a key carrying the path separator forges nothing and is ambiguous instead. Bare, the finding reads future.feature.flags, which an operator cannot tell from a path three levels deep into a nested object -- and this rule reports at the TOP level only, so being unable to say that is a report nobody can act on. Quoted, it says exactly what the file holds",
	},
	{
		name:   "a-key-containing-a-dot-changed-value",
		key:    compareDottedTopLevelKey,
		before: compareUnmodelledRaw,
		after:  compareUnmodelledRawOther,
		want: []compareKeyFinding{
			{
				rule:  "CR-3",
				path:  strconv.Quote(compareDottedTopLevelKey),
				kind:  "changed",
				width: compareWidthKept,
			},
		},
		why: "The dotted key at CR-3's report site. Two rules, three sites, two key shapes: this row and the three above are what make the amendment a property of every place a top-level key reaches a path, rather than of the one place somebody happened to patch",
	},
	{
		name:   "a-key-carrying-spaces-and-the-healthy-verdict-appeared",
		key:    compareSpacedVerdictTopLevelKey,
		before: "",
		after:  compareUnmodelledRaw,
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareSpacedVerdictTopLevelKey),
				kind:  "added",
				width: compareWidthGained,
			},
		},
		why: "R3.2 with a key that passes every clause of plainKey today: every rune is printable, there is no dot and no quote, and strconv.IsPrint is true of the ASCII space. This is the branch where such a key ARRIVES -- a writer that invents a key invents its name too -- and composed bare the finding is a single line whose tail is the healthy verdict verbatim. The line count stays right and no line equals the verdict, so the guard this file already had says nothing while a grep over the damaged report comes back with the wrong answer. The space is to a rendered LINE what the dot is to a path, and only the dot got a clause",
	},
	{
		name:   "a-key-carrying-spaces-and-the-healthy-verdict-changed-value",
		key:    compareSpacedVerdictTopLevelKey,
		before: compareUnmodelledRaw,
		after:  compareUnmodelledRawOther,
		want: []compareKeyFinding{
			{
				rule:  "CR-3",
				path:  strconv.Quote(compareSpacedVerdictTopLevelKey),
				kind:  "changed",
				width: compareWidthKept,
			},
		},
		why: "The spaced key at CR-3's report site, which is the one shape where the forged text is the ONLY line about the key: the key set is intact, so CR-2 says nothing at all. Three report sites and two rules, and an amendment applied at one site is not an amendment -- the key that forges a verdict will be the one at the site nobody patched. Both widths are of a value that exists, so neither may be zero",
	},
	{
		name:   "a-key-shaped-like-a-rendered-finding-appeared",
		key:    compareFindingShapedTopLevelKey,
		before: "",
		after:  compareUnmodelledRaw,
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareFindingShapedTopLevelKey),
				kind:  "added",
				width: compareWidthGained,
			},
		},
		why: "The quieter half of the same clause, and the one no verdict check can catch. Report.String separates a rule, a path, a kind and two counts by SINGLE SPACES, so a key carrying spaces splices extra fields into the middle of a finding line: read field by field -- which is the only way that format can be read -- the line states a loss the comparator never found, and the real finding sits past it where nothing looks. Quoting is what keeps a key to one field however many spaces it holds",
	},
	{
		name:   "a-key-containing-a-backslash-is-gone-after-the-operation",
		key:    compareBackslashTopLevelKey,
		before: compareUnmodelledRaw,
		after:  "",
		want: []compareKeyFinding{
			{
				rule:  "CR-2",
				path:  strconv.Quote(compareBackslashTopLevelKey),
				kind:  "missing",
				width: compareWidthLost,
			},
		},
		why: "R3.1 with the clause plainKey deliberately left out, and strconv.Quote is what settles it: Quote escapes by IsPrint PLUS the delimiter and the backslash, so a key holding a backslash is NOT one that quoting would merely have wrapped. Composed bare it puts an escape into a path that has no escapes, one line away from a quoted path that does -- and a reader cannot tell which convention the line is written in. Quoted, the key round trips exactly, which is what this row checks by composing its expectation the same way",
	},
}

// TestCompareQuotesATopLevelKeyThatCannotBeSplicedIntoAPath pins the CR-2 and
// CR-3 half of the path-composition rule childPath already applies to server
// keys: a key that is not plain is delimited with strconv.Quote, and the
// rendered report gains no line because of it.
//
// Every row runs compareRequireNoForgedReportLine FIRST, before the identity
// check that ends in a Fatal. The rendering property is the whole subject of
// these rows, and a Fatal on the path would otherwise stop the test before the
// property was ever asserted -- on exactly the rows that exist for it.
func TestCompareQuotesATopLevelKeyThatCannotBeSplicedIntoAPath(t *testing.T) {
	for _, tc := range compareExoticKeyCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before",
				compareExoticKeyDocument(compareAccountAlfa, tc.key, tc.before))
			after := compareParseFixture(t, "after",
				compareExoticKeyDocument(compareAccountBravo, tc.key, tc.after))

			report := Compare(before, after, json.RawMessage(compareAccountBravo))

			compareRequireNoForgedReportLine(t, report)

			got := compareKeyFindingsOf(report)

			want := slices.Clone(tc.want)
			slices.SortFunc(want, compareKeyFindingOrder)

			// Fatal rather than an error, for the reason the CR-2 and CR-3 table
			// gives: the width checks below read the two lists in step.
			//
			// The message quotes both paths, which is a display decision and not
			// an assertion: a path a wrong implementation composed from this
			// table's first key would otherwise break the message across lines
			// and print the forgery into whatever log recorded the run.
			if !compareKeyIdentitiesMatch(got, want) {
				t.Fatalf("Compare reported the CR-2 and CR-3 findings [%s], want exactly [%s]. %s",
					compareFormatExoticFindings(got), compareFormatExoticWants(want), tc.why)
			}

			for i, finding := range got {
				compareRequireWidthShape(t, finding, want[i].width)
			}

			if report.Healthy() {
				t.Errorf("Compare reports the pair as Healthy() while CR-2 and CR-3 found %d finding(s). %s",
					len(got), tc.why)
			}
		})
	}
}

// compareFormatExoticFindings renders findings for a failure message the way
// compareFormatKeyFindings does, with one difference that is the whole reason it
// exists: the path goes through strconv.Quote.
//
// A key from this table composed bare into a path carries a newline, and a
// failure message that printed it would break across lines and reproduce the
// forged verdict inside this test's own output -- the second copy of exactly
// what the rows are about. Quoting keeps a message one line per finding whatever
// the implementation did, and every field printed is still metadata (I-17).
func compareFormatExoticFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "no CR-2 or CR-3 findings"
	}

	parts := make([]string, 0, len(findings))
	for _, finding := range findings {
		parts = append(parts, finding.Rule+" "+strconv.Quote(finding.Path)+" "+finding.Kind+
			" "+strconv.Itoa(finding.WidthBefore)+"->"+strconv.Itoa(finding.WidthAfter))
	}

	return strings.Join(parts, "; ")
}

// compareFormatExoticWants renders a row's expectations in the same shape, minus
// the widths, which a row states as a constraint rather than as a number.
//
// The path is quoted a SECOND time here: a row's expectation is already the
// strconv.Quote of a key, and quoting it again is what keeps the expected and
// the reported halves of the message rendered by the same rule.
func compareFormatExoticWants(want []compareKeyFinding) string {
	if len(want) == 0 {
		return "no CR-2 or CR-3 findings"
	}

	parts := make([]string, 0, len(want))
	for _, finding := range want {
		parts = append(parts, finding.rule+" "+strconv.Quote(finding.path)+" "+finding.kind)
	}

	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------------------
// CR-4: the MCP block keeps its servers, their fields and their refresh tokens
// (R4.1, R4.2, R4.3, R4.4)
// ---------------------------------------------------------------------------
//
// Four assertions, each individually reportable, all under the rule name CR-4:
//
//	server set        (R4.1)  a server key present before and absent after   -> missing at mcpOAuth.<server>
//	                          a server key absent before and present after   -> added   at mcpOAuth.<server>
//	field set         (R4.2)  on a server present on BOTH sides, a field
//	                          that was there and is not                      -> missing at mcpOAuth.<server>.<field>
//	                          a field that was not there and is              -> added   at mcpOAuth.<server>.<field>
//	emptied           (R4.3)  a field on both sides that WAS a non-empty JSON
//	                          string and no longer is one -- "", null, a
//	                          number, a boolean, an object or an array       -> emptied at mcpOAuth.<server>.<field>
//	lost renewability (R4.4)  a server present on both sides that had a
//	                          non-empty refreshToken and no longer does --
//	                          absent, empty, or no longer a string           -> emptied at mcpOAuth.<server>
//
// # Why R4.4 reports at the ENTRY and not at the field
//
// It is a statement about the entry's ability to renew itself, and the other
// two clauses already name the field. That separation is what keeps the two
// apart when a refresh token is emptied in place: R4.3 reports
// mcpOAuth.<server>.refreshToken emptied, R4.4 reports mcpOAuth.<server>
// emptied -- two paths, two different statements, and not a duplicate. The row
// "an-entry-refresh-token-key-survived-with-an-empty-value" pins exactly that
// pair, and an implementation that reported R4.4 at the field path collapses it
// into one path reported twice.
//
// # The emptied clause is about LOSING THE STRING, not about the empty string
//
// R4.3 fires on a transition OUT of a non-empty JSON string, whatever the field
// landed on: "", the null literal, a number, a boolean, an object or an array.
// Reading it as the narrower "became the empty string" leaves a hole that is
// not hypothetical -- testdata/README.md records I-2's damage as "zeroing
// accessToken, expiresAt and refreshToken", and a writer that zeroes a field
// with null rather than with "" produces no field-set change (the key is on
// both sides), no CR-3 finding (mcpOAuth is excluded, because CR-4 judges it)
// and, unless the damage happens to reach refreshToken, no R4.4 finding either.
// The whole report then answers Healthy() on a file whose access token is gone.
// The row "an-entry-access-token-was-replaced-by-the-json-null-literal" is that
// exact file, and it is the reason this section was amended.
//
// The boundary stays a TRANSITION, never a snapshot: a field that was ALREADY
// null or a number before the operation and still is after it lost nothing, and
// two rows below pin that silence. Widths follow the values: the before side's
// decoded rune count, and zero after, because a field that stopped being a
// string has no string left to measure.
//
// # Why the rule is a TRANSITION and never a snapshot
//
// Three of the seven MCP servers on the reference machine are registered but
// were never authorized: accessToken is "" and refreshToken, expiresAt and
// scope are absent entirely. testdata/README.md records that state as HEALTHY,
// and it is shape-identical in isolation to a row of I-1's partial-damage
// table. The give-away is always the transition -- what the entry looked like
// before -- so every clause above is written as a change and never as a
// property of the after document alone.
//
// A CR-4 that judged snapshots would reject the real credential file on sight,
// which is the class of bug this whole story exists to prevent. It is pinned
// twice here: compareMCPBravoKey carries that exact healthy shape in EVERY row
// below and no row expects a finding about it, and one row is nothing but that
// entry surviving a switch untouched.
//
// # The trap CR-5 and CR-6 set for this sub-task
//
// 2.5 adds two LENIENCY clauses to this same function, and leniency can only
// turn findings off. A CR-4 that fires where they forbid it would have to be
// weakened later, and weakening a rule to get a later sub-task green is how a
// gate quietly stops gating. So two rows here already demand silence:
//
//   - an authorized entry whose accessToken, refreshToken and expiresAt all
//     changed to new non-empty values with its field set intact -- a sanctioned
//     renewal, which I-1 calls health, since MCP tokens rotate hourly on their
//     own;
//   - a registered-but-unauthorized entry identical on both sides.
//
// Both are asserted through Healthy(), the strong form: no rule found anything
// at all. That is safe because the pairs are clean under CR-1 to CR-3 by
// construction, and it is what rules out the comparator that reports damage on
// every input -- the one that satisfies every violating row in the table.
//
// # Never assume a map key equals its entry's serverName
//
// testdata/README.md lists that equality as one of three things INFERRED rather
// than measured. A comparator that keyed off serverName would make its verdict
// depend on an open question, and would report a path that does not exist in
// the file whenever the inference is wrong. Two servers below therefore carry a
// map key deliberately unrelated to their serverName, and the rows that damage
// them assert paths built from the MAP KEY. An implementation that walked
// serverName passes every other row and fails those two.
//
// # A server key must not be able to forge a report line
//
// The map key is the ONLY thing in a finding that comes out of the file rather
// than out of this package: a rule name, a kind and both widths are written
// here, and a path is written here except for the key spliced into it.
// Report.String renders one finding per line and quotes nothing, so a key that
// decodes with a newline in it renders a line of its own -- and a key decoding
// to "x\ncredential: healthy, no findings" renders the exact text an operator,
// or a grep, reads as the healthy verdict. A key containing a dot is quieter
// and still wrong: mcpOAuth.a.b.accessToken does not say where the server name
// ends.
//
// So a key is appended BARE only while it is plain -- non-empty, every rune
// printable, no dot and no quote -- and otherwise appended through
// strconv.Quote, which escapes the control characters and delimits the key so
// an interior dot is unambiguous. No truncation and no cap: the server's
// identity is the one thing a damage report must not lose, and an over-long
// line is an annoyance rather than a hazard. Five rows below pin the composed
// path -- one key per clause of "plain", plus one that keeps composing a field
// name below a quoted key -- and every row in the table additionally asserts
// that the RENDERING
// carries one line per finding and no line reading as the healthy verdict --
// the property the quoting exists to buy.
//
// # Two boundaries the clauses do not reach
//
// CR-4 is SILENT when mcpOAuth is absent on a side: CR-2 already reports the
// loss, and a block that is not there has no entries to judge. Both directions
// have a row, and both assert an empty CR-4 set rather than health, because
// CR-2 is correctly reporting on the same pair.
//
// CR-4 reports ONE finding -- mcpOAuth changed -- when the block is present but
// does not decode as a JSON object, and attempts no entry comparison. Silence
// there would be a hole rather than restraint: CR-3 excludes mcpOAuth from
// value comparison, so if CR-4 said nothing either, a block replaced wholesale
// by a string would pass every rule in the story.
//
// # Widths, and why these ones are pinned exactly
//
// Unlike CR-2 and CR-3, where no requirement chose between measuring a raw JSON
// text and a decoded value, the design fixes it here:
//
//   - a string field is the DECODED string's rune count on each side, and zero
//     where the field is absent, empty, or not a string. The raw text of the
//     same field counts two more, for the quotes, so a report built on it would
//     tell an operator that a blanked token still held two characters;
//   - a field-set finding about a field that is NOT a string -- an object, a
//     number -- is the RAW JSON text's rune count on the side that carries it,
//     and zero on the side that does not. Measuring a dropped discoveryState as
//     a string answers zero, so the finding renders "missing 0 -> 0 chars",
//     which asserts there was nothing there: the opposite of what a missing
//     finding means, and the same misreading the CR-2 width helper already
//     calls wrong;
//   - a whole server entry is the raw JSON text's rune count, which is the only
//     count an object has;
//   - an R4.4 finding, though it sits at the entry, carries the REFRESH TOKEN's
//     decoded counts, because that is the value the finding is about.
//
// The expected string counts are written as compareRunes(<the fixture value>)
// rather than as literals, so this table measures the fixture with the standard
// library instead of asking the reader to trust a hand count. The entry counts
// are measured from the parsed fixture by the test itself, for the same reason.
//
// # Filtering, never totals
//
// Every row asserts the CR-4 findings SPECIFICALLY -- filtered by rule,
// compared as a complete set. Some rows produce findings under other rules that
// are entirely correct: the two rows where mcpOAuth is absent on one side are
// CR-2 by construction, since there is no way to state "the block is gone"
// without the key set changing. A row that asserted a total would be asserting
// on rules it is not about.

// The four MCP server keys this table uses, and the relationship each one has
// to its entry's serverName.
//
// compareMCPAlphaKey and compareMCPBravoKey equal their entries' serverName,
// which is the shape testdata/README.md reconstructs for the real file.
// compareMCPCharlieKey and compareMCPDeltaKey deliberately do NOT: the equality
// is inferred rather than measured, so a rule that depended on it would depend
// on an open question. Every path this table asserts is built from the key.
const (
	compareMCPAlphaKey   = "example-alpha-search"
	compareMCPBravoKey   = "example-bravo-registry"
	compareMCPCharlieKey = "entry-charlie"
	compareMCPDeltaKey   = "entry-delta"
)

// compareMCPHealthyVerdictLine is the single line Report.String renders for a
// pair that came through undamaged, without its terminating newline.
//
// It is named here because it is the text a malicious or malformed server key
// tries to forge, and because two things must agree on it: the key below that
// contains it, and the assertion that no line of a DAMAGED report ever reads
// this way.
const compareMCPHealthyVerdictLine = "credential: healthy, no findings"

// The two server keys that are not plain, and the reason each one is in this
// table.
//
// compareMCPEchoKey decodes to two lines, the second of which is the healthy
// verdict verbatim. It is a legal JSON object key -- nothing forbids a control
// character inside a JSON string -- and every path CR-4 reports about that
// server splices it in. Composed bare, it turns one finding into two rendered
// lines and hands a reader the opposite verdict to the one the comparator
// reached.
//
// compareMCPFoxtrotKey contains dots, which forge nothing and are ambiguous
// instead: mcpOAuth.example.foxtrot.gateway.accessToken does not say where the
// server name ends and the field begins, so an operator cannot tell which
// server the finding is about.
//
// Neither is token-shaped and neither is a value: they are map keys, which is
// exactly why they are dangerous -- a Finding's path is the one place data out
// of the file reaches a rendered report.
// compareMCPEmptyKey and compareMCPQuoteKey are the two remaining clauses of
// "plain", and both are legal JSON object keys. The empty one composed bare
// renders mcpOAuth. -- a path whose last segment is simply missing, which reads
// as a truncated report rather than as a server whose key is empty. The one
// carrying a quote composed bare puts the quoted form's own delimiter into a
// path that is not quoted, so a reader cannot tell an escape from a character
// the key really holds.
const (
	compareMCPEchoKey    = "example-echo\n" + compareMCPHealthyVerdictLine
	compareMCPFoxtrotKey = "example.foxtrot.gateway"
	compareMCPEmptyKey   = ""
	compareMCPQuoteKey   = `example-"golf"-key`
)

// The two server keys this section's amendment adds, one per clause it adds to
// "plain". Both are legal JSON object keys and both are spliced into a path
// BARE today.
//
// compareMCPHotelKey is printable throughout, carries no dot and no quote, and
// ends in the healthy verdict verbatim -- strconv.IsPrint is true of the ASCII
// space, so it is judged plain. The one line CR-4 renders about it therefore
// states a verdict the comparator never reached, while the line count and the
// line-equality guard both stay happy: the forgery is inside a line rather than
// on a line of its own, which is the shape a newline-only defence misses.
//
// compareMCPIndiaKey ends in a backslash, so a field path composed bare reads
// mcpOAuth.example-india\.accessToken, where \. is an escaped separator under
// the convention the quoted form uses one line away. plainKey's comment argues
// that a bare segment has no escapes to misread; strconv.Quote disagrees,
// because it escapes by IsPrint plus the delimiter AND the backslash.
const (
	compareMCPHotelKey = "example-hotel " + compareMCPHealthyVerdictLine
	compareMCPIndiaKey = `example-india\`
)

// The string values the entries carry, one constant per value so a width
// expectation below can be written as compareRunes(the value itself).
//
// None of them is token-shaped. A real MCP token is 82 opaque characters; these
// are readable hyphenated phrases, because nothing that could be mistaken for a
// credential -- or that a secret scanner would flag -- is written into this
// repository, and testdata/README.md is explicit that there is no exception for
// this project's own files.
const (
	compareMCPAlphaAccess  = "mcp-alpha-access-placeholder"
	compareMCPAlphaRefresh = "mcp-alpha-refresh-placeholder"
	compareMCPAlphaScope   = "offline_access dataset_read"
	compareMCPAlphaSecret  = "mcp-alpha-client-secret-placeholder"

	// The same entry after a sanctioned renewal: new values, same field set,
	// nothing empty. Deliberately a different length from the values above, so
	// a comparator that reported a renewal would also be pinned on its widths.
	compareMCPAlphaAccessRenewed  = "mcp-alpha-access-renewed-once-placeholder"
	compareMCPAlphaRefreshRenewed = "mcp-alpha-refresh-renewed-once-placeholder"

	// A narrower scope than the one alpha starts with: a value change in a
	// field no CR-4 clause judges.
	compareMCPAlphaScopeReduced = "offline_access"

	// The unauthorized entry's client secret. A registered-but-never-authorized
	// server still has one -- it is issued at registration, not at
	// authorization -- and the real file's server 2 carries it.
	compareMCPBravoSecret = "mcp-bravo-client-secret-placeholder"

	compareMCPCharlieAccess  = "mcp-charlie-access-placeholder"
	compareMCPCharlieRefresh = "mcp-charlie-refresh-placeholder"

	compareMCPDeltaAccess  = "mcp-delta-access-placeholder"
	compareMCPDeltaRefresh = "mcp-delta-refresh-placeholder"

	compareMCPEchoAccess  = "mcp-echo-access-placeholder"
	compareMCPEchoRefresh = "mcp-echo-refresh-placeholder"

	compareMCPFoxtrotAccess  = "mcp-foxtrot-access-placeholder"
	compareMCPFoxtrotRefresh = "mcp-foxtrot-refresh-placeholder"

	compareMCPProbeAccess  = "mcp-probe-access-placeholder"
	compareMCPProbeRefresh = "mcp-probe-refresh-placeholder"
)

// The RAW JSON texts of the non-string values this table measures, written as
// constants so a width expectation is a measurement of the fixture rather than
// a number somebody counted by hand.
//
// A number is not written as a JSON string and has no decoded string to count,
// which is the whole subject of the rows that use these: the only character
// count such a value has is the text the file spends on it.
const (
	compareMCPAlphaExpiresAtRaw = "1816536000000"
	compareMCPBravoExpiresAtRaw = "1816536000002"

	// A number standing where a string used to stand. It is the same shape a
	// timestamp has, because that is what a writer reaching for a zero value in
	// the wrong field actually produces.
	compareMCPStrayNumber = "1816536000009"

	// An array and a boolean standing where a string used to stand. Both are
	// legal JSON and neither is a string, which is the only property the
	// emptied clause asks about.
	compareMCPStrayArray   = `["offline_access","dataset_read"]`
	compareMCPStrayBoolean = "true"
)

// The whitespace-only string values, decoded and as the raw JSON text a fixture
// writes for them.
//
// A JSON string holding nothing but whitespace is the narrowest surviving
// version of the false-healthy hole this section already closed for null, a
// number, an object and an array. It decodes as a string and it is not "", so a
// predicate that asks only whether the text differs from the empty string
// answers yes -- and a refresh token blanked to a single space then reads as a
// usable value while the entry it belongs to can no longer renew itself without
// a browser.
//
// The tab is written as the JSON ESCAPE and not as a tab: a raw control
// character is not legal inside a JSON string, so a fixture carrying one would
// not parse. It is here so the boundary is pinned as "carries no non-whitespace
// character" rather than as "is not a single space".
//
// The raw forms are built from the decoded ones by constant concatenation
// rather than written out twice, so a row's fixture and the rune count it
// expects cannot drift apart.
const (
	compareMCPWhitespaceValue = " "
	compareMCPWhitespaceRun   = "  "

	compareMCPWhitespaceRaw    = `"` + compareMCPWhitespaceValue + `"`
	compareMCPWhitespaceRunRaw = `"` + compareMCPWhitespaceRun + `"`
	compareMCPTabRaw           = `"\t"`
)

// compareMCPDiscoveryState is the object every authorized entry carries under
// discoveryState.
//
// Its field names are the second of testdata/README.md's three inferences: the
// real one was measured only as "an object". Nothing in this table asserts
// anything about its CONTENTS -- the rows that move it assert only how wide its
// raw text is -- and one constant is shared by every entry because no row
// distinguishes them.
//
// It is written without a space anywhere, so the rune count of this constant is
// also the rune count of the raw text the parsed document hands back for the
// field: json.RawMessage keeps the bytes a value arrived as, whitespace
// included.
//
// .test is a reserved TLD (RFC 2606), so nothing in it can resolve.
const compareMCPDiscoveryState = `{"issuer":"https://discovery.example.test",` +
	`"authorizationEndpoint":"https://discovery.example.test/oauth/authorize",` +
	`"discoveredAt":1816500000000}`

// compareMCPQuoted writes a value as the JSON string that holds it.
//
// A plain wrap rather than json.Marshal, and it is safe here because every
// value it is called with is a constant of this file containing no quote, no
// backslash and no control character. It is not a general encoder and must not
// become one: a fixture that needed escaping would be a fixture whose decoded
// width no longer matches its raw width in the way this table's comments claim.
//
// The KEYS a block is written under do not go through here -- see
// compareMCPServers.json, which has to encode two keys this function would
// corrupt.
func compareMCPQuoted(value string) string {
	return `"` + value + `"`
}

// compareRunes is the rune count of a string, which is what a finding's widths
// are documented to be (R6.1).
//
// Runes and not bytes, and it exists so a row can state its expected width as a
// measurement of the fixture rather than as a number somebody counted by hand.
// len([]rune(s)) rather than utf8.RuneCountInString because this file's import
// block is fixed and the two are the same count.
func compareRunes(value string) int {
	return len([]rune(value))
}

// compareMCPEntry is one server entry described field by field: for each, the
// raw JSON text of its value, or the empty string for a field the entry does
// not carry at all.
//
// Raw text rather than typed fields, for the reason compareKeyDoc uses it one
// section above and for one more that is specific to this rule: absence and
// emptiness are DIFFERENT inputs here, and both have to be sayable. A field the
// entry does not carry is the empty Go string; a field present and holding the
// empty JSON string is the two characters `""`. There is no ambiguity between
// them because "" is not valid JSON for any value.
//
// Raw text is also what lets a row put a number, an object, an array or the
// null literal where a string used to be, which is what the widened emptied
// clause is judged on.
//
// The field set is the one testdata/README.md records, so an entry here has the
// same shape as an entry in the real file: the opaque credentials, the two
// identifiers, the endpoint metadata and the discovery object.
type compareMCPEntry struct {
	serverName     string
	serverURL      string
	clientID       string
	clientSecret   string
	redirectURI    string
	accessToken    string
	refreshToken   string
	expiresAt      string
	scope          string
	discoveryState string
}

// json renders the entry as a JSON object, omitting every field it does not
// carry.
//
// The order is fixed and is not the order anything reads them in: Document is a
// map and equalJSON is canonical, so the order exists for whoever reads this
// file and for nobody else.
func (e compareMCPEntry) json() string {
	fields := []struct{ name, raw string }{
		{"serverName", e.serverName},
		{"serverUrl", e.serverURL},
		{"clientId", e.clientID},
		{"clientSecret", e.clientSecret},
		{"redirectUri", e.redirectURI},
		{"accessToken", e.accessToken},
		{"refreshToken", e.refreshToken},
		{"expiresAt", e.expiresAt},
		{"scope", e.scope},
		{"discoveryState", e.discoveryState},
	}

	written := make([]string, 0, len(fields))

	for _, field := range fields {
		if field.raw == "" {
			continue
		}

		written = append(written, `      "`+field.name+`": `+field.raw)
	}

	return "{\n" + strings.Join(written, ",\n") + "\n    }"
}

// compareMCPServer is one entry together with the key the MCP block holds it
// under. The two are separate fields because they are separate things -- see
// the key constants above.
type compareMCPServer struct {
	key   string
	entry compareMCPEntry
}

// compareMCPServers is a whole mcpOAuth block, described as an ORDERED list
// rather than a map.
//
// A Go map would be the obvious shape and is the wrong one twice over: its
// iteration order is randomised, so the rendered fixture would differ between
// runs of a test whose subject is a comparison of texts; and a map would make
// it awkward to say "this key holds an entry whose serverName is something
// else", which is the property two rows exist to test.
type compareMCPServers []compareMCPServer

// json renders the block as the JSON object the mcpOAuth key holds.
//
// The key goes through strconv.Quote rather than a bare pair of quotes, because
// two keys in this table cannot be written any other way: one carries a
// newline, which is not legal inside a JSON string unescaped, and a fixture
// that spliced it in raw would not parse at all. Quoting is a no-op for the
// keys that are plain -- Go's escaping and JSON's agree on printable ASCII --
// so every other row's fixture text is byte-for-byte what it was.
func (s compareMCPServers) json() string {
	written := make([]string, 0, len(s))

	for _, server := range s {
		written = append(written, `    `+strconv.Quote(server.key)+`: `+server.entry.json())
	}

	return "{\n" + strings.Join(written, ",\n") + "\n  }"
}

// with returns the block with one entry edited, leaving the receiver alone, so
// a row below reads as the single change it is.
//
// It panics when the key is not there, and that is deliberate: this is a
// package-level fixture builder, which cannot be handed a *testing.T, and the
// alternative -- returning the block unchanged -- would turn a typo in a key
// name into a row that quietly asserts a finding about damage it never
// inflicted. A panic names the mistake and stops; a silent no-op is a green
// test that tests nothing.
func (s compareMCPServers) with(key string, edit func(entry *compareMCPEntry)) compareMCPServers {
	// Clone copies the structs themselves, since compareMCPServer is a value
	// type holding only strings. Editing the copy cannot reach the receiver.
	out := slices.Clone(s)

	for i := range out {
		if out[i].key != key {
			continue
		}

		edit(&out[i].entry)

		return out
	}

	panic("compare_test: the MCP fixture builder was asked to edit a server the block does not carry. " +
		"The key is not named here, because one of this table's keys decodes to two lines and a panic " +
		"message is not the place to find that out. The mistake is in this test file")
}

// without returns the block with one entry removed. It panics for the reason
// with does.
func (s compareMCPServers) without(key string) compareMCPServers {
	out := slices.DeleteFunc(slices.Clone(s), func(server compareMCPServer) bool {
		return server.key == key
	})

	if len(out) == len(s) {
		panic("compare_test: the MCP fixture builder was asked to remove a server the block does not " +
			"carry. The mistake is in this test file")
	}

	return out
}

// plus returns the block with one entry appended -- a server the operation
// invented, or one the row needs on the before side only.
func (s compareMCPServers) plus(key string, entry compareMCPEntry) compareMCPServers {
	return append(slices.Clone(s), compareMCPServer{key: key, entry: entry})
}

// compareMCPAlphaEntry is an authorized server with the full field set: the
// shape four of the seven real servers are in.
var compareMCPAlphaEntry = compareMCPEntry{
	serverName:     compareMCPQuoted(compareMCPAlphaKey),
	serverURL:      compareMCPQuoted("https://alpha.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0001"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPAlphaAccess),
	refreshToken:   compareMCPQuoted(compareMCPAlphaRefresh),
	expiresAt:      compareMCPAlphaExpiresAtRaw,
	scope:          compareMCPQuoted(compareMCPAlphaScope),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPBravoEntry is a server that is REGISTERED BUT WAS NEVER AUTHORIZED,
// and it is the most important fixture in this section.
//
// accessToken is present and empty; refreshToken, expiresAt and scope are
// absent entirely; everything issued at registration time is there. That is
// health, not damage -- testdata/README.md says so in as many words, and three
// of the seven servers on the reference machine are in exactly this state.
//
// It sits in every row of this table, unchanged, and no row expects a finding
// about it. A comparator that judged the after document on its own would report
// it on every single row, which is the false positive that would make the whole
// gate unusable against the real file.
var compareMCPBravoEntry = compareMCPEntry{
	serverName:     compareMCPQuoted(compareMCPBravoKey),
	serverURL:      compareMCPQuoted("https://bravo.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0002"),
	clientSecret:   compareMCPQuoted(compareMCPBravoSecret),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    `""`,
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPCharlieEntry is a second authorized server whose serverName is NOT
// the key it is held under (compareMCPCharlieKey is "entry-charlie").
//
// The mismatch is the whole point: the key/serverName equality is inferred
// rather than measured, so every path CR-4 reports must be built from the key
// the block actually uses.
var compareMCPCharlieEntry = compareMCPEntry{
	serverName:     compareMCPQuoted("example-charlie-issue-tracker"),
	serverURL:      compareMCPQuoted("https://charlie.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0003"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPCharlieAccess),
	refreshToken:   compareMCPQuoted(compareMCPCharlieRefresh),
	expiresAt:      "1816536000003",
	scope:          compareMCPQuoted("offline_access issue_read"),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPDeltaEntry is the server one row's operation invents. Its key is
// unrelated to its serverName for the reason charlie's is.
var compareMCPDeltaEntry = compareMCPEntry{
	serverName:     compareMCPQuoted("example-delta-observability"),
	serverURL:      compareMCPQuoted("https://delta.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0004"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPDeltaAccess),
	refreshToken:   compareMCPQuoted(compareMCPDeltaRefresh),
	expiresAt:      "1816536000004",
	scope:          compareMCPQuoted("offline_access metric_read"),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPEchoEntry is an ordinary authorized entry held under a key that is
// not plain. Nothing about the ENTRY is unusual: the whole of the row is the
// key, and the entry is here so the row damages something real rather than an
// empty object.
//
// Its serverName is a plain readable name and is deliberately not the key: a
// comparator that reported serverName instead of the key would render a
// harmless path here and would pass the row for the wrong reason.
var compareMCPEchoEntry = compareMCPEntry{
	serverName:     compareMCPQuoted("example-echo-notifier"),
	serverURL:      compareMCPQuoted("https://echo.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0005"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPEchoAccess),
	refreshToken:   compareMCPQuoted(compareMCPEchoRefresh),
	expiresAt:      "1816536000005",
	scope:          compareMCPQuoted("offline_access event_read"),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPFoxtrotEntry is the same idea for a key containing dots.
var compareMCPFoxtrotEntry = compareMCPEntry{
	serverName:     compareMCPQuoted("example-foxtrot-gateway"),
	serverURL:      compareMCPQuoted("https://foxtrot.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0006"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPFoxtrotAccess),
	refreshToken:   compareMCPQuoted(compareMCPFoxtrotRefresh),
	expiresAt:      "1816536000006",
	scope:          compareMCPQuoted("offline_access route_read"),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPKeyProbeEntry is what the two remaining key rows hang on, and it is
// deliberately unremarkable: those rows are about the KEY, and an entry with
// something interesting in it would send a reader looking in the wrong place.
var compareMCPKeyProbeEntry = compareMCPEntry{
	serverName:     compareMCPQuoted("example-key-probe"),
	serverURL:      compareMCPQuoted("https://probe.example.test/mcp"),
	clientID:       compareMCPQuoted("client-identifier-0007"),
	redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
	accessToken:    compareMCPQuoted(compareMCPProbeAccess),
	refreshToken:   compareMCPQuoted(compareMCPProbeRefresh),
	expiresAt:      "1816536000007",
	scope:          compareMCPQuoted("offline_access probe_read"),
	discoveryState: compareMCPDiscoveryState,
}

// compareMCPBaseServers is the block both sides of a row start from: one
// authorized server keyed by its own name, one registered-but-unauthorized
// server, and one authorized server whose key is not its name.
//
// Rows damage a copy of it, so what a row changes is the whole of what it
// tests.
var compareMCPBaseServers = compareMCPServers{
	{key: compareMCPAlphaKey, entry: compareMCPAlphaEntry},
	{key: compareMCPBravoKey, entry: compareMCPBravoEntry},
	{key: compareMCPCharlieKey, entry: compareMCPCharlieEntry},
}

// compareMCPDocument builds a whole credential document around one mcpOAuth
// value: the three top-level keys the real file carries.
//
// An empty block string means the document does not carry mcpOAuth at all,
// which is the input half of "CR-4 is silent when the block is absent" and
// cannot be said any other way. The organization identifier is the same
// constant on both sides of every pair, so CR-2 and CR-3 have nothing to say
// about any fixture here.
func compareMCPDocument(account, block string) string {
	written := []string{`  "` + compareAccountPath + `": ` + account}

	if block != "" {
		written = append(written, `  "`+compareMCPPath+`": `+block)
	}

	written = append(written, `  "`+compareOrganizationPath+`": "`+compareOrganizationUUID+`"`)

	return "{\n" + strings.Join(written, ",\n") + "\n}"
}

// compareMCPServerPath is where a finding about a whole server entry sits, and
// compareMCPFieldPath where one about a field inside it sits.
//
// Both compose the path from the MAP KEY, which is the only name the block
// actually uses. They exist so no row writes a path out by hand: a typo would
// otherwise read as a disagreement with the implementation.
//
// They are for PLAIN keys, which every key they are called with is. A key that
// is not plain is composed by the two helpers below, and the split is on
// purpose: the rows that use those are asserting the quoting itself, so the
// expectation has to say strconv.Quote out loud rather than route through a
// predicate this file also implements.
func compareMCPServerPath(key string) string {
	return compareMCPPath + "." + key
}

func compareMCPFieldPath(key, field string) string {
	return compareMCPServerPath(key) + "." + field
}

// compareMCPQuotedServerPath and compareMCPQuotedFieldPath are where a finding
// sits when the server key is NOT plain: the key is delimited with
// strconv.Quote, which escapes its control characters and makes an interior dot
// unambiguous.
//
// Written as strconv.Quote of the key rather than as a literal string, because
// the escaping is exactly what these rows assert and a hand-written expectation
// would be asserting one reader's idea of it.
func compareMCPQuotedServerPath(key string) string {
	return compareMCPPath + "." + strconv.Quote(key)
}

func compareMCPQuotedFieldPath(key, field string) string {
	return compareMCPQuotedServerPath(key) + "." + field
}

// compareMCPWidthMode says how a row states the two widths a finding must
// carry. The zero value pins nothing, so a row that omits the widths asserts
// nothing about them rather than accidentally demanding two zeroes.
type compareMCPWidthMode int

const (
	// compareMCPWidthModeFree pins neither width. It is used only where the
	// design fixes no count -- see the mcpOAuth-is-not-an-object row.
	compareMCPWidthModeFree compareMCPWidthMode = iota

	// compareMCPWidthModeString means the row states both counts literally:
	// the DECODED rune count of a string value on each side, and zero where
	// there is no string to measure.
	compareMCPWidthModeString

	// compareMCPWidthModeRawText means the row states both counts literally as
	// the rune count of the value's RAW JSON TEXT on the side that carries it,
	// and zero on the side that does not. It is what a field-set finding about
	// a field that is not a string is measured with: an object and a number
	// have no decoded string, and measuring them as one answers zero on a side
	// that plainly carried something.
	compareMCPWidthModeRawText

	// compareMCPWidthModeEntry means the widths are the raw JSON rune counts
	// of the entry the finding's path names, measured from the fixture pair by
	// the test, and zero on a side that does not carry the entry. An object has
	// no other character count.
	compareMCPWidthModeEntry
)

// compareMCPWidth is what a row claims about one finding's two widths.
type compareMCPWidth struct {
	mode   compareMCPWidthMode
	before int
	after  int
}

// compareMCPWidthOfString states both counts of a string value directly.
func compareMCPWidthOfString(before, after int) compareMCPWidth {
	return compareMCPWidth{mode: compareMCPWidthModeString, before: before, after: after}
}

// compareMCPWidthOfRawText states both counts of a value that is not a string
// directly, as the rune count of the JSON text the file spends on it.
func compareMCPWidthOfRawText(before, after int) compareMCPWidth {
	return compareMCPWidth{mode: compareMCPWidthModeRawText, before: before, after: after}
}

// compareMCPWidthOfEntry defers to the fixture: the raw rune count of the whole
// entry on each side.
var compareMCPWidthOfEntry = compareMCPWidth{mode: compareMCPWidthModeEntry}

// compareMCPWidthUnpinned asserts nothing, and is used only where no
// requirement fixes a count.
var compareMCPWidthUnpinned = compareMCPWidth{mode: compareMCPWidthModeFree}

// compareMCPFinding is one CR-4 finding a row expects, stripped to what R4.1 to
// R4.4 and the design fix: where the damage sits, what shape it took, and what
// the two widths must be.
//
// The rule is not a field: every finding this table judges is CR-4, and the
// filter that selects them is the rule name.
type compareMCPFinding struct {
	path  string
	kind  string
	width compareMCPWidth
}

// compareMCPCase is one before/after pair of mcpOAuth blocks and the CR-4
// findings it must produce.
//
// Only the MCP block varies. Both documents are built by compareMCPDocument
// around the same organization identifier, and the account block always
// switches from alfa to bravo with bravo requested, so CR-1, CR-2 and CR-3 are
// silent by construction on every row that does not deliberately remove the MCP
// key -- checked mechanically by compareRequireOnlyTheMCPBlockDiffers rather
// than promised in a comment.
type compareMCPCase struct {
	name string

	// beforeBlock and afterBlock are the raw JSON text of the mcpOAuth value on
	// each side. The empty string means the document does not carry the key at
	// all.
	beforeBlock string
	afterBlock  string

	// want is the complete set of CR-4 findings, in any order. Nil means CR-4
	// must say nothing about this pair.
	want []compareMCPFinding

	// requireHealthy additionally demands that NO rule found anything. It is
	// set on the rows that are clean under all six, and it is what catches the
	// comparator that reports damage on every input -- that one satisfies every
	// violating row in this table.
	requireHealthy bool

	why string
}

var compareMCPCases = []compareMCPCase{
	{
		name:        "a-server-entry-vanished-after-the-operation",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock:  compareMCPBaseServers.without(compareMCPAlphaKey).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "R4.1, and I-1's measured damage: this is what `claude logout` did to the real file. Exactly one finding -- the field-set, emptied and lost-renewability clauses judge servers present on BOTH sides, and an entry that is gone has no fields to compare, so an implementation that ran them anyway reports a handful of findings about an entry that is not there",
	},
	{
		name:        "a-server-whose-map-key-is-not-its-server-name-vanished",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock:  compareMCPBaseServers.without(compareMCPCharlieKey).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPCharlieKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "R4.1 where the key and the serverName disagree. The path must name the MAP KEY: testdata/README.md lists key == serverName as inferred rather than measured, so a comparator that walked serverName would make its verdict depend on an open question and would report a path the file does not contain. It fails this row and passes every other one",
	},
	{
		name:        "a-server-entry-appeared-that-was-not-there-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock:  compareMCPBaseServers.plus(compareMCPDeltaKey, compareMCPDeltaEntry).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPDeltaKey),
				kind:  "added",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "R4.1's mirror. A server the operation invented is damage even though nothing was lost: the file no longer describes what the one before it did, and every operation after this one will faithfully preserve whatever was made up. The before width must be zero -- there was no entry to measure -- and a comparator that only walked the before block never visits this key at all",
	},
	{
		name:        "an-entry-lost-a-field-it-carried-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "scope"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaScope), 0),
			},
		},
		why: "R4.2: the entry survived and its field set did not. One finding and no more -- the emptied clause needs the field on both sides, and the refresh token is untouched, so an implementation that reported lost renewability here would be telling an operator this entry can no longer renew when it plainly can",
	},
	{
		name:        "an-entry-gained-a-field-it-did-not-carry-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.clientSecret = compareMCPQuoted(compareMCPAlphaSecret)
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "clientSecret"),
				kind:  "added",
				width: compareMCPWidthOfString(0, compareRunes(compareMCPAlphaSecret)),
			},
		},
		why: "R4.2 in the other direction. 'Differs' is a set comparison and not a subset one: a writer that added a field the previous file did not describe changed the entry as surely as one that dropped a field, and a comparator that only looked for losses says nothing here",
	},
	{
		name:        "an-entry-lost-the-discovery-state-object-it-carried-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.discoveryState = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "discoveryState"),
				kind:  "missing",
				width: compareMCPWidthOfRawText(compareRunes(compareMCPDiscoveryState), 0),
			},
		},
		why: "R4.2 on a field that is NOT a string, which is where a width taken as a decoded string lies outright. An object has no decoded string, so measuring it as one answers zero and the finding renders 'missing 0 -> 0 chars' -- an operator reading that is told there was nothing there, which is the opposite of what a missing finding means and the same misreading the CR-2 width helper already calls wrong. The count is the rune count of the raw JSON text, which is the only character count an object has",
	},
	{
		name:        "an-entry-lost-the-expires-at-number-it-carried-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.expiresAt = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "expiresAt"),
				kind:  "missing",
				width: compareMCPWidthOfRawText(compareRunes(compareMCPAlphaExpiresAtRaw), 0),
			},
		},
		why: "The same width rule on a number rather than an object, and expiresAt is not an arbitrary choice: testdata/README.md records I-2's damage as zeroing accessToken, expiresAt and refreshToken, so this is a field the measured damage actually touches. The refresh token is intact, so R4.4 stays silent and this row is one finding",
	},
	{
		name:        "the-unauthorized-entry-gained-an-expires-at-number",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPBravoKey, func(entry *compareMCPEntry) {
			entry.expiresAt = compareMCPBravoExpiresAtRaw
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPBravoKey, "expiresAt"),
				kind:  "added",
				width: compareMCPWidthOfRawText(0, compareRunes(compareMCPBravoExpiresAtRaw)),
			},
		},
		why: "R4.2's other direction with the same width rule, on the registered-but-never-authorized entry: a writer that invented an expiry for a server that was never authorized wrote something the previous file did not describe. The before count is zero because the key was absent, and the after count is the raw text's -- a zero there would say the writer added nothing",
	},
	{
		name: "the-unauthorized-entry-gained-the-discovery-state-object-it-did-not-carry",
		beforeBlock: compareMCPBaseServers.with(compareMCPBravoKey, func(entry *compareMCPEntry) {
			entry.discoveryState = ""
		}).json(),
		afterBlock: compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPBravoKey, "discoveryState"),
				kind:  "added",
				width: compareMCPWidthOfRawText(0, compareRunes(compareMCPDiscoveryState)),
			},
		},
		why: "An OBJECT gained rather than a number, so the raw-text width is pinned in both directions and on both kinds of non-string value. An implementation that special-cased only the missing side would pass the two rows above and fail this one",
	},
	{
		name:        "an-entry-access-token-went-from-a-value-to-an-empty-string",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = `""`
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaAccess), 0),
			},
		},
		why: "R4.3, and the row a key-list comparison misses entirely: the key set is identical on both sides and the entry is damaged. The kind must be emptied rather than missing -- the key is still there, and 'the writer dropped a key' and 'the writer blanked a value' are two bugs with two fixes. The refresh token survived intact, so R4.4 must stay silent: this entry can still renew itself",
	},
	{
		name:        "an-entry-access-token-was-replaced-by-the-json-null-literal",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = "null"
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaAccess), 0),
			},
		},
		why: "THE row this amendment exists for: an access token replaced by null while the refresh token stays intact. Every other clause is correctly silent -- the field set did not change, the entry can still renew itself, and CR-3 excludes mcpOAuth because CR-4 judges it -- so a comparator reading R4.3 as 'became the empty string' reports NOTHING and the whole report answers Healthy() on a file whose access token is gone. testdata/README.md records I-2's damage as zeroing accessToken, expiresAt and refreshToken; nothing says the writer zeroes with \"\" rather than with null, and the gate must not depend on which it picked. Exactly one finding at the FIELD, with the before token's decoded count and zero after: there is no string left to measure, and a comparator that counted null's four raw characters would be reporting a width for a token that is not there",
	},
	{
		name:        "an-entry-access-token-was-replaced-by-a-json-number",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPStrayNumber
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaAccess), 0),
			},
		},
		why: "The same hole with a different filler, and it is the shape a writer that put a timestamp in the wrong field produces. The clause is about LOSING the string, not about landing on null in particular: an implementation that widened R4.3 by adding one null check passes the row above and fails this one",
	},
	{
		name:        "an-entry-scope-was-replaced-by-a-json-object",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPDiscoveryState
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "scope"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaScope), 0),
			},
		},
		why: "A string field that became an OBJECT, on a field no token clause names -- R4.3 is about every field of the entry and not about the three the design happens to discuss. The after width is zero even though the object's raw text is long: the finding is about the string that was lost, and there is none left",
	},
	{
		name:        "an-entry-scope-was-replaced-by-a-json-array",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPStrayArray
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "scope"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaScope), 0),
			},
		},
		why: "The same transition onto an ARRAY, which is the one a writer splitting a space-separated scope into a list produces. Whatever the intent, the file no longer holds the string the one before it held, and no other rule in the story would say so",
	},
	{
		name:        "an-entry-scope-was-replaced-by-a-json-boolean",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPStrayBoolean
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "scope"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaScope), 0),
			},
		},
		why: "The last of the five JSON types a string can be replaced by, listed so the clause is pinned as 'is no longer a non-empty string' rather than as a list of the shapes somebody thought of. A boolean is the smallest of them and the easiest for a hand-rolled type switch to forget",
	},
	{
		name: "an-entry-access-token-was-already-the-json-null-literal-on-both-sides",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = "null"
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = "null"
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "The boundary the widened clause must not cross: the after side is not a non-empty string, and NOTHING was lost, because the before side was not one either. R4.3 is a transition out of a non-empty string and never a property of the after document -- an implementation that fires on 'after is not a non-empty string' reports this pair as damaged and would report the same about every field the real file carries as a number or an object",
	},
	{
		name: "an-entry-access-token-was-already-a-number-on-both-sides",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPStrayNumber
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPStrayNumber
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "The same boundary for the other way a value can fail to be a string, and it is the one that guards the real file: every authorized entry carries expiresAt as a NUMBER on both sides, so a clause that fired on any non-string after value would report a finding for every server on every healthy run",
	},
	{
		name:        "an-entry-refresh-token-key-survived-with-an-empty-value",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = `""`
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "refreshToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
		},
		why: "R4.3 and R4.4 at once, and the row that pins them apart. Two findings at two paths: the field was blanked, and the ENTRY can no longer renew itself. They are different statements about different things -- one names the value, the other the capability -- which is why R4.4 reports at the entry and why this is not one finding reported twice. Both carry the refresh token's decoded counts, because both are about that value",
	},
	{
		name:        "an-entry-refresh-token-key-was-removed",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "refreshToken"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
		},
		why: "R4.2 and R4.4 on the same edit, and the pair of kinds is the assertion: the field is MISSING, because the key is gone, while the entry is EMPTIED, because renewability is what it lost. An implementation that only checked for an empty refreshToken string says nothing here, and this is the shape the design's dropRefresh double produces",
	},
	{
		name:        "an-entry-refresh-token-was-replaced-by-the-json-null-literal",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = "null"
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "refreshToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
		},
		why: "TWO findings, and the pair is now symmetric with the \"\" row above -- which is the whole point of widening R4.3. The token was a non-empty string and is not one any more, whichever of null and \"\" the writer picked, so the FIELD was emptied; and the entry lost the ability to renew itself, so the ENTRY was emptied too. Reporting only the entry, as a narrow R4.3 does, tells an operator the capability is gone without ever naming the field that lost it -- and on a field that is not refreshToken the same narrowness reports nothing at all. Both findings carry the before token's decoded count and zero after: null is not a string and there is nothing left to measure, so a comparator that counted its four raw characters would be reporting a width for a token that is not there",
	},
	{
		name:        "an-entry-refresh-token-was-blanked-to-a-single-space",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = compareMCPWhitespaceRaw
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "refreshToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
		},
		why: "The narrowest surviving version of the false-healthy hole this table already closed for null, a number, an object and an array: a refresh token blanked to a single SPACE. It still decodes as a JSON string and it is not \"\", so a predicate that asks only whether the text differs from the empty string answers yes, both clauses stay silent, and the whole report answers Healthy() on an entry that now needs a browser round trip. Two findings, exactly the pair the \"\" row produces: the FIELD was emptied, and the ENTRY lost its renewability. Both carry the before token's decoded count and ZERO after -- what is left is not a usable value, and a width of one would tell an operator a character of the token survived",
	},
	{
		name:        "an-entry-access-token-was-blanked-to-a-tab",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPTabRaw
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaAccess), 0),
			},
		},
		why: "The same transition onto a whitespace character that is not the space, which is what pins the boundary as \"carries no non-whitespace character\" rather than as \"is not a single space\": an implementation that widened the predicate by hard-coding one character passes the row above and reports nothing here. One finding and no more -- this entry's refresh token is untouched, so R4.4 must stay silent and an implementation that fired it would tell an operator a capability was lost that is plainly still there",
	},
	{
		name: "an-entry-scope-was-already-whitespace-only-on-both-sides",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPWhitespaceRaw
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPWhitespaceRaw
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "The boundary the amendment must not cross, and it is the one the null-on-both-sides row already draws: NOTHING was lost, because the before side was not a usable value either. R4.3 is a transition out of a usable string and never a property of the after document. This row is also where a comparator that judges its two sides by DIFFERENT predicates fails first -- old on the before side, amended on the after -- which is the likeliest way to implement this amendment wrongly",
	},
	{
		name: "an-entry-access-token-went-from-whitespace-to-the-empty-string",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPWhitespaceRaw
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = `""`
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "A DECISION written down as a row so nobody later reads it as an oversight: the before side was already not a usable value, so nothing was lost and nothing is reported -- even though the after side is \"\", the most familiar shape this damage takes. Reporting it would make the clause a claim about the AFTER document, which is the snapshot reading every other row in this table exists to rule out. It is reported today, because \" \" reads as usable, and that is the same predicate this amendment corrects",
	},
	{
		name: "an-entry-whose-refresh-token-is-whitespace-only-on-both-sides-lost-its-access-token",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = compareMCPWhitespaceRaw
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.refreshToken = compareMCPWhitespaceRaw
			entry.accessToken = "null"
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaAccess), 0),
			},
		},
		why: "R4.4 cannot fire for an entry that never carried a usable refresh token, whatever else the operation did to it: this entry needed a browser round trip before the operation and needs one after, and lost renewability is a TRANSITION. Exactly one finding, at the token that really was lost -- an implementation that judged the two sides by different predicates would add an entry-level emptied here and name a capability that was never there, on top of the field finding that is correct",
	},
	{
		name: "an-entry-lost-a-field-whose-value-was-only-whitespace",
		beforeBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPWhitespaceRunRaw
		}).json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "scope"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPWhitespaceRun), 0),
			},
		},
		why: "The width half of the amendment, and the row that keeps it from leaking into the measurement. The field set changed, so this is R4.2 and the kind is missing rather than emptied -- and the before width is the TWO characters the file really spent on that value, not zero. Whether a value is usable is a judgement the rules make; a width answers a different question, how much of a value there was, and an implementation that trimmed inside the width function too would render \"missing 0 -> 0 chars\" here, which asserts there was nothing there",
	},
	{
		name:        "the-unauthorized-entry-lost-a-field-it-carried-before",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPBravoKey, func(entry *compareMCPEntry) {
			entry.clientSecret = ""
		}).json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPFieldPath(compareMCPBravoKey, "clientSecret"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPBravoSecret), 0),
			},
		},
		why: "R4.2 applied to a registered-but-never-authorized entry: being unauthorized is not an exemption from the rules, it is a healthy STATE. Exactly one finding, and the discriminator is what is absent from it -- accessToken is \"\" on both sides, and an implementation that read the after document as a snapshot would add an emptied finding for it here and on every other row in this table",
	},
	{
		name:        "every-authorized-entry-lost-its-refresh-token-at-once",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.
			with(compareMCPAlphaKey, func(entry *compareMCPEntry) { entry.refreshToken = "" }).
			with(compareMCPCharlieKey, func(entry *compareMCPEntry) { entry.refreshToken = "" }).
			json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMCPAlphaKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPAlphaKey, "refreshToken"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPAlphaRefresh), 0),
			},
			{
				path:  compareMCPServerPath(compareMCPCharlieKey),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPCharlieRefresh), 0),
			},
			{
				path:  compareMCPFieldPath(compareMCPCharlieKey, "refreshToken"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMCPCharlieRefresh), 0),
			},
		},
		why: "R4.2 and R4.4 across the whole block, which is what one switcher bug actually looks like. Four findings and not the first one: a report that stopped early turns a single fix into several runs of a hundred-iteration harness. Each pair carries ITS OWN entry's token width, so an implementation that measured one entry and reported it for every entry is caught here rather than in production",
	},
	{
		name:        "the-whole-mcp-block-was-replaced-by-a-value-that-is-not-an-object",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock:  `"the-writer-put-a-string-here"`,
		want: []compareMCPFinding{
			{
				path:  compareMCPPath,
				kind:  "changed",
				width: compareMCPWidthUnpinned,
			},
		},
		why: "The hole CR-4 has to close rather than step around. CR-2 is silent because the key is on both sides, and CR-3 excludes mcpOAuth precisely because CR-4 judges it -- so if CR-4 also said nothing, a block replaced wholesale would pass every rule in the story. One finding at the block itself and no entry comparison attempted: there are no entries to compare, and inventing findings for the three that vanished would describe a walk that never happened. The widths are not asserted because no requirement fixes a count for this case",
	},
	{
		name:        "the-mcp-block-is-absent-after-the-operation",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock:  "",
		want:        nil,
		why:         "CR-4 is silent when the block is not there: CR-2 already reports mcpOAuth missing, and a block that is absent has no entries to judge. Asserted as an empty CR-4 set rather than through Healthy(), because the CR-2 finding on this pair is correct and this row is not about it. An implementation that reported one CR-4 finding per lost entry would bury the one finding that matters under three that repeat it",
	},
	{
		name:        "the-mcp-block-was-not-there-before-the-operation",
		beforeBlock: "",
		afterBlock:  compareMCPBaseServers.json(),
		want:        nil,
		why:         "The same silence from the other side, and it is not symmetric by accident: a comparator that treated an absent before block as an empty one would report every server in the after document as added. CR-2 names the key that appeared, which is the whole of what is knowable here",
	},
	{
		name:        "a-server-whose-key-decodes-to-two-lines-vanished",
		beforeBlock: compareMCPBaseServers.plus(compareMCPEchoKey, compareMCPEchoEntry).json(),
		afterBlock:  compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedServerPath(compareMCPEchoKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "R4.1 with the one piece of data in a finding that comes out of the FILE rather than out of this package. The key is legal JSON and decodes with a newline in it, so a path composed bare renders a second line inside a report that writes one finding per line -- and this key's second line is the healthy verdict verbatim, so the report contradicts itself and a grep for it comes back wrong. The path must delimit the key with strconv.Quote, which escapes the newline and keeps the whole key: no truncation and no cap, because the server's identity is the one thing a damage report must not lose. This row is also checked by the rendering assertion every row runs -- one line per finding, and no line reading as the healthy verdict",
	},
	{
		name:        "a-server-whose-key-contains-a-dot-vanished",
		beforeBlock: compareMCPBaseServers.plus(compareMCPFoxtrotKey, compareMCPFoxtrotEntry).json(),
		afterBlock:  compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedServerPath(compareMCPFoxtrotKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "A key that forges nothing and is ambiguous instead: a path is object keys joined by dots, so a key carrying dots leaves a reader unable to say where the server name ends. Quoting delimits it. The entry widths are the raw JSON counts of the entry the key holds, which pins that the quoting changed the path and not what the finding measures",
	},
	{
		name:        "a-field-was-emptied-inside-a-server-whose-key-contains-a-dot",
		beforeBlock: compareMCPBaseServers.plus(compareMCPFoxtrotKey, compareMCPFoxtrotEntry).json(),
		afterBlock: compareMCPBaseServers.
			plus(compareMCPFoxtrotKey, compareMCPFoxtrotEntry).
			with(compareMCPFoxtrotKey, func(entry *compareMCPEntry) { entry.accessToken = "null" }).
			json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedFieldPath(compareMCPFoxtrotKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPFoxtrotAccess), 0),
			},
		},
		why: "The two amendments meeting: an access token replaced by null inside a server whose key is not plain. The path keeps composing below the quoted key -- mcpOAuth.\"...\".accessToken -- so the field name stays outside the quotes and a reader can still tell the two apart. An implementation that quoted the whole tail, or that stopped composing once it quoted, fails here and passes both rows above",
	},
	{
		name:        "a-server-whose-key-is-the-empty-string-vanished",
		beforeBlock: compareMCPBaseServers.plus(compareMCPEmptyKey, compareMCPKeyProbeEntry).json(),
		afterBlock:  compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedServerPath(compareMCPEmptyKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "The non-empty half of \"plain\", and it is the clause an implementation is likeliest to leave out because an empty key looks harmless. Composed bare the path is mcpOAuth. with nothing after it, which reads as a report that was cut off mid-word rather than as a server whose key really is empty -- and an operator cannot act on damage they cannot name. Quoted it is mcpOAuth.\"\", which says exactly what the file holds",
	},
	{
		name:        "a-server-whose-key-contains-a-quote-vanished",
		beforeBlock: compareMCPBaseServers.plus(compareMCPQuoteKey, compareMCPKeyProbeEntry).json(),
		afterBlock:  compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedServerPath(compareMCPQuoteKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "The last clause of \"plain\": a key carrying the delimiter the quoted form uses. Left bare it puts an unescaped quote into a path that is not quoted, so nothing in the rendered line says whether the quote is part of the key or the start of something the comparator added; escaped by strconv.Quote it round trips exactly, which is what this row checks by composing its expectation the same way",
	},
	{
		name:        "a-server-whose-key-carries-spaces-and-the-healthy-verdict-vanished",
		beforeBlock: compareMCPBaseServers.plus(compareMCPHotelKey, compareMCPKeyProbeEntry).json(),
		afterBlock:  compareMCPBaseServers.json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedServerPath(compareMCPHotelKey),
				kind:  "missing",
				width: compareMCPWidthOfEntry,
			},
		},
		why: "R4.1 with a server key that passes every clause of plain today -- printable throughout, no dot, no quote -- because strconv.IsPrint is true of the ASCII space. Composed bare the finding is ONE line whose tail is the healthy verdict verbatim: the line count is right, no line equals the verdict, and both guards this table had before the amendment pass while a grep over the damaged report matches. The space is to a rendered line what the dot is to a path, and only the dot got a clause. The rendering assertion every row runs is what catches it, and it had to be strengthened to do so",
	},
	{
		name:        "a-field-was-emptied-inside-a-server-whose-key-ends-in-a-backslash",
		beforeBlock: compareMCPBaseServers.plus(compareMCPIndiaKey, compareMCPKeyProbeEntry).json(),
		afterBlock: compareMCPBaseServers.
			plus(compareMCPIndiaKey, compareMCPKeyProbeEntry).
			with(compareMCPIndiaKey, func(entry *compareMCPEntry) { entry.accessToken = "null" }).
			json(),
		want: []compareMCPFinding{
			{
				path:  compareMCPQuotedFieldPath(compareMCPIndiaKey, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMCPProbeAccess), 0),
			},
		},
		why: "The clause plainKey's comment argues against, and strconv.Quote is what settles it: Quote escapes by IsPrint PLUS two unconditional characters, the delimiter \" -- already excluded -- and the backslash, which is not. Composed bare this path reads mcpOAuth.example-india\\.accessToken, where \\. is an escaped separator under the convention the quoted form uses one line away, so a reader cannot tell where the server name ends. Quoted, the key round trips and the field name stays outside the quotes, which is the composition the dotted-key row already pins",
	},
	{
		name:        "an-authorized-entry-had-its-tokens-renewed",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPQuoted(compareMCPAlphaAccessRenewed)
			entry.refreshToken = compareMCPQuoted(compareMCPAlphaRefreshRenewed)
			entry.expiresAt = "1816539600000"
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "I-1 verbatim: same keys, different values is HEALTH -- MCP tokens rotate hourly on their own, and this is the false positive that makes a content hash useless as a gate. The field set is intact and every new value is non-empty, so no clause fires. This row is CR-5's clause arriving early on purpose: a CR-4 that reported it would have to be weakened in 2.5, and weakening a rule to get a later sub-task green is how a gate stops gating",
	},
	{
		name:        "an-entry-scope-changed-value-while-its-field-set-stayed",
		beforeBlock: compareMCPBaseServers.json(),
		afterBlock: compareMCPBaseServers.with(compareMCPAlphaKey, func(entry *compareMCPEntry) {
			entry.scope = compareMCPQuoted(compareMCPAlphaScopeReduced)
		}).json(),
		want:           nil,
		requireHealthy: true,
		why:            "The same clause on a field CR-5 does not name, which is what makes this row worth its own line: CR-4 has four clauses and none of them reports a value change. An implementation that added a general 'this field differs' comparison would pass the renewal row by exempting the three token fields and still fail here -- and it would report every re-scoped server on the real file as damaged. A CHANGED value is never damage, and only a transition OUT of a non-empty string is",
	},
	{
		name:           "the-switch-touched-nothing-inside-the-mcp-block",
		beforeBlock:    compareMCPBaseServers.json(),
		afterBlock:     compareMCPBaseServers.json(),
		want:           nil,
		requireHealthy: true,
		why:            "The healthy pair, and the assertion the registered-but-never-authorized entry exists for: it carries accessToken \"\" with refreshToken, expiresAt and scope absent, on both sides, and that is the state three of the seven real servers are in. A comparator that judged the after document on its own reports it as damage and rejects the real file on sight. Asserted through Healthy() rather than an empty finding set, which also rules out the comparator that reports damage on every input",
	},
}

// TestCompareReportsMCPServersFieldsAndRefreshTokens pins CR-4: the MCP block
// keeps its servers, each entry keeps its fields, no field is blanked, and no
// entry loses its ability to renew itself (R4.1, R4.2, R4.3, R4.4).
//
// Each row is judged on the CR-4 findings alone, compared as a complete set --
// never on the report's total, which CR-1 and CR-2 already contribute to on
// some of these pairs. "Reports a finding naming that server" is pinned as
// path, kind and both widths together: a comparator that answered one wrong
// finding for every input satisfies a non-emptiness check and diagnoses
// nothing.
func TestCompareReportsMCPServersFieldsAndRefreshTokens(t *testing.T) {
	for _, tc := range compareMCPCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before", compareMCPDocument(compareAccountAlfa, tc.beforeBlock))
			after := compareParseFixture(t, "after", compareMCPDocument(compareAccountBravo, tc.afterBlock))

			// The row's own promise, checked rather than trusted: nothing
			// outside the MCP block differs, and the account block moved to the
			// account that was requested. Without this a row could quietly
			// violate CR-1 or CR-3 and fail for a reason that has nothing to do
			// with the MCP block it is about.
			compareRequireOnlyTheMCPBlockDiffers(t, before, after)

			report := Compare(before, after, json.RawMessage(compareAccountBravo))

			// Before anything else reads the report, and deliberately not
			// last: the rows whose server key is not plain fail the identity
			// check below with a Fatal, and the property this checks -- that a
			// key cannot forge a line of the rendering -- would then never be
			// asserted on the very rows that exist for it.
			compareRequireNoForgedReportLine(t, report)

			if tc.requireHealthy && !report.Healthy() {
				t.Fatalf("Compare reports damage on a pair that is compliant under every rule this "+
					"story defines. %s\n--- report ---\n%s", tc.why, report.String())
			}

			got := compareMCPFindingsOf(report)

			want := slices.Clone(tc.want)
			slices.SortFunc(want, compareMCPFindingOrder)

			// Fatal rather than an error: the width checks below read the two
			// lists in step, and comparing widths across findings that do not
			// describe the same damage would report a second failure that is
			// only an artefact of the first.
			if !compareMCPIdentitiesMatch(got, want) {
				t.Fatalf("Compare reported the CR-4 findings [%s], want exactly [%s]. %s\n"+
					"--- whole report ---\n%s",
					compareFormatMCPFindings(got), compareFormatMCPWants(want), tc.why, report.String())
			}

			for i, finding := range got {
				compareRequireMCPWidth(t, finding, want[i].width, before, after)
			}

			// A report carrying findings must not answer Healthy(). Healthy()
			// is what the harness turns into a pass or a fail, so a damaged
			// pair that reads healthy is the whole gate turning green.
			if len(want) > 0 && report.Healthy() {
				t.Errorf("Compare reports the pair as Healthy() while CR-4 found [%s]. %s",
					compareFormatMCPFindings(got), tc.why)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers for the CR-4 table
// ---------------------------------------------------------------------------

// compareMCPRule is the rule every finding in this table belongs to. Findings
// from any other rule are filtered out rather than counted: CR-2 reports on the
// two rows where the block is absent on one side, and that is correct
// behaviour rather than a regression.
const compareMCPRule = "CR-4"

// compareRequireOnlyTheMCPBlockDiffers fails when a fixture pair differs
// anywhere except the MCP block, or when the switch itself did not happen.
//
// Three checks, and each closes a way a row could fail for a reason it is not
// about:
//
//   - every top-level key outside the account block and the MCP block is on
//     both sides and canonically unchanged, so CR-2 and CR-3 stay silent;
//   - the after account block IS the requested one, so CR-1's mistargeted
//     clause stays silent;
//   - the before account block is a different one, so CR-1's unswitched clause
//     stays silent.
//
// The last two are what make requireHealthy a statement about CR-4 at all: a
// row that forgot to switch accounts would fail Healthy() with CR-1 findings
// and tell whoever read it nothing about the MCP block.
//
// Failures name keys and byte counts only, never a value.
func compareRequireOnlyTheMCPBlockDiffers(t *testing.T, before, after Document) {
	t.Helper()

	for _, key := range compareKeyUnion(before, after) {
		if key == compareAccountPath || key == compareMCPPath {
			continue
		}

		beforeValue, hadBefore := before.Get(key)
		afterValue, hasAfter := after.Get(key)

		if !hadBefore || !hasAfter {
			t.Fatalf("the fixture carries the top-level key %q on one side only. Only the MCP block "+
				"and the account block may differ in this table, or the row starts failing under a "+
				"rule it was never about. The fixture is the mistake here", key)
		}

		if !equalJSON(beforeValue, afterValue) {
			t.Fatalf("the fixture's %q differs between before (%d bytes) and after (%d bytes). That is "+
				"damage under CR-3 and would make the row fail for the wrong reason. The fixture is "+
				"the mistake here", key, len(beforeValue), len(afterValue))
		}
	}

	beforeAccount, hadBefore := before.Get(compareAccountPath)
	afterAccount, hasAfter := after.Get(compareAccountPath)

	if !hadBefore || !hasAfter {
		t.Fatalf("the fixture is missing the account block on one side. Every pair in this table must " +
			"be a switch that CR-1 has nothing to say about. The fixture is the mistake here")
	}

	if !equalJSON(afterAccount, json.RawMessage(compareAccountBravo)) {
		t.Fatalf("the fixture's after account block (%d bytes) is not the account this table requests. "+
			"CR-1 would report it as mistargeted and the row would fail for the wrong reason. The "+
			"fixture is the mistake here", len(afterAccount))
	}

	if equalJSON(beforeAccount, afterAccount) {
		t.Fatalf("the fixture's account block (%d bytes) is the same on both sides, so nothing was "+
			"switched and CR-1 would report the pair as unswitched. The fixture is the mistake here",
			len(beforeAccount))
	}
}

// compareRequireNoForgedReportLine fails when the rendered report carries a
// line the findings do not account for, or a line that reads as the healthy
// verdict while the report is damaged.
//
// It runs on EVERY row, not only on the two whose key is not plain, because
// the property is about the rendering and not about a fixture: one verdict line
// plus one line per finding is what R6.1 and R6.3 describe, and any excess line
// came out of the only piece of data in a finding that the file supplies -- the
// server key spliced into a path.
//
// # Why the failure messages count rather than quote
//
// No message below names the offending line, and that is deliberate. Printing it
// would put the forged verdict into this test's own output, where the next
// reader -- or the next grep over a CI log -- meets exactly the sentence the
// quoting exists to prevent. A count and a line number say what happened and
// where; the fixture keys are in this file for whoever needs the rest.
//
// # A line-equality check is necessary and is not sufficient
//
// strconv.IsPrint is true of the ASCII space -- Go's definition is "L, M, N, P,
// S and the ASCII space" -- so a key of printable characters and spaces is
// judged plain and spliced into a path bare, and it can END a finding line with
// the healthy verdict without that line ever being EQUAL to it. The count above
// is then right, the loop below finds nothing, and a grep over a damaged report
// matches: two of the three readers the quoting is justified by -- an operator,
// a grep, a log scraper -- are handed a verdict the comparator never reached.
//
// So the question the loop cannot ask is asked once more over the whole
// rendering, outside the quotes: the verdict text may appear only INSIDE a
// quoted segment, where the delimiters say it is a key the file supplied rather
// than a verdict this package wrote. That is where the keys in this file which
// carry the verdict inside them are already expected to keep it, so the
// strengthening costs those rows nothing and catches the spaced key they miss.
func compareRequireNoForgedReportLine(t *testing.T, report Report) {
	t.Helper()

	rendered := report.String()

	// One trailing newline per line, verdict included, so counting newlines
	// counts lines. A healthy report is the verdict alone: 1 == 0 + 1.
	lines := strings.Count(rendered, "\n")

	if want := len(report.Findings) + 1; lines != want {
		t.Errorf("the rendered report spans %d lines while carrying %d findings, want %d -- one "+
			"verdict line and one line per finding (R6.1, R6.3). The extra line was not written by "+
			"this package: a Finding's rule, kind and widths are ours and so is every segment of its "+
			"path except the server KEY, which comes out of the file. A key that decodes with a "+
			"newline in it and is composed into the path bare renders a line of its own. The line is "+
			"not reproduced here on purpose",
			lines, len(report.Findings), want)
	}

	if report.Healthy() {
		return
	}

	for i, line := range strings.Split(rendered, "\n") {
		if line != compareMCPHealthyVerdictLine {
			continue
		}

		t.Errorf("line %d of a report carrying %d findings reads exactly as the healthy verdict "+
			"(R6.4). A server key composed into a path unquoted forged it, so the report states both "+
			"verdicts at once and anything reading it by line -- an operator, a grep, a log scraper "+
			"-- can be handed the wrong one. strconv.Quote on a key that is not plain escapes the "+
			"newline and the forgery with it",
			i+1, len(report.Findings))
	}

	// The check the loop above cannot make: a key of printable characters and
	// spaces ends a finding line with the verdict without the line ever equalling
	// it, and a grep does not care which of the two happened.
	if strings.Contains(compareUnquotedText(rendered), compareMCPHealthyVerdictLine) {
		t.Errorf("a report carrying %d findings states the healthy verdict OUTSIDE any quoted "+
			"segment (R6.4), on a line that is not equal to it -- so the line count and the "+
			"line-equality check above both pass while a grep over the report is handed the wrong "+
			"verdict. A key whose runes are all printable is spliced into a path bare, and "+
			"strconv.IsPrint is true of the ASCII space, so a key of words and spaces carries "+
			"whatever it likes into a finding line. The text is not reproduced here on purpose",
			len(report.Findings))
	}
}

// compareUnquotedText is the rendered report with every quoted segment removed:
// what is left is the text this package composed, with the parts a KEY
// contributed taken out of it.
//
// It exists so "the report does not state the healthy verdict" can be asked of a
// report that is ALLOWED to carry the verdict text inside a path. A key that
// decodes to that sentence is legal JSON, and the remedy for it is quoting
// rather than deletion -- so strings.Contains over the raw rendering would fail
// on the correctly quoted form and would be an assertion no implementation could
// satisfy. Outside the quotes there is nothing a key can reach.
//
// The scan is strconv.Quote's own grammar and nothing more: a quote opens or
// closes a segment, a backslash inside one escapes the byte after it, and every
// byte outside a segment is kept. Bytes rather than runes, because every
// character it decides on is ASCII and a UTF-8 continuation byte is never one of
// them. An unbalanced quote -- which only a wrong implementation can produce --
// swallows the rest of the text rather than failing, and the identity assertions
// report that row anyway.
func compareUnquotedText(rendered string) string {
	var out strings.Builder

	inQuotes := false
	escaped := false

	for i := 0; i < len(rendered); i++ {
		char := rendered[i]

		switch {
		case escaped:
			escaped = false

		case inQuotes && char == '\\':
			escaped = true

		case char == '"':
			inQuotes = !inQuotes

		case !inQuotes:
			out.WriteByte(char)
		}
	}

	return out.String()
}

// compareMCPFindingsOf returns the CR-4 findings a report holds, in an order
// this file fixes.
//
// The sort is here so a row does not depend on the order the implementation
// happens to append its findings in. Report.String has its own ordering
// requirement (R6.3) and its own test; the order of the Findings slice is not
// part of CR-4's contract, and pinning it here would invent one.
func compareMCPFindingsOf(report Report) []Finding {
	var out []Finding

	for _, finding := range report.Findings {
		if finding.Rule != compareMCPRule {
			continue
		}

		out = append(out, finding)
	}

	slices.SortFunc(out, func(a, b Finding) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}

		return strings.Compare(a.Kind, b.Kind)
	})

	return out
}

// compareMCPFindingOrder sorts expectations the way compareMCPFindingsOf sorts
// findings, so a row may list what it wants in whatever order reads best.
func compareMCPFindingOrder(a, b compareMCPFinding) int {
	if a.path != b.path {
		return strings.Compare(a.path, b.path)
	}

	return strings.Compare(a.kind, b.kind)
}

// compareMCPIdentitiesMatch reports whether the findings a report produced name
// the same path and kind as the ones a row expects, element by element.
//
// Widths are checked separately, because two of the four ways this table
// states them need the fixture pair to answer.
func compareMCPIdentitiesMatch(got []Finding, want []compareMCPFinding) bool {
	if len(got) != len(want) {
		return false
	}

	for i, finding := range got {
		if finding.Path != want[i].path || finding.Kind != want[i].kind {
			return false
		}
	}

	return true
}

// compareRequireMCPWidth fails when a finding's two widths are not the counts
// the design fixes for what it describes.
//
// Exact numbers here, unlike the CR-2 and CR-3 table, and that is not a change
// of taste: the design chooses the measurement for CR-4 explicitly -- a string
// field by its decoded rune count, a field that is not a string by its raw JSON
// text's rune count, a whole entry by its raw JSON rune count, and a
// lost-renewability finding by the refresh token's counts even though it sits
// at the entry. A width nobody pinned would let an implementation report the
// raw text of a string field, which counts two more for the quotes and tells an
// operator a blanked token still held two characters -- or measure an object as
// a string and report that a dropped one held nothing at all.
func compareRequireMCPWidth(t *testing.T, finding Finding, want compareMCPWidth, before, after Document) {
	t.Helper()

	switch want.mode {
	case compareMCPWidthModeFree:
		return

	case compareMCPWidthModeString:
		if finding.WidthBefore != want.before || finding.WidthAfter != want.after {
			t.Errorf("the CR-4 %s finding at %q reports widths %d -> %d, want %d -> %d (R6.1). A "+
				"string value is measured as the DECODED string's rune count, and as zero where "+
				"there is no string to measure -- absent, empty, or not a string. The raw JSON "+
				"text of the same field counts two more, for the quotes",
				finding.Kind, finding.Path, finding.WidthBefore, finding.WidthAfter,
				want.before, want.after)
		}

	case compareMCPWidthModeRawText:
		if finding.WidthBefore != want.before || finding.WidthAfter != want.after {
			t.Errorf("the CR-4 %s finding at %q reports widths %d -> %d, want %d -> %d (R6.1). This "+
				"field is not a JSON string on the side that carries it, so it has no decoded "+
				"string to count and is measured as the rune count of its RAW JSON TEXT. Measuring "+
				"it as a string answers zero, and a finding reading 0 -> 0 asserts there was "+
				"nothing there -- the opposite of what it means",
				finding.Kind, finding.Path, finding.WidthBefore, finding.WidthAfter,
				want.before, want.after)
		}

	case compareMCPWidthModeEntry:
		key := compareMCPServerKeyOfPath(t, finding.Path)

		wantBefore := compareMCPRawEntryWidth(t, before, key)
		wantAfter := compareMCPRawEntryWidth(t, after, key)

		if finding.WidthBefore != wantBefore || finding.WidthAfter != wantAfter {
			t.Errorf("the CR-4 %s finding at %q reports widths %d -> %d, want %d -> %d (R6.1). A "+
				"whole server entry is measured as the rune count of its raw JSON text, which is "+
				"the only character count an object has, and as zero on the side that does not "+
				"carry the entry -- a width taken from a value that is not there was invented",
				finding.Kind, finding.Path, finding.WidthBefore, finding.WidthAfter,
				wantBefore, wantAfter)
		}

	default:
		t.Fatalf("this test names a width mode it does not implement (%d); the mistake is in this "+
			"test file", int(want.mode))
	}
}

// compareMCPServerKeyOfPath recovers the server key a finding's path names, so
// the entry it refers to can be measured in the fixture.
//
// A key that is not plain is quoted into the path, so the segment after
// mcpOAuth. has to be unquoted again to index the block. strconv.Unquote is the
// exact inverse of the strconv.Quote the path composition uses, which is why
// this helper is a two-line round trip rather than a parser.
//
// The failure message carries the error and nothing else: strconv.Unquote
// reports a syntax error without echoing its input, and echoing it here would
// print a key that may decode to two lines.
func compareMCPServerKeyOfPath(t *testing.T, path string) string {
	t.Helper()

	key := strings.TrimPrefix(path, compareMCPPath+".")

	if !strings.HasPrefix(key, `"`) {
		return key
	}

	unquoted, err := strconv.Unquote(key)
	if err != nil {
		t.Fatalf("the segment of a CR-4 path after %q opens with a quote and does not unquote: %v. A "+
			"path composes a key that is not plain with strconv.Quote, so the two have to round "+
			"trip", compareMCPPath, err)
	}

	return unquoted
}

// compareMCPRawEntryWidth is the rune count of one server entry's raw JSON text
// in a document, and zero where the document does not carry that entry.
//
// It reads the fixture rather than the implementation: the block is decoded
// into json.RawMessage values, which keep the exact bytes each entry arrived
// as, and the count is taken with the standard library. A comparator that
// re-encoded an entry before measuring it would produce a different number and
// be caught here.
//
// A block that will not decode as an object is a mistake in this file, and the
// message says so -- the one row where that is the SUBJECT does not pin its
// widths and never reaches this helper.
func compareMCPRawEntryWidth(t *testing.T, doc Document, key string) int {
	t.Helper()

	block, ok := doc.Get(compareMCPPath)
	if !ok {
		return 0
	}

	var entries map[string]json.RawMessage
	if err := json.Unmarshal(block, &entries); err != nil {
		t.Fatalf("the fixture's %d-byte MCP block does not decode as an object of entries: %v. The "+
			"fixture, not the code under test, is the mistake here", len(block), err)
	}

	raw, ok := entries[key]
	if !ok {
		return 0
	}

	return compareRunes(string(raw))
}

// compareFormatMCPFindings renders findings for a failure message: path, kind
// and both counts. Every one of those is written by this package and none of
// them is ever built from a value, so the message is safe to print (I-17).
//
// The path goes through strconv.Quote, which is a display decision and not an
// assertion: a path that a wrong implementation composed from a key carrying a
// newline would otherwise break this message across lines and print the very
// forgery the table is about. Quoting keeps a failure message one line per
// finding whatever the implementation did.
func compareFormatMCPFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "no CR-4 findings"
	}

	parts := make([]string, 0, len(findings))
	for _, finding := range findings {
		parts = append(parts, strconv.Quote(finding.Path)+" "+finding.Kind+
			" "+strconv.Itoa(finding.WidthBefore)+"->"+strconv.Itoa(finding.WidthAfter))
	}

	return strings.Join(parts, "; ")
}

// compareFormatMCPWants renders a row's expectations in the same shape, minus
// the widths, which three of the four modes state as a measurement rather than
// as a number.
func compareFormatMCPWants(want []compareMCPFinding) string {
	if len(want) == 0 {
		return "no CR-4 findings"
	}

	parts := make([]string, 0, len(want))
	for _, finding := range want {
		parts = append(parts, strconv.Quote(finding.path)+" "+finding.kind)
	}

	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------------------
// CR-5 and CR-6: health is not damage, and a verdict is a function of its
// inputs alone (R5.1, R5.2, R5.3, R5.4)
// ---------------------------------------------------------------------------
//
// Two rules that turn nothing on. Every other rule in the story reports damage;
// these two say which correct files a comparator is FORBIDDEN to report, and
// they are the reason CR-4 is written as a transition over key sets and
// emptiness rather than as value equality:
//
//	R5.1  an authorized entry whose accessToken, refreshToken and expiresAt
//	      changed value, with its field set unchanged and every new value
//	      non-empty -> no finding for that entry;
//	R5.2  an entry carrying an empty accessToken with refreshToken, expiresAt
//	      and scope absent, identically before and after -> no finding for it;
//	R5.3  a pair whose only difference is R5.1's renewal on every authorized
//	      entry -> the whole comparison is healthy;
//	R5.4  the same pair compared twice -> the same verdict, having consulted
//	      no clock and no source of randomness.
//
// # Why these tests exist even where the code does not have to change
//
// A correct CR-4 already satisfies R5.1 and R5.2, and the CR-4 table above
// already has a row for each on a two-entry block. That makes these rules easy
// to mistake for a formality, and the mistake is expensive: what the two-entry
// rows pin is that TODAY'S implementation is lenient in two places, while what
// these rules state is a property of the comparator over the shape the real
// file actually has. The whole risk this story is about is a future edit that
// reintroduces value-equality thinking -- a "the tokens differ, report it"
// clause, a content hash, a struct decode -- and such an edit passes a
// two-entry toy far more easily than it passes four authorized entries renewed
// at once beside three that were never authorized.
//
// So the pair below is the MEASURED shape from testdata/README.md: seven
// mcpOAuth entries, four authorized and three registered-but-never-authorized.
// It is built inline from this file's own builders rather than read from the
// template files, because those carry placeholders a materialiser fills in and
// a comparator test has no business depending on that machinery.
//
// # The transition is the whole of the diagnosis
//
// A registered-but-never-authorized entry -- accessToken "", and refreshToken,
// expiresAt and scope absent entirely -- is HEALTHY, and it is shape-identical
// IN ISOLATION to what an authorized entry becomes when I-2's damage hits it.
// Nothing in the after document tells the two apart; only what the entry looked
// like BEFORE does.
//
// That claim is asserted rather than asserted-about: the transition row runs
// compareRequireShapeIdenticalEntries, which fails unless the damaged entry and
// a genuinely healthy unauthorized entry have the same field names with the
// same fields holding a non-empty string, in the same after document. A row
// whose "damage" were distinguishable from health by looking at one side would
// be testing something easier than the thing that matters, and this is what
// stops it from quietly becoming that.
//
// # Every antecedent is checked, not assumed
//
// A leniency rule tested with a fixture that does not satisfy its antecedent is
// vacuous, and vacuous is the one failure mode a "reports nothing" assertion
// cannot show. So every row checks its own inputs first:
//
//   - the two MCP blocks really differ, or a healthy verdict is trivially true;
//   - every entry the row calls renewed really changed, in all three fields,
//     with its field set and its emptiness unchanged -- which IS R5.1's
//     antecedent, spelled out;
//   - the three unauthorized entries really carry the registered-but-never-
//     authorized shape, byte-identical on both sides -- R5.2's antecedent.
//
// # Filtering, per entry, never totals
//
// R5.1 and R5.2 are statements about an ENTRY, so the assertion is per entry:
// the CR-4 findings at mcpOAuth.<server> and below are compared, as a complete
// set, against what the row expects there. A row that asserted only the report
// total would pass an implementation that stayed silent about the entry under
// test and invented a finding about another one.

// The seven map keys of the measured shape, in the order testdata/README.md
// numbers them: 1, 3, 4 and 6 are authorized, 2, 5 and 7 are registered and
// were never authorized.
//
// compareMixedKey3 is deliberately NOT its entry's serverName. The README lists
// key == serverName as one of three things INFERRED rather than measured, so a
// rule that read serverName would make its verdict depend on an open question
// and would report a path the file does not contain whenever the inference is
// wrong. Every path this section asserts is built from the KEY.
const (
	compareMixedKey1 = "example-alpha-documentation-search-01"
	compareMixedKey2 = "example-registry-2"
	compareMixedKey3 = "entry-charlie-03"
	compareMixedKey4 = "example-delta-observability-metrics"
	compareMixedKey5 = "example-echo-storage"
	compareMixedKey6 = "example-foxtrot-workspace-graphs"
	compareMixedKey7 = "srv-07"
)

// The values the four authorized entries hold before the operation, and the
// fresh ones a sanctioned renewal replaces them with.
//
// None is token-shaped. A real MCP token is 82 opaque characters; these are
// readable hyphenated phrases, because nothing that could be mistaken for a
// credential -- or that a secret scanner would flag -- is written into this
// repository, and testdata/README.md is explicit that there is no exception for
// this project's own files.
//
// Each renewed value is a different LENGTH from the one it replaces, on purpose:
// an implementation that reported a renewal would then be pinned on its widths
// as well as on its silence, and a same-length replacement could hide a
// comparator that measured rather than compared.
//
// The scopes are short readable strings. The real server 6 carries a
// 7726-character scope, and that width is the uniform template's job to keep;
// nothing in this table is a claim about how wide a scope is.
const (
	compareMixedAccess1  = "mcp-mixed-01-access-placeholder"
	compareMixedRefresh1 = "mcp-mixed-01-refresh-placeholder"
	compareMixedExpires1 = "1816536000001"
	compareMixedScope1   = "offline_access dataset_read"

	compareMixedAccess1Fresh  = "mcp-mixed-01-access-after-renewal-placeholder"
	compareMixedRefresh1Fresh = "mcp-mixed-01-refresh-after-renewal-placeholder"
	compareMixedExpires1Fresh = "1816539600001"

	compareMixedAccess3  = "mcp-mixed-03-access-placeholder"
	compareMixedRefresh3 = "mcp-mixed-03-refresh-placeholder"
	compareMixedExpires3 = "1816536000003"
	compareMixedScope3   = "offline_access issue_read issue_write"

	compareMixedAccess3Fresh  = "mcp-mixed-03-access-after-renewal-placeholder"
	compareMixedRefresh3Fresh = "mcp-mixed-03-refresh-after-renewal-placeholder"
	compareMixedExpires3Fresh = "1816539600003"

	compareMixedAccess4  = "mcp-mixed-04-access-placeholder"
	compareMixedRefresh4 = "mcp-mixed-04-refresh-placeholder"
	compareMixedExpires4 = "1816536000004"
	compareMixedScope4   = "offline_access metric_read"

	compareMixedAccess4Fresh  = "mcp-mixed-04-access-after-renewal-placeholder"
	compareMixedRefresh4Fresh = "mcp-mixed-04-refresh-after-renewal-placeholder"
	compareMixedExpires4Fresh = "1816539600004"

	compareMixedAccess6  = "mcp-mixed-06-access-placeholder"
	compareMixedRefresh6 = "mcp-mixed-06-refresh-placeholder"
	compareMixedExpires6 = "1816536000006"
	compareMixedScope6   = "offline_access graph_read"

	compareMixedAccess6Fresh  = "mcp-mixed-06-access-after-renewal-placeholder"
	compareMixedRefresh6Fresh = "mcp-mixed-06-refresh-after-renewal-placeholder"
	compareMixedExpires6Fresh = "1816539600006"

	// The registered-but-never-authorized entry that was issued a client
	// secret. Only server 2 of the measured shape carries one -- it is issued at
	// REGISTRATION, not at authorization, which is why an unauthorized entry can
	// hold it and why the other two unauthorized entries do not.
	compareMixedSecret2 = "mcp-mixed-02-client-secret-placeholder"
)

// The four authorized entries: the full field set, which is the shape four of
// the seven real servers are in.
var (
	compareMixedEntry1 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey1),
		serverURL:      compareMCPQuoted("https://alpha.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0001"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    compareMCPQuoted(compareMixedAccess1),
		refreshToken:   compareMCPQuoted(compareMixedRefresh1),
		expiresAt:      compareMixedExpires1,
		scope:          compareMCPQuoted(compareMixedScope1),
		discoveryState: compareMCPDiscoveryState,
	}

	// The entry whose map key is not its serverName. Everything else about it is
	// ordinary: the mismatch is the point, and an entry with something else
	// unusual in it would send a reader looking in the wrong place.
	compareMixedEntry3 = compareMCPEntry{
		serverName:     compareMCPQuoted("example-charlie-issue-tracker-connector-01"),
		serverURL:      compareMCPQuoted("https://charlie.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0003"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    compareMCPQuoted(compareMixedAccess3),
		refreshToken:   compareMCPQuoted(compareMixedRefresh3),
		expiresAt:      compareMixedExpires3,
		scope:          compareMCPQuoted(compareMixedScope3),
		discoveryState: compareMCPDiscoveryState,
	}

	compareMixedEntry4 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey4),
		serverURL:      compareMCPQuoted("https://delta.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0004"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    compareMCPQuoted(compareMixedAccess4),
		refreshToken:   compareMCPQuoted(compareMixedRefresh4),
		expiresAt:      compareMixedExpires4,
		scope:          compareMCPQuoted(compareMixedScope4),
		discoveryState: compareMCPDiscoveryState,
	}

	compareMixedEntry6 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey6),
		serverURL:      compareMCPQuoted("https://foxtrot.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0006"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    compareMCPQuoted(compareMixedAccess6),
		refreshToken:   compareMCPQuoted(compareMixedRefresh6),
		expiresAt:      compareMixedExpires6,
		scope:          compareMCPQuoted(compareMixedScope6),
		discoveryState: compareMCPDiscoveryState,
	}
)

// The three registered-but-never-authorized entries, and they are the most
// important fixtures in this section.
//
// accessToken is present and EMPTY; refreshToken, expiresAt and scope are absent
// entirely; everything issued at registration time is there. testdata/README.md
// records that state as health in as many words, and three of the seven servers
// on the reference machine are in it.
//
// Entry 2 additionally carries the client secret it was issued at registration.
// The other two do not, which is the measured split and not a simplification --
// it also means entry 5 and entry 7 have exactly the field set an authorized
// entry collapses to under I-2's damage, which is what the transition row's
// shape check compares against.
var (
	compareMixedEntry2 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey2),
		serverURL:      compareMCPQuoted("https://registry.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0002"),
		clientSecret:   compareMCPQuoted(compareMixedSecret2),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    `""`,
		discoveryState: compareMCPDiscoveryState,
	}

	compareMixedEntry5 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey5),
		serverURL:      compareMCPQuoted("https://echo.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0005"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    `""`,
		discoveryState: compareMCPDiscoveryState,
	}

	compareMixedEntry7 = compareMCPEntry{
		serverName:     compareMCPQuoted(compareMixedKey7),
		serverURL:      compareMCPQuoted("https://golf.example.test/mcp"),
		clientID:       compareMCPQuoted("client-identifier-0007"),
		redirectURI:    compareMCPQuoted("http://localhost:44551/callback"),
		accessToken:    `""`,
		discoveryState: compareMCPDiscoveryState,
	}
)

// compareMixedServers is the whole measured block: seven entries, four
// authorized and three registered but never authorized, in the README's order.
var compareMixedServers = compareMCPServers{
	{key: compareMixedKey1, entry: compareMixedEntry1},
	{key: compareMixedKey2, entry: compareMixedEntry2},
	{key: compareMixedKey3, entry: compareMixedEntry3},
	{key: compareMixedKey4, entry: compareMixedEntry4},
	{key: compareMixedKey5, entry: compareMixedEntry5},
	{key: compareMixedKey6, entry: compareMixedEntry6},
	{key: compareMixedKey7, entry: compareMixedEntry7},
}

// The two halves of the 4/3 split, named so an assertion can say WHICH
// requirement an entry's silence belongs to: R5.1 for an authorized entry that
// was renewed, R5.2 for one that was never authorized.
var (
	compareMixedAuthorizedKeys = []string{
		compareMixedKey1, compareMixedKey3, compareMixedKey4, compareMixedKey6,
	}

	compareMixedUnauthorizedKeys = []string{
		compareMixedKey2, compareMixedKey5, compareMixedKey7,
	}
)

// compareMixedRenewed is the block after a SANCTIONED RENEWAL: on all four
// authorized entries, accessToken and refreshToken hold fresh non-empty values
// and expiresAt has advanced. Field sets are untouched and the three
// unauthorized entries are byte-identical.
//
// All four at once, and not one, because that is what an hour of uptime
// actually does to the file -- MCP tokens rotate on their own -- and because an
// implementation that exempted "the entry that changed" would pass a one-entry
// renewal and fail this.
func compareMixedRenewed() compareMCPServers {
	return compareMixedServers.
		with(compareMixedKey1, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPQuoted(compareMixedAccess1Fresh)
			entry.refreshToken = compareMCPQuoted(compareMixedRefresh1Fresh)
			entry.expiresAt = compareMixedExpires1Fresh
		}).
		with(compareMixedKey3, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPQuoted(compareMixedAccess3Fresh)
			entry.refreshToken = compareMCPQuoted(compareMixedRefresh3Fresh)
			entry.expiresAt = compareMixedExpires3Fresh
		}).
		with(compareMixedKey4, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPQuoted(compareMixedAccess4Fresh)
			entry.refreshToken = compareMCPQuoted(compareMixedRefresh4Fresh)
			entry.expiresAt = compareMixedExpires4Fresh
		}).
		with(compareMixedKey6, func(entry *compareMCPEntry) {
			entry.accessToken = compareMCPQuoted(compareMixedAccess6Fresh)
			entry.refreshToken = compareMCPQuoted(compareMixedRefresh6Fresh)
			entry.expiresAt = compareMixedExpires6Fresh
		})
}

// compareMixedTransitioned is the block after an authorized entry FELL INTO the
// unauthorized shape: entry 1's accessToken is blanked to "" and its
// refreshToken, expiresAt and scope are dropped.
//
// The resulting entry is indistinguishable, in the after document alone, from
// entries 5 and 7 -- which are healthy. The give-away is the transition, and
// that is the whole subject of the row this builds.
func compareMixedTransitioned() compareMCPServers {
	return compareMixedServers.with(compareMixedKey1, func(entry *compareMCPEntry) {
		entry.accessToken = `""`
		entry.refreshToken = ""
		entry.expiresAt = ""
		entry.scope = ""
	})
}

// compareMixedCase is one before/after pair over the measured shape, the CR-4
// findings it must produce, and the antecedents the row promises to satisfy.
type compareMixedCase struct {
	name string

	beforeBlock string
	afterBlock  string

	// renewed names the entries this row claims are renewed rather than
	// damaged. Every one of them is checked -- all three fields really changed,
	// the field set and the emptiness really did not -- so the claim cannot
	// become a comment. It is R5.1's antecedent, enforced.
	renewed []string

	// shapeTwins names two entries of the AFTER document whose field sets and
	// emptiness must be identical: the entry this row damages, and one that is
	// healthy. It is what makes the transition row a test of the transition
	// rather than of a snapshot anyone could have told apart.
	shapeTwins []string

	// healthy demands that NO rule found anything, which is R5.3.
	healthy bool

	// want is the complete set of CR-4 findings, in any order.
	want []compareMCPFinding

	why string
}

var compareMixedCases = []compareMixedCase{
	{
		name:        "every-authorized-entry-of-the-mixed-shape-had-its-tokens-renewed",
		beforeBlock: compareMixedServers.json(),
		afterBlock:  compareMixedRenewed().json(),
		renewed:     compareMixedAuthorizedKeys,
		healthy:     true,
		want:        nil,
		why:         "R5.1 four times over and R5.3 once, on the shape the real file has. Eight opaque values and four expiries moved and nothing else did, so a comparator built on value equality -- a content hash, a struct decode, a 'the tokens differ' clause -- reports eight findings on a file that is in perfect health, and the gate becomes an alarm that fires on every correct run. The three registered-but-never-authorized entries are asserted silent by the same loop, which is R5.2: being unauthorized is a healthy STATE and not an exemption, and an implementation that read the after document as a snapshot would report all three here and on every other row",
	},
	{
		name:        "an-authorized-entry-transitioned-into-the-unauthorized-shape",
		beforeBlock: compareMixedServers.json(),
		afterBlock:  compareMixedTransitioned().json(),
		renewed:     nil,
		shapeTwins:  []string{compareMixedKey1, compareMixedKey5},
		healthy:     false,
		want: []compareMCPFinding{
			{
				path:  compareMCPServerPath(compareMixedKey1),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMixedRefresh1), 0),
			},
			{
				path:  compareMCPFieldPath(compareMixedKey1, "accessToken"),
				kind:  "emptied",
				width: compareMCPWidthOfString(compareRunes(compareMixedAccess1), 0),
			},
			{
				path:  compareMCPFieldPath(compareMixedKey1, "expiresAt"),
				kind:  "missing",
				width: compareMCPWidthOfRawText(compareRunes(compareMixedExpires1), 0),
			},
			{
				path:  compareMCPFieldPath(compareMixedKey1, "refreshToken"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMixedRefresh1), 0),
			},
			{
				path:  compareMCPFieldPath(compareMixedKey1, "scope"),
				kind:  "missing",
				width: compareMCPWidthOfString(compareRunes(compareMixedScope1), 0),
			},
		},
		why: "The other side of R5.2, and the row the whole rule turns on: entry 1 ends the operation in EXACTLY the state entries 5 and 7 are in, and entries 5 and 7 are healthy. compareRequireShapeIdenticalEntries proves that mechanically over the after document, so nothing here can be told apart by looking at one side -- which means an implementation that satisfies R5.2 by recognising a shape reports nothing at all, and I-2's damage becomes invisible on the four entries that matter. Five findings at this entry and none anywhere else: three keys were dropped, the access token was blanked in place, and the ENTRY can no longer renew itself without a browser -- R4.4's finding at the entry's own path, carrying the refresh token's counts because that is the value it is about",
	},
}

// TestCompareCountsARenewalAsHealthAndATransitionAsDamage pins CR-5 and CR-6
// over the measured shape: a sanctioned renewal on every authorized entry is
// health, a registered-but-never-authorized entry is health, and an entry that
// TRANSITIONS from one to the other is damage (R5.1, R5.2, R5.3).
//
// Every assertion is per entry. R5.1 and R5.2 are statements about an entry, so
// a row that only compared report totals would pass an implementation that was
// silent about the entry under test and invented a finding about another.
func TestCompareCountsARenewalAsHealthAndATransitionAsDamage(t *testing.T) {
	for _, tc := range compareMixedCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before",
				compareMCPDocument(compareAccountAlfa, tc.beforeBlock))
			after := compareParseFixture(t, "after",
				compareMCPDocument(compareAccountBravo, tc.afterBlock))

			// The fixture's promises, checked rather than trusted. Everything
			// outside the MCP block is identical and the account switched to the
			// account requested, so CR-1, CR-2 and CR-3 are silent by
			// construction on every row here.
			compareRequireOnlyTheMCPBlockDiffers(t, before, after)

			// The blocks really differ, which is what keeps a healthy row from
			// being trivially true: "no finding on a pair that is identical" is
			// a claim about nothing.
			compareRequireMCPBlockDiffers(t, before, after)

			// R5.1's antecedent on every entry the row calls renewed, and R5.2's
			// on all three unauthorized entries, both spelled out as checks. A
			// leniency rule tested against a fixture that does not satisfy its
			// antecedent is vacuous, and vacuity is invisible to an assertion
			// whose expectation is "nothing".
			for _, key := range tc.renewed {
				compareRequireRenewedInPlace(t, before, after, key)
			}

			for _, key := range compareMixedUnauthorizedKeys {
				compareRequireRegisteredButUnauthorized(t, before, after, key)
			}

			if len(tc.shapeTwins) == 2 {
				compareRequireShapeIdenticalEntries(t, after, tc.shapeTwins[0], tc.shapeTwins[1])
			}

			report := Compare(before, after, json.RawMessage(compareAccountBravo))

			compareRequireNoForgedReportLine(t, report)

			// R5.3, and the strong form: no rule found anything at all. It is
			// safe here because the pair is clean under CR-1 to CR-3 by
			// construction, and it is what rules out the comparator that reports
			// damage on every input -- the one that satisfies the other row.
			if tc.healthy && !report.Healthy() {
				t.Fatalf("Compare reports damage on a pair whose only difference is a sanctioned "+
					"renewal (R5.3). %s\n--- report ---\n%s", tc.why, report.String())
			}

			got := compareMCPFindingsOf(report)

			want := slices.Clone(tc.want)
			slices.SortFunc(want, compareMCPFindingOrder)

			// Per entry first, because that is what R5.1 and R5.2 are about and
			// because a per-entry message says which of the seven the
			// implementation is wrong about. Errorf rather than Fatalf: all seven
			// are worth reporting in one run, since a comparator that reads the
			// after document as a snapshot is wrong about three of them at once.
			for _, server := range compareMixedServers {
				gotHere := compareMixedFindingsAt(got, server.key)
				wantHere := compareMixedWantsAt(want, server.key)

				if compareMCPIdentitiesMatch(gotHere, wantHere) {
					continue
				}

				t.Errorf("Compare reported the CR-4 findings [%s] at one entry of the seven, want "+
					"exactly [%s]. %s The entry is the %s one, and its silence is required by %s. %s",
					compareFormatMCPFindings(gotHere), compareFormatMCPWants(wantHere),
					compareMixedEntryLabel(server.key), compareMixedEntryClass(server.key),
					compareMixedEntryRequirement(server.key), tc.why)
			}

			// Then the whole CR-4 set, which is what catches a finding at a path
			// that belongs to no entry at all -- mcpOAuth itself, or a server key
			// the walk invented.
			//
			// Fatal rather than an error: the width checks below read the two
			// lists in step, and comparing widths across findings that do not
			// describe the same damage would report a second failure that is only
			// an artefact of the first.
			if !compareMCPIdentitiesMatch(got, want) {
				t.Fatalf("Compare reported the CR-4 findings [%s] over the whole block, want exactly "+
					"[%s]. %s\n--- whole report ---\n%s",
					compareFormatMCPFindings(got), compareFormatMCPWants(want), tc.why, report.String())
			}

			for i, finding := range got {
				compareRequireMCPWidth(t, finding, want[i].width, before, after)
			}

			// A report carrying findings must not answer Healthy(). Healthy() is
			// what the harness turns into a pass or a fail, so a damaged pair that
			// reads healthy is the whole gate turning green.
			if len(want) > 0 && report.Healthy() {
				t.Errorf("Compare reports the pair as Healthy() while CR-4 found [%s]. %s",
					compareFormatMCPFindings(got), tc.why)
			}
		})
	}
}

// compareVerdictRepeats is how many times the determinism check compares the
// same pair.
//
// More than two, for the reason fixtures_test.go gives its own materialiseRepeats
// at the module root: the failure this guards against is output built by ranging
// a Go map, whose order is deliberately randomised per run, and two runs can
// agree with each other by luck. Eight is the count that file settled on for the
// same property, and using a different number here would suggest the two were
// arrived at differently.
const compareVerdictRepeats = 8

// TestCompareReturnsTheSameVerdictForTheSamePair pins R5.4's behavioural half:
// comparing one pair repeatedly yields the same findings and the same rendered
// text every time.
//
// Both a healthy pair and a damaged one, because the two exercise different
// code: a healthy comparison walks every entry and appends nothing, and a
// damaged one appends from several clauses at once and renders a sorted report.
// A comparator whose findings permute between runs hands the hundred-iteration
// harness a different failure message each time, and an operator diffing two
// failing runs would be reading noise as signal.
//
// The documents are parsed ONCE and compared repeatedly, on purpose: re-parsing
// them per iteration would let a fresh map with a fresh iteration order hide a
// comparator that produced the same order by accident of allocation.
func TestCompareReturnsTheSameVerdictForTheSamePair(t *testing.T) {
	for _, tc := range compareMixedCases {
		t.Run(tc.name, func(t *testing.T) {
			before := compareParseFixture(t, "before",
				compareMCPDocument(compareAccountAlfa, tc.beforeBlock))
			after := compareParseFixture(t, "after",
				compareMCPDocument(compareAccountBravo, tc.afterBlock))

			target := json.RawMessage(compareAccountBravo)

			first := Compare(before, after, target)
			firstRendered := first.String()

			for run := 2; run <= compareVerdictRepeats; run++ {
				again := Compare(before, after, target)

				if again.Healthy() != first.Healthy() {
					t.Fatalf("comparison %d of the same pair answers Healthy() = %t while comparison 1 "+
						"answered %t (R5.4). A verdict is a function of the two documents and the "+
						"requested account, and of nothing else -- a gate whose answer depends on when "+
						"it ran cannot be rerun to confirm a fix",
						run, again.Healthy(), first.Healthy())
				}

				if !slices.Equal(again.Findings, first.Findings) {
					t.Fatalf("comparison %d of the same pair produced the findings [%s] while comparison "+
						"1 produced [%s] (R5.4). Nothing between the two calls changed, so the "+
						"difference came from inside: a walk over a Go map, whose iteration order is "+
						"randomised per run, or a value read from a clock",
						run,
						compareFormatMixedFindings(again.Findings),
						compareFormatMixedFindings(first.Findings))
				}

				if rendered := again.String(); rendered != firstRendered {
					t.Fatalf("comparison %d of the same pair renders %d characters of report while "+
						"comparison 1 rendered %d, over identical finding sets (R5.4, R6.3). The "+
						"rendering sorts what it prints precisely so that two runs can be diffed; the "+
						"text is not reproduced here because the difference is what matters and both "+
						"copies would bury it",
						run, compareRunes(rendered), compareRunes(firstRendered))
				}
			}
		})
	}
}

// The packages this one's own source must not import, and what each would let
// in. R5.4 says a verdict is reached "having consulted no clock and no source of
// randomness", and that is an absence: no number of repeated comparisons can
// prove it, because a clock read once per hour, or an RNG that returns the same
// value nine times in ten, agrees with itself for as long as anyone watches.
//
// An import check can prove it, and this is the level to prove it at. The whole
// package is in scope rather than compare.go alone: Compare calls into
// document.go for canonicalisation and equality, so a clock reached from there
// is a clock in the verdict.
var compareForbiddenImports = []struct{ path, why string }{
	{"time", "a verdict that consults the clock cannot be reproduced by rerunning it, and an expiry " +
		"judged against 'now' would call the same file healthy this hour and damaged the next"},
	{"math/rand", "the top-level functions are auto-seeded, so a sampled or shuffled comparison would " +
		"answer differently on every run"},
	{"math/rand/v2", "the same, and it is the import a reader reaching for randomness today would " +
		"actually write"},
	{"crypto/rand", "randomness is randomness whatever its quality; a comparator has nothing to " +
		"sample and nothing to salt"},
	{"os", "the environment and the filesystem are both inputs nobody passed: a verdict that changed " +
		"with an environment variable, or that re-read a file the caller already parsed, is not a " +
		"function of its arguments -- and BR-5 already says nothing under internal/ decides where its " +
		"text goes"},
	{"io/ioutil", "the deprecated door to the same filesystem, and the one an older habit reaches for"},
}

// TestCompareConsultsNoClockAndNoSourceOfRandomness pins R5.4's structural half
// over this package's own non-test source.
//
// # Why the direct imports and not the dependency closure
//
// Measured on this module: `go list -json ./internal/credential` reports a Deps
// list carrying time, os, runtime and internal/chacha8rand -- the last of which
// is the runtime's own generator, the one that randomises map iteration. Every
// Go package that links at all drags them in, so a closure-based assertion would
// fail on a package that imports nothing but encoding/json and would say nothing
// about this one's code. What is decidable, and what actually matters, is
// whether THIS package's source names any of them: a clock it cannot reach is a
// clock it cannot consult.
//
// # Why the source and not the go list record
//
// architecture_test.go at the module root shells out to `go list -json` and
// enforces the whole import graph; this is deliberately not that. It reads the
// directory it lives in with the standard library, which keeps the check inside
// the package it is about, needs no toolchain at run time, and -- because it
// reads every non-test .go file rather than the GoFiles list -- also sees a file
// held back by a build constraint, which go list would file elsewhere on the
// machine doing the reading.
//
// # Why the file names are asserted at the end
//
// A check that walks a directory and finds nothing passes. Naming the two source
// files that must have been read is what turns a rename, a moved package or a
// test run from the wrong directory into a failure instead of a silent green.
func TestCompareConsultsNoClockAndNoSourceOfRandomness(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("reading this package's own directory: %v. The check cannot report an absence it "+
			"was unable to look for", err)
	}

	fset := token.NewFileSet()

	var parsed []string

	for _, entry := range entries {
		name := entry.Name()

		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		// ImportsOnly stops the parser at the import block: the rest of the file
		// is not this check's business, and parsing less is one less way for the
		// check to fail on something it does not judge.
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parsing %s for its imports: %v. A file this package cannot parse is a mistake "+
				"in the package, not in this check", name, err)
		}

		parsed = append(parsed, name)

		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("the import path at %s does not unquote: %v. It came out of the parser, so "+
					"this is a mistake in this check", fset.Position(spec.Pos()), err)
			}

			for _, forbidden := range compareForbiddenImports {
				if path != forbidden.path {
					continue
				}

				t.Errorf("%s imports %q, and R5.4 says a comparison consults no clock and no source of "+
					"randomness: %s. If a later rule genuinely needs one, it needs a parameter -- a "+
					"value the caller passes and a test can pin -- rather than a package-level reach "+
					"for the ambient one",
					name, path, forbidden.why)
			}
		}
	}

	for _, want := range []string{"compare.go", "document.go"} {
		if !slices.Contains(parsed, want) {
			t.Errorf("%s was not among the %d non-test source files this check read (%v). An import "+
				"check that reads nothing passes, so the files it must have seen are named here",
				want, len(parsed), parsed)
		}
	}
}

// ---------------------------------------------------------------------------
// Helpers for the CR-5 and CR-6 table
// ---------------------------------------------------------------------------

// compareMixedFindingsAt returns the findings that sit at one server entry or
// inside it, keeping the order its caller established.
//
// The path is matched as the entry's own path or as that path followed by a dot,
// never as a bare prefix: mcpOAuth.srv-07 must not collect a finding about a
// server keyed srv-07-staging. None of this table's keys is a prefix of another,
// and the check is written this way so that adding one cannot make two entries'
// assertions silently overlap.
func compareMixedFindingsAt(findings []Finding, key string) []Finding {
	entry := compareMCPServerPath(key)

	var out []Finding

	for _, finding := range findings {
		if finding.Path == entry || strings.HasPrefix(finding.Path, entry+".") {
			out = append(out, finding)
		}
	}

	return out
}

// compareMixedWantsAt is the same selection over a row's expectations.
func compareMixedWantsAt(want []compareMCPFinding, key string) []compareMCPFinding {
	entry := compareMCPServerPath(key)

	var out []compareMCPFinding

	for _, finding := range want {
		if finding.path == entry || strings.HasPrefix(finding.path, entry+".") {
			out = append(out, finding)
		}
	}

	return out
}

// compareMixedEntryLabel is how a failure message names one of the seven
// entries: by its position in the block, never by its key.
//
// A position rather than a key, because the key is data out of the fixture and a
// message is exactly where the habit of printing it starts. The keys are in this
// file for whoever needs them.
func compareMixedEntryLabel(key string) string {
	for i, server := range compareMixedServers {
		if server.key == key {
			return "entry " + strconv.Itoa(i+1) + " of 7"
		}
	}

	return "an entry this table does not carry"
}

// compareMixedEntryClass says which half of the 4/3 split an entry is in, and
// compareMixedEntryRequirement which requirement its silence belongs to. They
// are what let one assertion produce two different diagnoses: an authorized
// entry reported after a renewal is R5.1, and an unauthorized one reported at
// all is R5.2, and those are different bugs.
func compareMixedEntryClass(key string) string {
	if slices.Contains(compareMixedAuthorizedKeys, key) {
		return "authorized"
	}

	return "registered-but-never-authorized"
}

func compareMixedEntryRequirement(key string) string {
	if slices.Contains(compareMixedAuthorizedKeys, key) {
		return "R5.1"
	}

	return "R5.2"
}

// compareFormatMixedFindings renders findings of ANY rule for a failure message:
// rule, quoted path, kind and both counts.
//
// It exists beside the three formatters above because the determinism test is
// the one assertion in this file that is not filtered by rule -- R5.4 is about
// the whole verdict -- and compareFormatMCPFindings would label an empty set
// "no CR-4 findings", which would be a claim the caller never made.
func compareFormatMixedFindings(findings []Finding) string {
	if len(findings) == 0 {
		return "no findings at all"
	}

	parts := make([]string, 0, len(findings))
	for _, finding := range findings {
		parts = append(parts, finding.Rule+" "+strconv.Quote(finding.Path)+" "+finding.Kind+
			" "+strconv.Itoa(finding.WidthBefore)+"->"+strconv.Itoa(finding.WidthAfter))
	}

	return strings.Join(parts, "; ")
}

// compareRequireMCPBlockDiffers fails when a pair's two MCP blocks are
// canonically the same value.
//
// It is the guard that keeps a healthy row from being trivially true. "No
// finding on a pair whose blocks are identical" is a claim about nothing, and a
// renewal fixture that stopped renewing -- an edit to one constant is enough --
// would turn into exactly that without a single assertion changing.
func compareRequireMCPBlockDiffers(t *testing.T, before, after Document) {
	t.Helper()

	beforeBlock, hadBefore := before.Get(compareMCPPath)
	afterBlock, hasAfter := after.Get(compareMCPPath)

	if !hadBefore || !hasAfter {
		t.Fatalf("the fixture is missing the MCP block on one side. Every pair in this table carries "+
			"the seven-entry measured shape on both. The fixture, not the code under test, is the "+
			"mistake here (before: %t, after: %t)", hadBefore, hasAfter)
	}

	if equalJSON(beforeBlock, afterBlock) {
		t.Fatalf("the fixture's MCP block (%d bytes before, %d after) is the same value on both sides. "+
			"A row asserting that a renewal produces no finding would then be asserting that an "+
			"unchanged file produces none, which is a claim about nothing. The fixture is the mistake "+
			"here", len(beforeBlock), len(afterBlock))
	}
}

// compareRequireRenewedInPlace fails unless one entry really underwent the
// operation R5.1 describes: accessToken, refreshToken and expiresAt all changed
// value, the field set did not, and every new value is non-empty.
//
// This is R5.1's antecedent written as a check rather than as a promise. A row
// that expects silence proves nothing unless the input is the input the rule is
// about, and "no finding" is the one expectation that cannot show a fixture
// which stopped satisfying it.
//
// Every message reports field names and byte counts. The values are constants of
// this file, but the discipline is the point (I-9).
func compareRequireRenewedInPlace(t *testing.T, before, after Document, key string) {
	t.Helper()

	beforeFields := compareMixedEntryFields(t, before, "before", key)
	afterFields := compareMixedEntryFields(t, after, "after", key)

	if !slices.Equal(compareEntryShape(beforeFields), compareEntryShape(afterFields)) {
		t.Fatalf("the entry at %s does not have the same field set with the same fields holding a "+
			"non-empty string on both sides, so the row's claim that it was RENEWED is false: a "+
			"renewal moves values and leaves the shape alone. The fixture is the mistake here",
			compareMCPServerPath(key))
	}

	for _, field := range []string{"accessToken", "refreshToken", "expiresAt"} {
		beforeValue, hadField := beforeFields[field]
		afterValue, hasField := afterFields[field]

		if !hadField || !hasField {
			t.Fatalf("the entry at %s does not carry %q on both sides, so it cannot have been renewed. "+
				"The fixture is the mistake here", compareMCPServerPath(key), field)
		}

		if equalJSON(beforeValue, afterValue) {
			t.Fatalf("the entry at %s carries the same %q on both sides (%d and %d bytes) while the row "+
				"claims a renewal. R5.1 is about a value that CHANGED, so a fixture that left one in "+
				"place tests a weaker rule than the one it names. The fixture is the mistake here",
				compareMCPServerPath(key), field, len(beforeValue), len(afterValue))
		}
	}

	// The two opaque values must be non-empty AFTER the renewal, which is the
	// half of R5.1's antecedent that separates it from damage: a refresh token
	// replaced by "" is not a renewal, it is I-2.
	for _, field := range []string{"accessToken", "refreshToken"} {
		if !compareHoldsNonEmptyString(afterFields[field]) {
			t.Fatalf("the entry at %s holds %q as something other than a non-empty string after the "+
				"operation, so the row describes damage rather than a renewal. The fixture is the "+
				"mistake here", compareMCPServerPath(key), field)
		}
	}
}

// compareRequireRegisteredButUnauthorized fails unless one entry carries the
// registered-but-never-authorized shape identically on both sides: accessToken
// present and empty, refreshToken, expiresAt and scope absent, and every byte of
// the entry unchanged.
//
// It is R5.2's antecedent, and it runs on all three of those entries on every
// row -- not only on the row that is about them. The false positive this rule
// exists to prevent is a comparator that reports a healthy unauthorized entry,
// and that comparator would report it on every pair, so every pair is where it
// should be looked for.
func compareRequireRegisteredButUnauthorized(t *testing.T, before, after Document, key string) {
	t.Helper()

	beforeFields := compareMixedEntryFields(t, before, "before", key)
	afterFields := compareMixedEntryFields(t, after, "after", key)

	accessToken, hasAccessToken := afterFields["accessToken"]

	if !hasAccessToken || compareHoldsNonEmptyString(accessToken) {
		t.Fatalf("the entry at %s does not carry an empty accessToken after the operation, so it is "+
			"not in the registered-but-never-authorized state R5.2 is about. The fixture is the "+
			"mistake here", compareMCPServerPath(key))
	}

	for _, field := range []string{"refreshToken", "expiresAt", "scope"} {
		if _, present := afterFields[field]; present {
			t.Fatalf("the entry at %s carries %q after the operation. The state R5.2 describes has "+
				"that field ABSENT -- it was never written, because the entry was never authorized -- "+
				"and an entry that carries it emptied is I-2's damage instead. The fixture is the "+
				"mistake here", compareMCPServerPath(key), field)
		}
	}

	if !slices.Equal(compareEntryShape(beforeFields), compareEntryShape(afterFields)) {
		t.Fatalf("the entry at %s does not have the same field set with the same fields holding a "+
			"non-empty string on both sides. R5.2 is about an entry that is in this state BEFORE and "+
			"AFTER; an entry that arrived in it is the transition row's subject. The fixture is the "+
			"mistake here", compareMCPServerPath(key))
	}
}

// compareRequireShapeIdenticalEntries fails unless two entries of the same
// document are indistinguishable by shape: the same field names, with the same
// fields holding a non-empty string.
//
// It is what makes the transition row a test of the TRANSITION. The damaged
// entry and a healthy unauthorized one are compared in the after document, and
// if they differ the row would be asserting damage that a snapshot could have
// diagnosed -- an easier claim than the one CR-4 and CR-6 are built around, and
// one that would leave the real hole open.
//
// Fatal, because a row that has lost this property is testing something else
// entirely and its remaining assertions would be reassuring rather than true.
func compareRequireShapeIdenticalEntries(t *testing.T, doc Document, damaged, healthy string) {
	t.Helper()

	damagedShape := compareEntryShape(compareMixedEntryFields(t, doc, "after", damaged))
	healthyShape := compareEntryShape(compareMixedEntryFields(t, doc, "after", healthy))

	if !slices.Equal(damagedShape, healthyShape) {
		t.Fatalf("in the after document the entry at %s and the entry at %s do not have the same "+
			"field names with the same fields holding a non-empty string: %v against %v. The row "+
			"claims the damaged entry is indistinguishable from a healthy one when looked at on its "+
			"own, and it is not -- so the row tests a snapshot rather than a transition. The fixture "+
			"is the mistake here",
			compareMCPServerPath(damaged), compareMCPServerPath(healthy), damagedShape, healthyShape)
	}
}

// compareEntryShape reduces one entry to what a SNAPSHOT of it can see: every
// field name in sorted order, each marked with whether the field still holds a
// non-empty JSON string.
//
// Names and a boolean, never a value or a width: two entries with the same shape
// hold different tokens, and this is a comparison of what an implementation
// could tell them apart by, not of what they contain. The marks are what make it
// more than a key list -- accessToken "" and accessToken with a token in it are
// the same key and are the difference I-1's partial-damage row turns on.
func compareEntryShape(fields map[string]json.RawMessage) []string {
	out := make([]string, 0, len(fields))

	for _, name := range slices.Sorted(maps.Keys(fields)) {
		mark := " (no non-empty string)"
		if compareHoldsNonEmptyString(fields[name]) {
			mark = " (non-empty string)"
		}

		out = append(out, name+mark)
	}

	return out
}

// compareHoldsNonEmptyString reports whether a raw JSON value is a string with
// at least one character in it. Absent bytes, "", the null literal, a number, a
// boolean, an object and an array all answer false.
//
// It is written out here rather than delegating to the package's own
// nonEmptyString, and that duplication is deliberate: this predicate is what the
// FIXTURE GUARDS above judge their inputs with, and a guard that asks the code
// under test whether the fixture is what it claims would agree with any
// implementation, including a wrong one. The pointer indirection is the same one
// jsonString needs and for the same reason -- encoding/json decodes the null
// literal into any type without an error, so a plain string would report "" for
// null and lose the distinction R4.3 turns on.
func compareHoldsNonEmptyString(raw json.RawMessage) bool {
	var value *string

	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}

	return value != nil && *value != ""
}

// compareMixedEntryFields decodes one server entry of a document into its fields,
// keeping the exact bytes each one arrived as.
//
// It reads the FIXTURE with the standard library rather than going through the
// comparator's own decoding, for the reason compareHoldsNonEmptyString does not
// call nonEmptyString: these are the guards that decide whether a row's input is
// what the row says it is, and a guard built on the code under test cannot fail
// when that code is wrong.
func compareMixedEntryFields(t *testing.T, doc Document, label, key string) map[string]json.RawMessage {
	t.Helper()

	block, ok := doc.Get(compareMCPPath)
	if !ok {
		t.Fatalf("the %s fixture carries no %q block. The fixture, not the code under test, is the "+
			"mistake here", label, compareMCPPath)
	}

	var entries map[string]json.RawMessage
	if err := json.Unmarshal(block, &entries); err != nil {
		t.Fatalf("the %s fixture's %d-byte MCP block does not decode as an object of entries: %v. The "+
			"fixture, not the code under test, is the mistake here", label, len(block), err)
	}

	raw, ok := entries[key]
	if !ok {
		t.Fatalf("the %s fixture's MCP block does not carry the entry at %s. The fixture, not the code "+
			"under test, is the mistake here", label, compareMCPServerPath(key))
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("the %s fixture's entry at %s does not decode as an object of fields: %v. The "+
			"fixture, not the code under test, is the mistake here",
			label, compareMCPServerPath(key), err)
	}

	return fields
}
