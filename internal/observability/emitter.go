package observability

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"
)

// ---------------------------------------------------------------------------
// The field keys
// ---------------------------------------------------------------------------

// eventKey is where the event name goes, and it is a dedicated field rather
// than only the message.
//
// R9's point is a single contract to consume: `watch` and every later
// diagnostic need ONE deterministic key to read the name out of, and a name
// buried in prose is a name every consumer has to re-parse. So the split is:
//
//	"event" -- the machine's key, the catalog's exact string, greppable
//	"msg"   -- the human's sentence, the descriptor's one-line description
//
// Neither field has to do the other's job, and neither can be improved by
// rewording the other.
//
// "event" is also checked against C7's denylist, because the emitter's own
// fields go through the same redaction as everybody else's: it is not on it, so
// the name survives. A key that WERE on it -- "token", say -- would produce a
// log naming nothing.
const eventKey = "event"

// unknownEventKey marks the defect report below, and exists so that "is this
// line a report about a bad event name" is answerable without holding a copy of
// the catalog on the reading side. It appears on no other record.
const unknownEventKey = "unknownEvent"

// resolveEvent turns an event into the two things its record is built from --
// how loud it is, and what it says -- and reports whether the catalog knew it.
//
// It is the one place R9.4's decision lives: an unknown event is not dropped
// and not guessed at, it becomes an ERROR-level defect report that names the
// offending value in prose. eventKey carries that same value as a field, so the
// machine and the human each get it in the form they read; %q quotes it, so a
// name that is empty or all whitespace is still visible as something rather
// than as a gap in a sentence.
//
// Describe's bool is not droppable, and that is why this function returns it.
// An unknown event comes back as the ZERO Descriptor, whose Level is 0 -- and 0
// is INFO, not DEBUG -- so a caller that ignored the bool would quietly promote
// every unknown event to an ordinary INFO line and R9.4 would report nothing.
func resolveEvent(e Event) (slog.Level, string, bool) {
	descriptor, known := Describe(e)
	if !known {
		return slog.LevelError, fmt.Sprintf("event name is not in the catalog: %q", e), false
	}

	return descriptor.Level, descriptor.Description, true
}

// ---------------------------------------------------------------------------
// The emitter
// ---------------------------------------------------------------------------

// Emitter writes one JSON object per event, one event per line (R9.1).
//
// It is design.md C9's composition and nothing more:
//
//	Emitter -> NewRedactHandler -> slog.JSONHandler -> io.Writer
//
// One path, one redaction point, one format. There is no branch in this file
// that reaches the writer any other way, and that is the property worth
// protecting: a second encoder -- even a correct one -- would be a second way
// for a credential to arrive unredacted, because C7 lives in the chain rather
// than at the call site. slog's JSON handler already emits exactly one object
// terminated by one newline per Handle, so there is nothing here to hand-roll.
//
// # The shape it writes
//
//	{"time":…,"level":"INFO","msg":"the active account was switched","event":"switch",…}
//
// time, level and msg are slog's built-ins; event is this package's. Caller
// attributes follow, in the order they were passed. Those four keys are
// therefore RESERVED: pass an attribute named "event" and the object comes out
// with the key twice, which is legal JSON that different parsers disagree
// about. The attributes are not filtered, because dropping what a caller asked
// to log is the worse failure of the two.
//
// # Concurrency
//
// Safe for use by any number of goroutines. The Emitter is immutable once
// built, and slog's own handler takes a mutex around a single Write of the
// fully formatted line (log/slog/handler.go: "Each call to Handle results in a
// single serialized call to io.Writer.Write"), so concurrent emissions
// interleave as whole lines and never as torn bytes.
//
// The guarantee covers what goes through this Emitter. It says nothing about a
// caller that also writes to the same io.Writer directly -- that writer has to
// be the emitter's alone, or the interleaving comes back.
//
// # What happens to a write error
//
// Emit returns nothing, per C9, so a failure of the writer has nowhere to go
// and is DISCARDED. That is a real cost, stated rather than hidden: a full disk
// or a closed pipe makes the process log-silent with no in-band signal.
//
// It is discarded rather than reported because there is nowhere left to report
// it TO -- the only sink this package has is the writer that just failed, and
// writing the failure to it would be the same call again. The party that can
// act is the one that constructed the writer: it still holds it, and wrapping
// it is how a caller who cares observes the error. Adding a second sink here
// would mean a second path to output, which is precisely what this composition
// exists to prevent.
type Emitter struct {
	// handler is the head of the chain: the redactor. It is the ONLY field, and
	// deliberately so -- the threshold lives inside the JSON handler underneath
	// it, so there is no second copy of it here to drift out of agreement with
	// the one that actually filters.
	handler slog.Handler
}

// NewEmitter builds the chain over w, writing every event at or above level.
//
// w must not be nil, and it is injected rather than defaulted because BR-5
// forbids anything under internal/ from reaching for os.Stdout. Whoever owns
// the process owns the destination; this package only formats.
//
// # The threshold, and the one place it bites
//
// level is fixed at construction and filtering happens in Enabled, before any
// record is built, so a filtered event costs a comparison and nothing else.
//
// Two catalog events sit below the default INFO threshold -- renew-skipped-cas
// and poll -- and one of them has an operational consequence worth stating
// here, where somebody wiring an emitter will read it:
//
//	The Stage 1 gate that counts CAS skips ("20 concurrent renewals -> 1
//	rotation, 19 with renew-skipped-cas") reads renew-skipped-cas, which the
//	catalog puts at DEBUG. An emitter built at INFO writes nothing for it, and
//	the gate then counts zero and passes for the wrong reason. That gate MUST
//	construct its emitter at slog.LevelDebug.
//
// A counter that reads zero because of a log threshold is exactly the silent
// failure the catalog exists to prevent, so it is written down rather than
// discovered.
//
// A failure of w is discarded; see Emitter for why, and for what it costs.
//
// Source positions are off, and no record carries a PC: with AddSource unset
// slog never looks at it, and a source line naming this file on every event
// would say where the logger is rather than where the event happened. It also
// keeps the runtime package out of internal/, which BR-4 requires.
func NewEmitter(w io.Writer, level slog.Level) *Emitter {
	return &Emitter{
		handler: NewRedactHandler(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})),
	}
}

// Emit writes one line for e, carrying its name, the catalog's level for it,
// the catalog's description as the message, and attrs.
//
// It drops nothing it was asked to write. An event the catalog does not know is
// reported rather than skipped: it comes out at ERROR, naming the offending
// value in both the event field and the message, with unknownEvent set. The
// alternative -- returning quietly -- would hide the exact defect the catalog
// exists to surface, and it would hide it in the code path where nobody is
// looking.
//
// The threshold applies to that report like it applies to everything else. An
// unknown event has no severity of its own, so ERROR is assigned to it and then
// the single gate is applied. Letting the report jump the gate would make the
// writer's behaviour un-derivable from its configuration -- "nothing below the
// threshold, except this one thing" -- and the practical effect of not doing so
// is nil at every threshold the catalog itself uses: DEBUG through ERROR all
// write it. Only a threshold configured above ERROR, which silences the whole
// log, silences it too.
//
// attrs are the caller's and are passed through untouched by this function; the
// redactor decides what survives. The attributes this function adds are TYPED
// on purpose -- slog.String and slog.Bool, never slog.Any -- because C7 fails
// closed on KindAny, and an event name handed over as slog.Any would come back
// as a character count.
func (em *Emitter) Emit(ctx context.Context, e Event, attrs ...slog.Attr) {
	level, message, known := resolveEvent(e)

	// Asked before the record is built, because that is where the threshold
	// lives: slog's Handle does NOT filter -- measured -- so a chain that only
	// configured HandlerOptions.Level and never called Enabled would write
	// every level regardless of it. The redactor delegates Enabled downstream,
	// so this one call reaches the JSON handler's threshold.
	if !em.handler.Enabled(ctx, level) {
		return
	}

	// time.Now, and not the zero time: slog OMITS the time field entirely for a
	// zero-timed record, and an event with no instant on it cannot be correlated
	// with anything.
	record := slog.NewRecord(time.Now(), level, message, 0)

	record.AddAttrs(slog.String(eventKey, string(e)))
	if !known {
		record.AddAttrs(slog.Bool(unknownEventKey, true))
	}

	// Last, so the emitter's own fields come first and every line starts the
	// same way, whatever the caller passed.
	record.AddAttrs(attrs...)

	// Discarded on purpose. See Emitter: the only sink is the writer that would
	// have failed, and C9 gives this signature nowhere to return it.
	_ = em.handler.Handle(ctx, record)
}
