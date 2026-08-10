package credential

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// The lossless document model (R1.1, R1.4)
// ---------------------------------------------------------------------------
//
// What is being pinned here is one property: the model has to carry a key it
// was never told about. I-1's damage is a credential file that comes back
// missing something, and the cheapest way to produce that damage is to model
// the file as a struct -- a struct drops every field nobody declared, silently
// and at parse time, so the loss has already happened before any merge rule
// gets a say. json.RawMessage is the refusal of that: each value keeps the
// bytes it arrived as, whether or not this module has an opinion about it.
//
// "Re-encoded" needs a definition, because the obvious one is wrong. A
// Document is a map, so re-encoding it sorts the top level alphabetically and
// compacts every value; comparing the whole file byte for byte would therefore
// report a change on a model that lost nothing at all. The property that
// actually matters, and the one asserted below, is per key: after
// parse -> re-encode -> parse, the key set is the same and every value is the
// same JSON, compacted. Compacted rather than semantic, on purpose -- an
// implementation that decoded each value into `any` and re-encoded it would
// reorder nested keys and expand escape sequences, and both of those are
// exactly the "we rewrote what we did not understand" behaviour this model
// exists to refuse.
//
// The package clause is `credential`, not `credential_test`, deliberately:
// this file grows unexported-symbol tests alongside these, and an external
// test package could not reach them.
//
// I-9 governs every failure message here. Nothing prints a value; the messages
// carry key names, byte counts and paths, because a test log is the text that
// gets pasted into an issue.

// documentUnmodelledKey is the top-level key this file pretends the module has
// never heard of. Nothing in internal/credential models it, no rule mentions
// it, and R1.1 says it must survive a round trip regardless. It is the whole
// point of the fixture: every other key in documentSource is one the project
// has already written down, so a struct-based model would carry those three and
// still fail this test on the fourth.
const documentUnmodelledKey = "futureFeatureFlags"

// documentSource is one credential file written the way a human or another
// tool would leave it: indented, and with its keys in whatever order somebody
// happened to type them.
//
// Three properties of this text are load-bearing.
//
//   - It is INDENTED. json.RawMessage keeps a value's source bytes verbatim,
//     newlines and all, while re-encoding compacts them. A round trip is
//     therefore not a byte-for-byte identity of the file, which is why the
//     assertions below compare compacted values rather than raw ones.
//   - Its keys are OUT OF ORDER. Parse must not depend on the order the file
//     was written in, and Keys() must not report it.
//   - No value contains <, > or &. encoding/json rewrites those three into
//     their numeric escape form on the way out, whatever they came in as, so a
//     fixture carrying one would fail this test with a complaint about the
//     standard library's HTML escaping rather than about the document model.
//     That escaping is a property of the encoder; it is not loss.
//
// The values are obvious placeholders. Nothing token-shaped is written into
// this repository's source: testdata/ has no secret-scan exception by design,
// and neither does internal/.
const documentSource = `{
  "organizationUuid": "00000000-0000-4000-8000-000000000000",
  "futureFeatureFlags": {
    "enabled": true,
    "rolloutPercent": 25,
    "cohorts": ["alpha", "beta"],
    "notes": {
      "zAddedLast": "key order inside a value is part of the value",
      "author": "a tool that never told this module anything",
      "accented": "caf\u00e9"
    },
    "retiredAt": null
  },
  "claudeAiOauth": {
    "accessToken": "placeholder-account-access-token",
    "expiresAt": 1816536000000,
    "scopes": ["user:inference", "user:profile"]
  },
  "mcpOAuth": {
    "example-registry": {
      "serverName": "example-registry",
      "accessToken": "placeholder-mcp-access-token"
    }
  }
}`

// documentSourceKeys is documentSource's complete top level, in the sorted
// order Keys() must report it. Four keys, one of which the module does not
// model.
var documentSourceKeys = []string{
	"claudeAiOauth",
	documentUnmodelledKey,
	"mcpOAuth",
	"organizationUuid",
}

// documentAccentedEscape is a JSON escape sequence sitting inside a value of
// the unmodelled key. It is asserted separately from the compacted comparison
// because of the failure message it buys: an implementation that routed values
// through `any` and re-encoded them emits the single character é here, and
// "the escape sequence was expanded" says what went wrong far more directly
// than "these two byte slices differ".
const documentAccentedEscape = `caf\u00e9`

// TestParseKeepsAnUnmodelledTopLevelKey pins R1.1: a top-level key the module
// does not model survives parse -> re-encode -> parse with its key set and its
// value unchanged.
//
// The round trip runs through Keys() and Get() rather than through
// json.Marshal(doc) on purpose. Those two are the whole documented surface, so
// reconstructing the file from them is what a consumer can actually do, and it
// pins nothing about how a Document chooses to marshal itself -- which the
// design does not specify. It also earns a free assertion: every key Keys()
// reports has to be answerable by Get().
func TestParseKeepsAnUnmodelledTopLevelKey(t *testing.T) {
	doc, err := Parse([]byte(documentSource))
	if err != nil {
		t.Fatalf("parsing the %d-byte fixture failed: %v", len(documentSource), err)
	}
	if doc == nil {
		t.Fatal("parsing a valid credential file returned a nil document and no error")
	}

	if got := doc.Keys(); !slices.Equal(got, documentSourceKeys) {
		t.Fatalf("Keys() is %v, want %v; the parse already lost or invented a key, so nothing "+
			"about a round trip can be measured from here", got, documentSourceKeys)
	}

	before, ok := doc.Get(documentUnmodelledKey)
	if !ok {
		t.Fatalf("Get(%q) reports the key is absent straight after parsing. A model that drops what "+
			"it was not told about is the exact shape of I-1's damage", documentUnmodelledKey)
	}
	if len(before) == 0 {
		t.Fatalf("Get(%q) returned an empty value for a key the fixture gives an object", documentUnmodelledKey)
	}

	encoded := documentReEncode(t, doc)

	again, err := Parse(encoded)
	if err != nil {
		t.Fatalf("re-parsing the %d re-encoded bytes failed: %v; whatever this model writes, it has "+
			"to be able to read back", len(encoded), err)
	}

	// The key set first: it is the assertion that says "nothing vanished", and
	// it is the one whose failure explains every other failure below.
	if got := again.Keys(); !slices.Equal(got, documentSourceKeys) {
		t.Fatalf("the top-level key set is %v after a round trip, want %v (R1.1)", got, documentSourceKeys)
	}

	after, ok := again.Get(documentUnmodelledKey)
	if !ok {
		t.Fatalf("%q is gone after a round trip (R1.1)", documentUnmodelledKey)
	}

	documentRequireSameJSON(t, documentUnmodelledKey, before, after)

	// The escape sequence, named individually. See documentAccentedEscape.
	if !bytes.Contains(after, []byte(documentAccentedEscape)) {
		t.Errorf("the escape sequence %s inside %q did not survive the round trip. A value that is "+
			"decoded and re-encoded rather than carried is a value this model rewrote, and rewriting "+
			"what it does not understand is what json.RawMessage is here to prevent",
			documentAccentedEscape, documentUnmodelledKey)
	}

	// Every other key too. A model that carried the unmodelled key and mangled
	// a known one is not lossless either, and "we handle the unknown key" is a
	// claim worth making about the whole file rather than one field of it.
	for _, key := range documentSourceKeys {
		first, firstOK := doc.Get(key)
		second, secondOK := again.Get(key)

		if !firstOK || !secondOK {
			t.Errorf("Get(%q) reports present=%v before the round trip and present=%v after",
				key, firstOK, secondOK)
			continue
		}

		documentRequireSameJSON(t, key, first, second)
	}

	// The other half of Get's contract. A Get that answered true for everything
	// would satisfy every assertion above.
	if raw, ok := doc.Get("noSuchKeyIsInTheFixture"); ok || raw != nil {
		t.Errorf("Get on a key the document does not carry returned present=%v and %d bytes, "+
			"want false and nothing", ok, len(raw))
	}
}

// documentScrambledSource is a document whose top level is written in an order
// chosen to be wrong in every direction at once: digits, capitals, an
// underscore and lowercase names, none of them in sequence.
//
// Nine keys, because the failure this fixture exists to catch is a Keys() that
// forgot to sort and got away with it. Go randomises map iteration order
// deliberately, so an unsorted Keys() returns a fresh permutation on each call;
// with nine keys, one of those permutations in 362 880 is the sorted one.
const documentScrambledSource = `{
  "zzz": 1,
  "mcpOAuth": {},
  "Alpha": 2,
  "10-numeric": 3,
  "claudeAiOauth": {},
  "organizationUuid": "00000000-0000-4000-8000-000000000000",
  "_underscore": 4,
  "beta": 5,
  "Zeta": 6
}`

// documentScrambledKeysSorted is documentScrambledSource's key set in the order
// Keys() must report it: Go's ordering for strings, which is byte-wise. Digits
// (0x30) come before capitals (0x41), which come before the underscore (0x5f),
// which comes before lowercase (0x61). Written out rather than computed,
// because a want list produced by sorting is a restatement of whatever the
// implementation did rather than an assertion about it.
var documentScrambledKeysSorted = []string{
	"10-numeric",
	"Alpha",
	"Zeta",
	"_underscore",
	"beta",
	"claudeAiOauth",
	"mcpOAuth",
	"organizationUuid",
	"zzz",
}

// documentKeysRepeats is how many times the sorted check calls Keys(). More
// than once, for the reason given on documentScrambledSource: a single call to
// an unsorted Keys() can come back sorted by luck, and only repetition tells
// "sorted" apart from "lucky".
const documentKeysRepeats = 32

// TestDocumentKeysAreSorted pins the second half of C1's interface: Keys()
// returns the document's top level, sorted, and returns it the same way every
// time it is asked.
func TestDocumentKeysAreSorted(t *testing.T) {
	t.Run("sorted-and-stable", func(t *testing.T) {
		doc, err := Parse([]byte(documentScrambledSource))
		if err != nil {
			t.Fatalf("parsing the scrambled fixture failed: %v", err)
		}

		for call := 1; call <= documentKeysRepeats; call++ {
			got := doc.Keys()

			if len(got) != len(documentScrambledKeysSorted) {
				t.Fatalf("call %d: Keys() returned %d keys, want %d; a key was dropped or reported twice",
					call, len(got), len(documentScrambledKeysSorted))
			}

			// Both checks, and not one. slices.IsSorted alone would accept a
			// Keys() that sorted a wrong set; the equality alone would not say
			// that "sorted" is what broke.
			if !slices.IsSorted(got) {
				t.Fatalf("call %d: Keys() returned %v, which is not in order. The order Go's own sort "+
					"produces for strings is byte-wise, so capitals precede lowercase", call, got)
			}

			if !slices.Equal(got, documentScrambledKeysSorted) {
				t.Fatalf("call %d: Keys() returned %v, want %v", call, got, documentScrambledKeysSorted)
			}
		}
	})

	t.Run("an-empty-object-is-a-document-with-no-keys", func(t *testing.T) {
		// The boundary between R1.4 and a valid file. {} is a JSON object, so it
		// parses; it simply has nothing in it. A Parse that rejected it would be
		// refusing a legal input, and one that reported keys for it would be
		// inventing them.
		doc, err := Parse([]byte(`{}`))
		if err != nil {
			t.Fatalf("parsing {} returned an error: %v. An empty object is an object", err)
		}
		if doc == nil {
			t.Fatal("parsing {} returned a nil document and no error; the two together are how a caller " +
				"tells success from failure")
		}
		if got := doc.Keys(); len(got) != 0 {
			t.Errorf("Keys() on a document parsed from {} returned %v, want none", got)
		}
	})
}

// documentBadInput is one input that is not a JSON object, and what Parse's
// refusal of it has to say.
//
// An error is a value in this project, so "it returned something non-nil" is
// not an assertion. Each row therefore names either the word the message must
// carry -- what was found instead of an object -- or the fact that the parser's
// own syntax diagnosis has to reach the caller.
type documentBadInput struct {
	// name is the subtest name and describes the input, not the expectation.
	name string

	// input is the raw bytes handed to Parse.
	input string

	// wantErrAny lists acceptable spellings of what was found instead of an
	// object; the message must contain at least one of them. A list rather than
	// a single string because "bool" and "boolean" are the same statement, and
	// pinning which one is pinning prose.
	wantErrAny []string

	// wantSyntaxErr says the error must unwrap to *json.SyntaxError. It is set
	// for the inputs that are not JSON at all, where there is no "what was
	// found" to name and the useful content is the standard library's own
	// diagnosis: the offending character and where it sat. Reaching the caller
	// means wrapping with %w -- an error reformatted with %v has thrown the
	// diagnosis away and left prose in its place.
	wantSyntaxErr bool

	// sentinel is a value carried inside input that must NOT appear in the
	// error message. See the I-9 assertion in the test body.
	sentinel string
}

// documentSecretSentinel stands in for the case that makes an echoing error
// message dangerous: a credential file truncated to a single JSON string, whose
// contents are then a token. It is deliberately not token-shaped -- nothing
// that would trip a secret scanner is written into this repository -- and
// deliberately distinctive, so "the error contains it" is unambiguous.
const documentSecretSentinel = "sentinel-value-a-parser-must-not-echo"

// documentBadInputs is the table of R1.4: everything that is not a JSON object.
var documentBadInputs = []documentBadInput{
	{
		name:       "a-json-array",
		input:      `[{"claudeAiOauth":{}}]`,
		wantErrAny: []string{"array"},
	},
	{
		name:       "a-bare-string",
		input:      `"` + documentSecretSentinel + `"`,
		wantErrAny: []string{"string"},
		sentinel:   documentSecretSentinel,
	},
	{
		name:       "a-bare-number",
		input:      `42`,
		wantErrAny: []string{"number"},
	},
	{
		name:       "a-bare-boolean",
		input:      `true`,
		wantErrAny: []string{"bool", "boolean"},
	},
	{
		// The row that has to be written by hand, and the reason this table is
		// not just "forward whatever encoding/json said". Measured on this
		// toolchain: unmarshalling the four bytes `null` into a
		// map[string]json.RawMessage returns NO error and leaves the map nil. A
		// Parse that only forwards the standard library's verdict therefore
		// answers a file holding `null` with an empty document and a nil error,
		// and every consumer downstream reads that as a credential file with
		// nothing in it -- which is precisely the state the merge is supposed to
		// refuse to produce.
		name:       "the-json-null-literal",
		input:      `null`,
		wantErrAny: []string{"null"},
	},
	{
		name:          "a-truncated-object",
		input:         `{"claudeAiOauth":`,
		wantSyntaxErr: true,
	},
	{
		name:          "no-input-at-all",
		input:         ``,
		wantSyntaxErr: true,
	},
	{
		name:          "whitespace-only",
		input:         "  \n\t ",
		wantSyntaxErr: true,
	},
	{
		name:          "a-missing-colon",
		input:         `{"claudeAiOauth" {}}`,
		wantSyntaxErr: true,
	},
	{
		// Bytes after a complete object. This is the row that separates
		// json.Unmarshal from json.Decoder.Decode: a decoder stops at the end of
		// the first value and reports success, leaving everything after it
		// unread. On a credential file, silently ignoring appended bytes is loss
		// dressed up as a clean parse.
		name:          "bytes-appended-after-a-complete-object",
		input:         `{"claudeAiOauth":{}}{"mcpOAuth":{}}`,
		wantSyntaxErr: true,
	},
}

// TestParseRejectsInputThatIsNotAJSONObject pins R1.4: an input that is not a
// JSON object produces an error AND no document.
//
// Both halves are asserted on every row. A Parse that returned a half-built
// document beside its error would be usable by a caller who ignored the error,
// and a caller who ignores an error is the one this rule is written for.
//
// The errors themselves are printed in the messages below, which is safe here
// and would not be in production: every input in this table is a constant in
// this file. What keeps a production error from echoing a caller's bytes is the
// sentinel assertion, not the discretion of the messages.
func TestParseRejectsInputThatIsNotAJSONObject(t *testing.T) {
	for _, tc := range documentBadInputs {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Parse([]byte(tc.input))

			if err == nil {
				t.Fatalf("parsing %d bytes that are not a JSON object returned no error (R1.4); "+
					"the caller has no way left to tell this from a credential file", len(tc.input))
			}

			// "no document" means nil, not an empty one: a caller that checks
			// the document before the error must find nothing there.
			if doc != nil {
				t.Errorf("a document was returned alongside the error, carrying %d key(s). On failure "+
					"Parse must return nothing, so no caller can act on a half-read file",
					len(doc.Keys()))
			}

			if len(tc.wantErrAny) > 0 && !documentErrMentionsAny(err, tc.wantErrAny) {
				t.Errorf("the error does not say what was found instead of an object; want it to "+
					"contain one of %v, got: %v. An error that only says the input was rejected "+
					"leaves the reader guessing which of ten reasons applied",
					tc.wantErrAny, err)
			}

			if tc.wantSyntaxErr {
				var syntaxErr *json.SyntaxError
				if !errors.As(err, &syntaxErr) {
					t.Errorf("the error does not unwrap to *json.SyntaxError, so the parser's own "+
						"diagnosis -- which character, at which offset -- did not reach the caller. "+
						"Wrap it with %%w rather than reformatting it with %%v. Got: %v", err)
				}
			}

			// I-9, at the one boundary where a credential can end up inside an
			// error message: the input itself. The value is withheld from this
			// message for the same reason the assertion exists.
			if tc.sentinel != "" && strings.Contains(err.Error(), tc.sentinel) {
				t.Errorf("the error echoes the %d-character input value back to the caller (the value "+
					"is withheld here on purpose: I-9). A truncated credential file is a bare JSON "+
					"string whose contents are a token, and an error that quotes it copies the leak "+
					"into every log that records the failure", len(tc.sentinel))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// documentReEncode writes a Document back out as JSON, using nothing but the
// documented surface: Keys() to enumerate the top level and Get() to fetch each
// value. It is the round trip's "re-encode" half.
//
// Going through the accessors rather than marshalling the Document directly is
// deliberate twice over. C1 specifies Parse, Get and Keys and says nothing
// about how a Document marshals, so asserting through json.Marshal(doc) would
// pin a contract the design never wrote down. And every key Keys() reports has
// to be answerable by Get(), which this loop checks for free.
func documentReEncode(t *testing.T, doc Document) []byte {
	t.Helper()

	keys := doc.Keys()

	top := make(map[string]json.RawMessage, len(keys))
	for _, key := range keys {
		raw, ok := doc.Get(key)
		if !ok {
			t.Fatalf("Keys() reports %q but Get(%q) says it is absent; the two disagree about what "+
				"this document holds", key, key)
		}
		top[key] = raw
	}

	encoded, err := json.Marshal(top)
	if err != nil {
		t.Fatalf("re-encoding the document failed: %v. A value that cannot be written back is a value "+
			"this model altered on the way in", err)
	}

	return encoded
}

// documentRequireSameJSON fails when two raw values are not the same JSON.
//
// The comparison is over the COMPACTED forms, and that choice is the whole
// subtlety of this file. json.RawMessage keeps the bytes a value arrived as,
// indentation included, while re-encoding compacts them; a raw byte comparison
// would therefore report "changed" for a document that lost nothing. Compacting
// both sides removes the whitespace and nothing else -- key order inside a
// value is preserved, escape sequences are not expanded, and a number keeps its
// literal decimal text -- so what survives this comparison is the value itself,
// not a semantic summary of it.
//
// Neither value is printed. Byte counts and the key name are enough to act on,
// and a credential file's values are the last thing that should be echoed into
// a test log (I-9).
func documentRequireSameJSON(t *testing.T, key string, before, after json.RawMessage) {
	t.Helper()

	beforeCompact := documentCompact(t, key+" before the round trip", before)
	afterCompact := documentCompact(t, key+" after the round trip", after)

	if bytes.Equal(beforeCompact, afterCompact) {
		return
	}

	t.Errorf("the value of %q changed across the round trip: %d bytes in, %d bytes out, compacted "+
		"(R1.1). The values are withheld on purpose (I-9). A model that carries each value's exact "+
		"bytes cannot produce this; one that decodes values into Go types and writes them back can, "+
		"and that rewriting is what a key nobody modelled cannot survive",
		key, len(beforeCompact), len(afterCompact))
}

// documentCompact removes insignificant whitespace from a raw JSON value.
func documentCompact(t *testing.T, label string, raw json.RawMessage) []byte {
	t.Helper()

	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatalf("the %d bytes held for %s are not valid JSON: %v. Whatever a Document stores per "+
			"key, it has to be a JSON value", len(raw), label, err)
	}

	return out.Bytes()
}

// documentErrMentionsAny reports whether an error message contains any of the
// given words. Case-insensitive, so a message that opens a sentence with the
// word still counts: which case the prose uses is not the assertion.
func documentErrMentionsAny(err error, want []string) bool {
	got := strings.ToLower(err.Error())

	return slices.ContainsFunc(want, func(word string) bool {
		return strings.Contains(got, strings.ToLower(word))
	})
}

// ---------------------------------------------------------------------------
// Canonical equality (R1.2, R1.3)
// ---------------------------------------------------------------------------
//
// This section is about the OTHER comparison this package needs, and the two
// must not be mistaken for each other.
//
// documentRequireSameJSON above asks "are these the same bytes, whitespace
// aside". That is the right question for a round trip through this module,
// which promises to carry values it never decoded, and a wrong-but-tempting
// question to ask about a file some other program wrote back. The comparator
// asks a deliberately weaker one: "are these the same VALUE, however they
// happen to have been written". A switcher re-indents the file and emits its
// top level in whatever order its own map produced, so a byte comparison would
// report damage on a switcher that damaged nothing -- and a harness whose alarm
// fires on correct behaviour is a harness nobody can use. That is R1.2.
//
// canonical(v) decodes one raw value into `any` through a json.Decoder with
// UseNumber(); equalJSON(a, b) compares two of those. Both are unexported,
// which is why this file is package `credential` rather than `credential_test`.
//
// UseNumber is what R1.3 rests on, and the fixtures below are chosen to make
// its absence fail rather than to describe it. Without it every JSON number
// decodes to float64, and float64 represents every integer up to 2^53 exactly
// and only every second one above it; from there on "equal" quietly means
// "equal after a rounding nobody asked for". The numbers here therefore
// straddle 2^53. The real refreshTokenExpiresAt (1816536000000) would not: it
// is far below the line, survives a float64 round trip unharmed, and a test
// built on it would pass against exactly the implementation this rule exists to
// forbid.
//
// I-9 governs the messages here as it does above. Nothing token-shaped is
// written into these fixtures, and no assertion echoes a value it was handed --
// the JSON below is literal text written in this file, so a case name and a
// byte count are enough to act on.

// canonicalCase is one pair of raw JSON values and the verdict equalJSON owes
// them.
//
// `why` is not decoration. The name of a failing row says which pair broke;
// `why` says which wrong implementation the row was written to catch, which is
// the sentence the reader actually needs before touching anything.
type canonicalCase struct {
	name string
	a    string
	b    string
	why  string
}

// canonicalEqualCases are pairs that differ only in how they were written down.
// Every row here is something a real switcher does to a file on its way out.
var canonicalEqualCases = []canonicalCase{
	{
		name: "the-same-bytes-twice",
		a:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000"}`,
		b:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000"}`,
		why:  "the floor: a comparator that cannot report identical input as equal is not a comparator",
	},
	{
		name: "re-indented-across-several-lines",
		a:    `{"claudeAiOauth":{"accessToken":"placeholder-account-access-token","expiresAt":1816536000000}}`,
		b: `{
  "claudeAiOauth": {
    "accessToken": "placeholder-account-access-token",
    "expiresAt": 1816536000000
  }
}`,
		why: "a switcher writes the file back with its own indentation, and indentation is not damage (R1.2)",
	},
	{
		name: "top-level-keys-written-in-another-order",
		a:    `{"claudeAiOauth":{},"mcpOAuth":{},"organizationUuid":"00000000-0000-4000-8000-000000000000"}`,
		b:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000","mcpOAuth":{},"claudeAiOauth":{}}`,
		why:  "Go re-encodes a map in sorted order whatever order it read; key order is not damage (R1.2)",
	},
	{
		name: "keys-reordered-three-levels-down",
		a:    `{"mcpOAuth":{"example-registry":{"serverName":"example-registry","accessToken":"placeholder-mcp-access-token"}}}`,
		b:    `{"mcpOAuth":{"example-registry":{"accessToken":"placeholder-mcp-access-token","serverName":"example-registry"}}}`,
		why:  "reordering is not confined to the top level, so neither is the rule that forgives it",
	},
	{
		name: "an-escape-sequence-and-the-character-it-denotes",
		a:    `{"notes":{"accented":"caf\u00e9"}}`,
		b:    `{"notes":{"accented":"café"}}`,
		why:  "whether a writer escapes a non-ASCII character is a property of the writer, not of the string",
	},
	{
		name: "go-s-html-escaping-of-a-value",
		a:    `{"notes":{"author":"<tool> & co"}}`,
		b:    `{"notes":{"author":"\u003ctool\u003e \u0026 co"}}`,
		why:  "encoding/json rewrites <, > and & into escapes on every write, so this pair appears the moment a Go switcher touches such a value",
	},
	{
		name: "an-integer-beyond-2^53-inside-a-reordered-object",
		a:    `{"expiresAt":9007199254740993,"scopes":["user:inference","user:profile"]}`,
		b:    `{"scopes":["user:inference","user:profile"],"expiresAt":9007199254740993}`,
		why:  "R1.2 and R1.3 meet here: an implementation that rounds the integer or that compares bytes fails this single row",
	},
	{
		name: "a-scalar-with-whitespace-around-it",
		a:    `"placeholder-account-access-token"`,
		b:    "  \n\t\"placeholder-account-access-token\"  \n",
		why:  "a raw value carries the whitespace the file put around it; the value does not change because of it",
	},
	{
		name: "an-empty-object-written-open",
		a:    `{}`,
		b:    "{\n}",
		why:  "the smallest case of the same property, and the one a hand-written comparator usually forgets",
	},
}

// canonicalUnequalCases are pairs that are genuinely different values. Each row
// is a change a comparator has to see, because each is a shape I-1's damage
// actually takes.
var canonicalUnequalCases = []canonicalCase{
	{
		name: "a-changed-number",
		a:    `{"claudeAiOauth":{"expiresAt":1816536000000}}`,
		b:    `{"claudeAiOauth":{"expiresAt":1816536000001}}`,
		why:  "one digit is the whole difference between the account that was requested and another one",
	},
	{
		name: "a-changed-string",
		a:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000"}`,
		b:    `{"organizationUuid":"00000000-0000-4000-8000-000000000001"}`,
		why:  "the value of a key this project never models is exactly what CR-3 has to notice changing",
	},
	{
		name: "a-changed-nesting-depth",
		a:    `{"mcpOAuth":{"example-registry":"placeholder-mcp-access-token"}}`,
		b:    `{"mcpOAuth":{"example-registry":{"accessToken":"placeholder-mcp-access-token"}}}`,
		why:  "an implementation that compared leaf text and ignored the shape holding it would report these equal",
	},
	{
		name: "a-change-three-levels-down-under-an-identical-top-level",
		a:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000","mcpOAuth":{"example-registry":{"serverName":"example-registry","accessToken":"placeholder-mcp-access-token"}}}`,
		b:    `{"organizationUuid":"00000000-0000-4000-8000-000000000000","mcpOAuth":{"example-registry":{"serverName":"example-registry","accessToken":"placeholder-mcp-access-token-2"}}}`,
		why:  "the top level is identical, so an implementation that compared only the top level answers equal here and sees no damage at all",
	},
	{
		name: "a-number-and-the-same-digits-as-a-string",
		a:    `{"expiresAt":1}`,
		b:    `{"expiresAt":"1"}`,
		why:  "an implementation that compared printed forms, or that normalised everything to text, would lose the type",
	},
	{
		name: "a-boolean-and-the-word-for-it",
		a:    `{"enabled":true}`,
		b:    `{"enabled":"true"}`,
		why:  "same mistake as the row above, at the type a config value most often flips between",
	},
	{
		name: "an-explicit-null-and-an-absent-key",
		a:    `{"retiredAt":null}`,
		b:    `{}`,
		why:  "a merge has to tell 'the field was never there' from 'the field was explicitly cleared', and so does the comparator that judges it",
	},
	{
		name: "an-empty-array-and-an-empty-object",
		a:    `{"scopes":[]}`,
		b:    `{"scopes":{}}`,
		why:  "both hold nothing and neither is the other; an implementation that decoded loosely enough to merge the two kinds would report equal",
	},
	{
		name: "an-array-in-another-order",
		a:    `{"scopes":["user:inference","user:profile"]}`,
		b:    `{"scopes":["user:profile","user:inference"]}`,
		why:  "R1.2 forgives key order because objects are unordered; an array is not, and an implementation that sorted everything would erase the difference",
	},
	{
		name: "a-value-emptied-out",
		a:    `{"mcpOAuth":{"example-registry":{"accessToken":"placeholder-mcp-access-token"}}}`,
		b:    `{"mcpOAuth":{"example-registry":{"accessToken":""}}}`,
		why:  "CR-4's damage in one row: the key set is intact and the entry is now worthless",
	},
	{
		name: "a-top-level-key-that-appeared",
		a:    `{"claudeAiOauth":{}}`,
		b:    `{"claudeAiOauth":{},"mcpOAuth":{}}`,
		why:  "an implementation that walked the first document's keys and stopped would never look at the second's extra one",
	},
}

// TestEqualJSONIgnoresFormattingAndKeyOrder pins R1.2: two documents that
// differ only in whitespace or in the order their keys were written are the
// same value.
//
// Each row is asserted in both directions and each side against itself. That is
// cheap and it closes two doors: a comparator that treated its first argument as
// the authority would be asymmetric, and one that could not match a value with
// itself is broken in a way every other row would blame on the fixture.
func TestEqualJSONIgnoresFormattingAndKeyOrder(t *testing.T) {
	for _, tc := range canonicalEqualCases {
		t.Run(tc.name, func(t *testing.T) {
			canonicalRequireValidFixtures(t, tc)

			if !equalJSON(json.RawMessage(tc.a), json.RawMessage(tc.b)) {
				t.Errorf("equalJSON reports these two forms as different values (R1.2). %s. The forms are "+
					"%d and %d bytes of text; nothing but the text differs, so a comparison over raw "+
					"bytes cannot pass this row -- which is why the comparator must not be one",
					tc.why, len(tc.a), len(tc.b))
			}

			if equalJSON(json.RawMessage(tc.b), json.RawMessage(tc.a)) != equalJSON(json.RawMessage(tc.a), json.RawMessage(tc.b)) {
				t.Errorf("equalJSON answers differently depending on which form is passed first. Equality " +
					"is symmetric, and a comparator that treats one side as the authority will report " +
					"damage or health depending on argument order alone")
			}

			canonicalRequireEqualToItself(t, "the first form", tc.a)
			canonicalRequireEqualToItself(t, "the second form", tc.b)
		})
	}
}

// TestEqualJSONDetectsAChangedValue is the other half of the same rule. R1.2
// buys nothing on its own: a comparator that answered true to everything would
// satisfy every row of the test above and would report a wiped credential file
// as healthy.
func TestEqualJSONDetectsAChangedValue(t *testing.T) {
	for _, tc := range canonicalUnequalCases {
		t.Run(tc.name, func(t *testing.T) {
			canonicalRequireValidFixtures(t, tc)

			if equalJSON(json.RawMessage(tc.a), json.RawMessage(tc.b)) {
				t.Errorf("equalJSON reports two different values as equal. %s. A comparator that answers "+
					"true here calls a damaged file healthy, which is the one verdict this harness "+
					"exists to make impossible", tc.why)
			}

			if equalJSON(json.RawMessage(tc.b), json.RawMessage(tc.a)) {
				t.Errorf("equalJSON reports the same two values as equal when they are passed the other "+
					"way round. %s", tc.why)
			}
		})
	}
}

// canonicalBeyondFloat64 is 2^53 + 1: the first odd integer a float64 cannot
// hold. It is the fixture R1.3 is written around.
const canonicalBeyondFloat64 = "9007199254740993"

// canonicalFloat64Neighbour is 2^53, the value a float64 rounds the line above
// to. It is named so the failure message can say what a wrong implementation
// produced instead of leaving the reader to work it out, and so the pair can be
// compared directly: an implementation that lost UseNumber() reports these two
// distinct integers as the same number.
const canonicalFloat64Neighbour = "9007199254740992"

// TestCanonicalPreservesAnIntegerBeyondExactFloat64 pins R1.3: an integer too
// large to be held exactly as a binary floating-point value is reproduced
// exactly after a parse and a re-encode.
//
// The assertion runs through json.Marshal of canonical()'s result rather than
// through a type assertion on it. Marshalling is the observable behaviour the
// requirement is about -- what comes back out when the value is written again --
// and it says nothing about which Go type carried the number in between, which
// the design chose but the requirement does not care about.
func TestCanonicalPreservesAnIntegerBeyondExactFloat64(t *testing.T) {
	t.Run("as-a-bare-number", func(t *testing.T) {
		got := canonicalReEncode(t, canonicalBeyondFloat64)

		if string(got) != canonicalBeyondFloat64 {
			t.Errorf("the integer %s came back as %s after canonical() and a re-encode (R1.3). float64 "+
				"holds every integer up to 2^53 exactly and only every second one above it, so an "+
				"implementation that decoded without UseNumber() answers %s here -- and from that "+
				"point on 'equal' means 'equal after a rounding nobody asked for'",
				canonicalBeyondFloat64, got, canonicalFloat64Neighbour)
		}
	})

	t.Run("nested-inside-a-credential-shaped-object", func(t *testing.T) {
		// The same property where it will actually be met: a timestamp inside an
		// account block, not a number standing on its own. An implementation that
		// special-cased top-level scalars would pass the subtest above and lose
		// this one.
		const source = `{"claudeAiOauth":{"expiresAt":` + canonicalBeyondFloat64 + `,"scopes":["user:inference"]}}`

		got := canonicalReEncode(t, source)

		if !bytes.Contains(got, []byte(canonicalBeyondFloat64)) {
			t.Errorf("the %d re-encoded bytes do not contain the integer %s that went in (R1.3); an "+
				"implementation that rounded it writes %s in its place. The re-encoded text is "+
				"withheld here on purpose (I-9), because in production the object around this "+
				"number is an account block",
				len(got), canonicalBeyondFloat64, canonicalFloat64Neighbour)
		}
	})

	t.Run("two-integers-a-float64-cannot-tell-apart-are-not-equal", func(t *testing.T) {
		// R1.3 stated as the comparator's problem rather than the encoder's. These
		// two decimal literals are different integers and the same float64, so an
		// implementation that dropped UseNumber() reports them equal -- and a
		// harness built on it would sign off on a swapped expiry.
		if equalJSON(json.RawMessage(canonicalBeyondFloat64), json.RawMessage(canonicalFloat64Neighbour)) {
			t.Errorf("equalJSON reports %s and %s as the same value (R1.3). They differ by one and are "+
				"indistinguishable only once a number has been through a float64",
				canonicalBeyondFloat64, canonicalFloat64Neighbour)
		}
	})
}

// canonicalMalformedInput is one input that is not a JSON value at all, and the
// reason it is in the table.
type canonicalMalformedInput struct {
	name  string
	input string
	why   string
}

// canonicalMalformedInputs is what canonical() has to refuse. Every entry is
// something a half-written file produces: a process killed mid-write, a
// truncated read, an empty file where a credential file was expected.
var canonicalMalformedInputs = []canonicalMalformedInput{
	{
		name:  "an-unterminated-object",
		input: `{"claudeAiOauth":`,
		why:   "a write interrupted after the key and before the value",
	},
	{
		name:  "a-key-with-no-value",
		input: `{"claudeAiOauth":}`,
		why:   "structurally complete and still not JSON, so a check that only counted braces would let it through",
	},
	{
		name:  "nothing-at-all",
		input: ``,
		why:   "the file a truncating write leaves behind",
	},
	{
		name:  "a-bare-word",
		input: `nope`,
		why:   "text where a value was expected",
	},
}

// canonicalWellFormedProbe is the valid value the malformed inputs are compared
// against. Its content is irrelevant; that it parses is the point.
const canonicalWellFormedProbe = `{"claudeAiOauth":{"accessToken":"placeholder-account-access-token"}}`

// TestEqualJSONRefusesInputItCannotParse pins the answer to a question the
// design leaves implicit: what a comparator says about bytes it could not read.
//
// It says "not equal", in every direction, including for two byte-identical
// malformed inputs. That last case is the one worth stating out loud, because
// the obvious optimisation -- return true early when the two byte slices match
// -- makes it answer the opposite. "Equal" is a claim that two values are the
// same value; where there is no value there is nothing to claim, and a harness
// whose comparator reports "unchanged" about a file it never understood has
// reported health it did not verify.
func TestEqualJSONRefusesInputItCannotParse(t *testing.T) {
	for _, tc := range canonicalMalformedInputs {
		t.Run(tc.name, func(t *testing.T) {
			if json.Valid([]byte(tc.input)) {
				t.Fatalf("the %d bytes this row calls malformed are in fact valid JSON; the row is a "+
					"mistake in this test rather than a verdict about the comparator", len(tc.input))
			}

			if _, err := canonical(json.RawMessage(tc.input)); err == nil {
				t.Errorf("canonical() accepted %d bytes that are not a JSON value (%s) and returned no "+
					"error. Everything downstream then compares whatever it decided they meant",
					len(tc.input), tc.why)
			}

			if equalJSON(json.RawMessage(tc.input), json.RawMessage(canonicalWellFormedProbe)) {
				t.Errorf("equalJSON reports %d malformed bytes and a well-formed object as equal", len(tc.input))
			}

			if equalJSON(json.RawMessage(canonicalWellFormedProbe), json.RawMessage(tc.input)) {
				t.Errorf("equalJSON reports a well-formed object and %d malformed bytes as equal when the "+
					"malformed side is passed second", len(tc.input))
			}

			if equalJSON(json.RawMessage(tc.input), json.RawMessage(tc.input)) {
				t.Errorf("equalJSON reports two byte-identical malformed inputs (%d bytes) as equal. "+
					"Nothing was compared here: neither side yielded a value. A short-circuit on "+
					"matching bytes produces exactly this answer, and it turns 'I could not read "+
					"either file' into 'the file is unchanged'", len(tc.input))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers for the canonical-equality section
// ---------------------------------------------------------------------------

// canonicalRequireValidFixtures fails the row when either side of a case is not
// valid JSON.
//
// It is a guard on this test file rather than an assertion about the package: a
// typo in a fixture would otherwise surface as "the comparator got this wrong",
// which is the most expensive kind of false alarm a harness can raise.
func canonicalRequireValidFixtures(t *testing.T, tc canonicalCase) {
	t.Helper()

	if !json.Valid([]byte(tc.a)) {
		t.Fatalf("the first form of %q is not valid JSON (%d bytes); the row is a typo in this test",
			tc.name, len(tc.a))
	}

	if !json.Valid([]byte(tc.b)) {
		t.Fatalf("the second form of %q is not valid JSON (%d bytes); the row is a typo in this test",
			tc.name, len(tc.b))
	}
}

// canonicalRequireEqualToItself fails when a value does not compare equal to
// itself. Reflexivity is not an interesting property to hold, but its absence
// would make every other failure in this section point at the wrong place.
func canonicalRequireEqualToItself(t *testing.T, label, raw string) {
	t.Helper()

	if !equalJSON(json.RawMessage(raw), json.RawMessage(raw)) {
		t.Errorf("equalJSON says %s (%d bytes of valid JSON) is not equal to itself", label, len(raw))
	}
}

// canonicalReEncode runs one raw JSON value through canonical() and writes the
// result back out. It is the "parsed and re-encoded" of R1.3, in one step.
func canonicalReEncode(t *testing.T, raw string) []byte {
	t.Helper()

	value, err := canonical(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("canonical() rejected %d bytes of valid JSON: %v", len(raw), err)
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("re-encoding what canonical() returned for %d bytes failed: %v. A value that cannot "+
			"be written back is a value this decode altered on the way in", len(raw), err)
	}

	return encoded
}
