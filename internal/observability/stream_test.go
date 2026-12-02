// TestStream is the contract test across all three of this package's parts at
// once: the catalog (C8) says what an event is, the emitter (C9) writes it, and
// the redactor (C7) decides what of it reaches the writer. Each of them is
// already covered on its own by catalog_test.go, emitter_test.go and
// redact_test.go. What none of those three can see is the SEAM between them.
//
// Two failures live only in the seam, and both look like working code from
// inside a single package:
//
//   - a descriptor field the emitter never writes. catalog_test.go proves every
//     event has a Level and a Description; emitter_test.go proves the emitter
//     writes SOME level and SOME message. Neither one fails if the emitter
//     stamps a constant INFO on all fifteen, because neither one compares the
//     written line against the catalog row for that same event, fifteen times,
//     in one stream.
//   - a redaction net the emitter's attribute path routes around. redact_test.go
//     proves the handler redacts what it is handed. It says nothing about what
//     the emitter hands it, and an emitter that reached slog.NewJSONHandler by
//     any second route would still pass every assertion in that file.
//
// So this file asserts on BYTES -- one buffer, fifteen emissions, read back the
// way `watch` will read them -- and reads its expectations out of
// eventDescriptors, the same table the emitter consults.
//
// # Why the internal test package
//
// package observability, not observability_test, for the same reason
// catalog_test.go is: C8 deliberately exports no enumerator, and this test's
// central promise is that a SIXTEENTH event cannot silently escape it. Reading
// eventDescriptors directly is what makes the sweep self-extending -- a new row
// in that table is emitted, parsed and asserted with no edit here -- and
// streamCatalogSize below then forces a human to acknowledge it. A hardcoded
// list in an external test would have to be updated by the same person who
// forgot to update the catalog.
//
// emitter_test.go covers the other half of that choice -- that C9's exported
// surface is sufficient for an outside consumer -- from observability_test. A
// directory holds both, and each file sits where its question can be answered.
//
// # What is deliberately NOT reused from the implementation
//
// The redaction marker is respelled as an escape below rather than read from
// redactionMarker, and the field keys are written out rather than read from
// eventKey. Being inside the package makes both reachable; using them would
// make this file agree with the implementation by construction, which is
// exactly the agreement a contract test exists to test.
package observability

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// The contract, written out
// ---------------------------------------------------------------------------

// The field keys of the emitted object, spelled here rather than taken from
// emitter.go. They ARE the contract: rename one and every saved query written
// against the stream breaks, so a rename has to fail a test rather than pass
// one.
const (
	streamFieldTime         = "time"
	streamFieldLevel        = "level"
	streamFieldMessage      = "msg"
	streamFieldEvent        = "event"
	streamFieldUnknownEvent = "unknownEvent"
)

// streamMarker is section 7's redaction marker, written as an escape on purpose
// -- redact_test.go explains why at length, and the reason applies twice as hard
// from inside the package: redactionMarker is one identifier away, and using it
// would turn this assertion from "the bytes are U+2026" into "the bytes are
// whatever redact.go currently says".
const streamMarker = "\u2026REDACTED\u2026"

// The three credential prefixes of design.md C7.
const (
	streamOATPrefix  = "sk-ant-oat01-"
	streamORTPrefix  = "sk-ant-ort01-"
	streamBarePrefix = "sk-ant-"
)

// streamTokenChars is the length section 7's own example reports, "(108 chars)",
// so the expected strings below are the document's character for character.
const streamTokenChars = 108

// streamToken builds one credential fixture: a real credential SHAPE and no
// entropy, assembled at run time so neither the prefix and the body nor a whole
// token-shaped string appears in this source. testdata/README.md's rule, and
// .gitleaks.toml's house rule that new code gets no allowlist entry.
//
// filler is one character repeated, and every fixture below uses a DIFFERENT
// one. That is not decoration: the sweep asserts "this token appears nowhere in
// the stream" once per fixture, and two fixtures sharing a token would make a
// leak from one of them report under the other's key and the other's net --
// measured, while probing this file. A leak has to name the path it came out of,
// or the diagnostic sends the reader to the wrong half of C7.
func streamToken(prefix, filler string) string {
	return prefix + strings.Repeat(filler, streamTokenChars-len(prefix))
}

// streamPrefixShape is R7.1's rendering: the matched prefix without its trailing
// hyphen, the marker, and the ORIGINAL character count.
func streamPrefixShape(shown string, chars int) string {
	return fmt.Sprintf("%s%s(%d chars)", shown, streamMarker, chars)
}

// streamKeyShape is R7.2's: no prefix at all, because a value caught by its key
// has no format worth teaching and its head leaks as much as its tail.
func streamKeyShape(chars int) string {
	return fmt.Sprintf("%s(%d chars)", streamMarker, chars)
}

// ---------------------------------------------------------------------------
// The catalog, as this test pins it
// ---------------------------------------------------------------------------

// streamCatalogSize is the fifteen of docs/overview/03-tecnologia.md section 7.
//
// The sweep below iterates eventDescriptors and so extends itself to a
// sixteenth event automatically -- the new event is emitted, parsed, and held to
// its own descriptor with no edit here. This constant is the other half: it
// FAILS on that sixteenth event, by name, so the extension is acknowledged
// rather than silent. Between the two, an event added to the catalog can neither
// escape the assertions nor slip in unnoticed.
//
// Acknowledged once so far: renew-failed, 2026-12-02 (WARN, so
// streamBelowInfoEvents is unchanged).
const streamCatalogSize = 19

// streamBelowInfoEvents is the trap, named.
//
// Two of the fifteen are DEBUG. An emitter built at the default INFO threshold
// writes nothing for them -- which is R9.5 working correctly -- so a sweep that
// only asserted "every line is well-formed" would report on thirteen events
// while believing it covered fifteen, and the two it skipped would be exactly
// the two nobody looks at. Writing them down here turns the hole into a pinned
// property: the DEBUG sweep must produce fifteen lines, the INFO sweep must
// produce thirteen, and the two it drops must be precisely these.
//
// Sorted by name, because that is the order streamCatalogEvents returns.
var streamBelowInfoEvents = []Event{EventPoll, EventRenewSkippedCAS}

// streamCatalogEvents is every event the catalog knows, in a deterministic
// order.
//
// Sorted rather than map order: a Go map iterates randomly, and a test whose
// fixture rotation depends on iteration order would assign a different secret to
// a different event on every run -- green on the run that happened to avoid the
// broken combination.
func streamCatalogEvents(t *testing.T) []Event {
	t.Helper()

	events := slices.Sorted(maps.Keys(eventDescriptors))
	if len(events) != streamCatalogSize {
		t.Fatalf("the catalog holds %d event(s), and this test is written for %d: %v\n"+
			"An event was added or removed. The sweep below already covers it -- "+
			"update this constant, and check streamBelowInfoEvents if the new event is DEBUG.",
			len(events), streamCatalogSize, events)
	}

	return events
}

// ---------------------------------------------------------------------------
// One secret-shaped attribute per event, alternating the two nets
// ---------------------------------------------------------------------------

// streamSecret is one secret-shaped attribute and the exact text it must come
// out as, plus which of C7's two nets is supposed to catch it.
//
// net is carried so a failure names the path that broke rather than only the
// value that came out wrong: "the key net let a value through" and "the prefix
// net let a value through" are different bugs in different code.
type streamSecret struct {
	net   string
	key   string
	token string
	// body is the token minus its prefix -- the secret material proper. The
	// prefix net SHOWS the prefix by design, so "the token is absent from the
	// stream" and "no part of the secret is present" are two different
	// assertions, and only the second one bites when a rendering half-works.
	body string
	want string
}

// streamKeyNet builds a fixture caught by C7's key denylist: the value is
// replaced whole, with no prefix shown, whatever it happens to start with.
//
// Its body is still measured from the prefix, even though the key net shows no
// prefix. The credential prefixes are not secret -- they appear in this file, in
// redact.go, and in the stream itself wherever the prefix net fired -- so a body
// that included one would be a substring the stream legitimately contains, and
// the leak check would have to be weakened to accommodate it.
func streamKeyNet(key, token string) streamSecret {
	return streamSecret{
		net:   "key-denylist",
		key:   key,
		token: token,
		body:  streamBody(token),
		want:  streamKeyShape(streamTokenChars),
	}
}

// streamPrefixNet builds a fixture caught by C7's value-prefix net: the key is
// ordinary, so only the value's own opening gives it away.
func streamPrefixNet(key, prefix, token string) streamSecret {
	shown := strings.TrimSuffix(prefix, "-")

	return streamSecret{
		net:   "value-prefix",
		key:   key,
		token: token,
		body:  streamBody(token),
		want:  streamPrefixShape(shown, streamTokenChars),
	}
}

// streamBody is a token's secret material: everything after the credential
// prefix it opens with. It is derived by scanning the same three prefixes C7
// knows, longest first, rather than being handed the prefix -- so a fixture
// cannot be built that quietly reports the whole token as its own body and turns
// the leak check into a tautology.
func streamBody(token string) string {
	longest := ""
	for _, prefix := range []string{streamOATPrefix, streamORTPrefix, streamBarePrefix} {
		if len(prefix) > len(longest) && strings.HasPrefix(token, prefix) {
			longest = prefix
		}
	}

	return strings.TrimPrefix(token, longest)
}

// streamSecrets is the rotation the sweep cycles through, one fixture per event.
//
// It alternates the nets rather than picking one, because the two reach the
// writer by different code paths inside redactAttr and an emitter can route
// around either independently: the key net fires on the attribute's KEY before
// the value is ever looked at, the prefix net only on a value slog classified as
// a string. A sweep that only ever used denylisted keys would pass over an
// emitter that handed its attributes over as slog.Any -- every fixture would
// still be redacted, by the wrong net, for the wrong reason.
//
// Six entries against fifteen events, so the cycle does not line up with the
// catalog and each net sees a spread of events rather than the same third of
// them. All three prefixes and three denylisted keys appear, each fixture with
// its own filler character so a leak names its own path.
var streamSecrets = []streamSecret{
	streamKeyNet("accessToken", streamToken(streamOATPrefix, "A")),
	streamPrefixNet("credential", streamOATPrefix, streamToken(streamOATPrefix, "B")),
	streamKeyNet("refreshToken", streamToken(streamORTPrefix, "C")),
	streamPrefixNet("upstreamValue", streamORTPrefix, streamToken(streamORTPrefix, "D")),
	streamKeyNet("apiKey", streamToken(streamBarePrefix, "E")),
	streamPrefixNet("observed", streamBarePrefix, streamToken(streamBarePrefix, "F")),
}

// streamSecretFor is the fixture event number i carries.
func streamSecretFor(i int) streamSecret {
	return streamSecrets[i%len(streamSecrets)]
}

// ---------------------------------------------------------------------------
// One ordinary attribute per event
// ---------------------------------------------------------------------------

// streamOrdinaryKey is not on C7's denylist and its values carry no credential
// prefix, so R7.6 says every one of them must arrive byte for byte.
const streamOrdinaryKey = "account"

// streamOrdinaryValue is distinct per event on purpose. A constant value would
// still prove "the ordinary attribute survived", but it would prove nothing
// about WHICH line it survived on -- and a stream whose lines were shuffled,
// duplicated or shifted by one would pass every other assertion in this file.
func streamOrdinaryValue(e Event) string {
	return "acct-for-" + string(e)
}

// ---------------------------------------------------------------------------
// Emitting, and reading back the way a consumer would
// ---------------------------------------------------------------------------

// streamEmitAll drives one emitter over one buffer: every event in turn, each
// carrying one ordinary attribute and one secret-shaped one.
//
// One emitter and one buffer, not one per event, because the thing under test is
// the STREAM. A fresh buffer per event would test fifteen single emissions and
// could not see a missing separator, a shifted line or a lost event.
func streamEmitAll(t *testing.T, level slog.Level, events []Event) []byte {
	t.Helper()

	var buf bytes.Buffer
	emitter := NewEmitter(&buf, level)

	for i, event := range events {
		secret := streamSecretFor(i)
		emitter.Emit(context.Background(), event,
			slog.String(streamOrdinaryKey, streamOrdinaryValue(event)),
			slog.String(secret.key, secret.token),
		)
	}

	return buf.Bytes()
}

// streamLines splits an NDJSON buffer into one decoded object per line, and
// fails on anything that is not newline-delimited JSON.
//
// # Why bytes.Split and not bufio.Scanner
//
// A Scanner caps a token at bufio.MaxScanTokenSize (64 KiB) unless it is handed
// a bigger buffer, and it reports the overflow through Err() -- not through the
// Scan loop, which simply STOPS. So the natural spelling of this helper, a
// `for scanner.Scan()` loop, silently returns fewer lines than the stream holds
// on a long attribute. That is the precise failure mode this file exists to
// catch, and a splitter that can produce it cannot be trusted to report it.
// bytes.Split has no size limit at all: the buffer is already in memory and the
// split is bounded by nothing but the buffer itself.
//
// # What is checked here rather than at each call site
//
// Three things, each a way a plausible implementation could be wrong:
//
//   - the buffer ends in a newline, so the LAST object is terminated rather than
//     merely written;
//   - every line begins with '{', so nothing indents or pretty-prints;
//   - every line holds EXACTLY ONE JSON value, via Decoder.More rather than one
//     Unmarshal. Unmarshal rejects `{}{}` but accepts `{} `, so "does it parse"
//     alone would accept trailing junk -- and two objects concatenated with no
//     separator is exactly what a broken stream looks like.
func streamLines(t *testing.T, out []byte) []map[string]any {
	t.Helper()

	if len(out) == 0 {
		return nil
	}

	if out[len(out)-1] != '\n' {
		t.Fatalf("the stream does not end in a newline, so its last object is unterminated: %q",
			streamTail(out))
	}

	raw := bytes.Split(out[:len(out)-1], []byte("\n"))
	lines := make([]map[string]any, len(raw))
	for i, r := range raw {
		if len(r) == 0 {
			t.Fatalf("line %d is empty, so the stream holds a blank line", i)
		}
		if r[0] != '{' {
			t.Fatalf("line %d does not begin with '{': %q", i, streamTail(r))
		}

		decoder := json.NewDecoder(bytes.NewReader(r))
		var line map[string]any
		if err := decoder.Decode(&line); err != nil {
			t.Fatalf("line %d is not one JSON object: %v (line: %q)", i, err, streamTail(r))
		}
		if decoder.More() {
			t.Fatalf("line %d holds more than one JSON value, so two events were written "+
				"without a separator between them: %q", i, streamTail(r))
		}

		lines[i] = line
	}

	return lines
}

// streamTail keeps a failure message readable when the offending line carries a
// 64 KiB attribute. A diagnostic nobody can scroll through is a diagnostic
// nobody reads.
func streamTail(b []byte) []byte {
	const most = 300
	if len(b) <= most {
		return b
	}

	return append(append([]byte{}, b[:most]...), "... (truncated)"...)
}

// streamString reads one string field, failing rather than returning a zero
// value when it is absent or is some other type. A missing field read as "" lets
// a "want" of "" pass over an emitter that wrote nothing at all.
func streamString(t *testing.T, line map[string]any, key string) string {
	t.Helper()

	value, present := line[key]
	if !present {
		t.Fatalf("the emitted object has no %q field: %v", key, streamKeysOf(line))
	}

	text, isString := value.(string)
	if !isString {
		t.Fatalf("field %q is %T (%v), want a string", key, value, value)
	}

	return text
}

// streamKeysOf is a line's field names, sorted, for a failure message.
func streamKeysOf(line map[string]any) []string {
	return slices.Sorted(maps.Keys(line))
}

// ---------------------------------------------------------------------------
// The test
// ---------------------------------------------------------------------------

func TestStream(t *testing.T) {
	events := streamCatalogEvents(t)

	// -----------------------------------------------------------------------
	// R9.1, R9.2, R9.3 -- the whole catalog through one stream
	// -----------------------------------------------------------------------

	// slog.LevelDebug, and this is the load-bearing argument in the file.
	//
	// Built at INFO instead, this sweep writes THIRTEEN lines: renew-skipped-cas
	// and poll are below the threshold and are correctly dropped. Every
	// assertion below would still pass, on thirteen events, while the test
	// reported fifteen. The count assertion is what makes the difference
	// audible.
	t.Run("every-catalog-event-at-debug-writes-one-standalone-line-carrying-its-own-descriptor", func(t *testing.T) {
		out := streamEmitAll(t, slog.LevelDebug, events)

		// R9.1, over the raw bytes and before any parsing. One newline per
		// event: pretty-printed JSON, an embedded newline, or a missing
		// terminator each change this number, and none of them is visible once
		// the buffer has been parsed into objects.
		if got, want := bytes.Count(out, []byte("\n")), len(events); got != want {
			t.Fatalf("%d event(s) wrote %d newline(s), want exactly %d.\n"+
				"Too many: the stream is not one object per line.\n"+
				"Too few: an event is missing from it -- and at the DEBUG threshold "+
				"this emitter was built with, no level can account for that.",
				len(events), got, want)
		}

		// R9.3, over the raw bytes, for every fixture and not only the ones
		// this run happened to use. The question is what reached the io.Writer;
		// a check on a decoded FIELD would miss a credential that leaked into
		// msg, into a key, or into a line other than its own.
		for _, secret := range streamSecrets {
			if bytes.Contains(out, []byte(secret.token)) {
				t.Errorf("the %s fixture under key %q reached the writer in clear text",
					secret.net, secret.key)
			}

			// The body separately, because the prefix net SHOWS the prefix by
			// design: a rendering that dropped the marker but kept the tail
			// would still not contain the whole token.
			if bytes.Contains(out, []byte(secret.body)) {
				t.Errorf("the secret material behind key %q (%s net) reached the writer, "+
					"even though the whole token did not", secret.key, secret.net)
			}
		}

		lines := streamLines(t, out)
		if len(lines) != len(events) {
			t.Fatalf("%d event(s) parsed into %d line(s), want %d -- an event is missing "+
				"from the stream, and at DEBUG no threshold can account for it",
				len(events), len(lines), len(events))
		}

		// Both nets have to have been exercised. Without this, a future edit
		// that collapsed streamSecrets to a single net would leave the whole
		// sweep green while testing half of C7 through the emitter.
		netsUsed := make(map[string]int, 2)

		for i, event := range events {
			descriptor, known := Describe(event)
			if !known {
				t.Fatalf("fixture broken: %q came out of the catalog but Describe does not know it", event)
			}

			secret := streamSecretFor(i)
			netsUsed[secret.net]++

			t.Run(string(event), func(t *testing.T) {
				line := lines[i]

				// R9.2, first half: the stable machine key. The name, not the
				// description -- a consumer greps this field literally.
				if got, want := streamString(t, line, streamFieldEvent), string(event); got != want {
					t.Errorf("%s = %q, want %q", streamFieldEvent, got, want)
				}

				// R9.2, second half, read out of the catalog rather than
				// written down. A hardcoded "INFO" here would pass over an
				// emitter that ignored the descriptor entirely -- which is the
				// easy bug, because the zero slog.Level IS INFO.
				if got, want := streamString(t, line, streamFieldLevel), descriptor.Level.String(); got != want {
					t.Errorf("%s = %q, want the catalog's %q", streamFieldLevel, got, want)
				}

				// The other descriptor field. Both of them are written, or the
				// catalog is carrying a column nobody consumes.
				if got, want := streamString(t, line, streamFieldMessage), descriptor.Description; got != want {
					t.Errorf("%s = %q, want the descriptor's %q", streamFieldMessage, got, want)
				}

				// A real instant. slog omits the time field entirely for a
				// zero-timed record, so an emitter that forgot to stamp its
				// records still emits valid JSON -- and a line with no instant
				// on it correlates with nothing.
				if stamp := streamString(t, line, streamFieldTime); stamp == "" {
					t.Errorf("%s is empty", streamFieldTime)
				}

				// A known event is not a defect report. This marker appears on
				// no other record, and an emitter that set it everywhere would
				// make it useless without failing anything else.
				if _, present := line[streamFieldUnknownEvent]; present {
					t.Errorf("a catalogued event carries %q, which marks a defect report",
						streamFieldUnknownEvent)
				}

				// R7.6 through the emitter: byte for byte, and distinct per
				// event, so this also pins line i to event i.
				if got, want := streamString(t, line, streamOrdinaryKey), streamOrdinaryValue(event); got != want {
					t.Errorf("%s = %q, want %q -- either an ordinary value was mangled "+
						"or this line belongs to another event", streamOrdinaryKey, got, want)
				}

				// R9.3 for this line, at the exact rendering C7 specifies.
				// "contains REDACTED" would pass over a prefix net that showed
				// the whole prefix including its hyphen, or a count that
				// measured the replacement instead of the value.
				if got := streamString(t, line, secret.key); got != secret.want {
					t.Errorf("%s = %q, want %q (%s net)", secret.key, got, secret.want, secret.net)
				}

				// The shape of the whole object, not only the fields asked
				// about. An extra key is a leak channel nobody declared, and a
				// secret rewritten under a DIFFERENT key would satisfy every
				// assertion above while still being in the stream.
				want := []string{
					secret.key, streamFieldEvent, streamFieldLevel,
					streamFieldMessage, streamOrdinaryKey, streamFieldTime,
				}
				slices.Sort(want)
				if got := streamKeysOf(line); !slices.Equal(got, want) {
					t.Errorf("the line's fields are %v, want exactly %v", got, want)
				}
			})
		}

		for _, net := range []string{"key-denylist", "value-prefix"} {
			if netsUsed[net] == 0 {
				t.Errorf("the sweep exercised C7's %s net zero times, so half of the "+
					"redaction contract went unverified through the emitter", net)
			}
		}
	})

	// -----------------------------------------------------------------------
	// R9.5 -- the two the default threshold silences, named
	// -----------------------------------------------------------------------

	// The same fifteen emissions at INFO. This is the trap above, asserted from
	// both ends: exactly thirteen lines arrive, and the two that do not are
	// exactly the DEBUG pair. Either half alone is weak -- a count of thirteen
	// says nothing about WHICH thirteen, and a named pair says nothing about
	// whether a fourteenth also went missing.
	t.Run("an-info-emitter-drops-exactly-the-two-debug-events-and-nothing-else", func(t *testing.T) {
		// The pair is read back out of the catalog first, so this case cannot
		// go stale: retune an event to DEBUG, or add a sixteenth one there, and
		// it fails here by name instead of quietly widening the gap.
		var belowInfo []Event
		for _, event := range events {
			if eventDescriptors[event].Level < slog.LevelInfo {
				belowInfo = append(belowInfo, event)
			}
		}
		if !slices.Equal(belowInfo, streamBelowInfoEvents) {
			t.Fatalf("the events below INFO are now %v, and this case is written for %v",
				belowInfo, streamBelowInfoEvents)
		}

		out := streamEmitAll(t, slog.LevelInfo, events)
		lines := streamLines(t, out)

		if got, want := len(lines), len(events)-len(belowInfo); got != want {
			t.Fatalf("%d event(s) at the INFO threshold wrote %d line(s), want %d "+
				"(%d catalogued minus the %d below INFO)",
				len(events), got, want, len(events), len(belowInfo))
		}

		written := make(map[Event]struct{}, len(lines))
		for i, line := range lines {
			event := Event(streamString(t, line, streamFieldEvent))
			written[event] = struct{}{}

			// Nothing under the threshold slipped through by another route --
			// the emitter's unknown-event path, say, which assigns its own
			// level rather than reading one.
			descriptor, known := Describe(event)
			if !known {
				t.Errorf("line %d names %q, which is not in the catalog", i, event)

				continue
			}
			if descriptor.Level < slog.LevelInfo {
				t.Errorf("line %d is %q at %v, which is below the INFO threshold it was built with",
					i, event, descriptor.Level)
			}
		}

		var missing []Event
		for _, event := range events {
			if _, present := written[event]; !present {
				missing = append(missing, event)
			}
		}
		if !slices.Equal(missing, streamBelowInfoEvents) {
			t.Errorf("the INFO stream is missing %v, want exactly %v -- "+
				"an event vanished for a reason other than the threshold",
				missing, streamBelowInfoEvents)
		}
	})

	// -----------------------------------------------------------------------
	// A line longer than a Scanner's default buffer
	// -----------------------------------------------------------------------

	// R9.1 says one JSON object and one newline per event. It says nothing about
	// how big the object may be, and an emitter is handed whatever a caller
	// logs. This case pins the boundary that a reader is most likely to trip
	// over, and it pins it at bufio.MaxScanTokenSize rather than at a number,
	// so the fixture grows with the constant if it ever changes.
	t.Run("an-attribute-larger-than-a-scanners-buffer-still-arrives-whole-on-one-line", func(t *testing.T) {
		// One character repeated: no credential prefix anywhere in it, so
		// nothing here should be touched by either net.
		long := strings.Repeat("y", bufio.MaxScanTokenSize+1)
		secret := streamSecrets[0]

		var buf bytes.Buffer
		NewEmitter(&buf, slog.LevelDebug).Emit(context.Background(), EventSwitch,
			slog.String(streamOrdinaryKey, long),
			slog.String(secret.key, secret.token),
		)

		out := buf.Bytes()
		if got := bytes.Count(out, []byte("\n")); got != 1 {
			t.Fatalf("one emission wrote %d newline(s), want exactly 1", got)
		}
		if bytes.Contains(out, []byte(secret.token)) {
			t.Error("the credential reached the writer in clear text on a long line")
		}

		lines := streamLines(t, out)
		if len(lines) != 1 {
			t.Fatalf("one emission parsed into %d object(s), want 1", len(lines))
		}

		if got := streamString(t, lines[0], streamOrdinaryKey); got != long {
			t.Errorf("the long attribute came back %d character(s) long, want %d "+
				"-- it was truncated or rewritten", len(got), len(long))
		}
		if got := streamString(t, lines[0], secret.key); got != secret.want {
			t.Errorf("%s = %q, want %q", secret.key, got, secret.want)
		}

		// The hazard, demonstrated rather than described: the same buffer read
		// with the obvious splitter loses the line entirely, and loses it
		// through Err() -- Scan simply returns false, so a loop that did not
		// check would report zero lines and call the stream empty. This is why
		// streamLines uses bytes.Split.
		scanner := bufio.NewScanner(bytes.NewReader(out))
		scanned := 0
		for scanner.Scan() {
			scanned++
		}
		if !errors.Is(scanner.Err(), bufio.ErrTooLong) {
			t.Errorf("bufio.Scanner read this line without complaint (%d line(s), err %v); "+
				"the reason streamLines avoids it no longer holds and the comment there is stale",
				scanned, scanner.Err())
		}
	})
}
