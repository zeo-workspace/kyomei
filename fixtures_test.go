package kyomei_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// What the credential templates are, and why they hold no token
// ---------------------------------------------------------------------------
//
// testdata/credentials/*.template.json is the shape of ~/.claude/.credentials.json
// with every secret replaced by a {{PLACEHOLDER}}. The shape is the point: seven
// mcpOAuth entries beside the account block, one scope field several kilobytes
// long, three entries registered but not yet authorized. I-1 -- never replace
// .credentials.json wholesale -- is only testable against a fixture that wide,
// because whole-file replacement looks harmless when the file has one server in
// it.
//
// They hold placeholders rather than tokens because R6.5 asks for zero
// secret-scan findings over the whole tree, testdata/ included, and
// .gitleaks.toml deliberately grants that directory no exception
// (TestGatesSecretScanConfigCarriesNoTestdataException pins the absence). A
// committed 108-character token would set R6.5 against format realism; a
// placeholder satisfies both, and sub-task 5.2 renders the real widths at test
// time into a *.materialized.json that .gitignore already refuses to track.
//
// This file uses moduleRoot from gates_test.go: same package, same meaning of
// "the module root", and duplicating it would be two definitions of one idea.

const (
	// templateGlob is where the fixtures live, relative to the module root. It
	// is a glob and not a list on purpose: a third template added later is
	// checked without anyone remembering to register it. The per-template
	// authorization split still has to be declared in templateContract below,
	// so "added later" cannot mean "added unchecked".
	templateGlob = "testdata/credentials/*.template.json"

	// templateReadmeRelPath is the placeholder contract. Every {{PLACEHOLDER}}
	// a template uses must appear in it verbatim; an undocumented placeholder
	// is one the materialiser has no reason to know about.
	templateReadmeRelPath = "testdata/README.md"

	// templateMCPServerCount is how many mcpOAuth entries every template
	// carries (R6.4). Seven is this machine's real count, and it is the number
	// that makes I-1's damage visible.
	templateMCPServerCount = 7

	// templateAccountScopeCount is the length of claudeAiOauth.scopes on the
	// real file.
	templateAccountScopeCount = 5
)

// templateContract declares, per template, how many of its seven mcpOAuth
// entries are authorized. Two templates exist because R6.4 and the real file
// disagree, and both readings deserve a fixture:
//
//	uniform  -- seven authorized entries, seven non-empty refresh tokens. This
//	            is R6.4 read literally, and it is the deterministic fixture.
//	mixed    -- the 4/3 split this machine actually has. A validator trained
//	            only on the uniform case would reject the real file, which is
//	            exactly the class of bug this story exists to prevent.
//
// A template that matches templateGlob but is absent from this table fails:
// without a declared split, assertion "the 4/3 split holds" would silently not
// apply to it.
var templateContract = []struct {
	name       string
	authorized int
	why        string
}{
	{
		name:       "uniform-seven-authorized.template.json",
		authorized: templateMCPServerCount,
		why:        "R6.4 read literally -- all seven entries carry a non-empty refresh token",
	},
	{
		name:       "mixed-four-authorized-three-registered.template.json",
		authorized: 4,
		why:        "the split measured on this machine -- four authorized, three registered but not authorized",
	},
}

// templateCredentialPrefixes are the openings a real Anthropic credential
// starts with. The scan is over the raw bytes rather than the parsed values, so
// a prefix hiding in a key, a URL or a comment-shaped string is caught too.
var templateCredentialPrefixes = []string{"sk-ant-oat01-", "sk-ant-ort01-", "sk-ant-"}

// templatePlaceholderRe is the whole of a placeholder value: {{UPPER_SNAKE}}.
// Anchored, because "contains a placeholder" would accept a real token with a
// placeholder glued on the end.
var templatePlaceholderRe = regexp.MustCompile(`^\{\{[A-Z][A-Z0-9_]*\}\}$`)

// templatePlaceholderScanRe finds every {{...}} in a file, well-formed or not,
// so a typo like {{access_token}} is reported instead of ignored.
var templatePlaceholderScanRe = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// templateTopLevelKeys is the complete top level of the real file. Three keys,
// not the two the prose usually mentions: organizationUuid is real and a
// wholesale rewrite drops it like everything else.
var templateTopLevelKeys = []string{"claudeAiOauth", "mcpOAuth", "organizationUuid"}

// templateAccountFields is the complete claudeAiOauth block. Every field of it
// was measured, so the assertion can be set equality rather than "at least
// these".
var templateAccountFields = []string{
	"accessToken", "expiresAt", "rateLimitTier", "refreshToken",
	"refreshTokenExpiresAt", "scopes", "subscriptionType",
}

// templateEntryAlwaysFields are the mcpOAuth fields every entry carries,
// authorized or not.
var templateEntryAlwaysFields = []string{
	"accessToken", "clientId", "discoveryState", "redirectUri", "serverName", "serverUrl",
}

// templateEntryAuthorizedFields appear only on an authorized entry. On an
// entry that was registered but never authorized they are ABSENT, not empty --
// which is what keeps a healthy unauthorized entry distinguishable from I-1's
// partial damage ("key present, value empty").
var templateEntryAuthorizedFields = []string{"expiresAt", "refreshToken", "scope"}

// templateEntryOptionalFields may appear on any entry. clientSecret belongs to
// a confidential client and most servers have none.
var templateEntryOptionalFields = []string{"clientSecret"}

// templateEntryKnownFields is the union of the three groups above: every field
// an mcpOAuth entry is allowed to carry. Anything outside it was invented, and
// an invented field teaches a consumer to expect something the real file will
// not hand it.
var templateEntryKnownFields = templateFieldSet(
	templateEntryAlwaysFields,
	templateEntryAuthorizedFields,
	templateEntryOptionalFields,
)

// templateFieldSet collects field-name groups into a lookup set.
func templateFieldSet(groups ...[]string) map[string]bool {
	set := make(map[string]bool)
	for _, group := range groups {
		for _, field := range group {
			set[field] = true
		}
	}

	return set
}

// TestTemplates pins R6.4 and R6.5 over the committed credential fixtures:
// every template parses, carries exactly seven mcpOAuth entries, holds
// placeholders instead of tokens, and contains nothing a secret scanner would
// have to be told to excuse.
func TestTemplates(t *testing.T) {
	root := moduleRoot(t)

	paths, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(templateGlob)))
	if err != nil {
		t.Fatalf("globbing %s failed: %v", templateGlob, err)
	}

	// A glob that matches nothing would make every assertion below pass over an
	// empty set. That is the failure mode this check exists for: a green test
	// run proving only that no fixture exists.
	if len(paths) == 0 {
		t.Fatalf("no file matches %s: the credential fixtures are missing, and with none present "+
			"every assertion in this test passes vacuously", templateGlob)
	}

	readme := templateReadme(t, root)

	found := make(map[string]bool, len(paths))
	for _, path := range paths {
		name := filepath.Base(path)
		found[name] = true

		t.Run(name, func(t *testing.T) {
			templateCheckFile(t, name, path, readme)
		})
	}

	for _, want := range templateContract {
		if !found[want.name] {
			t.Errorf("testdata/credentials/%s is missing, and it is not interchangeable with the other template: %s",
				want.name, want.why)
		}
	}
}

// templateReadme reads the placeholder contract, and holds it to the same
// no-credentials rule as the fixtures it documents.
func templateReadme(t *testing.T, root string) string {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(templateReadmeRelPath))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the placeholder contract %s is missing: %v", templateReadmeRelPath, err)
	}

	templateRejectCredentialPrefix(t, templateReadmeRelPath, raw)

	return string(raw)
}

// templateCheckFile runs every per-template assertion.
func templateCheckFile(t *testing.T, name, path, readme string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s failed: %v", name, err)
	}

	templateRejectCredentialPrefix(t, name, raw)

	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("%s does not parse as JSON: %v", name, err)
	}

	templateCheckTopLevel(t, name, top)
	templateCheckAccount(t, name, top)
	templateCheckMCP(t, name, top)
	templateCheckPlaceholdersDocumented(t, name, raw, readme)
}

// templateRejectCredentialPrefix fails if the raw bytes contain the opening of
// a real credential. The match is reported by prefix and offset, never by
// value: a gate that echoes what it found makes its own log the second copy of
// the leak (I-9).
func templateRejectCredentialPrefix(t *testing.T, name string, raw []byte) {
	t.Helper()

	for _, prefix := range templateCredentialPrefixes {
		if at := bytes.Index(raw, []byte(prefix)); at >= 0 {
			t.Errorf("%s contains the credential prefix %q at byte %d. testdata/ has no secret-scan "+
				"exception, by design, so anything token-shaped here fails the gate", name, prefix, at)
		}
	}
}

// templateCheckTopLevel pins the three top-level keys, exactly.
func templateCheckTopLevel(t *testing.T, name string, top map[string]json.RawMessage) {
	t.Helper()

	templateRequireKeySet(t, name, top, templateTopLevelKeys)

	if uuid, ok := templateStringField(t, name, top, "organizationUuid"); ok {
		templateRequirePlaceholder(t, name+".organizationUuid", uuid)
	}
}

// templateCheckAccount pins the claudeAiOauth block: two placeholder tokens,
// two numeric timestamps, five scopes, and two plain descriptive strings.
func templateCheckAccount(t *testing.T, name string, top map[string]json.RawMessage) {
	t.Helper()

	label := name + ".claudeAiOauth"
	acct := templateObjectField(t, label, top, "claudeAiOauth")

	templateRequireKeySet(t, label, acct, templateAccountFields)

	for _, field := range []string{"accessToken", "refreshToken"} {
		if value, ok := templateStringField(t, label, acct, field); ok {
			templateRequirePlaceholder(t, label+"."+field, value)
		}
	}

	// Timestamps stay numbers. Quoting one is a shape change the parser under
	// test would silently have to absorb.
	for _, field := range []string{"expiresAt", "refreshTokenExpiresAt"} {
		templateRequireNumberField(t, label, acct, field)
	}

	var scopes []json.RawMessage
	if raw, ok := acct["scopes"]; ok {
		if err := json.Unmarshal(raw, &scopes); err != nil {
			t.Errorf("%s.scopes is not a JSON array: %v", label, err)
		} else if len(scopes) != templateAccountScopeCount {
			t.Errorf("%s.scopes has %d elements, want %d", label, len(scopes), templateAccountScopeCount)
		}
	}

	for _, field := range []string{"subscriptionType", "rateLimitTier"} {
		if value, ok := templateStringField(t, label, acct, field); ok && value == "" {
			t.Errorf("%s.%s is empty; the real file always carries a value", label, field)
		}
	}
}

// templateCheckMCP pins the mcpOAuth block: exactly seven entries, and the
// authorization split this template declared in templateContract. Asserting the
// split explicitly is what stops a later edit from quietly uniformising the
// mixed template -- the shape that would then go untested is the real file's.
func templateCheckMCP(t *testing.T, name string, top map[string]json.RawMessage) {
	t.Helper()

	label := name + ".mcpOAuth"

	// The declared split is fetched first, so a template that matched the glob
	// without declaring one says exactly that instead of failing on whatever
	// field it happens to differ in.
	want := templateWantAuthorized(t, name)

	mcp := templateObjectField(t, label, top, "mcpOAuth")

	if len(mcp) != templateMCPServerCount {
		t.Fatalf("%s has %d server entries, want %d (R6.4): fewer than seven is the width at which "+
			"whole-file replacement stops looking like damage", label, len(mcp), templateMCPServerCount)
	}

	keys := make([]string, 0, len(mcp))
	for key := range mcp {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	authorized, withRefresh := 0, 0
	for _, key := range keys {
		entryLabel := label + "[" + key + "]"
		entry := templateObject(t, entryLabel, mcp[key])

		isAuthorized, hasRefresh := templateCheckEntry(t, entryLabel, entry)
		if isAuthorized {
			authorized++
		}
		if hasRefresh {
			withRefresh++
		}
	}

	if authorized != want {
		t.Errorf("%s has %d authorized entries and %d registered-but-unauthorized, want %d and %d",
			label, authorized, len(mcp)-authorized, want, templateMCPServerCount-want)
	}

	// Counted separately from authorized on purpose. R6.4 is about the refresh
	// token specifically, and an entry with an access token but no refresh
	// token is the exact state I-2 warns produces a credential nobody can renew.
	if withRefresh != want {
		t.Errorf("%s has %d entries with a non-empty refresh token, want %d (R6.4)",
			label, withRefresh, want)
	}
}

// templateCheckEntry pins one mcpOAuth entry and reports whether it is
// authorized and whether it carries a non-empty refresh token.
//
// The asymmetry between the two states is the whole reason the mixed template
// exists. An authorized entry carries accessToken, refreshToken, expiresAt and
// scope. An entry that was registered but never authorized carries an EMPTY
// accessToken and does not carry the other three at all. That absence is what
// separates a healthy unauthorized server from I-1's partial damage, where a
// key survives with its value emptied.
func templateCheckEntry(t *testing.T, label string, entry map[string]json.RawMessage) (authorized, hasRefresh bool) {
	t.Helper()

	for field := range entry {
		if !templateEntryKnownFields[field] {
			t.Errorf("%s carries the field %q, which was not observed on the real file; an invented "+
				"field teaches a consumer to expect something that will not be there", label, field)
		}
	}

	for _, field := range templateEntryAlwaysFields {
		if _, ok := entry[field]; !ok {
			t.Errorf("%s has no %q field; every entry on the real file carries it", label, field)
		}
	}

	for _, field := range []string{"serverName", "serverUrl", "clientId", "redirectUri"} {
		if value, ok := templateStringField(t, label, entry, field); ok && value == "" {
			t.Errorf("%s.%s is empty", label, field)
		}
	}

	// discoveryState is an object on the real file. Mirroring it as a string
	// would hand a consumer a type it will not meet.
	if _, present := entry["discoveryState"]; present {
		if state := templateObjectField(t, label+".discoveryState", entry, "discoveryState"); len(state) == 0 {
			t.Errorf("%s.discoveryState is an empty object; the real one carries fields", label)
		}
	}

	if secret, ok := templateStringField(t, label, entry, "clientSecret"); ok {
		templateRequirePlaceholder(t, label+".clientSecret", secret)
	}

	access, _ := templateStringField(t, label, entry, "accessToken")
	authorized = access != ""

	if !authorized {
		for _, field := range templateEntryAuthorizedFields {
			if _, ok := entry[field]; ok {
				t.Errorf("%s has an empty accessToken but still carries %q. On the real file an "+
					"unauthorized entry omits it entirely, and that absence is what distinguishes a "+
					"healthy unauthorized server from I-1 partial damage", label, field)
			}
		}
		return authorized, false
	}

	templateRequirePlaceholder(t, label+".accessToken", access)

	for _, field := range templateEntryAuthorizedFields {
		if _, ok := entry[field]; !ok {
			t.Errorf("%s has a non-empty accessToken but no %q. An entry with an access token and no "+
				"refresh token is the state I-2 warns about: nothing can renew it", label, field)
		}
	}

	if refresh, ok := templateStringField(t, label, entry, "refreshToken"); ok {
		if refresh == "" {
			t.Errorf("%s.refreshToken is empty, want a non-empty placeholder (R6.4)", label)
		} else {
			templateRequirePlaceholder(t, label+".refreshToken", refresh)
			hasRefresh = true
		}
	}

	templateRequireNumberField(t, label, entry, "expiresAt")

	if scope, ok := templateStringField(t, label, entry, "scope"); ok && scope == "" {
		t.Errorf("%s.scope is empty on an authorized entry", label)
	}

	return authorized, hasRefresh
}

// templateCheckPlaceholdersDocumented ties the fixtures to their contract:
// every {{PLACEHOLDER}} a template uses appears verbatim in testdata/README.md.
func templateCheckPlaceholdersDocumented(t *testing.T, name string, raw []byte, readme string) {
	t.Helper()

	seen := make(map[string]bool)
	for _, found := range templatePlaceholderScanRe.FindAllString(string(raw), -1) {
		if seen[found] {
			continue
		}
		seen[found] = true

		if !templatePlaceholderRe.MatchString(found) {
			t.Errorf("%s uses %s, which is not the {{UPPER_SNAKE}} placeholder shape the contract defines",
				name, found)
			continue
		}

		if !strings.Contains(readme, found) {
			t.Errorf("%s uses the placeholder %s but %s never names it; a placeholder nobody wrote down "+
				"is one the materialiser has no reason to fill", name, found, templateReadmeRelPath)
		}
	}

	if len(seen) == 0 {
		t.Errorf("%s contains no placeholder at all, so either it holds literals or it holds nothing "+
			"a materialiser could substitute", name)
	}
}

// templateWantAuthorized returns the declared authorization split, and fails
// when a template matched the glob without declaring one.
func templateWantAuthorized(t *testing.T, name string) int {
	t.Helper()

	for _, want := range templateContract {
		if want.name == name {
			return want.authorized
		}
	}

	t.Fatalf("%s matches %s but declares no expected authorization split; add it to templateContract, "+
		"or the split assertions silently do not apply to it", name, templateGlob)

	return 0
}

// ---------------------------------------------------------------------------
// Typed accessors
// ---------------------------------------------------------------------------
//
// None of these reports a MISSING field, and none of them calls Fatal. Both
// choices are deliberate:
//
//   - Absence is asserted in exactly one place per block (a key-set comparison,
//     or templateEntryAlwaysFields), so an accessor reporting it too would print
//     the same problem twice and make the real list of problems harder to read.
//   - A Fatal here would abort the subtest at the first bad field, and the
//     assertion most worth reaching -- the authorization split -- runs last. A
//     mixed template quietly uniformised would then fail with a message about
//     some other field instead of the one that says what happened.

// templateRequireKeySet fails when an object's key set is not exactly want.
func templateRequireKeySet(t *testing.T, label string, obj map[string]json.RawMessage, want []string) {
	t.Helper()

	got := make([]string, 0, len(obj))
	for key := range obj {
		got = append(got, key)
	}
	sort.Strings(got)

	sorted := append([]string(nil), want...)
	sort.Strings(sorted)

	if strings.Join(got, ",") != strings.Join(sorted, ",") {
		t.Errorf("%s keys are %v, want exactly %v", label, got, sorted)
	}
}

// templateObjectField decodes a present field as a JSON object, or returns nil.
// A nil map reads as an empty one, so callers need no special case.
func templateObjectField(t *testing.T, label string, obj map[string]json.RawMessage, field string) map[string]json.RawMessage {
	t.Helper()

	raw, ok := obj[field]
	if !ok {
		return nil
	}

	return templateObject(t, label, raw)
}

// templateObject decodes raw as a JSON object, or returns nil.
func templateObject(t *testing.T, label string, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Errorf("%s is not a JSON object: %v", label, err)
		return nil
	}

	return obj
}

// templateStringField decodes a present field as a JSON string. The second
// result is false when the field is absent or is not a string.
func templateStringField(t *testing.T, label string, obj map[string]json.RawMessage, field string) (string, bool) {
	t.Helper()

	raw, ok := obj[field]
	if !ok {
		return "", false
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Errorf("%s.%s is not a JSON string: %v", label, field, err)
		return "", false
	}

	return value, true
}

// templateRequireNumberField fails when a present field is not a JSON number.
func templateRequireNumberField(t *testing.T, label string, obj map[string]json.RawMessage, field string) {
	t.Helper()

	raw, ok := obj[field]
	if !ok {
		return
	}

	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		t.Errorf("%s.%s is not a JSON number: %v", label, field, err)
	}
}

// templateRequirePlaceholder fails when a value is anything other than a
// {{PLACEHOLDER}}.
//
// The offending value is never printed. If the assertion fires because someone
// pasted a real token, printing it would copy the leak into the test log, which
// is precisely the output that gets pasted into an issue (I-9).
func templateRequirePlaceholder(t *testing.T, label, value string) {
	t.Helper()

	if !templatePlaceholderRe.MatchString(value) {
		t.Errorf("%s holds a %d-character literal, want a {{PLACEHOLDER}} (the value is withheld on "+
			"purpose: I-9). A literal here is either a fake that teaches the wrong format or a real "+
			"credential that fails the secret scan", label, len(value))
	}
}

// ---------------------------------------------------------------------------
// TestMaterialise -- rendering a template into the observed widths (R6.1-R6.4)
// ---------------------------------------------------------------------------
//
// The materialiser turns a committed template into the file a validator will
// actually meet: the same shape, but with every {{PLACEHOLDER}} replaced by a
// value of the width and opening a real credential has. It exists because
// those two properties cannot be committed together -- a 108-character
// high-entropy string under testdata/ is exactly what a secret scanner is
// built to find (R6.5) -- so the width is applied at test time and never
// written down.
//
// NOTHING HERE WRITES A FILE. The materialiser is a pure
// (template bytes, seed) -> (bytes, error) function: it opens nothing, creates
// nothing, and has no init(). That is hazard control, not tidiness. Stage 5 of
// the gate runs `gitleaks detect --no-git`, which walks the working tree as
// ordinary files and honours neither .gitignore nor .semgrepignore, so one
// materialised file left under testdata/ would fail the gate for everybody
// until somebody deleted it. .gitignore listing
// testdata/**/*.materialized.json stops the commit; it does not stop the scan.
// materialiseCheckTestdataClean asserts the directory is still token-free
// after every render in this test.
//
// The widths asserted below are written as literals on purpose. They are the
// measurement recorded in testdata/README.md, and stating them a second time
// here -- independently of the materialiser's own table -- is what keeps this
// test an assertion about the observed file rather than a restatement of the
// implementation's opinion of it.

const (
	// materialiseSeed is the fixed seed every assertion renders from. Fixed and
	// written down, because R6.3 is "two runs are byte-identical" and a seed
	// taken from the clock, the environment or an auto-seeded RNG cannot be.
	materialiseSeed = "kyomei-fixture-seed-v1"

	// materialiseSeedOther exists only to prove the seed is actually consulted.
	// Without it, a materialiser that ignored its seed entirely would satisfy
	// R6.3 perfectly.
	materialiseSeedOther = "kyomei-fixture-seed-v2"

	materialiseUniformName = "uniform-seven-authorized.template.json"
	materialiseMixedName   = "mixed-four-authorized-three-registered.template.json"

	// materialiseRepeats is how many times the determinism check renders. More
	// than two, because the failure it guards against -- iterating a Go map to
	// build output, whose order is deliberately randomised per run -- can agree
	// with itself twice by luck.
	materialiseRepeats = 8

	// The measured widths, from testdata/README.md.
	materialiseWantAccountWidth = 108
	materialiseWantMCPWidth     = 82
	materialiseWantSecretWidth  = 40
	materialiseWantUUIDWidth    = 36
)

// The two openings a real Anthropic credential starts with. Repeated from
// templateCredentialPrefixes, which is a list to scan FOR; these two are the
// specific ones the materialiser must reproduce, and which is which matters.
const (
	materialiseWantAccessPrefix  = "sk-ant-oat01-"
	materialiseWantRefreshPrefix = "sk-ant-ort01-"
)

// materialiseWantUUIDRe is the RFC 4122 version-4 text shape: 36 characters,
// lowercase hex, the version nibble pinned to 4 and the variant nibble to
// 8/9/a/b. Anchored, so a 36-character string that merely contains a UUID
// fails.
var materialiseWantUUIDRe = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestMaterialise pins R6.1 through R6.4 over the materialiser: the account
// tokens come out at the measured width behind the measured prefix, the MCP
// tokens come out at their own (different, and smaller) width, the same seed
// renders byte-identically, both templates keep their authorization split, and
// a placeholder nobody defined is an error rather than raw {{...}} text left
// in the output.
func TestMaterialise(t *testing.T) {
	root := moduleRoot(t)

	uniform := materialiseReadTemplate(t, root, materialiseUniformName)
	mixed := materialiseReadTemplate(t, root, materialiseMixedName)

	t.Run("account tokens", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		label := materialiseUniformName + ".claudeAiOauth"
		acct := templateObjectField(t, label, top, "claudeAiOauth")

		// R6.1 and R6.2. The two prefixes are checked separately because they
		// differ by three characters (oat/ort) and swapping them produces a
		// file that passes every length assertion and still teaches a validator
		// that an access token opens like a refresh token.
		materialiseCheckToken(t, label+".accessToken", acct, "accessToken",
			materialiseWantAccountWidth, materialiseWantAccessPrefix)
		materialiseCheckToken(t, label+".refreshToken", acct, "refreshToken",
			materialiseWantAccountWidth, materialiseWantRefreshPrefix)
	})

	t.Run("organization uuid", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		uuid, ok := templateStringField(t, materialiseUniformName, top, "organizationUuid")
		if !ok {
			t.Fatalf("%s has no organizationUuid after materialisation", materialiseUniformName)
		}

		if len(uuid) != materialiseWantUUIDWidth {
			t.Errorf("organizationUuid is %d characters, want %d", len(uuid), materialiseWantUUIDWidth)
		}

		if !materialiseWantUUIDRe.MatchString(uuid) {
			t.Errorf("organizationUuid %q is not the RFC 4122 version-4 text shape; a consumer that "+
				"parses it as a UUID would reject the fixture", uuid)
		}
	})

	t.Run("mcp tokens are narrower than the account tokens", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		keys, entries := materialiseMCPEntries(t, materialiseUniformName, top)
		for _, key := range keys {
			label := materialiseUniformName + ".mcpOAuth[" + key + "]"

			// 82, not 108. Rendering every token at one width is the exact error
			// this fixture exists to catch: it looks right and teaches a
			// validator a length rule the real file breaks.
			materialiseCheckToken(t, label+".accessToken", entries[key], "accessToken",
				materialiseWantMCPWidth, "")
			materialiseCheckToken(t, label+".refreshToken", entries[key], "refreshToken",
				materialiseWantMCPWidth, "")
		}
	})

	t.Run("mcp tokens carry no anthropic prefix", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		keys, entries := materialiseMCPEntries(t, materialiseUniformName, top)
		for _, key := range keys {
			for _, field := range []string{"accessToken", "refreshToken"} {
				value, ok := templateStringField(t, key, entries[key], field)
				if !ok {
					continue
				}

				// An MCP token is issued by a third-party server, not by
				// Anthropic. Giving it an Anthropic opening would teach a Stage
				// 0 validator a rule the real file has never satisfied.
				for _, prefix := range templateCredentialPrefixes {
					if strings.HasPrefix(value, prefix) {
						t.Errorf("mcpOAuth[%s].%s opens with %q, which no third-party MCP token does",
							key, field, prefix)
					}
				}
			}
		}
	})

	t.Run("client secret", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		_, entries := materialiseMCPEntries(t, materialiseUniformName, top)

		entry, ok := entries["example-registry-2"]
		if !ok {
			t.Fatalf("example-registry-2 is missing; it is the only entry carrying a clientSecret")
		}

		materialiseCheckToken(t, "example-registry-2.clientSecret", entry, "clientSecret",
			materialiseWantSecretWidth, "")
	})

	t.Run("the same seed renders byte-identically", func(t *testing.T) {
		// R6.3, over both templates: the mixed one exercises the branch where
		// only some placeholders are present, and a substitution set built by
		// iterating a map would come out shuffled there too.
		for _, tc := range []struct {
			name     string
			template []byte
		}{
			{materialiseUniformName, uniform},
			{materialiseMixedName, mixed},
		} {
			first, err := materialise(tc.template, materialiseSeed)
			if err != nil {
				t.Fatalf("materialising %s failed: %v", tc.name, err)
			}

			for run := 2; run <= materialiseRepeats; run++ {
				again, err := materialise(tc.template, materialiseSeed)
				if err != nil {
					t.Fatalf("materialising %s on run %d failed: %v", tc.name, run, err)
				}

				if !bytes.Equal(first, again) {
					t.Fatalf("materialising %s from seed %q gave %d bytes on run 1 and a different "+
						"result on run %d (R6.3). A generator that is not reproducible cannot be "+
						"used to compare two runs of anything",
						tc.name, materialiseSeed, len(first), run)
				}
			}
		}
	})

	t.Run("a different seed renders differently", func(t *testing.T) {
		first, err := materialise(uniform, materialiseSeed)
		if err != nil {
			t.Fatalf("materialising with seed %q failed: %v", materialiseSeed, err)
		}

		other, err := materialise(uniform, materialiseSeedOther)
		if err != nil {
			t.Fatalf("materialising with seed %q failed: %v", materialiseSeedOther, err)
		}

		if bytes.Equal(first, other) {
			t.Errorf("two different seeds rendered identical output, so the seed is not consulted; " +
				"R6.3 would then be satisfied by a materialiser that emits one constant file")
		}
	})

	t.Run("distinct placeholders get distinct values", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		// One value per placeholder the uniform template carries: two account
		// tokens, the uuid, seven MCP access tokens, seven MCP refresh tokens
		// and one client secret.
		const wantDistinct = 18

		seen := make(map[string]string, wantDistinct)
		count := 0

		record := func(where, value string) {
			count++
			if value == "" {
				t.Errorf("%s materialised to the empty string", where)
				return
			}
			if first, dup := seen[value]; dup {
				t.Errorf("%s and %s materialised to the SAME value. A materialiser that emits one "+
					"token everywhere is deterministic and useless: it hides which entry a bug "+
					"clobbered", first, where)
				return
			}
			seen[value] = where
		}

		acctLabel := "claudeAiOauth"
		acct := templateObjectField(t, acctLabel, top, "claudeAiOauth")
		for _, field := range []string{"accessToken", "refreshToken"} {
			if value, ok := templateStringField(t, acctLabel, acct, field); ok {
				record(acctLabel+"."+field, value)
			}
		}

		if uuid, ok := templateStringField(t, "top", top, "organizationUuid"); ok {
			record("organizationUuid", uuid)
		}

		keys, entries := materialiseMCPEntries(t, materialiseUniformName, top)
		for _, key := range keys {
			for _, field := range []string{"accessToken", "refreshToken", "clientSecret"} {
				if value, ok := templateStringField(t, key, entries[key], field); ok {
					record("mcpOAuth["+key+"]."+field, value)
				}
			}
		}

		if count != wantDistinct {
			t.Errorf("collected %d materialised values, want %d; the uniform template's placeholder "+
				"set changed and this assertion no longer covers all of it", count, wantDistinct)
		}
	})

	t.Run("no placeholder survives", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			template []byte
		}{
			{materialiseUniformName, uniform},
			{materialiseMixedName, mixed},
		} {
			out, _ := materialiseRender(t, tc.name, tc.template, materialiseSeed)

			if left := templatePlaceholderScanRe.FindAllString(string(out), -1); len(left) > 0 {
				t.Errorf("%s still holds %d placeholder(s) after materialisation, first %s. Raw "+
					"{{...}} text in the output would make a format assertion pass against a string "+
					"that is not a token", tc.name, len(left), left[0])
			}
		}
	})

	t.Run("uniform: seven entries with a refresh token", func(t *testing.T) {
		// R6.4 read literally. Counted after materialisation, not before,
		// because "the placeholder was there" and "a token came out" are
		// different claims.
		_, top := materialiseRender(t, materialiseUniformName, uniform, materialiseSeed)

		keys, entries := materialiseMCPEntries(t, materialiseUniformName, top)
		if len(keys) != templateMCPServerCount {
			t.Fatalf("materialised %s has %d mcpOAuth entries, want %d (R6.4)",
				materialiseUniformName, len(keys), templateMCPServerCount)
		}

		withRefresh := 0
		for _, key := range keys {
			refresh, ok := templateStringField(t, key, entries[key], "refreshToken")
			if !ok {
				t.Errorf("mcpOAuth[%s] has no refreshToken after materialisation (R6.4)", key)
				continue
			}
			if refresh == "" {
				t.Errorf("mcpOAuth[%s].refreshToken is empty after materialisation (R6.4)", key)
				continue
			}
			withRefresh++
		}

		if withRefresh != templateMCPServerCount {
			t.Errorf("%d of %d materialised entries carry a non-empty refresh token, want all of them (R6.4)",
				withRefresh, templateMCPServerCount)
		}
	})

	t.Run("mixed: the four/three split survives", func(t *testing.T) {
		_, top := materialiseRender(t, materialiseMixedName, mixed, materialiseSeed)

		wantAuthorized := templateWantAuthorized(t, materialiseMixedName)

		keys, entries := materialiseMCPEntries(t, materialiseMixedName, top)
		if len(keys) != templateMCPServerCount {
			t.Fatalf("materialised %s has %d mcpOAuth entries, want %d",
				materialiseMixedName, len(keys), templateMCPServerCount)
		}

		authorized := 0
		for _, key := range keys {
			entry := entries[key]

			access, ok := templateStringField(t, key, entry, "accessToken")
			if !ok {
				t.Errorf("mcpOAuth[%s] lost its accessToken during materialisation", key)
				continue
			}

			if access == "" {
				// A registered-but-unauthorized entry. It must come out of the
				// materialiser exactly as it went in: an empty accessToken and
				// no refreshToken, expiresAt or scope AT ALL. A materialiser
				// that helpfully fills these in has destroyed the only fixture
				// that carries this machine's real shape, and a validator
				// trained on the result would call the real file damaged.
				for _, field := range templateEntryAuthorizedFields {
					if _, present := entry[field]; present {
						t.Errorf("mcpOAuth[%s] has an empty accessToken but materialisation gave it a "+
							"%q field. On the real file an unauthorized entry omits it entirely, and "+
							"that absence is what separates a healthy unauthorized server from I-1 "+
							"partial damage", key, field)
					}
				}
				continue
			}

			authorized++

			materialiseCheckToken(t, "mcpOAuth["+key+"].accessToken", entry, "accessToken",
				materialiseWantMCPWidth, "")
			materialiseCheckToken(t, "mcpOAuth["+key+"].refreshToken", entry, "refreshToken",
				materialiseWantMCPWidth, "")
		}

		if authorized != wantAuthorized {
			t.Errorf("materialised %s has %d authorized entries and %d registered-but-unauthorized, "+
				"want %d and %d: materialisation changed the split the fixture exists to preserve",
				materialiseMixedName, authorized, len(keys)-authorized,
				wantAuthorized, templateMCPServerCount-wantAuthorized)
		}
	})

	t.Run("an unknown placeholder is an error", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			template string
			offender string
		}{
			{
				name:     "only an unknown placeholder",
				template: `{"a":"{{NOT_A_REAL_PLACEHOLDER}}"}`,
				offender: "NOT_A_REAL_PLACEHOLDER",
			},
			{
				// The all-or-nothing case: one placeholder the materialiser
				// knows, one it does not. Substituting the first and returning
				// is the failure mode that leaves raw {{...}} in a file that
				// otherwise looks rendered.
				name:     "a known placeholder beside an unknown one",
				template: `{"a":"{{ACCESS_TOKEN}}","b":"{{NOT_A_REAL_PLACEHOLDER}}"}`,
				offender: "NOT_A_REAL_PLACEHOLDER",
			},
		} {
			out, err := materialise([]byte(tc.template), materialiseSeed)

			if err == nil {
				t.Errorf("%s: materialising a template with no substitution for {{%s}} returned no "+
					"error; the raw {{...}} text would then reach a format assertion and pass it",
					tc.name, tc.offender)
				continue
			}

			if !strings.Contains(err.Error(), tc.offender) {
				t.Errorf("%s: the error does not name the offending placeholder %s: %v",
					tc.name, tc.offender, err)
			}

			if len(out) != 0 {
				t.Errorf("%s: the materialiser returned %d bytes alongside its error; on failure it "+
					"must return nothing, so no caller can use a half-rendered template",
					tc.name, len(out))
			}

			if bytes.Contains(out, []byte("{{")) {
				t.Errorf("%s: the materialiser emitted raw {{...}} text", tc.name)
			}
		}
	})

	t.Run("a placeholder with no substitution is an error", func(t *testing.T) {
		subs := materialiseAllValues(t, materialiseSeed)
		delete(subs, "ACCESS_TOKEN")

		out, err := materialiseUsing(uniform, subs)
		if err == nil {
			t.Fatalf("dropping the ACCESS_TOKEN substitution rendered without error")
		}

		if !strings.Contains(err.Error(), "ACCESS_TOKEN") {
			t.Errorf("the error does not name the placeholder left without a substitution: %v", err)
		}

		if len(out) != 0 {
			t.Errorf("the materialiser returned %d bytes alongside its error", len(out))
		}
	})

	t.Run("a substitution the template never uses is an error", func(t *testing.T) {
		// The rename catcher. The mixed template legitimately carries only 12
		// of the 18 placeholders, so handing it all 18 must be refused: if it
		// were tolerated, renaming {{MCP_ACCESS_TOKEN_5}} in the uniform
		// template would leave its substitution defined, unused and unreported.
		subs := materialiseAllValues(t, materialiseSeed)

		out, err := materialiseUsing(mixed, subs)
		if err == nil {
			t.Fatalf("handing %s a substitution set with 6 placeholders it does not carry rendered "+
				"without error", materialiseMixedName)
		}

		if !strings.Contains(err.Error(), "MCP_ACCESS_TOKEN_5") {
			t.Errorf("the error does not name a substitution the template never used: %v", err)
		}

		if len(out) != 0 {
			t.Errorf("the materialiser returned %d bytes alongside its error", len(out))
		}
	})

	t.Run("the uniform template still uses every declared placeholder", func(t *testing.T) {
		// The other half of the rename catcher, and the reason the check above
		// is worth having: the uniform template is the one that must exercise
		// the WHOLE substitution set. If it stops, this fails.
		subs := materialiseAllValues(t, materialiseSeed)

		if _, err := materialiseUsing(uniform, subs); err != nil {
			t.Errorf("%s no longer uses every declared placeholder, so part of the substitution set "+
				"is covered by nothing: %v", materialiseUniformName, err)
		}
	})

	t.Run("testdata stays token-free", func(t *testing.T) {
		// Rendering both templates first, so this runs against the directory as
		// it is AFTER the materialiser has done everything it does.
		if _, err := materialise(uniform, materialiseSeed); err != nil {
			t.Fatalf("materialising %s failed: %v", materialiseUniformName, err)
		}
		if _, err := materialise(mixed, materialiseSeed); err != nil {
			t.Fatalf("materialising %s failed: %v", materialiseMixedName, err)
		}

		materialiseCheckTestdataClean(t, root)
	})
}

// ---------------------------------------------------------------------------
// TestMaterialise helpers
// ---------------------------------------------------------------------------

// materialiseReadTemplate reads one committed template. The directory comes
// from templateGlob rather than a second hard-coded path.
func materialiseReadTemplate(t *testing.T, root, name string) []byte {
	t.Helper()

	path := filepath.Join(root, filepath.Dir(filepath.FromSlash(templateGlob)), name)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the template %s failed: %v", name, err)
	}

	return raw
}

// materialiseRender materialises a template and returns both the bytes and the
// parsed top level. Parsing here is itself an assertion: substituting a value
// that needed JSON escaping would produce a file that no longer parses.
func materialiseRender(t *testing.T, name string, template []byte, seed string) ([]byte, map[string]json.RawMessage) {
	t.Helper()

	out, err := materialise(template, seed)
	if err != nil {
		t.Fatalf("materialising %s failed: %v", name, err)
	}

	if !json.Valid(out) {
		t.Fatalf("materialising %s produced %d bytes that are not valid JSON", name, len(out))
	}

	top := templateObject(t, "materialised "+name, out)
	templateRequireKeySet(t, "materialised "+name, top, templateTopLevelKeys)

	return out, top
}

// materialiseMCPEntries returns the materialised mcpOAuth entries and their
// keys in sorted order, so every loop over them runs in a fixed sequence.
func materialiseMCPEntries(t *testing.T, name string, top map[string]json.RawMessage) ([]string, map[string]map[string]json.RawMessage) {
	t.Helper()

	label := "materialised " + name + ".mcpOAuth"
	mcp := templateObjectField(t, label, top, "mcpOAuth")

	keys := make([]string, 0, len(mcp))
	entries := make(map[string]map[string]json.RawMessage, len(mcp))

	for key, raw := range mcp {
		keys = append(keys, key)
		entries[key] = templateObject(t, label+"["+key+"]", raw)
	}
	sort.Strings(keys)

	return keys, entries
}

// materialiseCheckToken asserts one materialised field is exactly wantWidth
// characters and, when wantPrefix is not empty, opens with it.
//
// Unlike templateRequirePlaceholder this one PRINTS what it saw on failure.
// That is safe here and it is deliberate: the value was generated in this
// process from a constant seed, so it cannot be a real credential, and a
// prefix mismatch is unfixable from a message that will not say what the
// prefix was. Only the opening is printed, never the body.
func materialiseCheckToken(t *testing.T, label string, obj map[string]json.RawMessage, field string, wantWidth int, wantPrefix string) {
	t.Helper()

	value, ok := templateStringField(t, label, obj, field)
	if !ok {
		t.Errorf("%s is missing after materialisation", label)
		return
	}

	if len(value) != wantWidth {
		t.Errorf("%s is %d characters, want exactly %d. The widths differ by level and rendering "+
			"them all alike is the error this fixture exists to catch", label, len(value), wantWidth)
	}

	if wantPrefix == "" {
		return
	}

	if !strings.HasPrefix(value, wantPrefix) {
		got := value
		if len(got) > len(wantPrefix) {
			got = got[:len(wantPrefix)]
		}
		t.Errorf("%s opens with %q, want %q", label, got, wantPrefix)
	}
}

// materialiseAllValues builds the complete substitution set: one value for
// every placeholder the contract declares, whatever template uses it.
func materialiseAllValues(t *testing.T, seed string) map[string]string {
	t.Helper()

	subs, err := materialiseValues(seed, materialiseSpecs)
	if err != nil {
		t.Fatalf("building the substitution set from seed %q failed: %v", seed, err)
	}

	return subs
}

// materialiseCheckTestdataClean walks testdata/ and fails on anything that
// looks like a rendered fixture or carries a credential opening.
//
// This is the hazard guard, not a formality. gitleaks runs with --no-git and
// honours no ignore list, so a materialised file written here would fail the
// pre-push gate for everyone until it was deleted -- and it would do so long
// after the test that wrote it had finished.
func materialiseCheckTestdataClean(t *testing.T, root string) {
	t.Helper()

	dir := filepath.Join(root, "testdata")

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}

		name := info.Name()
		if strings.HasSuffix(name, ".materialized.json") || strings.HasSuffix(name, ".materialised.json") {
			t.Errorf("%s is a rendered fixture left on disk. gitleaks --no-git reads it whatever "+
				".gitignore says, so it fails the gate for everyone: the materialiser must work in "+
				"memory, or write only into t.TempDir()", rel)
			return nil
		}

		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		templateRejectCredentialPrefix(t, rel, raw)

		return nil
	})
	if err != nil {
		t.Fatalf("walking testdata/ failed: %v", err)
	}
}

// ---------------------------------------------------------------------------
// The materialiser
// ---------------------------------------------------------------------------
//
// Why it lives in a test file and not in internal/fixture
// ------------------------------------------------------
//
// It has exactly one consumer: this file. docs/overview/04-estrutura.md lists
// the ten internal/ packages this project has, and TestPackageSkeleton asserts
// there are exactly those ten. Inventing an eleventh for one caller would add
// a directory the structure document does not list -- which is precisely the
// drift the boundary tests exist to prevent. When Stage 0 adds the second
// consumer, promoting this section to a package is a mechanical move.
//
// Why a hash chain and not math/rand
// ----------------------------------
//
// R6.3 asks for byte-identical output from the same seed, and that has to hold
// across Go releases, not just across two runs this afternoon. math/rand is
// the wrong instrument twice over: its top-level functions are seeded randomly
// at program start, and neither it nor math/rand/v2 promises the byte stream a
// given seed produces is stable forever -- v2 exists precisely because the
// generators were replaced.
//
// SHA-256 cannot drift. It is FIPS 180-4: one input, one output, defined
// outside Go. So each value is read off a counter-mode hash chain,
//
//	block(i) = SHA-256( len(seed) || seed || len(name) || name || uint32(i) )
//
// concatenated until it is long enough. Length-prefixing the two strings is
// what stops ("ab","c") and ("a","bc") hashing alike, which would give two
// different placeholders the same token. Including the placeholder NAME is
// what makes the values differ from each other while staying stable per
// (seed, name): a generator that emitted one value everywhere would satisfy
// R6.3 and hide which entry a bug clobbered.
//
// The other determinism trap is closer to home: Go randomises map iteration
// order deliberately. Nothing below builds output by ranging over a map --
// substitution follows the order placeholders appear in the template, and
// every diagnostic list is sorted before it is printed.
//
// What shape the values take
// --------------------------
//
// Account tokens keep their measured opening (13 characters) and fill the
// remaining 95 from the alphabet below, for 108 in total.
//
// MCP tokens get NO prefix. They are issued by the third-party servers
// themselves, not by Anthropic, and the only thing ever measured about them is
// their width. Inventing an Anthropic opening for them would teach a Stage 0
// validator a rule the real file has never satisfied, so they are what an
// opaque bearer token is when you know nothing else about it: 82 characters
// from the same alphabet, and no structure claimed. organizationUuid is the
// one value with a shape worth reproducing, and it gets the RFC 4122
// version-4 text form.

// materialiseAlphabet is base64url without padding: the character class of
// essentially every opaque OAuth bearer token, and the narrowest realistic
// assumption available for a value whose alphabet was never measured.
//
// Two properties earn it the job. Every character is safe inside a JSON string
// -- no quote, no backslash -- so substituting one into a template cannot
// produce a file that stops parsing. And it holds exactly 64 characters, which
// divides 256, so folding a hash byte with % introduces no bias at all. The
// bias would not matter for a fixture; having none means nobody has to work
// out whether it does.
const materialiseAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// The measured openings of the two account credentials. Three characters apart
// (oat/ort), which is why the spec table names them individually rather than
// deriving one from the other.
const (
	materialiseAccessPrefix  = "sk-ant-oat01-"
	materialiseRefreshPrefix = "sk-ant-ort01-"
)

// materialiseShape is how a value is built once its width is known.
type materialiseShape uint8

const (
	// materialiseShapeOpaque is an optional literal opening followed by
	// alphabet characters, up to the declared width.
	materialiseShapeOpaque materialiseShape = iota

	// materialiseShapeUUID is the RFC 4122 version-4 text form,
	// 8-4-4-4-12 lowercase hex.
	materialiseShapeUUID
)

// materialiseSpec is one placeholder and the value it renders to. width is the
// TOTAL materialised width including prefix, so it can be compared directly
// against the table in testdata/README.md.
type materialiseSpec struct {
	name   string
	width  int
	prefix string
	shape  materialiseShape
	why    string
}

// materialiseSpecs is the substitution contract: every placeholder
// testdata/README.md documents, with the width measured there.
//
// The widths are literals, matching that table line for line. A named constant
// would read better in isolation and worse here, where the point is that a
// reader can hold the document and the code side by side.
var materialiseSpecs = materialiseBuildSpecs()

// materialiseBuildSpecs assembles the table. The fourteen MCP token entries
// are generated rather than written out: fourteen near-identical literals
// differing in one digit is where a transposed index hides.
func materialiseBuildSpecs() []materialiseSpec {
	specs := []materialiseSpec{
		{
			name:   "ACCESS_TOKEN",
			width:  108,
			prefix: materialiseAccessPrefix,
			why:    "claudeAiOauth.accessToken, measured at 108 characters (R6.1)",
		},
		{
			name:   "REFRESH_TOKEN",
			width:  108,
			prefix: materialiseRefreshPrefix,
			why:    "claudeAiOauth.refreshToken, same width as the access token, different opening (R6.2)",
		},
		{
			name:  "ORGANIZATION_UUID",
			width: 36,
			shape: materialiseShapeUUID,
			why:   "organizationUuid, an RFC 4122 version-4 UUID in text form",
		},
	}

	for n := 1; n <= templateMCPServerCount; n++ {
		index := strconv.Itoa(n)
		specs = append(specs,
			materialiseSpec{
				name:  "MCP_ACCESS_TOKEN_" + index,
				width: 82,
				why:   "an MCP server's access token: 82 characters, and no Anthropic opening -- the server issued it",
			},
			materialiseSpec{
				name:  "MCP_REFRESH_TOKEN_" + index,
				width: 82,
				why:   "an MCP server's refresh token, same width and same absence of an opening (R6.4)",
			},
		)
	}

	specs = append(specs, materialiseSpec{
		name:  "MCP_CLIENT_SECRET_2",
		width: 40,
		why:   "the one confidential client's secret, measured at 40 characters",
	})

	return specs
}

// materialise renders a template into the observed widths, deterministically
// from seed.
//
// It is pure: template bytes and a seed in, bytes out. No file is opened, no
// directory is created, and there is no package state to carry a value from
// one call to the next. Writing the result anywhere under testdata/ is the
// caller's decision to get wrong, and the reason not to is in
// materialiseCheckTestdataClean.
//
// Only the placeholders the template actually carries are substituted, which
// is what lets the mixed template -- which uses 12 of the 18 -- render without
// a special case. A placeholder with no spec is an error: emitting the raw
// {{...}} text instead would leave a value that is not a token in a file that
// otherwise looks rendered, and a downstream format assertion would pass
// against it.
func materialise(template []byte, seed string) ([]byte, error) {
	names, err := materialisePlaceholderNames(template)
	if err != nil {
		return nil, err
	}

	subs := make(map[string]string, len(names))
	var unknown []string

	for _, name := range names {
		spec, ok := materialiseSpecOf(name)
		if !ok {
			unknown = append(unknown, name)
			continue
		}

		value, err := materialiseValue(seed, spec)
		if err != nil {
			return nil, fmt.Errorf("rendering {{%s}}: %w", name, err)
		}

		subs[name] = value
	}

	if len(unknown) > 0 {
		return nil, fmt.Errorf("no substitution is defined for %d placeholder(s): %s. Emitting the raw "+
			"{{...}} text instead would leave a string that is not a token where a token belongs; "+
			"document the placeholder in %s and add it to materialiseSpecs",
			len(unknown), materialiseBraced(unknown), templateReadmeRelPath)
	}

	return materialiseUsing(template, subs)
}

// materialiseUsing substitutes a caller-supplied set, and refuses in BOTH
// directions.
//
// A placeholder the set does not cover is the obvious error. A substitution
// the template never uses is the less obvious one, and it is the reason this
// function exists separately from materialise: it catches a placeholder that
// was renamed. The rename makes the old substitution unused rather than wrong,
// and unused is silent -- the fixture simply stops covering whatever that
// placeholder stood for, and every test still passes.
func materialiseUsing(template []byte, subs map[string]string) ([]byte, error) {
	names, err := materialisePlaceholderNames(template)
	if err != nil {
		return nil, err
	}

	used := make(map[string]bool, len(names))
	var missing []string

	for _, name := range names {
		used[name] = true
		if _, ok := subs[name]; !ok {
			missing = append(missing, name)
		}
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("no substitution for %d placeholder(s): %s",
			len(missing), materialiseBraced(missing))
	}

	// Sorted, because ranging a map is deliberately unordered in Go and a
	// diagnostic that shuffles between runs is one nobody can diff.
	unused := make([]string, 0, len(subs))
	for name := range subs {
		if !used[name] {
			unused = append(unused, name)
		}
	}
	sort.Strings(unused)

	if len(unused) > 0 {
		return nil, fmt.Errorf("%d substitution(s) are defined but this template uses none of them: %s. "+
			"A renamed placeholder leaves its substitution behind exactly like this, and nothing else "+
			"reports that the fixture stopped covering it",
			len(unused), materialiseBraced(unused))
	}

	// Substitution follows first-appearance order in the template, so the walk
	// is fixed. Each replacement consumes the braces too, so no substituted
	// value can be re-read as part of another placeholder.
	out := string(template)
	for _, name := range names {
		out = strings.ReplaceAll(out, "{{"+name+"}}", subs[name])
	}

	// Belt and braces: the checks above are over distinct names, this one is
	// over the result. Nothing that still looks like a placeholder leaves here.
	if left := templatePlaceholderScanRe.FindAllString(out, -1); len(left) > 0 {
		return nil, fmt.Errorf("%d placeholder(s) survived substitution, first %s",
			len(left), left[0])
	}

	return []byte(out), nil
}

// materialiseValues renders one value per spec, and reports a duplicate name
// in the table -- two specs for one placeholder would mean the second silently
// decided the width.
func materialiseValues(seed string, specs []materialiseSpec) (map[string]string, error) {
	values := make(map[string]string, len(specs))

	for _, spec := range specs {
		if _, duplicate := values[spec.name]; duplicate {
			return nil, fmt.Errorf("materialiseSpecs declares %q twice", spec.name)
		}

		value, err := materialiseValue(seed, spec)
		if err != nil {
			return nil, err
		}

		values[spec.name] = value
	}

	return values, nil
}

// materialiseValue renders one spec. The declared width is verified against
// the result rather than trusted, so a spec whose prefix is longer than its
// width says so instead of quietly rendering short.
func materialiseValue(seed string, spec materialiseSpec) (string, error) {
	var value string

	switch spec.shape {
	case materialiseShapeUUID:
		value = materialiseUUID(seed, spec.name)

	case materialiseShapeOpaque:
		body := spec.width - len(spec.prefix)
		if body <= 0 {
			return "", fmt.Errorf("spec %q (%s) declares width %d behind a %d-character opening, "+
				"leaving no room for a body", spec.name, spec.why, spec.width, len(spec.prefix))
		}
		value = spec.prefix + materialiseChars(seed, spec.name, body)

	default:
		return "", fmt.Errorf("spec %q (%s) has an unhandled shape %d", spec.name, spec.why, spec.shape)
	}

	if len(value) != spec.width {
		return "", fmt.Errorf("spec %q (%s) declares width %d but rendered %d characters",
			spec.name, spec.why, spec.width, len(value))
	}

	return value, nil
}

// materialiseChars returns n alphabet characters drawn from the hash chain for
// (seed, name).
func materialiseChars(seed, name string, n int) string {
	raw := materialiseStream(seed, name, n)

	out := make([]byte, n)
	for i, b := range raw {
		out[i] = materialiseAlphabet[int(b)%len(materialiseAlphabet)]
	}

	return string(out)
}

// materialiseUUID returns the RFC 4122 version-4 text form, its 16 bytes taken
// from the same chain. The version and variant nibbles are forced, so the
// result is a UUID a parser will accept rather than 36 characters that merely
// have hyphens in the right places.
func materialiseUUID(seed, name string) string {
	raw := materialiseStream(seed, name, 16)
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80

	h := hex.EncodeToString(raw)

	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// materialiseStream returns n deterministic bytes for (seed, name): SHA-256
// over the two length-prefixed strings and a counter, concatenated block by
// block until it is long enough.
//
// The length prefixes are load-bearing. Without them ("ab", "c") and
// ("a", "bc") hash to the same block, and two placeholders whose names happen
// to concatenate alike would render the same token.
func materialiseStream(seed, name string, n int) []byte {
	out := make([]byte, 0, n+sha256.Size)

	for counter := uint32(0); len(out) < n; counter++ {
		h := sha256.New()
		materialiseWriteField(h, seed)
		materialiseWriteField(h, name)

		var suffix [4]byte
		binary.BigEndian.PutUint32(suffix[:], counter)
		_, _ = h.Write(suffix[:])

		out = h.Sum(out)
	}

	return out[:n]
}

// materialiseWriteField writes a length-prefixed string. hash.Hash.Write is
// documented never to return an error, which is why the result is discarded
// explicitly rather than checked.
func materialiseWriteField(h hash.Hash, field string) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(field)))

	_, _ = h.Write(length[:])
	_, _ = h.Write([]byte(field))
}

// materialisePlaceholderNames returns the distinct placeholder names a
// template uses, WITHOUT braces and in first-appearance order.
//
// First-appearance order rather than sorted, because it is the order
// substitution then runs in, and reading the template top to bottom is the one
// ordering a reader can check against the file.
//
// A {{...}} that is not the {{UPPER_SNAKE}} shape the contract defines is an
// error rather than something to skip: skipping it would leave the raw text in
// the output, which is the one outcome this whole function exists to prevent.
func materialisePlaceholderNames(template []byte) ([]string, error) {
	var names, malformed []string

	seen := make(map[string]bool)

	for _, found := range templatePlaceholderScanRe.FindAllString(string(template), -1) {
		if seen[found] {
			continue
		}
		seen[found] = true

		if !templatePlaceholderRe.MatchString(found) {
			malformed = append(malformed, found)
			continue
		}

		names = append(names, strings.TrimSuffix(strings.TrimPrefix(found, "{{"), "}}"))
	}

	if len(malformed) > 0 {
		return nil, fmt.Errorf("the template holds %d value(s) that look like a placeholder but are "+
			"not the {{UPPER_SNAKE}} shape the contract defines: %s",
			len(malformed), strings.Join(malformed, ", "))
	}

	return names, nil
}

// materialiseSpecOf looks a placeholder name up in the contract. A linear walk
// over eighteen entries needs no package-level map, and so cannot be read
// before it is built.
func materialiseSpecOf(name string) (materialiseSpec, bool) {
	for _, spec := range materialiseSpecs {
		if spec.name == name {
			return spec, true
		}
	}

	return materialiseSpec{}, false
}

// materialiseBraced renders names back into {{...}} form for a diagnostic, so
// the reader can grep the message straight against the template.
func materialiseBraced(names []string) string {
	braced := make([]string, len(names))
	for i, name := range names {
		braced[i] = "{{" + name + "}}"
	}

	return strings.Join(braced, ", ")
}
