package observability

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// The output format
// ---------------------------------------------------------------------------

// redactionMarker is the marker docs/overview/03-tecnologia.md section 7
// specifies, and the ONE place its bytes are written:
//
//	sk-ant-ort01…REDACTED…(108 chars)
//
// The separator is U+2026 HORIZONTAL ELLIPSIS -- one rune, e2 80 a6 -- and not
// three ASCII dots. It is deliberate, and it is deliberately confined here: the
// marker is a runtime output format a diagnostics consumer may parse, so
// matching the document outranks keeping this repository's Go source ASCII.
// Change these bytes and every consumer of the log format changes with them.
const redactionMarker = "…REDACTED…"

// redaction renders one redacted value: what is safe to show, then the marker,
// then the ORIGINAL character count.
//
// Two shapes come out of it, and the difference is the point:
//
//	shown = "sk-ant-ort01"  ->  sk-ant-ort01…REDACTED…(108 chars)   (R7.1)
//	shown = ""             ->  …REDACTED…(108 chars)                (R7.2)
//
// A value caught by its prefix keeps that prefix because the prefix teaches the
// format without exposing the value (I-9). A value caught by its KEY shows
// nothing: its key says nothing about its format, so its head would be leak
// rather than lesson.
//
// chars is always the length of the value being replaced, never of the
// replacement. Getting that backwards is the quiet bug: the output still looks
// redacted, and the number is simply wrong.
func redaction(shown string, chars int) string {
	return fmt.Sprintf("%s%s(%d chars)", shown, redactionMarker, chars)
}

// ---------------------------------------------------------------------------
// The two nets
// ---------------------------------------------------------------------------

// credentialPrefixes are the openings a real Anthropic credential starts with.
// Adding one is a line here and nothing else, in any position.
//
// "sk-ant-" is a prefix of the other two, so a scan that took the FIRST match
// would report every oat01 token as if its format were the bare one --
// redacted, but teaching the wrong shape. longestPrefixAt takes the longest, so
// this list's order carries no meaning.
//
// It is written shortest-first on purpose, and that is the load-bearing part:
// ordered longest-first, a first-match regression would keep producing the right
// answer and TestRedact's longest-prefix case would pass over it. This ordering
// is the one that makes the test bite. Measured -- with the list reversed, that
// mutation survives the whole suite.
var credentialPrefixes = []string{
	"sk-ant-",
	"sk-ant-oat01-",
	"sk-ant-ort01-",
}

// sensitiveKeys is the denylist of design.md C7, spelled the way the credential
// file spells each field. Adding one is a line here and nothing else.
//
// The spelling is documentation: matching is case-insensitive, and it is
// equality rather than containment, so "accessToken" and "ACCESSTOKEN" are the
// same key while "accessTokenCount" is a different one.
var sensitiveKeys = []string{
	"accessToken",
	"refreshToken",
	"apiKey",
	"token",
	"secret",
	"password",
	"authorization",
	"clientSecret",
}

// sensitiveKeySet is sensitiveKeys folded to lower case once, at startup, so the
// per-attribute cost is one map lookup rather than a walk with a case-folding
// compare at every step.
var sensitiveKeySet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(sensitiveKeys))
	for _, key := range sensitiveKeys {
		set[strings.ToLower(key)] = struct{}{}
	}

	return set
}()

// isSensitiveKey reports whether key is on the denylist, case-insensitively.
func isSensitiveKey(key string) bool {
	_, denied := sensitiveKeySet[strings.ToLower(key)]

	return denied
}

// displayPrefix is the part of a matched prefix the prefix net shows. The
// trailing hyphen goes: section 7 renders the example "sk-ant-ort01…", and the
// marker's own ellipsis already reads as the separator the hyphen would be.
func displayPrefix(prefix string) string {
	return strings.TrimSuffix(prefix, "-")
}

// longestPrefixAt returns the longest credential prefix s carries at offset i.
//
// Longest rather than first: see credentialPrefixes. The scan is over bytes and
// every prefix is ASCII, so an offset that lands inside a multi-byte rune simply
// matches nothing.
func longestPrefixAt(s string, i int) (string, bool) {
	longest := ""
	for _, prefix := range credentialPrefixes {
		if len(prefix) > len(longest) && strings.HasPrefix(s[i:], prefix) {
			longest = prefix
		}
	}

	return longest, longest != ""
}

// isCredentialByte reports whether c can be part of a credential's body. The
// alphabet is base64url plus the hyphen the prefixes themselves use, which is
// what lets a scan find where a token interpolated into a sentence ends.
func isCredentialByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '-', c == '_':
		return true
	default:
		return false
	}
}

// redactInPlace replaces every credential inside s with the prefix shape, and
// leaves the rest of s alone (R7.4). It is what a message gets: a token
// interpolated into a sentence is the same leak as one passed as an attribute,
// and replacing the whole sentence would throw away the diagnostic that made
// somebody log it.
//
// A credential runs from its prefix to the end of the credential alphabet, so
// the count reported is the token's length, not the sentence's.
//
// A string holding no credential is returned unchanged, byte for byte, with no
// allocation (R7.6).
func redactInPlace(s string) string {
	var out strings.Builder

	// written is how far s has been copied into out; i is the scan head.
	written, i := 0, 0
	for i < len(s) {
		prefix, found := longestPrefixAt(s, i)
		if !found {
			i++

			continue
		}

		end := i + len(prefix)
		for end < len(s) && isCredentialByte(s[end]) {
			end++
		}

		out.WriteString(s[written:i])
		out.WriteString(redaction(displayPrefix(prefix), utf8.RuneCountInString(s[i:end])))
		written, i = end, end
	}

	if written == 0 {
		return s
	}
	out.WriteString(s[written:])

	return out.String()
}

// redactValueText is the value net (R7.1), applied to text a CALLER supplied.
//
// A value that BEGINS with a credential prefix is replaced whole: R7.1 says to
// write "only that prefix, a redaction marker, and the original character
// count", so a tail glued onto the token goes with it and the count is the whole
// value's. A value that merely contains one falls through to the in-place net --
// R7.1 does not describe that case and R7.6 does not protect it, and a token in
// the middle of a string is exactly as leaked as a token at its start.
func redactValueText(s string) string {
	if prefix, found := longestPrefixAt(s, 0); found {
		return redaction(displayPrefix(prefix), utf8.RuneCountInString(s))
	}

	return redactInPlace(s)
}

// keyRedaction is the key net (R7.2): the marker and the value's character
// count, with no prefix shown. The value's text form is read for its LENGTH
// only, and never written.
func keyRedaction(v slog.Value) string {
	return redaction("", utf8.RuneCountInString(v.String()))
}

// ---------------------------------------------------------------------------
// The handler
// ---------------------------------------------------------------------------

// NewRedactHandler wraps next so that no credential reaches it in clear text
// (I-9). It is a decorator: it composes with slog.NewJSONHandler, or with any
// other handler, without either of them knowing about the other.
//
// Redaction happens on the way OUT rather than at the call site, which is the
// whole point -- a forgotten slog.Info cannot leak what the handler will not
// write. Every route to the downstream handler is covered: a record's
// attributes, the attributes bound by WithAttrs, the groups opened by
// WithGroup, values reached through slog.Group and slog.LogValuer, and the
// record's own message.
//
// next must not be nil.
func NewRedactHandler(next slog.Handler) slog.Handler {
	return redactHandler{next: next}
}

// redactHandler is immutable once built -- it holds one interface value and
// never writes to it -- so it is safe for concurrent use by construction, which
// is what the slog.Handler contract demands of every handler.
type redactHandler struct {
	next slog.Handler
}

// Enabled delegates: whether a record is worth building is the downstream
// handler's decision, and answering it here would silently override the level
// somebody configured.
func (h redactHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle redacts the record's message and every one of its attributes, then
// hands a fresh record downstream.
//
// A new record rather than a mutated one: a Record's copies share state, so
// editing the caller's would reach back into it. Attributes are added in the
// order they were iterated, which is the order the undecorated chain would have
// written them.
//
// The downstream error is returned unchanged, so errors.Is still answers about
// it. A handler that swallowed it would turn a failed write into a log line
// nobody knows is missing.
func (h redactHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, redactInPlace(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(a))

		return true
	})

	return h.next.Handle(ctx, out)
}

// WithAttrs redacts before binding. An attribute attached to the handler is
// written on every record it produces, so a secret bound here is a secret
// leaked many times rather than once (R7.3).
//
// The accumulating is left to the downstream handler, which is what keeps the
// ordering and the group qualification identical to the undecorated chain's.
func (h redactHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	// A fresh slice rather than an in-place edit: the contract lets a handler
	// own the one it is given, but a caller that reuses its slice is a caller
	// this decorator has no reason to surprise.
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(a)
	}

	return redactHandler{next: h.next.WithAttrs(redacted)}
}

// WithGroup opens the group downstream and keeps decorating. A group name is
// structure, not a value, so there is nothing in it to redact -- but everything
// that lands inside it still passes through redactAttr.
func (h redactHandler) WithGroup(name string) slog.Handler {
	// The contract: an empty name returns the receiver.
	if name == "" {
		return h
	}

	return redactHandler{next: h.next.WithGroup(name)}
}

// ---------------------------------------------------------------------------
// Walking one attribute
// ---------------------------------------------------------------------------

// redactAttr returns a with its value made safe to write.
//
// The order of the two nets matters: the key net runs first, so a denied key
// hides the prefix even when the value carries one (R7.2 beats R7.1).
//
// What "can inspect" means, since R7.5 (redact what you cannot inspect) and
// R7.6 (leave an ordinary value alone) collide if it is left vague:
//
//	inspectable = the value's whole content is readable through log/slog's own
//	              typed accessors, AND the downstream handler renders that same
//	              content.
//
// That holds for every kind slog gives an accessor for -- String, Int64,
// Uint64, Float64, Bool, Duration, Time and Group -- once Resolve has turned a
// LogValuer into one of them. It does not hold for KindAny, whose rendering is
// decided by the dynamic type (its MarshalJSON, its exported fields), not by
// anything readable here; see redactAnyAttr.
//
// So an int, a bool and a duration come out untouched (R7.6), and an arbitrary
// struct comes out redacted (R7.5).
func redactAttr(a slog.Attr) slog.Attr {
	// Resolve first, always. A LogValuer that has not been resolved is a value
	// nobody has looked at yet (R7.3). Resolve is recursive, caps itself at 100
	// hops, and recovers a panicking LogValue into an error value -- so it
	// cannot hang or crash the logger here.
	a.Value = a.Value.Resolve()

	if isSensitiveKey(a.Key) {
		// No recursion under a denied key: the whole subtree goes, group and
		// all. The key said the value is a secret; its shape is not a defence.
		return slog.String(a.Key, keyRedaction(a.Value))
	}

	switch a.Value.Kind() {
	case slog.KindGroup:
		members := a.Value.Group()
		redacted := make([]slog.Attr, len(members))
		for i, m := range members {
			redacted[i] = redactAttr(m)
		}

		return slog.Attr{Key: a.Key, Value: slog.GroupValue(redacted...)}

	case slog.KindString:
		return slog.String(a.Key, redactValueText(a.Value.String()))

	case slog.KindAny:
		return redactAnyAttr(a)

	case slog.KindBool, slog.KindDuration, slog.KindFloat64,
		slog.KindInt64, slog.KindTime, slog.KindUint64:
		// No caller text in any of these: slog renders them itself from a
		// number, a bool or an instant, over an alphabet of digits, signs and
		// the fixed words "true", "false" and the duration units. None of it can
		// spell a credential prefix, so there is nothing for either net to find
		// and R7.6 applies -- unchanged, and not even read.
		return a

	default:
		// KindLogValuer cannot arrive here, Resolve guarantees it. Anything else
		// is a kind added to log/slog after this handler was written, which is
		// by definition one it has not been taught to read. Fail closed.
		return slog.String(a.Key, keyRedaction(a.Value))
	}
}

// redactAnyAttr handles KindAny, the boundary R7.5 is about.
//
// A KindAny holds an arbitrary Go value. Reading its fmt text and then passing
// the value itself downstream would be inspecting one rendering and emitting
// another -- a type can have a clean String and a MarshalJSON full of the
// secret -- so no branch here lets the raw value through. Either it is replaced
// by text this function has already run the nets over, or it is replaced by a
// redaction.
//
// Two exceptions, both provable rather than convenient:
//
//   - nil carries no content, so there is nothing to inspect and nothing to
//     leak. It also covers the zero Attr, which the slog.Handler contract says
//     a handler must ignore -- give it a value and the downstream handler would
//     write a field nobody logged.
//   - an error's text form is fixed by the language, and slog's own JSON
//     handler already writes an error as exactly that text. Substituting it
//     changes nothing about the output and keeps errors readable, which matters:
//     a log where every error reads "…REDACTED…(42 chars)" is a log people route
//     around.
//
// Everything else is redacted, and the cost is stated rather than hidden:
// slog.Any with a struct, a map or a slice comes out as a character count. Pass
// what you want written as typed attributes, or as a slog.Group.
func redactAnyAttr(a slog.Attr) slog.Attr {
	switch a.Value.Any().(type) {
	case nil:
		return a

	case error:
		// Value.String, not err.Error: it goes through fmt, which turns a
		// panicking or typed-nil error into text instead of taking the process
		// down with it.
		return slog.String(a.Key, redactValueText(a.Value.String()))

	default:
		return slog.String(a.Key, keyRedaction(a.Value))
	}
}
