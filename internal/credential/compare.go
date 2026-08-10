package credential

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Finding is one piece of damage a comparison rule found: which rule saw it,
// which JSON path it sits at, what shape the damage took, and how many
// characters the value held on each side (R6.1).
//
// # Why two widths stand where the value would go
//
// The widths are not a compromise reached to keep a report short -- they are
// the whole design of this type. I-17 says a finding is metadata and never
// content, and this is the first component in the module that handles
// credential values at all, so that line is held here or it is not held. A
// width answers what an operator actually needs from a report -- was the token
// replaced by another token, or was it blanked? -- and cannot be pasted back
// into a terminal as a working credential. The value would answer the same
// question and hand over the account with it, into whatever issue tracker the
// report was pasted into. There is no redacted middle ground either: a
// surviving prefix or tail is still enough to confirm which credential a report
// belongs to, which is why I-17 forbids the truncated shape by name, and why a
// value that turned out to be empty is not an exception worth carving out.
//
// # Why there is no sixth field, and what adding one costs
//
// The guarantee above is a property of the type rather than a habit of its
// callers, and it stays one only while every field is written by this package:
// a rule identifier it defines, a path it composes from key names, a kind it
// names, two counts it measured. None of them is ever filled from a value read
// out of a credential file. A new field would not have that property by
// construction -- and six comparison rules plus the integration harness report
// through this struct, so a field able to hold a value makes every leak
// downstream a matter of discipline at each call site: String below is then one
// edit away from printing it, and so is the next failure message anybody
// writes. Whoever needs a sixth field is asking for that trade, and the answer
// has to be argued rather than assumed.
//
// The fields are exported because the integration harness sits in another
// package -- kyomei_test, at module root -- and asserts that a failing run named
// the expected rule and path. It cannot reach a field it cannot name.
type Finding struct {
	// Rule is the comparison rule that produced the finding, CR-1 to CR-6.
	Rule string

	// Path is where the damage sits: object keys joined by dots, as in
	// organizationUuid or mcpOAuth.<server>.refreshToken. It is safe to print
	// precisely because it is composed of key names and never of a value.
	//
	// A key is nevertheless the one part of a finding the FILE supplies, so a
	// key that is not plain is quoted into the path rather than spliced in
	// bare. Two functions build a path and there are no others -- topLevelPath
	// for a key at the top level, childPath for one inside a block -- and both
	// render the key through pathSegment, so the quoting cannot hold at one
	// level and not at the next. See childPath for what it buys.
	Path string

	// Kind is the shape of the damage -- missing, added, emptied, changed,
	// unswitched or mistargeted. It is not decoration: two findings can share a
	// path and both widths and still be different damage, since a key that
	// vanished and a value that was blanked look identical in every other
	// field, and they are two different switcher bugs with two different fixes.
	Kind string

	// WidthBefore is the character count of the value in the before document,
	// and zero where there was no value to count.
	WidthBefore int

	// WidthAfter is the same count taken from the after document. Both are
	// reported because either one alone hides the direction of the change.
	WidthAfter int
}

// Report is the verdict on one before/after pair: every finding the rules
// produced, or none at all.
//
// Every finding, and deliberately not the first. One switcher bug usually
// damages several places at once -- a whole-file write takes mcpOAuth and
// organizationUuid together -- and a report that stopped at the first would turn
// a single fix into several runs of a hundred-iteration harness.
//
// The slice belongs to whoever built the report. String renders from a copy
// rather than sorting this one in place, because the harness reads Findings to
// name what failed and a rendering that rearranged them underneath it would be
// a side effect nobody would think to look for.
type Report struct {
	Findings []Finding
}

// Healthy reports whether the pair came through undamaged: a comparison that
// produced no finding is the definition of a healthy pair (R6.4).
//
// It counts findings; it does not judge them. A Finding with nothing filled in
// -- written by a rule that forgot to set its fields -- still makes the report
// unhealthy, because the alternative is a comparator whose own bug reads as
// health, and this predicate is what the harness turns into a pass or a fail.
//
// Length rather than a nil test, so a slice that was allocated and never
// appended to answers the same as one that was never allocated. Both mean the
// rules found nothing.
func (r Report) Healthy() bool {
	return len(r.Findings) == 0
}

// String renders the report as text an operator can paste into an issue
// (R6.1, R6.2, R6.3).
//
// Safe to paste is inherited here rather than maintained: a Finding cannot hold
// a value, so no format string below can print one. R6.2 -- exclude from the
// rendered report every value present in either input document -- is satisfied
// by the type, which is the only way to satisfy it that survives the next edit
// to this function.
//
// Findings render sorted by rule and then by path, so two comparisons that
// found the same damage produce the same text whatever order the rules appended
// it in (R6.3). Text that shuffles between runs cannot be diffed, and a reader
// comparing two failing runs would be reading noise as signal.
//
// strings.Builder and fmt.Sprintf, never fmt.Print or os.Stdout: nothing under
// internal/ decides where its text goes (BR-5). This returns a string and lets
// its caller choose.
func (r Report) String() string {
	if r.Healthy() {
		return "credential: healthy, no findings\n"
	}

	// A copy, because sorting r.Findings would reorder the caller's slice: the
	// receiver is a value, the backing array it points at is not.
	ordered := slices.Clone(r.Findings)
	slices.SortFunc(ordered, findingOrder)

	var out strings.Builder

	// The parenthetical is for whoever is about to paste this into an issue:
	// what follows is paths and counts, and reading it does not oblige anyone to
	// scrub it first. The count is there so a truncated paste is visible as one.
	count := len(ordered)
	out.WriteString(fmt.Sprintf("credential: damaged, %d %s (paths and character counts only, never values)\n",
		count, findingNoun(count)))

	for _, finding := range ordered {
		out.WriteString(fmt.Sprintf("  %s %s %s %d -> %d chars\n",
			finding.Rule, finding.Path, finding.Kind, finding.WidthBefore, finding.WidthAfter))
	}

	return out.String()
}

// findingOrder orders two findings the way a report renders them: by rule, then
// by path, then across the fields that remain.
//
// The first two keys are the order the design asks for. The last three are what
// make it deterministic rather than almost deterministic: rule and path alone
// leave two findings of the same rule at the same path tied, and a tie is
// resolved by whatever order the caller happened to append them in. Sorting the
// tie away costs three comparisons and closes the case; the same pair reported
// by two runs then renders identically even when one run appended them the
// other way round.
//
// Sorting stably is NOT the alternative it looks like. A stable sort preserves
// the caller's order among tied findings faithfully, which means it preserves
// two different caller orders as two different renderings -- exactly the
// nondeterminism R6.3 exists to rule out.
func findingOrder(a, b Finding) int {
	return cmp.Or(
		cmp.Compare(a.Rule, b.Rule),
		cmp.Compare(a.Path, b.Path),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.WidthBefore, b.WidthBefore),
		cmp.Compare(a.WidthAfter, b.WidthAfter),
	)
}

// findingNoun is the header's noun for a count of findings. A report reading
// "1 findings" reads as a bug in the thing reporting the bug, which is not what
// somebody staring at a damaged credential file needs to wonder about.
func findingNoun(count int) string {
	if count == 1 {
		return "finding"
	}

	return "findings"
}

// Compare judges one credential file before and after a switch against the
// account block that was requested, and returns every finding the comparison
// rules produced (C3).
//
// # Pure, and why nothing in the signature enforces it
//
// No file access, no clock, no randomness -- and no writes to anything the
// caller handed over. A Document is a map and a target is a byte slice, so both
// arrive by reference and a rule could normalise a block in place without the
// compiler noticing. The harness feeds one iteration's after document in as the
// next iteration's before, so a comparator that did would corrupt the input it
// is about to judge and then report, in perfect good faith, damage it caused
// itself. Every rule below only reads.
//
// # The shape of the body
//
// One append per rule, each rule taking only the arguments it needs. CR-5 and
// CR-6 are added by appending a line here rather than by rewriting the
// dispatch, and they do not inherit a target parameter that only CR-1 looks at
// -- a single shared rule signature would hand every rule an argument it must
// then be trusted to ignore.
//
// CR-2 and CR-3 are two lines rather than one for the same reason. They walk
// the same keys and ask two questions with two different scopes -- every
// top-level key for the first, every key no other rule owns for the second --
// and folding them into a single loop puts CR-3's exclusions where a later
// reader can apply them to CR-2 by moving one branch. That mistake is silent
// and it is exactly I-1: the account block and the MCP block would then be
// allowed to vanish without a word.
//
// Findings accumulate: from every rule, and within a rule from every check that
// fired. A damaged verdict names all of them and not the first, because one
// switcher bug usually damages several places at once and a report that stopped
// early turns a single fix into several runs of a hundred-iteration harness.
// Two rules reporting on one piece of damage is that same design and not a
// duplicate -- an account block that vanished is both "the switch did not
// happen" (CR-1) and "the file lost a key" (CR-2), and they are two facts.
//
// The nil slice is the healthy answer and is left nil. Report.Healthy reads
// length rather than testing for nil, so there is nothing to preallocate and no
// difference for a caller to notice.
func Compare(before, after Document, target json.RawMessage) Report {
	var findings []Finding

	findings = append(findings, compareAccount(before, after, target)...)
	findings = append(findings, compareKeySet(before, after)...)
	findings = append(findings, comparePreservation(before, after)...)
	findings = append(findings, compareMCP(before, after)...)

	return Report{Findings: findings}
}

// accountKey is the top-level key the account block lives under, and the path
// every CR-1 finding names.
//
// One constant for both jobs on purpose: the key a rule looks up and the path
// it reports can then never drift apart, which is the failure mode where a
// report names a location the comparator never examined.
const accountKey = "claudeAiOauth"

// mcpKey is the top-level key the MCP block lives under, and the first segment
// of every path CR-4 reports at.
//
// It is named here for three jobs and none of them is a list of keys the module
// knows. CR-4 looks it up to find the block it judges entry by entry, and
// composes its paths from it; CR-3 reads it to step aside, because that
// judgement is CR-4's; CR-2 does not read it at all, and walks it like any
// other key. Naming a key is only an allowlist when the walk is driven by the
// names, and no walk in this file is: CR-2 and CR-3 range over the union of the
// two documents' top-level keys, and CR-4 over the union of whatever server and
// field keys the blocks actually carry.
const mcpKey = "mcpOAuth"

// refreshTokenKey is the field R4.4 is about: the one an entry needs to renew
// itself, and the only thing that stands between a working server and a browser
// round trip.
//
// It is the third key name this file holds and it is not a step towards an
// allowlist, because nothing walks it. Every walk in CR-4 ranges over keys the
// documents carry; this name is only ever LOOKED UP, in the one clause whose
// requirement names it. R4.4 is a claim about renewability, exactly one field
// grants it, and a rule that instead judged "some token-looking field" would be
// inventing a requirement nobody wrote -- and would fire on accessToken, which
// rotates hourly by design.
const refreshTokenKey = "refreshToken"

// ruleAccount is CR-1's identifier, as it appears in a Finding and in the
// rendered report.
const ruleAccount = "CR-1"

// ruleKeySet is CR-2's identifier and rulePreservation is CR-3's.
//
// Two rules and not one, because they are two questions an operator acts on
// differently -- the file came back with a different set of keys, or a key came
// back holding a different value -- and because their scopes differ: CR-2
// covers every top-level key without exception, CR-3 every key whose value is
// not already some other rule's to judge.
const (
	ruleKeySet       = "CR-2"
	rulePreservation = "CR-3"
)

// ruleMCP is CR-4's identifier. One rule and not four, even though R4.1 to R4.4
// are four independently reportable assertions: they are four clauses of a
// single question -- did the MCP block come back intact -- and each finding
// already says which of them fired through its path and its kind. A reader
// filtering a report for "the MCP rule" would otherwise have to know four
// names.
const ruleMCP = "CR-4"

// The shapes a finding takes. They are separate kinds rather than one "wrong"
// because they are separate bugs with separate fixes, and an operator reading
// "the account block is wrong" learns none of them:
//
//   - missing -- the value was there before the operation and is not after, so
//     the switcher wrote a partial file;
//   - added -- it was not there before and is after, so the switcher invented
//     something the previous file did not describe;
//   - emptied -- the key survived and the string it held did not, whether the
//     writer blanked it to "", left nothing but whitespace behind, or left
//     something that is not a string at all standing in its place, so the field
//     was written out and its contents lost on the way;
//   - changed -- it is on both sides and is not the same value;
//   - unswitched -- the account block is the block that was there before, so
//     nothing happened;
//   - mistargeted -- the account block is not the account that was asked for,
//     so something happened, to the wrong account.
//
// missing is shared rather than duplicated: CR-1 reports it about the account
// block specifically, CR-2 about any top-level key, that one included, and CR-4
// about a server entry or one of its fields. The rule field and the path are
// what tell them apart in a report, which is why a finding carries a rule, a
// path AND a kind.
//
// emptied and missing are the pair that has to stay distinct. A key the writer
// dropped and a key it kept while losing the value are indistinguishable in
// every other field of a finding, and they are two different switcher bugs: one
// wrote a partial object, the other wrote a complete one out of an incomplete
// value in memory. An operator told only that "the refresh token is wrong"
// learns neither.
const (
	kindMissing     = "missing"
	kindAdded       = "added"
	kindEmptied     = "emptied"
	kindChanged     = "changed"
	kindUnswitched  = "unswitched"
	kindMistargeted = "mistargeted"
)

// compareAccount is CR-1: the account block after the operation is the one that
// was requested (R2.1, R2.2, R2.3, R2.4).
//
// # Why this rule carries the gate
//
// Every other rule in the story asks whether something was PRESERVED, and a
// switcher that does nothing preserves everything perfectly. Without CR-1 a
// hundred iterations over a no-op is a hundred greens, and the whole invariance
// gate is vacuous. This is the one rule that asks whether the work was done.
//
// # Precedence
//
// An absent block yields exactly ONE finding and the other two questions are
// not asked (R2.3). "Equal to the block before it" and "equal to the requested
// account" are claims about a block that is not there; answering them would add
// two findings that describe nothing and bury the one that does.
//
// A block that IS there is judged by both remaining checks independently, each
// appending its own finding when it fires. They answer different questions and
// both answers can be true at once: a no-op run while account B was requested
// is both "nothing happened" and "the account is not B", and an operator handed
// only the first would go looking for the wrong bug.
//
// unswitched requires the block on BOTH sides. It does not consult the target
// at all -- a run that was asked for the account it already had and did nothing
// still did nothing (R2.1) -- and it is not reported when the block was absent
// before, because "unchanged" is not a fact about a value that never existed.
//
// # Equality is canonical, never byte-level
//
// equalJSON throughout. The file this rule judges is written back by another
// program, which re-indents it and emits objects in whatever order its own map
// produced, so under bytes.Equal a correct switch reads as a change -- and,
// far worse for this rule, a no-op that merely re-indented the file reads as a
// successful switch. That second one is a false negative in the only rule that
// can catch a switcher doing nothing.
//
// equalJSON fails closed on a value it cannot canonicalise, and both callers
// below want exactly that: an unreadable after block is not equal to the target
// and is reported, rather than passing because nothing could be compared.
func compareAccount(before, after Document, target json.RawMessage) []Finding {
	beforeBlock, hadBefore := before.Get(accountKey)
	afterBlock, hasAfter := after.Get(accountKey)

	// R2.3. Nothing else is asked about a block that is not there.
	//
	// Absent means the key is not in the document, which is Get's own
	// distinction and is kept rather than widened: a key present but written as
	// the JSON null literal is present-but-wrong, so it falls through to the two
	// checks below and comes back as mistargeted. Both routes report the pair
	// and keep the gate closed; only the diagnosis handed to the operator
	// differs, and "the switcher wrote null" is not "the switcher wrote a
	// partial file".
	//
	// nil rather than afterBlock for the after width, so the zero does not rest
	// on Get happening to return nil for a key it does not hold.
	if !hasAfter {
		return []Finding{accountFinding(kindMissing, beforeBlock, nil)}
	}

	var findings []Finding

	// R2.1: the operation did nothing.
	if hadBefore && equalJSON(beforeBlock, afterBlock) {
		findings = append(findings, accountFinding(kindUnswitched, beforeBlock, afterBlock))
	}

	// R2.2: the operation landed somewhere else. Its silence is R2.4's other
	// half -- a block that equals the requested account has nothing reported
	// about it here.
	if !equalJSON(afterBlock, target) {
		findings = append(findings, accountFinding(kindMistargeted, beforeBlock, afterBlock))
	}

	return findings
}

// accountFinding builds one CR-1 finding: it measures both blocks and keeps the
// counts.
//
// The rule and the path are bound here rather than passed in, because CR-1
// reports at one place and only there. A finding can then never name a location
// the rule did not examine.
//
// accountKey goes in as it is, and does NOT go through topLevelPath. That is the
// difference the quoting is about rather than an omission: CR-2 and CR-3 report
// a key the FILE chose, and this rule reports a constant this package wrote --
// plain by inspection, and the same string whatever the file holds. Routing it
// through a defence against file-supplied data would suggest there is something
// here to defend against, and hide where there really is.
//
// The target is deliberately not a parameter. A finding has no field to hold
// it, and the widths a reader needs are the two the document actually carried;
// measuring the requested account here would only invite a later edit to report
// what it contained.
func accountFinding(kind string, beforeBlock, afterBlock json.RawMessage) Finding {
	return findingAt(ruleAccount, accountKey, kind, beforeBlock, afterBlock)
}

// compareKeySet is CR-2: the top-level key set survives the operation intact
// (R3.1, R3.2, R3.4).
//
// # No allowlist, which is the whole of R3.4
//
// The loop walks the union of both key sets and knows the name of nothing. That
// is the substance of this rule and not a matter of taste: a comparator driven
// by a list of keys this project has heard of catches every loss except the one
// that actually happens, because the key that disappears in production is by
// definition the one nobody thought to list. Decoding the document into a
// struct is the same mistake spelled differently, and it is why Document is a
// map -- see its own comment.
//
// The union, and not either side alone. Ranging over before never visits a key
// that appeared (R3.2); ranging over after never visits one that was lost
// (R3.1). Those are the two halves of this rule, and each side alone answers
// one of them.
//
// # Both of CR-3's exclusions are inside this rule
//
// claudeAiOauth and mcpOAuth are outside CR-3 because another rule judges each
// of their values, and neither is outside this one. A block that is not there
// has no contents for that other rule to judge, so a CR-2 that skipped them
// would let I-1's headline damage -- a whole-file write that takes the MCP
// block with it -- through without a word. The overlap this produces with CR-1
// on a vanished account block is deliberate: see Compare.
//
// # Present means present, null included
//
// Presence is Get's absent-versus-null distinction, kept rather than widened. A
// key written as the JSON null literal is present, and calling it missing would
// tell an operator the writer dropped a key when what it did was blank one --
// two different bugs, and the second is CR-3's to report as a change.
func compareKeySet(before, after Document) []Finding {
	var findings []Finding

	for _, key := range topLevelKeys(before, after) {
		beforeValue, hadBefore := before.Get(key)
		afterValue, hasAfter := after.Get(key)

		// topLevelPath at both branches, and not the key itself. This rule walks
		// whatever the file carries -- that is R3.4 -- so the key it reports is
		// data OUT OF THE FILE, and one that is not plain does at the top level
		// what a server key does one level down: it forges a rendered line, or
		// it leaves the path ambiguous. See topLevelPath.
		switch {
		// R3.1. nil for the side that has nothing rather than the value Get
		// handed back for it: the zero width then states that there was nothing
		// to measure instead of resting on what Get returns for a key it does
		// not hold.
		case hadBefore && !hasAfter:
			findings = append(findings,
				findingAt(ruleKeySet, topLevelPath(key), kindMissing, beforeValue, nil))

		// R3.2, the mirror. A key the operation invented is damage even though
		// nothing was lost: the file no longer describes what the one before it
		// did, and every operation after this one will faithfully preserve
		// whatever was made up.
		//
		// It is also the branch where a key that cannot be spliced in bare is
		// likeliest to ARRIVE, since a writer that invents a key invents its
		// name too -- so a quoting fix that reached only the loss branch above
		// would miss exactly the case it was written for.
		case !hadBefore && hasAfter:
			findings = append(findings,
				findingAt(ruleKeySet, topLevelPath(key), kindAdded, nil, afterValue))
		}

		// No third branch, and none is reachable: a key in the union is on at
		// least one side, and a key on both is exactly what this rule has
		// nothing to say about.
	}

	return findings
}

// comparePreservation is CR-3: every top-level key that is not some other
// rule's to judge still holds the value it held (R3.3, R3.4).
//
// It is the rule that catches the damage a key-set check calls healthy. A file
// that came back with all of its keys and a different organizationUuid has the
// right shape and points at another organization, and nothing in CR-2 would
// mention it.
//
// # Silent about a key that is on one side only
//
// A key present before and absent after is CR-2's missing, and a key present
// only after is CR-2's added. Neither is reported here, because there are not
// two values to compare: "changed" is a claim about a value that exists on both
// sides, and reporting it for a key that is gone would describe a value that is
// not there and add a second finding about damage already named.
//
// # Canonical equality, never bytes
//
// equalJSON, for the reason it exists: the file this rule judges is written
// back by another program, which re-indents it and emits objects in whatever
// order its own map produced. Under bytes.Equal every key that was merely
// copied through a JSON writer reads as changed -- an alarm that fires on every
// correct implementation is one nobody can act on, and the noise would bury the
// key that really did change.
//
// equalJSON fails closed, which is the answer this rule wants: a value that
// cannot be canonicalised is not equal to anything and is reported, rather than
// passing because nothing could be compared.
func comparePreservation(before, after Document) []Finding {
	var findings []Finding

	for _, key := range topLevelKeys(before, after) {
		// The exclusions, and the only place any key is named. R3.4 lives in
		// the shape of this test: it asks whether some other rule owns the key,
		// never whether this module has heard of it.
		if judgedByAnotherRule(key) {
			continue
		}

		beforeValue, hadBefore := before.Get(key)
		afterValue, hasAfter := after.Get(key)

		// One side only: CR-2's finding, not this rule's. There are not two
		// values to compare.
		if !hadBefore || !hasAfter {
			continue
		}

		// R3.3. topLevelPath for the reason CR-2 uses it: the key is data out of
		// the file, and this is the third of the three places a top-level key
		// reaches a path. It is also the only shape where a forged line would be
		// the ONLY line about the key -- the key set is intact here, so CR-2 has
		// nothing to say about it.
		if !equalJSON(beforeValue, afterValue) {
			findings = append(findings,
				findingAt(rulePreservation, topLevelPath(key), kindChanged, beforeValue, afterValue))
		}
	}

	return findings
}

// judgedByAnotherRule reports whether a top-level key's VALUE is some other
// rule's to judge. It is CR-3's exclusion list in full, and it is read by CR-3
// alone.
//
// Two keys, each excluded because another rule already asks a better question
// about it:
//
//   - claudeAiOauth is CR-1's, judged against the account that was REQUESTED
//     rather than against its previous value. A correct switch changes that
//     block on purpose, so a CR-3 that judged it would report every successful
//     switch as damage;
//   - mcpOAuth is CR-4's, judged entry by entry. A sanctioned token renewal
//     changes that block without damaging it, and only a rule that looks inside
//     can tell a renewal from a loss.
//
// This is a denylist of two named keys and never an allowlist of known ones,
// and that difference is the whole of R3.4. A key nobody modelled falls through
// here and is judged exactly like organizationUuid. Inverting the test -- ask
// whether the key is one this module knows, and judge only those -- passes
// every case written about the keys somebody thought of and says nothing about
// the one that matters.
func judgedByAnotherRule(key string) bool {
	return key == accountKey || key == mcpKey
}

// compareMCP is CR-4: the MCP block comes back with the same servers, each
// entry with the same fields, no field that held a string left without one, and
// no entry stripped of its ability to renew itself (R4.1, R4.2, R4.3, R4.4).
//
// # A transition, never a snapshot, and that is the whole rule
//
// Three of the seven servers on the reference machine are REGISTERED BUT WERE
// NEVER AUTHORIZED: accessToken is the empty string and refreshToken, expiresAt
// and scope are absent entirely. testdata/README.md records that state as
// healthy, and in isolation it is shape-identical to a row of I-1's
// partial-damage table. Nothing in the after document tells the two apart --
// only what the entry looked like before does. So every clause below is written
// as a change and none as a property of one side, and a CR-4 expressed as value
// equality or as a shape check would reject the real credential file on sight,
// which is the class of bug this comparator exists to prevent.
//
// It is also why nothing here compares values. A changed value is not damage:
// MCP tokens rotate hourly on their own, and a rule that reported a renewal
// would have to be weakened the moment CR-5 lands -- and weakening a rule to
// get a later change green is how a gate quietly stops gating.
//
// # Never assume a map key equals its entry's serverName
//
// The walk ranges over whatever keys the two blocks hold, and every path is
// composed from those keys. testdata/README.md lists key == serverName as one
// of three things INFERRED rather than measured, so a rule that read serverName
// instead would make its verdict depend on an open question, and would report a
// path the file does not contain whenever the inference is wrong.
//
// # Where the rule stops
//
// Silent when the block is absent on a side. CR-2 already reports the loss, and
// a block that is not there has no entries to judge; treating an absent before
// block as an empty one would report every server in the after document as
// invented.
//
// One finding and no walk when the block is present and is not an object.
// Silence there would be a hole rather than restraint: CR-3 steps aside from
// mcpOAuth precisely because this rule judges it, so a block replaced wholesale
// by a string would otherwise pass every rule in the story. Enumerating the
// entries that "vanished" would be worse -- it would describe a walk that never
// happened.
func compareMCP(before, after Document) []Finding {
	beforeBlock, hadBlock := before.Get(mcpKey)
	afterBlock, hasBlock := after.Get(mcpKey)

	// Presence is Get's absent-versus-null distinction. A block written as the
	// null literal is present and falls through to the object check below, which
	// refuses it: null is not an object, and "the writer replaced the block with
	// null" is not "the writer dropped the key".
	if !hadBlock || !hasBlock {
		return nil
	}

	beforeServers, beforeIsObject := jsonObject(beforeBlock)
	afterServers, afterIsObject := jsonObject(afterBlock)

	// Either side, because a block that cannot be read cannot be compared to one
	// that can. The widths are the two blocks' raw JSON text, which is the only
	// character count a whole block has.
	if !beforeIsObject || !afterIsObject {
		return []Finding{findingAt(ruleMCP, mcpKey, kindChanged, beforeBlock, afterBlock)}
	}

	var findings []Finding

	// The union, for the reason CR-2 walks one: ranging over before never visits
	// a server that appeared, ranging over after never visits one that was lost,
	// and those are the two halves of R4.1.
	for _, server := range unionKeys(beforeServers, afterServers) {
		beforeEntry, hadEntry := beforeServers[server]
		afterEntry, hasEntry := afterServers[server]

		path := childPath(mcpKey, server)

		switch {
		// R4.1. This is the damage `claude logout` did to the real file, and it
		// is ONE finding: the three remaining clauses judge entries present on
		// both sides, and an entry that is gone has no fields to compare and no
		// renewability left to lose. Running them anyway would bury the finding
		// that matters under a handful describing an entry that is not there.
		case hadEntry && !hasEntry:
			findings = append(findings, findingAt(ruleMCP, path, kindMissing, beforeEntry, nil))

		// R4.1's mirror. A server the operation invented is damage even though
		// nothing was lost: the file no longer describes what the one before it
		// did, and every operation after this one will faithfully preserve
		// whatever was made up.
		case !hadEntry && hasEntry:
			findings = append(findings, findingAt(ruleMCP, path, kindAdded, nil, afterEntry))

		// On both sides, which is what the other three clauses need. No third
		// case is reachable: a key in the union is on at least one side.
		default:
			findings = append(findings, compareServerEntry(path, beforeEntry, afterEntry)...)
		}
	}

	return findings
}

// compareServerEntry judges one server entry that both documents carry: its
// field set, the fields that stopped holding the string they held, and its
// ability to renew itself (R4.2, R4.3, R4.4).
//
// path is the entry's path, composed by the caller from the key the block
// actually holds it under, so a finding here cannot name a server the walk did
// not visit.
//
// # Why R4.4 reports at the entry and not at the field
//
// It is a statement about what the ENTRY can no longer do, and the field-set
// and blanking clauses above already name the field. Keeping them apart is what
// makes a refresh token emptied in place read as the two facts it is:
// mcpOAuth.<server>.refreshToken emptied, the value was blanked, and
// mcpOAuth.<server> emptied, this server can no longer renew itself without a
// browser. Reporting R4.4 at the field would collapse that into one path
// reported twice.
func compareServerEntry(path string, beforeEntry, afterEntry json.RawMessage) []Finding {
	beforeFields, beforeIsObject := jsonObject(beforeEntry)
	afterFields, afterIsObject := jsonObject(afterEntry)

	// An entry that is not an object, handled exactly as a block that is not
	// one: one finding, no walk. Its field set is not empty, it is unreadable,
	// and reporting every field of the other side as missing or added would
	// describe a walk that never happened. Saying nothing would leave a hole one
	// level below the one the block check closes -- an entry replaced wholesale
	// by a string is invisible to every other rule in the story.
	if !beforeIsObject || !afterIsObject {
		return []Finding{findingAt(ruleMCP, path, kindChanged, beforeEntry, afterEntry)}
	}

	var findings []Finding

	for _, field := range unionKeys(beforeFields, afterFields) {
		beforeValue, hadField := beforeFields[field]
		afterValue, hasField := afterFields[field]

		fieldPath := childPath(path, field)

		switch {
		// R4.2, both halves. "Differs" is a set comparison and not a subset one:
		// a writer that added a field the previous file did not describe changed
		// the entry as surely as one that dropped a field.
		//
		// fieldFindingAt rather than stringFindingAt, because a field set holds
		// whatever the entry carried: discoveryState is an object and expiresAt
		// is a number, and neither has a decoded string to count. Measured as
		// strings they report 0 -> 0, which states there was nothing there --
		// the opposite of what a missing finding means.
		case hadField && !hasField:
			findings = append(findings,
				fieldFindingAt(ruleMCP, fieldPath, kindMissing, beforeValue, nil))

		case !hadField && hasField:
			findings = append(findings,
				fieldFindingAt(ruleMCP, fieldPath, kindAdded, nil, afterValue))

		// R4.3, and it is the row a key-set comparison misses entirely: the keys
		// are identical on both sides and the entry is damaged.
		//
		// The clause is about LOSING THE STRING and not about landing on the
		// empty one: a transition out of a usable JSON string, whatever the
		// field became -- "", a run of whitespace, the null literal, a number, a
		// boolean, an object or an array. Read narrowly, as "became the empty
		// string", it leaves a hole that is not hypothetical. testdata/README.md
		// records I-2's damage as zeroing accessToken, expiresAt and
		// refreshToken, and a writer that zeroes with null rather than with ""
		// changes no field set (the key is on both sides), trips no CR-3
		// (mcpOAuth is excluded precisely because this rule judges it) and,
		// unless the damage happens to reach refreshToken, trips no R4.4 either.
		// The whole report then answers Healthy() on a file whose access token
		// is gone. A field blanked to a single SPACE is the narrowest form of
		// the same hole and reads even more like health, since it still decodes
		// as a string -- nonEmptyString is where that is settled, for both
		// clauses at once.
		//
		// Still a TRANSITION and never a snapshot. The before side has to have
		// been a usable string for anything to have been lost: a field that was
		// ALREADY null, a number or whitespace on both sides lost nothing, and a
		// clause that fired on "the after value is not a usable string" would
		// report every expiresAt in the real file on every healthy run. Both
		// sides go through the one predicate for that reason -- a stricter test
		// on the after side than on the before side is that same snapshot bug
		// wearing a transition's shape.
		//
		// stringFindingAt, so the widths are the before side's decoded count and
		// zero after: the finding is about the string that is gone, and there is
		// none left to measure. Counting the four raw characters of null would
		// report a width for a value that is not there, and so would counting
		// the one character of a value blanked to a space.
		case nonEmptyString(beforeValue) && !nonEmptyString(afterValue):
			findings = append(findings,
				stringFindingAt(ruleMCP, fieldPath, kindEmptied, beforeValue, afterValue))
		}

		// No clause for a field on both sides holding two different non-empty
		// values. That is a renewal, and I-1 calls it health.
	}

	// R4.4, asked after the fields because it is a statement about the entry as
	// a whole: it could renew itself without a browser, and now it cannot.
	//
	// !nonEmptyString is the whole of the design's "absent, empty, or no longer
	// a string", with a blank run of whitespace counted among the empty: every
	// one of them leaves the entry needing a browser round trip, which is the
	// fact this reports. Which of them it was is already visible in the
	// field-set and blanking findings at the field's own path.
	//
	// Read on the BEFORE side too, and by the same predicate, because lost
	// renewability is a transition: an entry whose refresh token was already
	// whitespace never had a capability to lose, and reporting one here would
	// name a capability that never existed on top of whatever real damage the
	// operation did.
	//
	// The two tokens are read into names because the widths are theirs, even
	// though the path is the entry's -- the token is the value the finding is
	// about, and an entry's own character count would answer a question nobody
	// asked. A field the entry does not carry indexes to nil, which jsonString
	// refuses and nonEmptyStringWidth counts as zero.
	beforeToken := beforeFields[refreshTokenKey]
	afterToken := afterFields[refreshTokenKey]

	if nonEmptyString(beforeToken) && !nonEmptyString(afterToken) {
		findings = append(findings,
			stringFindingAt(ruleMCP, path, kindEmptied, beforeToken, afterToken))
	}

	return findings
}

// nonEmptyString reports whether a raw JSON value is a JSON string carrying at
// least one character that is part of a value. It is the only predicate CR-4's
// two value clauses are written from, and each reads it on both sides.
//
// One predicate and not two, because both clauses ask the same question: is
// there still a usable string here. Absent bytes, the empty string, a string of
// nothing but whitespace, the JSON null literal, a number, a boolean, an object
// and an array all answer no, and the clauses want them treated alike -- R4.3
// fires when a field STOPS being a usable string whichever of those it landed
// on, and R4.4 when the refresh token stops being one by any route at all.
// Which route it was is what a finding's kind and path already say.
//
// # Why whitespace is emptiness here
//
// "Empty" is the question the CLAUSES need answered, and a refresh token
// blanked to a single space is empty by that question however non-empty it is
// by len: it still decodes as a JSON string, it is not "", and the entry
// holding it now needs a browser round trip exactly as if the writer had used
// "" or null. Judging it usable is the narrowest surviving form of the
// false-healthy hole this predicate was widened once already to close -- the
// whole report answers Healthy() on a token that was blanked. TrimSpace rather
// than a character list, so the answer does not depend on which whitespace the
// writer reached for: a tab and a newline blank a token as thoroughly as a
// space.
//
// # Read on both sides, by both clauses, and that is load-bearing
//
// Both clauses are TRANSITIONS -- a value that was usable and is not -- so the
// before side is judged by this same function and never by a laxer one. Judging
// the two sides differently is the likeliest way to get this wrong and the
// worst: an entry whose refresh token was already whitespace on both sides
// would then be reported as having LOST its renewability, a capability it never
// had, and R4.4 would be making a claim about the after document rather than
// about a change.
//
// A companion predicate for "is the empty string" is what this replaced, and it
// is the shape to resist: R4.3 written from it fires only when a string became
// a string, so a writer that zeroes a field with null reads as health -- see
// the clause in compareServerEntry.
func nonEmptyString(raw json.RawMessage) bool {
	text, isString := jsonString(raw)

	return isString && strings.TrimSpace(text) != ""
}

// topLevelKeys returns every key either document carries, sorted and without
// repeats. It names the level CR-2 and CR-3 work at; unionKeys below does the
// counting.
//
// The union is what makes a rule built on it symmetric: a lost key appears only
// in before and a gained one only in after, so a walk over one side answers half
// of R3.1 and R3.2 and stays silent about the other half.
func topLevelKeys(before, after Document) []string {
	return unionKeys(before, after)
}

// unionKeys returns every key either object carries, sorted and without
// repeats. It is what CR-2 and CR-3 need at the top level and what CR-4 needs
// twice more below it -- over the MCP block's server keys, then over one
// entry's field keys -- and all three walks are symmetric for the same reason
// topLevelKeys gives.
//
// A Document is assignable to this parameter without a conversion because it is
// a map type over the same pair, which is part of why Document is a map type at
// all.
//
// Sorted, for the reason Document.Keys is: Go randomises map iteration
// deliberately, so an unsorted walk would append findings in a fresh order on
// every run. Nothing downstream depends on that order -- Report.String sorts
// what it renders (R6.3) -- but a comparator whose Findings slice permutes
// between runs hands the harness a different failure message each time, and
// ruling that out costs one sort of a handful of keys.
//
// The maps are ranged directly rather than through Document.Keys, which would
// sort each side only to have both merged and sorted again.
func unionKeys(before, after map[string]json.RawMessage) []string {
	union := make(map[string]struct{}, len(before)+len(after))

	for key := range before {
		union[key] = struct{}{}
	}

	for key := range after {
		union[key] = struct{}{}
	}

	return slices.Sorted(maps.Keys(union))
}

// topLevelPath is the path a key at the top level sits at: the key itself while
// it is plain, and quoted where it is not.
//
// A path at this level is one segment, so this is pathSegment under the name of
// what it produces -- and the name is the whole reason it exists. A call site
// reading topLevelPath(key) says it is COMPOSING a path; one reading key says
// the path simply IS the key, which is true of its characters and false of where
// they came from. Three call sites report a top-level key -- CR-2's two branches
// and CR-3's one -- and a quoting fix that reaches only some of them is not a
// fix, because the key that forges a line will be the one at the site nobody
// patched.
//
// Why the quoting, in full, is childPath's comment: the key is the one part of a
// finding the file supplies, Report.String writes one finding per line and
// quotes nothing, and a top-level key decoding to
// "x\ncredential: healthy, no findings" forges the healthy verdict inside a
// damaged report exactly as a server key would. The dot is the same story one
// level up -- a bare future.feature.flags cannot be told from a path three
// levels into a nested object, and these two rules report at the top level only,
// so being unable to say that leaves an operator with damage they cannot locate.
//
// It is a no-op on every plain key, which is every key anyone has seen in a real
// credential file, and that is what it should be. The quoting is a defence
// against a key nobody modelled, and R3.4 is precisely the requirement that such
// keys reach these two rules.
func topLevelPath(key string) string {
	return pathSegment(key)
}

// childPath extends a path with the key of something inside it, as in
// mcpOAuth.<server> and then mcpOAuth.<server>.refreshToken.
//
// A path is built here and in topLevelPath -- the composer for a key inside a
// block and the composer for one at the top level, and there is no third -- from
// key names and never from a value, which is what makes a Finding's Path safe to
// print into an issue (I-17). Neither is a formatter: passing a value through
// one would put that value into a report, and there are two places to notice
// that rather than six.
//
// # Why the key is not always appended as it is
//
// Safe to print is not the same as safe to render, and a key is where the two
// part company. It is the ONLY thing in a finding that comes out of the file
// rather than out of this package -- the rule, the kind and both widths are
// written here, and so is every segment of a path except the key spliced into
// it. Report.String writes one finding per line and quotes nothing, so a key
// that decodes with a newline in it renders a line of its own, and a key
// decoding to "x\ncredential: healthy, no findings" renders the exact text an
// operator, or a grep, reads as the healthy verdict (R6.4). The report then
// states both verdicts at once and anything reading it by line can be handed
// the wrong one.
//
// A key carrying a dot forges nothing and is ambiguous instead: a path is keys
// joined by dots, so mcpOAuth.a.b.accessToken does not say where the server
// name ends and the field begins, and an operator cannot act on damage they
// cannot locate.
//
// So a key that is plain is appended exactly as it is, and any other key is
// appended through strconv.Quote -- whole, and with no cap or truncation. The
// key's identity is the one thing a damage report must not lose, and an
// over-long line is an annoyance where a name cut in half is a dead end.
//
// Composition continues normally below a quoted key, as in
// mcpOAuth."a.b".accessToken: the field name stays outside the quotes, so a
// reader can still tell the server from the field it carries.
func childPath(parent, key string) string {
	return parent + "." + pathSegment(key)
}

// pathSegment renders one key the way a path carries it: as it is while it is
// plain, and quoted otherwise. See childPath for what quoting buys.
//
// Both composers route their key through this one function, which is what keeps
// the quoting from holding at one level and not at the next: a hole closed for
// mcpOAuth.<server> and left open for the top-level key above it is the same
// hole, and it was open for exactly as long as the two levels rendered their
// keys by different means.
func pathSegment(key string) string {
	if plainKey(key) {
		return key
	}

	return strconv.Quote(key)
}

// plainKey reports whether a key can be spliced into a path as it is. Six
// clauses, and each one is a way a bare key misleads whoever reads the line:
//
//   - non-empty -- a key that is empty leaves nothing where a segment should
//     be: a top-level path that is the empty string, or a nested one ending in
//     a dot with nothing after it. Either reads as a report cut off mid-word
//     rather than as a key that really is empty;
//   - every rune printable -- a control character ends the rendered line and
//     starts a line the comparator never wrote, which is the forgery childPath
//     describes;
//   - no space -- the space is to a rendered LINE what the dot is to a path.
//     Report.String separates a rule, a path, a kind and two counts by single
//     spaces, so a bare key carrying spaces splices extra fields into the
//     middle of a finding: read field by field, which is the only way that
//     format can be read, the line states damage the comparator never found and
//     the real finding sits past it. The same clause is what stops a key ENDING
//     a finding line with the healthy verdict verbatim -- the line count is
//     then right and no line EQUALS the verdict, so a newline-only defence sees
//     nothing while a grep over a damaged report comes back with the wrong
//     answer;
//   - no dot -- the dot is the path separator, and a key holding one makes the
//     path ambiguous about where the key ends;
//   - no quote -- the quote is the delimiter the quoted form uses, and a bare
//     one cannot be told from the quoting this file adds;
//   - no backslash -- the backslash is the ESCAPE the quoted form uses, and a
//     bare segment is rendered one line away from a quoted one in the same
//     report. mcpOAuth.a\.accessToken reads as an escaped separator under that
//     convention, so a reader cannot say where the key ends -- which is the dot
//     clause's ambiguity reached by another route.
//
// The space clause needs no companion for the other whitespace characters, and
// that is a property of the printability clause above rather than an omission:
// tab, NBSP, U+2028, U+0085 and every Cf rune already fail strconv.IsPrint. The
// ASCII space is the one whitespace character IsPrint admits, so it is the one
// that has to be named.
//
// strconv.IsPrint rather than unicode.IsPrint, though the two share a
// definition: it is the predicate strconv.Quote escapes RUNES by, and Quote
// escapes exactly two characters more, unconditionally -- the delimiter " and
// the backslash. Those four clauses together are therefore "quoting would only
// have wrapped it", stated in full: the earlier claim that IsPrint alone was
// that predicate was false of the backslash, which Quote escapes and IsPrint
// admits. Plain is that set minus the space and the dot, so it is strictly
// stronger, and deliberately: those two are not about quoting at all but about
// the separators the rendered line and the path are read by, and a key carrying
// one misleads even where Quote would have left it alone.
//
// Ranging over the key sees whole runes, and a key decoded by encoding/json is
// always valid UTF-8 -- the decoder writes U+FFFD for an encoding it cannot
// read -- so there is no byte here that is not a rune.
//
// The body is written as those two groups and not as one list of characters,
// because they are two different arguments and a later reader has to be able to
// tell which one a clause belongs to before removing it. That is how the
// backslash came to be missing: it was weighed as a quoting question, answered
// "a bare segment has no escapes to misread", and the answer was wrong because
// Quote does escape it.
func plainKey(key string) bool {
	if key == "" {
		return false
	}

	// The separators a reader parses the report by: the dot between the
	// segments of a path, the space between the fields of a rendered line.
	// Neither has anything to do with quoting -- strconv.Quote leaves both
	// alone -- and a key carrying one misleads exactly where it would have been
	// wrapped and nothing more. Bytes are enough for an ASCII cutset, since no
	// UTF-8 continuation byte is ASCII.
	if strings.ContainsAny(key, pathAndLineSeparators) {
		return false
	}

	// What strconv.Quote escapes rather than merely wraps: any rune it does not
	// count as printable, plus the two characters it escapes unconditionally --
	// its delimiter and its escape.
	for _, r := range key {
		if !strconv.IsPrint(r) || r == '"' || r == '\\' {
			return false
		}
	}

	return true
}

// pathAndLineSeparators are the characters a reader of a report splits on: the
// dot a path is composed with, and the space Report.String puts between a
// finding's fields.
//
// They are named together because they are one clause of plainKey with one
// justification -- a key carrying either one is read as more than a key -- and
// because neither is a character strconv.Quote would escape. Reading them off
// the format string instead is what an implementation must not do: the format
// is a rendering choice and this is the set a key is judged against, and tying
// them would make a future column separator silently widen or narrow the rule.
const pathAndLineSeparators = ". "

// jsonObject decodes a raw JSON value as an object whose members keep the exact
// bytes they arrived as, and reports whether it was an object at all.
//
// json.RawMessage members, so a member can be measured as it was written and
// handed on to another decode. Re-encoding one would change its character count
// -- indentation is part of a raw JSON text -- and a report whose widths came
// out of this comparator's own formatting would be describing itself.
//
// Two ways to not be an object, and both matter here. A number, a string or an
// array fails the unmarshal outright. The JSON null literal does NOT: it
// unmarshals into a map without an error and leaves the map nil, because null
// reads as "not present" for every map in encoding/json. Testing for nil after
// a successful decode catches exactly that and nothing else -- decoding an
// object always allocates, `{}` included -- and it is the same rejection Parse
// makes at the top level, for the same reason.
func jsonObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var members map[string]json.RawMessage

	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, false
	}

	if members == nil {
		return nil, false
	}

	return members, true
}

// jsonString decodes a raw JSON value that is a string, and reports whether it
// was one. Absent bytes, the null literal, a number, an object -- none of them
// is a string, and each answers false.
//
// A *string rather than a string, and that indirection is the whole function.
// encoding/json unmarshals the JSON null literal into any Go type without an
// error and without touching the value, so decoding into a string would answer
// "" with no error for null -- indistinguishable from a field that really holds
// the empty string. R4.3 turns on exactly that distinction: a token replaced by
// null is not a token blanked in place. A pointer left nil is what null looks
// like, and a type error is what everything else looks like.
func jsonString(raw json.RawMessage) (string, bool) {
	var value *string

	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}

	if value == nil {
		return "", false
	}

	return *value, true
}

// findingAt builds one finding at a path about a value measured as the JSON
// TEXT it is written as, which is the only character count a whole object has.
//
// Every rule reports through this builder or one of its two siblings below,
// which is the point of having them. Measuring a value is the only step in the
// module that touches a credential at all, so it happens in the width functions
// at the end of this file and nowhere else -- each of them keeps a count and
// drops the bytes, rather than a dozen call sites each free to keep something
// else. Which of them a rule reaches, by naming a builder, is a design decision
// about what the finding is ABOUT, taken once at the call site and visible
// there.
//
// For CR-2 and CR-3 the path is topLevelPath of the key the rule looked up, so
// a finding cannot name a location the rule did not examine. CR-4 composes its
// paths with childPath from the keys its walk visited, which gives the same
// guarantee one and two levels down. Rules that report at one fixed place bind
// it in a wrapper instead -- see accountFinding.
//
// Callers pass nil for a side that carries no value. rawWidth counts nil as
// zero by arithmetic, and passing it states at the call site which side had
// nothing to measure -- a width taken from a value that does not exist would be
// a number the rule invented.
func findingAt(rule, path, kind string, beforeValue, afterValue json.RawMessage) Finding {
	return measuredFindingAt(rule, path, kind, beforeValue, afterValue, rawWidth)
}

// stringFindingAt builds one finding at a path about a value the design
// measures as a STRING: the decoded string's rune count on each side, and zero
// where there is no usable string to measure.
//
// It exists because the raw text of a string field counts two more than the
// string, for the quotes, and more still for every escape the writer chose. A
// blanked token reported through findingAt would come back as two characters
// wide, telling an operator something survived. It did not.
//
// nonEmptyStringWidth and not stringWidth, which is the same sentence one step
// further: a side holding nothing but whitespace has no usable value left
// either, and reporting "1 -> 1" for a token blanked to a space would tell an
// operator a character of it survived. The two clauses that reach this builder
// are the ones that judge a value usable, so the width they report is taken by
// the same judgement -- see nonEmptyStringWidth for why fieldFindingAt keeps
// the honest count instead.
//
// The path and the value are independent arguments on purpose, and R4.4 is why:
// a finding about an entry's lost renewability sits at the entry's path and
// carries the refresh token's counts, because the token is what the finding is
// about.
func stringFindingAt(rule, path, kind string, beforeValue, afterValue json.RawMessage) Finding {
	return measuredFindingAt(rule, path, kind, beforeValue, afterValue, nonEmptyStringWidth)
}

// fieldFindingAt builds one finding at a path about a value that may be of ANY
// JSON type: each side is measured as the string it holds where it holds one,
// and as the raw JSON text the file spends on it where it does not.
//
// It exists for CR-4's field-set clause, which reports on whatever the entry
// happened to carry rather than on a value the design chose the shape of. Half
// the fields of a real entry are not strings -- discoveryState is an object,
// expiresAt a number -- and neither has a decoded string to count, so
// stringFindingAt answers zero on the side that plainly carried something and
// the finding renders "missing 0 -> 0 chars". That tells an operator there was
// nothing there, which is the opposite of what a missing finding means, and it
// hides the loss the finding exists to report.
//
// The blanking clause deliberately does NOT use this, and the difference is
// what each finding is ABOUT. A field-set finding is about a value that was
// there and is not, of whatever type it was; a blanking finding is about the
// STRING that was lost, so the side that stopped being a string has nothing
// left to count and the raw text of the null or the number standing in its
// place would be a width for a value that is not there.
//
// The same difference is why this one counts whitespace and stringFindingAt's
// width does not. A field the writer dropped is reported at what the file spent
// on it, "  " included: two characters were there, and answering zero would
// assert there was nothing to lose. Usability is a judgement for the rules, not
// for a count -- see nonEmptyStringWidth, which is where the rules that need
// both get them.
func fieldFindingAt(rule, path, kind string, beforeValue, afterValue json.RawMessage) Finding {
	return measuredFindingAt(rule, path, kind, beforeValue, afterValue, fieldWidth)
}

// measuredFindingAt fills in one finding, measuring both sides with the width
// function its caller chose. It is the only place in the module that builds a
// Finding.
//
// Only one, and that is the point rather than a tidying. I-17 says a finding is
// metadata and never content, and the way that survives the next edit is for
// there to be a single function to read: every field here is written either
// from something this package names -- a rule identifier, a path composed from
// key names, a kind -- or from a COUNT of a value, and never from the value
// itself. Three builders each with their own struct literal made that a claim
// about three functions, and about however many the next rule adds.
//
// The width function is the whole of what the three builders differ by, so
// passing it is what lets each of them be the one line that names its
// measurement. It is not a parameter any RULE passes: the choice is made in a
// named builder, and a call site chooses by naming that builder.
func measuredFindingAt(
	rule, path, kind string,
	beforeValue, afterValue json.RawMessage,
	width func(json.RawMessage) int,
) Finding {
	return Finding{
		Rule:        rule,
		Path:        path,
		Kind:        kind,
		WidthBefore: width(beforeValue),
		WidthAfter:  width(afterValue),
	}
}

// rawWidth is the character count of a raw JSON value as it is written in the
// file, and zero for a value that is not there.
//
// Runes, not bytes. A Finding's widths are documented as character counts, and
// the two answers part company the moment a value carries a non-ASCII
// character: a report saying a block grew by three would be describing bytes
// nobody typed. utf8.RuneCount is len([]rune(...)) without the intermediate
// slice, and it counts a nil slice as zero by the same arithmetic rather than
// by a special case -- an absent key has no value to measure.
//
// What this measures is the JSON TEXT, which is the only character count a
// whole object has. A rule judging a single string value wants the decoded
// string's rune count instead: the raw bytes of "ab" are four characters and
// the value is two, and the difference is the quotes plus any escape the
// encoder chose.
func rawWidth(raw json.RawMessage) int {
	return utf8.RuneCount(raw)
}

// stringWidth is the character count of the string a raw JSON value holds, and
// zero where there is no string to hold one: a value that is absent, that is
// the empty string, or that is not a string at all.
//
// Those three cases answering the same zero is the design's choice and not a
// shortcut. A width says how much of a value there is, and all three have none;
// which of them it was is what the finding's KIND says, at a path composed from
// the keys the walk visited.
//
// It counts whitespace like any other character, and that is the honest answer
// to the question a width asks: a field written as "  " is two characters the
// file really spent. Whether those two characters amount to a usable value is a
// judgement the RULES make, and it is made in nonEmptyString -- trimming here
// would push that judgement into the measurement and make a dropped
// whitespace-only field render "missing 0 -> 0 chars", which asserts there was
// nothing there. nonEmptyStringWidth is where the two meet, for the findings
// that want them to.
//
// The count is taken after decoding, so it is the number of characters the
// value has rather than the number the file spent writing it down. Runes, for
// the reason rawWidth counts them: a Finding's widths are documented as
// character counts, and a token carrying one non-ASCII character would
// otherwise be reported a byte too wide.
func stringWidth(raw json.RawMessage) int {
	value, _ := jsonString(raw)

	return utf8.RuneCountInString(value)
}

// nonEmptyStringWidth is stringWidth on a side that holds a usable string, and
// zero on one that does not -- absent, not a string, the empty string, or
// nothing but whitespace.
//
// It is the width the emptied and lost-renewability findings report, and the
// reason it is a wrapper rather than a trim inside stringWidth is that the two
// answer different questions and only one of them may be a judgement:
//
//   - a finding about a value that is GONE answers zero on the side it went
//     from, because there is no usable value left. A width of 1 for a token
//     blanked to a single space would tell an operator a character of it
//     survived;
//   - a finding about a field the writer DROPPED still answers what the file
//     spent, because a count of zero asserts there was nothing there -- the
//     opposite of what missing means. That is fieldWidth's job, and it goes on
//     reaching stringWidth directly.
//
// Trimming inside stringWidth would satisfy the first and break the second, so
// the split is what makes both true at once. The predicate is read rather than
// restated, so "not a usable value" is decided in exactly one place and this
// cannot drift from the clauses that report through it.
func nonEmptyStringWidth(raw json.RawMessage) int {
	if !nonEmptyString(raw) {
		return 0
	}

	return stringWidth(raw)
}

// fieldWidth is the character count of a value of any JSON type: the string it
// holds where it is a string, the JSON text it is written as where it is not,
// and zero where there is no value at all.
//
// It is rawWidth and stringWidth chosen between rather than a measurement of
// its own, and it delegates to them for that reason: how a string is measured
// is stated once, in stringWidth, and this cannot drift from it. The absent
// case needs no branch -- an absent value is not a string, and rawWidth counts
// nil as zero by arithmetic.
//
// stringWidth and deliberately not nonEmptyStringWidth, which is the one width
// above that consults a rule's judgement: a field the writer dropped is
// reported at what the file spent on it, a value of "  " included, because a
// count of zero would assert there was nothing there to lose. fieldFindingAt
// makes the same point from the call site.
//
// The choice is what makes the count mean "how much was there" for a value
// whose type the rule did not pick. A number and an object have no decoded
// string, so measuring them as one answers zero for something the file plainly
// carried; a string measured as raw text counts two more, for the quotes, and
// more still for every escape the writer chose.
func fieldWidth(raw json.RawMessage) int {
	if _, isString := jsonString(raw); isString {
		return stringWidth(raw)
	}

	return rawWidth(raw)
}
