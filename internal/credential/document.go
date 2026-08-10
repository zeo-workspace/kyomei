package credential

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
)

// Document is one credential file's top level, and nothing else: every key is
// held with the exact bytes its value arrived as.
//
// It is a map over json.RawMessage and deliberately NOT a struct. A struct
// drops every field nobody declared, silently and at parse time -- so the loss
// has already happened before any merge rule gets a say, and a file that comes
// back missing a key is exactly the damage I-1 forbids. Nothing here ever looks
// inside a value, which is what lets a key this module has never heard of
// survive a round trip (R1.1).
//
// Being a map TYPE is part of the contract rather than an implementation
// detail: the zero Document is nil, and nil is what Parse returns when it
// refuses an input, so `doc == nil` is how a caller tells "no document" from a
// document with nothing in it.
//
// The elements are reachable directly, so Get and Keys are conveniences rather
// than encapsulation. That is why Get hands back the stored bytes: a defensive
// copy there would suggest a guarantee this type cannot make.
type Document map[string]json.RawMessage

// Parse reads raw as a credential file's top level (R1.1), or returns an error
// naming what it found instead and no document at all (R1.4).
//
// json.Unmarshal rather than json.Decoder.Decode, and the difference is not
// stylistic: a decoder stops at the end of the first value and reports success,
// so `{"a":1}{"b":2}` would come back as a clean read of `{"a":1}` with
// everything after it silently unread. On a credential file that is loss
// wearing the face of a successful parse.
//
// No message below carries a byte of raw (I-9). A truncated credential file is
// a bare JSON string whose contents are a token, so what gets reported is
// widths and kinds -- never values.
func Parse(raw []byte) (Document, error) {
	var doc Document

	if err := json.Unmarshal(raw, &doc); err != nil {
		// Value is the parser's own word for what it found -- "array",
		// "string", "number", "bool" -- taken from the structured field rather
		// than scraped out of the message text, so R1.4's "name what was found"
		// does not rest on the standard library keeping its wording.
		//
		// Both branches wrap with %w, and that symmetry is the point: a caller
		// can then tell a malformed file (*json.SyntaxError) from a well-formed
		// one of the wrong shape (*json.UnmarshalTypeError) through errors.As.
		// Naming one kind in prose while passing the other through as a value
		// would leave the pair unbranchable.
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return nil, fmt.Errorf("credential: want a JSON object, found a JSON %s (%d bytes): %w",
				typeErr.Value, len(raw), err)
		}

		return nil, fmt.Errorf("credential: parsing %d bytes: %w", len(raw), err)
	}

	// The one rejection encoding/json will not make for us. Measured on this
	// toolchain: unmarshalling `null` into a map returns NO error and leaves the
	// map untouched, because JSON null reads as "not present" for every map,
	// slice and pointer. A Parse that only forwarded that verdict would answer a
	// credential file holding `null` with an empty document and a nil error, and
	// every consumer downstream would read it as a file with nothing in it.
	//
	// Testing for nil is what catches it, and it catches nothing else: decoding
	// an object always allocates the map, `{}` included, so a nil map after a
	// successful decode means the input was the null literal and can mean
	// nothing more.
	if doc == nil {
		return nil, fmt.Errorf("credential: want a JSON object, found the JSON null literal (%d bytes)", len(raw))
	}

	return doc, nil
}

// Get returns the raw bytes stored under key, and whether the document carries
// it at all. A key that is absent yields nil and false -- which is not the same
// answer as a key whose value is the four bytes `null`, and the difference
// matters to a merge that has to tell "the field was never there" from "the
// field was explicitly cleared".
//
// The bytes are the document's own, not a copy. See Document.
func (d Document) Get(key string) (json.RawMessage, bool) {
	raw, ok := d[key]

	return raw, ok
}

// Keys returns the document's top-level keys, sorted.
//
// Sorted because Go randomises map iteration deliberately: an unsorted answer
// would be a fresh permutation on every call, and every consumer that writes,
// diffs or logs a document would inherit that nondeterminism. The order is Go's
// for strings, which is byte-wise -- digits, then capitals, then the underscore,
// then lowercase -- and not a human alphabet.
//
// A Document holding nothing -- including the nil one Parse returns on failure
// -- yields an empty slice rather than misbehaving: ranging over a nil map is
// legal, and `{}` is an object that simply holds no keys.
func (d Document) Keys() []string {
	return slices.Sorted(maps.Keys(d))
}

// equalJSON reports whether two raw JSON values are the same value, however
// each of them happens to have been written down (R1.2).
//
// Byte comparison is refused here, and that refusal is the reason this function
// exists at all. json.RawMessage keeps the bytes a value arrived as, so
// bytes.Equal answers "were these two files typed the same way" -- and the
// files this comparison judges are written back by another program. Any
// switcher re-indents what it writes and emits an object in whatever order its
// own map produced, so under a byte comparison indentation and key order would
// masquerade as damage: the alarm would fire on every correct implementation,
// and an alarm that fires on correct behaviour is one nobody can act on.
//
// It fails closed. A side that cannot be canonicalised is not equal to
// anything, including to a byte-identical side that cannot be canonicalised
// either. "Equal" is the claim that two values are the same value, and where no
// value could be read there is nothing to claim -- which is also why there is no
// bytes.Equal fast path for identical input: it would turn "neither file could
// be read" into "the file is unchanged", health nobody verified.
//
// Both errors are dropped rather than wrapped and propagated because there is
// one answer to give for either of them and it is the same answer: not equal.
// Which side failed, and why, is canonical's to report to a caller that wants
// it.
func equalJSON(a, b json.RawMessage) bool {
	valueA, err := canonical(a)
	if err != nil {
		return false
	}

	valueB, err := canonical(b)
	if err != nil {
		return false
	}

	// DeepEqual over the decoded shapes forgives formatting and nothing else.
	// An object decodes to a map, so the order its keys were written in is gone
	// by construction, at every depth; an array decodes to a slice and keeps its
	// order, because an array's order is part of its value. Types survive too --
	// json.Number("1") and the string "1" are different types -- so a number
	// never compares equal to the text of its own digits.
	return reflect.DeepEqual(valueA, valueB)
}

// canonical decodes one raw JSON value into the shape equalJSON compares:
// map[string]any for an object, []any for an array, json.Number for every
// number. Bytes that are not exactly one JSON value yield an error and no
// value.
//
// UseNumber is load-bearing rather than a detail, and it is the whole of R1.3.
// Without it every JSON number decodes to float64, which holds every integer up
// to 2^53 exactly and only every second one above it: 9007199254740993 comes
// back as 9007199254740992, and from that point on "equal" quietly means "equal
// after a rounding nobody asked for" -- on values that are expiry timestamps.
// With it a number keeps the literal decimal text it was written with, so it
// re-encodes exactly as it arrived and two integers a float64 cannot tell apart
// stay two values.
//
// What this deliberately does NOT do is normalise. 1 and 1.0 are different
// json.Numbers and compare as different values here. No rule asks for them to be
// the same, and inventing that normalisation would be deciding, on nobody's
// behalf, that a value rewritten from one form to the other is not a change.
//
// No message below carries a byte of raw (I-9), for the reason Parse gives: a
// truncated credential file is a bare JSON string whose contents are a token.
func canonical(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("credential: canonicalising %d bytes: %w", len(raw), err)
	}

	// Where the first value ended, read before the check below moves the
	// decoder past it.
	end := dec.InputOffset()

	// A decoder stops at the end of the first value and reports success, so
	// without this `{"a":1}{"b":2}` would canonicalise to `{"a":1}` and
	// equalJSON would call a file it read half of unchanged. That is the same
	// loss wearing the face of a successful parse that Parse refuses, and it is
	// worth refusing twice: Parse guards a whole document, this guards any raw
	// value a caller hands over directly.
	//
	// io.EOF is what "nothing but whitespace follows" looks like -- Decode skips
	// trailing space while looking for a value it never finds. A second Decode
	// rather than dec.More(), which answers false on a stray ] or }, exactly the
	// bytes a half-written file trails. What that second read decodes is thrown
	// away; that there was anything to decode is the entire question.
	//
	// Unwrapped, unlike the failure above, and deliberately so: the two ways to
	// arrive here are a well-formed second value (no error at all) and malformed
	// trailing bytes (a syntax error), and wrapping only the second would leave
	// the pair unbranchable. The offset is what a reader needs from either.
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("credential: %d bytes carry more than the one JSON value ending at offset %d",
			len(raw), end)
	}

	return value, nil
}
