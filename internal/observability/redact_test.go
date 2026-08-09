package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
)

// ---------------------------------------------------------------------------
// The shapes under test
// ---------------------------------------------------------------------------

// wantMarker is the redaction marker docs/overview/03-tecnologia.md section 7
// specifies, written as an escape on purpose.
//
// The separator there is U+2026 HORIZONTAL ELLIPSIS -- one rune, e2 80 a6 --
// and not three ASCII dots. Spelling it \u2026 here, where the implementation
// spells it as the character, is what keeps this expectation about RUNTIME
// BYTES rather than about source text: the two cannot agree by having been
// copied from one another, and a later "tidy the source into ASCII" pass
// through redact.go fails here instead of quietly changing the log format.
const wantMarker = "\u2026REDACTED\u2026"

// The three credential prefixes of design.md C7, longest first so the ordering
// hazard is visible: "sk-ant-" is a prefix of the other two, and a naive
// first-match scan would report every oat01 token as a bare "sk-ant" one.
const (
	oatPrefix  = "sk-ant-oat01-"
	ortPrefix  = "sk-ant-ort01-"
	barePrefix = "sk-ant-"
)

// realTokenLen is the length section 7's own example reports, "(108 chars)". The
// fixtures below are built to it so the expected strings in this file are the
// document's, character for character.
const realTokenLen = 108

// The fixtures carry a real credential SHAPE and no entropy: the prefix, then
// one letter repeated. testdata/README.md's rule is that this repository holds
// no token-shaped string a secret scanner would have to be told to excuse, and
// a run of identical letters is not one. Built at run time, so not even the
// prefix and the body appear adjacent in the source.
var (
	oatToken  = oatPrefix + strings.Repeat("A", realTokenLen-len(oatPrefix))
	ortToken  = ortPrefix + strings.Repeat("B", realTokenLen-len(ortPrefix))
	bareToken = barePrefix + strings.Repeat("C", 20)
)

// prefixShape is what R7.1 asks for: the matched prefix, the marker, and the
// ORIGINAL character count. The count is the easy bug -- the redacted string is
// 33 characters long and the value it replaced is 108.
func prefixShape(shown string, chars int) string {
	return fmt.Sprintf("%s%s(%d chars)", shown, wantMarker, chars)
}

// keyShape is what R7.2 asks for: no prefix at all. A value caught by its key
// has no format worth teaching, and its head is as much of a secret as its tail.
func keyShape(chars int) string {
	return fmt.Sprintf("%s(%d chars)", wantMarker, chars)
}

// ---------------------------------------------------------------------------
// Values the handler has to reach through, or refuse to
// ---------------------------------------------------------------------------

// valuerToken hides a credential behind slog.LogValuer. Nothing sees the string
// until Resolve is called, so a handler that inspects before resolving passes
// the secret straight through.
type valuerToken string

func (v valuerToken) LogValue() slog.Value { return slog.StringValue(string(v)) }

// valuerGroup resolves to a GROUP holding a credential. Value.Resolve does not
// resolve a group's members, and it does not walk into them either: the handler
// has to recurse itself after resolving.
type valuerGroup string

func (v valuerGroup) LogValue() slog.Value {
	return slog.GroupValue(slog.String("accessToken", string(v)))
}

// opaquePayload is R7.5's case: an arbitrary struct handed to slog.Any. How a
// downstream handler renders it is decided by the type (its exported fields,
// its MarshalJSON if it has one), not by anything the redactor can read, so the
// redactor must not let it through. fmt renders it "{1}", three characters.
type opaquePayload struct{ N int }

// ---------------------------------------------------------------------------
// The downstream handler under the decorator
// ---------------------------------------------------------------------------

// capturedAttr is one attribute as the downstream handler received it, with its
// key qualified by every group it sits inside ("session.accessToken"). Keeping
// the slog.Value rather than a string is what lets R7.6 be asserted honestly: an
// int that came out as the string "42" is a redaction bug, not a pass.
type capturedAttr struct {
	key   string
	value slog.Value
}

// capturedRecord is one Handle call: the message, then the handler's bound
// attributes followed by the record's own, in the order a real handler would
// write them.
type capturedRecord struct {
	message string
	attrs   []capturedAttr
}

// capture is the shared sink. The mutex is not decoration: TestRedact runs the
// decorated handler from several goroutines under -race.
type capture struct {
	mu      sync.Mutex
	records []capturedRecord

	// err is what Handle returns, so the propagation case has something to
	// propagate.
	err error

	// enabled is what Enabled returns, so delegation can be told from a
	// decorator that hardcodes true.
	enabled bool
}

func newCapture() *capture { return &capture{enabled: true} }

func (c *capture) handler() slog.Handler { return captureHandler{c: c} }

func (c *capture) sole(t *testing.T) capturedRecord {
	t.Helper()

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.records) != 1 {
		t.Fatalf("the downstream handler saw %d record(s), want exactly 1", len(c.records))
	}

	return c.records[0]
}

func (c *capture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.records)
}

// captureHandler accumulates WithAttrs and WithGroup exactly as a real handler
// does, so the assertions below are about ordering and nesting as much as about
// redaction. It deliberately does NOT resolve LogValuers: resolving is the
// decorator's job, and a sink that resolved would hide a decorator that did not.
type captureHandler struct {
	c      *capture
	groups []string
	bound  []capturedAttr
}

func (h captureHandler) Enabled(_ context.Context, _ slog.Level) bool { return h.c.enabled }

func (h captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := h
	out.bound = append(slices.Clip(h.bound), flattenAttrs(h.groups, attrs)...)

	return out
}

func (h captureHandler) WithGroup(name string) slog.Handler {
	out := h
	out.groups = append(slices.Clip(h.groups), name)

	return out
}

func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	var own []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		own = append(own, a)

		return true
	})

	rec := capturedRecord{message: r.Message}
	rec.attrs = append(rec.attrs, h.bound...)
	rec.attrs = append(rec.attrs, flattenAttrs(h.groups, own)...)

	h.c.mu.Lock()
	h.c.records = append(h.c.records, rec)
	h.c.mu.Unlock()

	return h.c.err
}

func flattenAttrs(groups []string, attrs []slog.Attr) []capturedAttr {
	prefix := ""
	if len(groups) > 0 {
		prefix = strings.Join(groups, ".") + "."
	}

	var out []capturedAttr
	for _, a := range attrs {
		out = append(out, flattenAttr(prefix, a)...)
	}

	return out
}

func flattenAttr(prefix string, a slog.Attr) []capturedAttr {
	if a.Value.Kind() != slog.KindGroup {
		return []capturedAttr{{key: prefix + a.Key, value: a.Value}}
	}

	// An empty group key inlines its members, which is the slog.Handler
	// contract's rule and therefore the shape the decorator has to preserve.
	inner := prefix
	if a.Key != "" {
		inner = prefix + a.Key + "."
	}

	var out []capturedAttr
	for _, m := range a.Value.Group() {
		out = append(out, flattenAttr(inner, m)...)
	}

	return out
}

// ---------------------------------------------------------------------------
// Assertion helpers
// ---------------------------------------------------------------------------

func (r capturedRecord) keys() []string {
	out := make([]string, len(r.attrs))
	for i, a := range r.attrs {
		out[i] = a.key
	}

	return out
}

func (r capturedRecord) value(t *testing.T, key string) slog.Value {
	t.Helper()

	for _, a := range r.attrs {
		if a.key == key {
			return a.value
		}
	}

	t.Fatalf("the downstream handler received no attribute %q; it received %v", key, r.keys())

	return slog.Value{}
}

// wantText asserts an attribute arrived as a string with exactly these bytes.
func (r capturedRecord) wantText(t *testing.T, key, want string) {
	t.Helper()

	v := r.value(t, key)
	if got := v.String(); got != want {
		t.Errorf("attribute %q arrived as %q, want %q", key, got, want)
	}
}

// logOne sends one record through h and returns Handle's error.
func logOne(h slog.Handler, msg string, attrs ...slog.Attr) error {
	r := slog.NewRecord(time.Time{}, slog.LevelInfo, msg, 0)
	r.AddAttrs(attrs...)

	return h.Handle(context.Background(), r)
}

// redacting wires a fresh capture behind the decorator and logs one record.
func redacting(t *testing.T, msg string, attrs ...slog.Attr) capturedRecord {
	t.Helper()

	c := newCapture()
	if err := logOne(observability.NewRedactHandler(c.handler()), msg, attrs...); err != nil {
		t.Fatalf("Handle returned %v, want nil", err)
	}

	return c.sole(t)
}

// ---------------------------------------------------------------------------
// TestRedact
// ---------------------------------------------------------------------------

// TestRedact pins R7.1 to R7.6 over observability.NewRedactHandler: the two
// redaction nets, their two distinct output shapes, the recursion that makes the
// coverage total, the fail-closed boundary, and the error propagation.
func TestRedact(t *testing.T) {
	t.Run("R7.1-prefix-match-preserves-prefix-and-original-length", func(t *testing.T) {
		rec := redacting(t, "badge issued", slog.String("credential", oatToken))

		// 108, not 33: the count is the value's, not the replacement's.
		rec.wantText(t, "credential", prefixShape("sk-ant-oat01", realTokenLen))
	})

	t.Run("R7.1-the-marker-is-one-horizontal-ellipsis-not-three-dots", func(t *testing.T) {
		rec := redacting(t, "badge issued", slog.String("credential", oatToken))
		got := rec.value(t, "credential").String()

		if !strings.Contains(got, "\u2026") {
			t.Errorf("%q holds no U+2026; section 7 of 03-tecnologia.md specifies that rune", got)
		}
		if strings.Contains(got, "...") {
			t.Errorf("%q holds three ASCII dots; the marker is one U+2026, not an approximation", got)
		}
	})

	t.Run("R7.1-longest-prefix-wins", func(t *testing.T) {
		rec := redacting(t, "renew",
			slog.String("access", oatToken),
			slog.String("refresh", ortToken),
			slog.String("bare", bareToken),
		)

		rec.wantText(t, "access", prefixShape("sk-ant-oat01", realTokenLen))
		rec.wantText(t, "refresh", prefixShape("sk-ant-ort01", realTokenLen))
		rec.wantText(t, "bare", prefixShape("sk-ant", len(bareToken)))

		// Said again as a negative, because the bug is silent: an oat01 token
		// reported as a bare sk-ant one still looks redacted.
		if got := rec.value(t, "access").String(); strings.HasPrefix(got, "sk-ant"+wantMarker) {
			t.Errorf("%q reports the shortest matching prefix; the longest one wins, or the shape teaches the wrong format", got)
		}
	})

	t.Run("R7.1-a-prefixed-value-is-replaced-whole-not-in-place", func(t *testing.T) {
		// R7.1 says "write ONLY that prefix, a redaction marker, and the count".
		// The tail goes with it, and the count is the whole value's.
		value := oatToken + " (expired)"
		rec := redacting(t, "renew", slog.String("credential", value))

		rec.wantText(t, "credential", prefixShape("sk-ant-oat01", len(value)))
	})

	t.Run("R7.2-key-match-hides-the-prefix", func(t *testing.T) {
		rec := redacting(t, "badge issued", slog.String("accessToken", oatToken))

		rec.wantText(t, "accessToken", keyShape(realTokenLen))

		if strings.Contains(rec.value(t, "accessToken").String(), "sk-ant") {
			t.Error("a key-matched value showed its prefix; its head is as much of the secret as its tail")
		}
	})

	t.Run("R7.2-key-match-is-case-insensitive", func(t *testing.T) {
		for _, key := range []string{"accessToken", "AccessToken", "ACCESSTOKEN", "accesstoken"} {
			t.Run(key, func(t *testing.T) {
				rec := redacting(t, "badge issued", slog.String(key, oatToken))
				rec.wantText(t, key, keyShape(realTokenLen))
			})
		}
	})

	t.Run("R7.2-every-denied-key-is-denied", func(t *testing.T) {
		// The whole denylist of design.md C7, so adding a key to the
		// implementation without adding it here is the only way to shrink it.
		denied := []string{
			"accessToken", "refreshToken", "apiKey", "token",
			"secret", "password", "authorization", "clientSecret",
		}

		for _, key := range denied {
			t.Run(key, func(t *testing.T) {
				rec := redacting(t, "load", slog.String(key, "hunter2"))
				rec.wantText(t, key, keyShape(len("hunter2")))
			})
		}
	})

	t.Run("R7.2-key-match-wins-with-no-credential-prefix-in-sight", func(t *testing.T) {
		rec := redacting(t, "load", slog.String("password", "hunter2"))

		rec.wantText(t, "password", keyShape(7))
	})

	t.Run("R7.2-the-count-is-characters-not-bytes", func(t *testing.T) {
		// "h\u00e9llo" is U+00E9 LATIN SMALL LETTER E WITH ACUTE: five characters
		// and six bytes. The document says chars, so the count is runes.
		rec := redacting(t, "load", slog.String("secret", "h\u00e9llo"))

		rec.wantText(t, "secret", keyShape(5))
	})

	t.Run("R7.3-a-secret-inside-a-group", func(t *testing.T) {
		rec := redacting(t, "switch",
			slog.Group("account",
				slog.String("accessToken", oatToken),
				slog.String("credential", ortToken),
			),
		)

		rec.wantText(t, "account.accessToken", keyShape(realTokenLen))
		rec.wantText(t, "account.credential", prefixShape("sk-ant-ort01", realTokenLen))
	})

	t.Run("R7.3-a-secret-inside-nested-groups", func(t *testing.T) {
		rec := redacting(t, "switch",
			slog.Group("outer", slog.Group("inner", slog.String("credential", oatToken))),
		)

		rec.wantText(t, "outer.inner.credential", prefixShape("sk-ant-oat01", realTokenLen))
	})

	t.Run("R7.3-a-secret-in-WithAttrs", func(t *testing.T) {
		c := newCapture()
		h := observability.NewRedactHandler(c.handler()).
			WithAttrs([]slog.Attr{slog.String("accessToken", oatToken), slog.String("account", "work")})

		if err := logOne(h, "switch"); err != nil {
			t.Fatalf("Handle returned %v, want nil", err)
		}

		rec := c.sole(t)
		rec.wantText(t, "accessToken", keyShape(realTokenLen))
		rec.wantText(t, "account", "work")
	})

	t.Run("R7.3-a-secret-in-WithGroup-WithAttrs-keeps-its-nesting", func(t *testing.T) {
		c := newCapture()
		h := observability.NewRedactHandler(c.handler()).
			WithGroup("session").
			WithAttrs([]slog.Attr{slog.String("accessToken", oatToken)})

		if err := logOne(h, "switch", slog.String("credential", ortToken)); err != nil {
			t.Fatalf("Handle returned %v, want nil", err)
		}

		rec := c.sole(t)
		rec.wantText(t, "session.accessToken", keyShape(realTokenLen))
		rec.wantText(t, "session.credential", prefixShape("sk-ant-ort01", realTokenLen))

		// Ordering: what WithAttrs bound comes before the record's own, the way
		// the undecorated chain would have written it.
		if want := []string{"session.accessToken", "session.credential"}; !slices.Equal(rec.keys(), want) {
			t.Errorf("the downstream handler received %v, want %v; the decorator reordered or re-nested", rec.keys(), want)
		}
	})

	t.Run("R7.3-a-secret-behind-a-LogValuer", func(t *testing.T) {
		rec := redacting(t, "switch", slog.Any("credential", valuerToken(oatToken)))

		rec.wantText(t, "credential", prefixShape("sk-ant-oat01", realTokenLen))
	})

	t.Run("R7.3-a-secret-behind-a-LogValuer-that-resolves-to-a-group", func(t *testing.T) {
		// Value.Resolve stops at the group: its members are the decorator's
		// problem, and a decorator that only resolved would emit the token.
		rec := redacting(t, "switch", slog.Any("account", valuerGroup(oatToken)))

		rec.wantText(t, "account.accessToken", keyShape(realTokenLen))
	})

	t.Run("R7.4-a-secret-interpolated-into-the-message-is-redacted-in-place", func(t *testing.T) {
		rec := redacting(t, "renewing with "+ortToken+" now")

		want := "renewing with " + prefixShape("sk-ant-ort01", realTokenLen) + " now"
		if rec.message != want {
			t.Errorf("message arrived as %q, want %q", rec.message, want)
		}
	})

	t.Run("R7.4-every-secret-in-the-message-is-redacted", func(t *testing.T) {
		rec := redacting(t, oatToken+" then "+ortToken)

		want := prefixShape("sk-ant-oat01", realTokenLen) + " then " + prefixShape("sk-ant-ort01", realTokenLen)
		if rec.message != want {
			t.Errorf("message arrived as %q, want %q", rec.message, want)
		}
	})

	t.Run("R7.4-a-message-with-no-secret-is-untouched", func(t *testing.T) {
		const msg = "renewing account 3 (attempt 2)"

		rec := redacting(t, msg)
		if rec.message != msg {
			t.Errorf("message arrived as %q, want it byte for byte: %q", rec.message, msg)
		}
	})

	t.Run("R7.5-an-uninspectable-type-is-redacted", func(t *testing.T) {
		rec := redacting(t, "load",
			slog.Any("payload", opaquePayload{N: 1}),
			slog.Any("entries", map[string]string{"k": "v"}),
		)

		// fmt renders these "{1}" and "map[k:v]": three and eight characters.
		rec.wantText(t, "payload", keyShape(3))
		rec.wantText(t, "entries", keyShape(8))
	})

	t.Run("R7.5-an-uninspectable-type-never-reaches-the-downstream-handler", func(t *testing.T) {
		// The half that matters: not just "it looks redacted", but "the raw
		// value is gone". A struct that arrived as KindAny would be rendered by
		// the downstream handler from its own fields, whatever this decorator
		// printed.
		rec := redacting(t, "load", slog.Any("payload", opaquePayload{N: 1}))

		if got := rec.value(t, "payload").Kind(); got != slog.KindString {
			t.Errorf("payload arrived as kind %v, want %v; the raw value must not pass through", got, slog.KindString)
		}
	})

	t.Run("R7.5-an-error-is-inspected-rather-than-blanket-redacted", func(t *testing.T) {
		// The other direction of the KindAny boundary. An error's text form is
		// fixed by the language, and slog's own JSON handler already writes an
		// error as that text, so the decorator can substitute it and run the
		// nets over it instead of throwing the diagnostic away.
		rec := redacting(t, "renew",
			slog.Any("clean", errors.New("disk full")),
			slog.Any("dirty", fmt.Errorf("upstream rejected %s", oatToken)),
		)

		rec.wantText(t, "clean", "disk full")
		rec.wantText(t, "dirty", "upstream rejected "+prefixShape("sk-ant-oat01", realTokenLen))
	})

	t.Run("R7.6-ordinary-values-pass-through-unchanged", func(t *testing.T) {
		when := time.Date(2026, 8, 9, 17, 32, 0, 0, time.UTC)

		rec := redacting(t, "poll",
			slog.Int("count", 42),
			slog.Bool("degraded", true),
			slog.Duration("elapsed", 1500*time.Millisecond),
			slog.Float64("ratio", 0.25),
			slog.Uint64("epoch", 7),
			slog.Time("at", when),
			slog.String("note", "renewing account 3"),
			slog.Any("missing", nil),
		)

		for _, want := range []struct {
			key  string
			kind slog.Kind
			text string
		}{
			{"count", slog.KindInt64, "42"},
			{"degraded", slog.KindBool, "true"},
			{"elapsed", slog.KindDuration, "1.5s"},
			{"ratio", slog.KindFloat64, "0.25"},
			{"epoch", slog.KindUint64, "7"},
			{"at", slog.KindTime, when.String()},
			{"note", slog.KindString, "renewing account 3"},
			{"missing", slog.KindAny, "<nil>"},
		} {
			v := rec.value(t, want.key)
			if v.Kind() != want.kind {
				t.Errorf("attribute %q arrived as kind %v, want %v; an ordinary value must not be turned into a redaction",
					want.key, v.Kind(), want.kind)
			}
			if got := v.String(); got != want.text {
				t.Errorf("attribute %q arrived as %q, want %q", want.key, got, want.text)
			}
		}
	})

	t.Run("R7.6-the-zero-attr-survives-so-the-downstream-handler-can-ignore-it", func(t *testing.T) {
		// The slog.Handler contract says an Attr whose key and value are both
		// zero is ignored. Redacting it would give it a value, and the
		// downstream handler would then write a field nobody logged.
		rec := redacting(t, "poll", slog.Attr{})

		v := rec.value(t, "")
		if !v.Equal(slog.Value{}) {
			t.Errorf("the zero Attr arrived as %q (kind %v), want the zero Attr", v.String(), v.Kind())
		}
	})

	t.Run("the-downstream-error-propagates", func(t *testing.T) {
		sentinel := errors.New("the sink is closed")

		c := newCapture()
		c.err = sentinel

		err := logOne(observability.NewRedactHandler(c.handler()), "switch", slog.String("account", "work"))
		if !errors.Is(err, sentinel) {
			t.Errorf("Handle returned %v, want it to carry %v; a discarded write error is an invisible lost log", err, sentinel)
		}
	})

	t.Run("Enabled-delegates", func(t *testing.T) {
		for _, enabled := range []bool{true, false} {
			c := newCapture()
			c.enabled = enabled

			got := observability.NewRedactHandler(c.handler()).Enabled(context.Background(), slog.LevelInfo)
			if got != enabled {
				t.Errorf("Enabled returned %t while the downstream handler answers %t", got, enabled)
			}
		}
	})

	t.Run("the-handler-is-safe-for-concurrent-use", func(t *testing.T) {
		c := newCapture()
		root := observability.NewRedactHandler(c.handler())

		const goroutines, each = 8, 50

		var wg sync.WaitGroup
		for g := range goroutines {
			wg.Add(1)
			go func() {
				defer wg.Done()

				// Deriving handlers concurrently is as much of the surface as
				// logging through them.
				h := root.WithGroup(fmt.Sprintf("worker%d", g)).
					WithAttrs([]slog.Attr{slog.String("accessToken", oatToken)})

				for range each {
					if err := logOne(h, "renewing with "+ortToken, slog.String("credential", oatToken)); err != nil {
						t.Errorf("Handle returned %v, want nil", err)
					}
				}
			}()
		}
		wg.Wait()

		if got := c.count(); got != goroutines*each {
			t.Errorf("the downstream handler saw %d records, want %d", got, goroutines*each)
		}
	})

	t.Run("composed-with-a-JSON-handler", func(t *testing.T) {
		// How sub-task 6.3 will wire it. The decorator must leave one valid JSON
		// object per line and must not have disturbed the group nesting.
		var buf bytes.Buffer

		log := slog.New(observability.NewRedactHandler(slog.NewJSONHandler(&buf, nil))).
			WithGroup("session").
			With(slog.String("accessToken", oatToken))
		log.Info("badge issued for "+ortToken, slog.String("credential", ortToken))

		line := strings.TrimSuffix(buf.String(), "\n")
		if strings.Contains(line, "\n") {
			t.Fatalf("the handler wrote more than one line:\n%s", buf.String())
		}

		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("the line is not one JSON object: %v\n%s", err, line)
		}

		session, ok := event["session"].(map[string]any)
		if !ok {
			t.Fatalf("no nested \"session\" object in %s; the decorator flattened the group", line)
		}
		if got, want := session["accessToken"], keyShape(realTokenLen); got != want {
			t.Errorf("session.accessToken is %v, want %q", got, want)
		}
		if got, want := session["credential"], prefixShape("sk-ant-ort01", realTokenLen); got != want {
			t.Errorf("session.credential is %v, want %q", got, want)
		}
		if got, want := event["msg"], "badge issued for "+prefixShape("sk-ant-ort01", realTokenLen); got != want {
			t.Errorf("msg is %v, want %q", got, want)
		}

		// The claim that actually matters, made over the raw bytes: no body of
		// either token survived anywhere in the line.
		for _, body := range []string{
			strings.Repeat("A", realTokenLen-len(oatPrefix)),
			strings.Repeat("B", realTokenLen-len(ortPrefix)),
		} {
			if strings.Contains(line, body) {
				t.Errorf("the written line still holds a token body:\n%s", line)
			}
		}
	})
}
