package observability_test

// TestEmitter is written in the EXTERNAL test package, observability_test, and
// that is a deliberate choice rather than the one catalog_test.go made.
//
// R9 is a contract about what a CONSUMER reads: `watch` and every later
// diagnostic parse the bytes this emitter writes, and design.md C9 exports
// exactly two names to produce them. Everything asserted below -- NewEmitter,
// Emit, Describe, the fifteen Event constants -- is reachable from outside the
// package, so testing from outside proves the exported surface is sufficient on
// its own. An internal test could reach eventDescriptors directly and would
// still pass if C9's surface were missing something a consumer needs.
//
// It shares the package with redact_test.go, and reuses its wantMarker,
// keyShape, oatToken and realTokenLen on purpose: the redaction shape asserted
// here must be the SAME shape asserted there, or the two files could drift into
// agreeing about a format neither one produces.
//
// encoding/json appears here and must never appear in emitter.go. The test
// decodes what the implementation wrote; an implementation that encoded its own
// JSON would be a second path to the writer, and the one thing that path could
// bypass is redaction.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lucascouts/kyomei/internal/observability"
)

// ---------------------------------------------------------------------------
// The contract this file pins
// ---------------------------------------------------------------------------

// The field keys of the emitted object. They are written out here, not derived
// from the implementation, because they ARE the contract: rename one and every
// saved query and every consumer written against it breaks, so a rename must
// fail a test rather than pass one.
//
// time, level and msg are slog's own built-ins. event and unknownEvent are this
// emitter's, and neither is on C7's denylist -- if they were, the emitter's own
// fields would come out redacted and the log would name nothing.
const (
	fieldTime         = "time"
	fieldLevel        = "level"
	fieldMessage      = "msg"
	fieldEvent        = "event"
	fieldUnknownEvent = "unknownEvent"
)

// emitAllEvents is the constants of catalog.go, in declaration order: section
// 7's fifteen and renew-failed (2026-12-02).
//
// Written out rather than enumerated, because C8 deliberately exports no
// enumerator. catalog_test.go already proves this set is exactly the catalog's;
// what this file needs it for is different -- driving one emission per event so
// that all four levels, not just the convenient one, go through Emit.
var emitAllEvents = []observability.Event{
	observability.EventSwitch,
	observability.EventRenew,
	observability.EventRenewSkippedCAS,
	observability.EventRenewSkippedCooldown,
	observability.EventQuarantine,
	observability.EventCoordinatorStart,
	observability.EventEpochBump,
	observability.EventStaleEpochRejected,
	observability.EventStartupGuardBlocked,
	observability.EventBadgeIssued,
	observability.EventBadgeDenied,
	observability.EventVaultBackup,
	observability.EventVaultRestoreDrill,
	observability.EventPoll,
	observability.EventPollThrottled,
	observability.EventRenewFailed,
}

// ---------------------------------------------------------------------------
// Reading the output the way a consumer would
// ---------------------------------------------------------------------------

// emitLines parses an NDJSON buffer into one map per line, and fails the test
// on anything that is not newline-delimited JSON.
//
// It is strict on the three things R9.1 is actually about, and each of them is
// a way a plausible-looking implementation could be wrong:
//
//   - the buffer ends in a newline, so the last object is terminated rather
//     than merely written;
//   - every line begins with '{', so nothing indents, prefixes or pretty-prints;
//   - every line holds EXACTLY ONE JSON value, checked with Decoder.More rather
//     than a single Unmarshal. Unmarshal on "{}{}" fails, but on "{} " it does
//     not, and a test that only asked "does it parse" would accept trailing
//     junk.
func emitLines(t *testing.T, out []byte) []map[string]any {
	t.Helper()

	if len(out) == 0 {
		return nil
	}

	if out[len(out)-1] != '\n' {
		t.Fatalf("output does not end in a newline: %q", out)
	}

	raw := bytes.Split(out[:len(out)-1], []byte("\n"))
	lines := make([]map[string]any, len(raw))
	for i, r := range raw {
		if len(r) == 0 {
			t.Fatalf("line %d is empty, so the stream holds a blank line: %q", i, out)
		}
		if r[0] != '{' {
			t.Fatalf("line %d does not begin with '{': %q", i, r)
		}

		decoder := json.NewDecoder(bytes.NewReader(r))
		var line map[string]any
		if err := decoder.Decode(&line); err != nil {
			t.Fatalf("line %d is not one JSON object: %v (line: %q)", i, err, r)
		}
		if decoder.More() {
			t.Fatalf("line %d holds more than one JSON value: %q", i, r)
		}

		lines[i] = line
	}

	return lines
}

// soleEmitLine is R9.1 for a single emission: exactly one newline in the whole
// buffer, and exactly one object parsed out of it.
//
// Counting newlines over the raw bytes is the half that matters. "The output
// parses as one object" would also hold for an object written with an embedded
// newline, and one event spread over two lines is precisely the thing NDJSON
// exists to prevent.
func soleEmitLine(t *testing.T, out []byte) map[string]any {
	t.Helper()

	if got := bytes.Count(out, []byte("\n")); got != 1 {
		t.Fatalf("one emission wrote %d newline(s), want exactly 1: %q", got, out)
	}

	lines := emitLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("one emission parsed into %d object(s), want exactly 1: %q", len(lines), out)
	}

	return lines[0]
}

// emitString reads one string field, failing rather than returning a zero value
// when it is absent or is some other type. A missing field that read as "" would
// let a "want" of "" pass over an emitter that wrote nothing at all.
func emitString(t *testing.T, line map[string]any, key string) string {
	t.Helper()

	value, present := line[key]
	if !present {
		t.Fatalf("the emitted object has no %q field: %v", key, line)
	}

	text, isString := value.(string)
	if !isString {
		t.Fatalf("field %q is %T (%v), want a string", key, value, value)
	}

	return text
}

// ---------------------------------------------------------------------------
// The test
// ---------------------------------------------------------------------------

func TestEmitter(t *testing.T) {
	ctx := context.Background()

	// -----------------------------------------------------------------------
	// R9.1 -- one event, one line
	// -----------------------------------------------------------------------

	t.Run("one-emission-writes-exactly-one-newline-terminated-object", func(t *testing.T) {
		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelInfo)

		emitter.Emit(ctx, observability.EventSwitch)

		out := buf.Bytes()
		if len(out) == 0 {
			t.Fatal("an INFO event emitted at the INFO threshold wrote nothing")
		}

		line := soleEmitLine(t, out)

		// A timestamp, and a real one. slog omits the time field entirely when
		// the record carries the zero time, so an emitter that forgot to stamp
		// its records would still produce valid JSON -- and a log line with no
		// instant on it is not a log line anybody can correlate.
		if stamp := emitString(t, line, fieldTime); stamp == "" {
			t.Errorf("field %q is empty: %v", fieldTime, line)
		}
	})

	t.Run("two-emissions-write-two-independently-parseable-lines", func(t *testing.T) {
		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelInfo)

		emitter.Emit(ctx, observability.EventSwitch)
		emitter.Emit(ctx, observability.EventRenew)

		out := buf.Bytes()
		if got := bytes.Count(out, []byte("\n")); got != 2 {
			t.Errorf("two emissions wrote %d newline(s), want exactly 2: %q", got, out)
		}

		lines := emitLines(t, out)
		if len(lines) != 2 {
			t.Fatalf("two emissions parsed into %d object(s), want 2: %q", len(lines), out)
		}

		// Each line stands alone. This is what separates NDJSON from one
		// accidental object: the second event must not be nested in, appended
		// to, or merged with the first.
		if got, want := emitString(t, lines[0], fieldEvent), string(observability.EventSwitch); got != want {
			t.Errorf("line 0 %s = %q, want %q", fieldEvent, got, want)
		}
		if got, want := emitString(t, lines[1], fieldEvent), string(observability.EventRenew); got != want {
			t.Errorf("line 1 %s = %q, want %q", fieldEvent, got, want)
		}
	})

	// -----------------------------------------------------------------------
	// R9.2 -- the name and the catalog's level
	// -----------------------------------------------------------------------

	// Every one of the fifteen, and the expectation is read from Describe
	// rather than written down here.
	//
	// That is the whole anti-vacuity move: a hardcoded "INFO" would pass over an
	// emitter that ignored the catalog and stamped INFO on everything, which is
	// exactly the bug the zero slog.Level makes easy to write. Reading the level
	// back through the same catalog the emitter is supposed to consult means the
	// only way to pass is to have consulted it.
	//
	// The emitter is built at DEBUG so the threshold filters nothing: the two
	// DEBUG events would otherwise be silently skipped and this loop would
	// report on thirteen events while claiming fifteen.
	t.Run("every-event-carries-its-name-and-the-catalogs-level", func(t *testing.T) {
		for _, event := range emitAllEvents {
			t.Run(string(event), func(t *testing.T) {
				descriptor, known := observability.Describe(event)
				if !known {
					t.Fatalf("fixture broken: %q is not in the catalog", event)
				}

				var buf bytes.Buffer
				emitter := observability.NewEmitter(&buf, slog.LevelDebug)

				emitter.Emit(ctx, event)

				line := soleEmitLine(t, buf.Bytes())

				if got, want := emitString(t, line, fieldEvent), string(event); got != want {
					t.Errorf("%s = %q, want %q", fieldEvent, got, want)
				}
				if got, want := emitString(t, line, fieldLevel), descriptor.Level.String(); got != want {
					t.Errorf("%s = %q, want the catalog's %q", fieldLevel, got, want)
				}

				// msg carries the descriptor's one-line description: the event
				// name is the machine's key, the message is the human's
				// sentence, and neither has to do the other's job.
				if got, want := emitString(t, line, fieldMessage), descriptor.Description; got != want {
					t.Errorf("%s = %q, want the descriptor's %q", fieldMessage, got, want)
				}
			})
		}
	})

	// -----------------------------------------------------------------------
	// R9.4 -- an event the catalog does not know
	// -----------------------------------------------------------------------

	t.Run("an-event-absent-from-the-catalog-is-reported-at-error-level-naming-it", func(t *testing.T) {
		const offender = observability.Event("not-a-declared-event")

		if _, known := observability.Describe(offender); known {
			t.Fatalf("fixture broken: %q must NOT be in the catalog", offender)
		}

		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelDebug)

		emitter.Emit(ctx, offender, slog.String("account", "work"))

		out := buf.Bytes()
		if len(out) == 0 {
			t.Fatal("an unknown event was DROPPED; R9.4 says it is reported, and " +
				"silence here hides the very defect the catalog exists to surface")
		}

		line := soleEmitLine(t, out)

		// ERROR, not the zero Level. Describe returns (Descriptor{}, false) for
		// an unknown event, and Descriptor{}.Level is 0 -- which is INFO, not
		// DEBUG. An emitter that dropped the bool would emit this at INFO and
		// look almost right.
		if got, want := emitString(t, line, fieldLevel), slog.LevelError.String(); got != want {
			t.Errorf("%s = %q, want %q", fieldLevel, got, want)
		}

		// "Naming the offending value" is asserted twice, because the two
		// readers are different: the machine reads the event field, the human
		// reads the message.
		if got, want := emitString(t, line, fieldEvent), string(offender); got != want {
			t.Errorf("%s = %q, want the offending value %q", fieldEvent, got, want)
		}
		if msg := emitString(t, line, fieldMessage); !strings.Contains(msg, string(offender)) {
			t.Errorf("%s = %q, want it to name the offending value %q", fieldMessage, msg, offender)
		}

		// A marker a consumer can filter on without holding a copy of the
		// catalog. Without it, "is this line a defect report" is answerable only
		// by re-deriving the catalog on the reading side.
		if got := line[fieldUnknownEvent]; got != true {
			t.Errorf("%s = %v (%T), want true", fieldUnknownEvent, got, got)
		}

		// The call's own attributes are not collateral damage. Dropping them
		// would throw away the context that says WHERE the bad name came from.
		if got, want := emitString(t, line, "account"), "work"; got != want {
			t.Errorf("account = %q, want %q -- the caller's attributes were dropped", got, want)
		}
	})

	// -----------------------------------------------------------------------
	// R9.5 -- the threshold, in both directions
	// -----------------------------------------------------------------------

	// One direction alone cannot tell "correctly filtered" from "broken": an
	// emitter that wrote nothing ever would pass the quiet half, and an emitter
	// that ignored the threshold would pass the loud half.
	t.Run("an-event-below-the-threshold-writes-nothing-and-above-it-writes", func(t *testing.T) {
		const belowInfo = observability.EventRenewSkippedCAS

		descriptor, known := observability.Describe(belowInfo)
		if !known {
			t.Fatalf("fixture broken: %q is not in the catalog", belowInfo)
		}
		if descriptor.Level != slog.LevelDebug {
			t.Fatalf("fixture broken: %q is %v, and this case needs an event below INFO",
				belowInfo, descriptor.Level)
		}

		var quiet bytes.Buffer
		observability.NewEmitter(&quiet, slog.LevelInfo).
			Emit(ctx, belowInfo, slog.String("account", "work"))

		// Zero bytes, not "no useful output". A partial line, a bare newline or
		// an empty object would each break a consumer reading line by line.
		if quiet.Len() != 0 {
			t.Errorf("a DEBUG event at the INFO threshold wrote %d byte(s), want none: %q",
				quiet.Len(), quiet.String())
		}

		var loud bytes.Buffer
		observability.NewEmitter(&loud, slog.LevelDebug).
			Emit(ctx, belowInfo, slog.String("account", "work"))

		line := soleEmitLine(t, loud.Bytes())
		if got, want := emitString(t, line, fieldEvent), string(belowInfo); got != want {
			t.Errorf("%s = %q, want %q", fieldEvent, got, want)
		}
		if got, want := emitString(t, line, fieldLevel), slog.LevelDebug.String(); got != want {
			t.Errorf("%s = %q, want %q", fieldLevel, got, want)
		}
	})

	// The unknown-event report is a record like any other, and the threshold
	// applies to it too.
	//
	// It is a decision, not an accident, so it is pinned here: R9.4 assigns the
	// report ERROR, and R9.5 then answers what a threshold ABOVE error does with
	// it. Making the defect report bypass the gate would create a second rule
	// for reaching the writer -- "nothing below the threshold, except this" --
	// and a writer contract with an exception in it is one nobody can predict
	// from the configuration. At every threshold the catalog itself uses (DEBUG
	// through ERROR) the report is written; only a threshold configured above
	// ERROR, which silences everything, silences it too.
	t.Run("the-unknown-event-report-obeys-the-threshold-like-any-other-record", func(t *testing.T) {
		const offender = observability.Event("also-not-declared")

		var atError bytes.Buffer
		observability.NewEmitter(&atError, slog.LevelError).Emit(ctx, offender)

		line := soleEmitLine(t, atError.Bytes())
		if got, want := emitString(t, line, fieldLevel), slog.LevelError.String(); got != want {
			t.Errorf("%s = %q, want %q at an ERROR threshold", fieldLevel, got, want)
		}

		var aboveError bytes.Buffer
		observability.NewEmitter(&aboveError, slog.LevelError+4).Emit(ctx, offender)

		if aboveError.Len() != 0 {
			t.Errorf("a threshold above ERROR wrote %d byte(s) for an unknown event, want none: %q",
				aboveError.Len(), aboveError.String())
		}
	})

	// -----------------------------------------------------------------------
	// R9.3's composition -- the smoke test 6.4 proves exhaustively
	// -----------------------------------------------------------------------

	t.Run("caller-attributes-pass-through-and-secret-shaped-ones-are-redacted", func(t *testing.T) {
		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelInfo)

		emitter.Emit(ctx, observability.EventRenew,
			slog.String("account", "work"),
			slog.Int64("attempt", 2),
			slog.String("accessToken", oatToken),
		)

		out := buf.Bytes()

		// The raw bytes, before any parsing. The question is what reached the
		// io.Writer, and a check on the decoded value would miss a token that
		// leaked into some other field on the way.
		if bytes.Contains(out, []byte(oatToken)) {
			t.Error("the credential reached the writer in clear text")
		}

		line := soleEmitLine(t, out)

		if got, want := emitString(t, line, "account"), "work"; got != want {
			t.Errorf("account = %q, want %q -- an ordinary value must survive intact", got, want)
		}

		// A number stays a number. JSON decodes it as float64, so compare its
		// rendering: an emitter that stringified everything on the way out would
		// produce "2" here and break every consumer doing arithmetic on it.
		if got, want := fmt.Sprint(line["attempt"]), "2"; got != want {
			t.Errorf("attempt = %v (%T), want the number %s", line["attempt"], line["attempt"], want)
		}

		// The exact R7.2 shape, built by redact_test.go's own helper: caught by
		// its KEY, so no prefix is shown, and the count is the original value's.
		if got, want := emitString(t, line, "accessToken"), keyShape(realTokenLen); got != want {
			t.Errorf("accessToken = %q, want %q", got, want)
		}
	})

	// -----------------------------------------------------------------------
	// Concurrency
	// -----------------------------------------------------------------------

	// Several goroutines through one Emitter, under -race.
	//
	// The interesting failure is not a data race the detector catches -- it is
	// interleaving: two records whose bytes are woven together produce a line
	// that is not valid JSON. So the assertion is that every line still parses
	// on its own, and that all 200 (goroutine, index) pairs arrived exactly once.
	// Torn output shows up as a parse failure, a lost pair, or both.
	t.Run("concurrent-emission-is-safe-and-writes-whole-lines", func(t *testing.T) {
		const goroutines, perGoroutine = 8, 25

		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelInfo)

		var wg sync.WaitGroup
		for g := range goroutines {
			wg.Add(1)
			go func() {
				defer wg.Done()

				for i := range perGoroutine {
					emitter.Emit(ctx, observability.EventSwitch,
						slog.Int("g", g), slog.Int("i", i))
				}
			}()
		}
		wg.Wait()

		lines := emitLines(t, buf.Bytes())
		if want := goroutines * perGoroutine; len(lines) != want {
			t.Fatalf("got %d line(s), want %d", len(lines), want)
		}

		seen := make(map[string]int, goroutines*perGoroutine)
		for n, line := range lines {
			if got, want := emitString(t, line, fieldEvent), string(observability.EventSwitch); got != want {
				t.Errorf("line %d %s = %q, want %q", n, fieldEvent, got, want)
			}
			seen[fmt.Sprintf("%v/%v", line["g"], line["i"])]++
		}

		if want := goroutines * perGoroutine; len(seen) != want {
			t.Errorf("got %d distinct (goroutine, index) pair(s), want %d -- "+
				"a missing or duplicated pair means output was lost or torn", len(seen), want)
		}
		for pair, count := range seen {
			if count != 1 {
				t.Errorf("pair %s appeared %d times, want once", pair, count)
			}
		}
	})

	// -----------------------------------------------------------------------
	// BR-5 -- the injected writer is the only sink
	// -----------------------------------------------------------------------

	// Nothing under internal/ writes to standard output, and here that is
	// checked at RUN TIME rather than by reading the source: os.Stdout is
	// pointed at a file for the duration of two emissions, and the file must
	// come back empty.
	//
	// The swap window holds nothing but the two Emit calls -- no t.Run, no
	// t.Log, no formatting -- because the test framework's own progress output
	// goes to os.Stdout and would otherwise land in the capture and be read as
	// the emitter's.
	t.Run("nothing-is-written-to-standard-output", func(t *testing.T) {
		var buf bytes.Buffer
		emitter := observability.NewEmitter(&buf, slog.LevelDebug)

		path := filepath.Join(t.TempDir(), "captured-stdout")
		captured, err := os.Create(path)
		if err != nil {
			t.Fatalf("creating the stdout capture file: %v", err)
		}

		realStdout := os.Stdout
		os.Stdout = captured
		emitter.Emit(ctx, observability.EventSwitch, slog.String("account", "work"))
		emitter.Emit(ctx, observability.Event("neither-is-this-declared"))
		os.Stdout = realStdout

		if err := captured.Close(); err != nil {
			t.Fatalf("closing the stdout capture file: %v", err)
		}

		leaked, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading the stdout capture file: %v", err)
		}
		if len(leaked) != 0 {
			t.Errorf("the emitter wrote %d byte(s) to standard output: %q", len(leaked), leaked)
		}

		// The other half: the bytes went somewhere. A capture that is empty
		// because the emitter emitted nothing at all would pass the check above.
		if lines := emitLines(t, buf.Bytes()); len(lines) != 2 {
			t.Errorf("the injected writer received %d line(s), want 2", len(lines))
		}
	})
}
