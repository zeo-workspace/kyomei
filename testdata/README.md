# testdata/ — credential fixtures

Everything under this directory is a **template**: the shape of a real
`~/.claude/.credentials.json` with every secret replaced by a `{{PLACEHOLDER}}`.

**No file here ever holds a credential, not even an expired one.** That is a hard
rule, not a preference — see "Why templates" below.

```
testdata/
  README.md                                                   <- this contract
  credentials/
    uniform-seven-authorized.template.json                    <- R6.4 read literally
    mixed-four-authorized-three-registered.template.json      <- this machine's real split
```

`fixtures_test.go` (`TestTemplates`, at the module root) enforces every rule on
this page against every file matching `credentials/*.template.json`. It globs, so
a third template added later is checked automatically — but it must also declare
its authorization split in `templateContract`, or the test fails rather than
skipping it.

---

## Why templates instead of committed tokens

A real account token is a **108-character high-entropy string**. Committed, it is
exactly the thing a secret scanner is built to find — so R6.5 ("zero findings,
including over `testdata/`") and format realism would be in direct conflict, and
one of them would have to be watered down.

A placeholder settles it: the file keeps the real *shape*, the scanner has nothing
to find, and sub-task 5.2 renders the real *widths* at test time into a
`*.materialized.json`, which `.gitignore` already refuses to track.

**There is no `gitleaks` allowlist entry for `testdata/`, and there will not be
one.** `.gitleaks.toml` allows three exact *values* in three exact files and
nothing else; `gates_test.go` asserts that no directive in it names `testdata`.
The reasoning is worth stating plainly: this directory is kept token-free *by
construction*, so an exception here could never excuse a known-safe placeholder —
it could only ever hide a real regression. Anything token-shaped that appears
under `testdata/` is a bug, and the gate is right to fail.

---

## The placeholder contract

A placeholder is `{{UPPER_SNAKE_CASE}}`, and it is the **entire** field value —
never a prefix, a suffix, or a fragment glued to a literal.

Placeholders carry no width. The width belongs to this table, and the materialiser
(sub-task 5.2) is what applies it.

### Account level

| Placeholder | Field | Materialised width | Notes |
|---|---|---|---|
| `{{ACCESS_TOKEN}}` | `claudeAiOauth.accessToken` | 108 | measured |
| `{{REFRESH_TOKEN}}` | `claudeAiOauth.refreshToken` | 108 | measured |
| `{{ORGANIZATION_UUID}}` | `organizationUuid` | 36 | UUID shape |

### MCP level — one set per server entry

`n` is the server's position in the measured table below, and it is part of the
placeholder name on purpose: four identical `{{MCP_ACCESS_TOKEN}}` values would
all materialise to the same token, and "which server got clobbered" would stop
being visible in a diff.

| n | `mcpOAuth` key | Placeholders in `uniform-…` | Present in `mixed-…`? |
|---|---|---|---|
| 1 | `example-alpha-documentation-search-01` | `{{MCP_ACCESS_TOKEN_1}}`, `{{MCP_REFRESH_TOKEN_1}}` | yes, both |
| 2 | `example-registry-2` | `{{MCP_ACCESS_TOKEN_2}}`, `{{MCP_REFRESH_TOKEN_2}}`, `{{MCP_CLIENT_SECRET_2}}` | only `{{MCP_CLIENT_SECRET_2}}` |
| 3 | `example-charlie-issue-tracker-connector-01` | `{{MCP_ACCESS_TOKEN_3}}`, `{{MCP_REFRESH_TOKEN_3}}` | yes, both |
| 4 | `example-delta-observability-metrics` | `{{MCP_ACCESS_TOKEN_4}}`, `{{MCP_REFRESH_TOKEN_4}}` | yes, both |
| 5 | `example-echo-storage` | `{{MCP_ACCESS_TOKEN_5}}`, `{{MCP_REFRESH_TOKEN_5}}` | neither |
| 6 | `example-foxtrot-workspace-graphs` | `{{MCP_ACCESS_TOKEN_6}}`, `{{MCP_REFRESH_TOKEN_6}}` | yes, both |
| 7 | `srv-07` | `{{MCP_ACCESS_TOKEN_7}}`, `{{MCP_REFRESH_TOKEN_7}}` | neither |

Materialised widths: `{{MCP_ACCESS_TOKEN_n}}` and `{{MCP_REFRESH_TOKEN_n}}` are
**82** characters — *not* the 108 of the account tokens, and getting that wrong is
the kind of detail a fixture exists to prevent. `{{MCP_CLIENT_SECRET_2}}` is **40**.

### The shape the materialiser applies

The table above fixes the *widths*. `TestMaterialise` in `fixtures_test.go` fixes
what fills them, and these are the decisions it made:

* **Alphabet: base64url without padding** (`A-Z a-z 0-9 - _`) for every opaque
  value. It is the character class of essentially every bearer token, no
  character in it needs JSON escaping, and 64 divides 256 so folding a hash byte
  into it is unbiased.
* **Account tokens keep their measured 13-character opening**, then 95 alphabet
  characters — 108 in total. The two openings differ by three letters, and which
  one belongs to the access token and which to the refresh token is asserted
  separately.
* **MCP tokens carry no opening at all.** They are issued by the third-party MCP
  servers themselves, not by Anthropic, and the only thing ever measured about
  them is their width. Giving them an Anthropic-looking prefix would teach a
  Stage 0 validator a rule the real file has never satisfied.
* **`organizationUuid`** gets the RFC 4122 version-4 text form, so a consumer
  that parses it as a UUID succeeds rather than seeing 36 arbitrary characters.
* **Determinism (R6.3) comes from a SHA-256 chain**, not from `math/rand`: a
  value is read off `SHA-256(seed + placeholder name + counter)`. SHA-256 is
  FIPS 180-4 and cannot change between Go releases; `math/rand` promises no such
  stability and its top-level functions are auto-seeded. Including the
  placeholder name is what makes each value differ from the others while staying
  fixed for a given seed.

**The materialiser writes no file.** It is a pure bytes-in, bytes-out function,
and it must stay one: `gitleaks` runs with `--no-git`, which reads the working
tree as ordinary files and honours neither `.gitignore` nor `.semgrepignore`. A
rendered fixture left under this directory would therefore fail the pre-push gate
for everyone until somebody deleted it — the `.gitignore` entry stops the commit,
not the scan. If a future consumer genuinely needs the rendered file on disk, it
belongs in `t.TempDir()`, which is cleaned up even when a test panics.

### What is deliberately *not* a placeholder

* **Timestamps** (`expiresAt`, `refreshTokenExpiresAt`, `discoveryState.discoveredAt`)
  are literal JSON **numbers**. `{{...}}` where a number belongs would make the file
  invalid JSON, and "quote it and let the materialiser fix it later" is a shape
  change a consumer would silently have to absorb. The materialiser is free to
  recompute these; it must keep them numbers.
* **`clientId`** is a public OAuth registration identifier, not a secret. It keeps a
  synthetic literal at the measured width.
* **`serverName`, `serverUrl`, `redirectUri`, `scope`, `subscriptionType`,
  `rateLimitTier`, `scopes`** are not secrets either.

---

## The two templates, and why both exist

R6.4 says all seven `mcpOAuth` entries carry a non-empty refresh token. The real
file says **four of seven** do. Both readings get a fixture, because each one
catches a bug the other cannot.

### `uniform-seven-authorized.template.json`

Seven servers, every one authorized, seven non-empty refresh tokens. This is R6.4
read literally, and it is the fixture to use for **determinism and format tests**:
every entry has the full field set, so a test never has to special-case one.

### `mixed-four-authorized-three-registered.template.json`

The 4/3 split measured on this machine. Servers 1, 3, 4 and 6 are authorized;
servers 2, 5 and 7 are **registered but not authorized**.

**The three unauthorized entries are HEALTHY, not damaged.** A server can be
registered with the client without a user ever having completed its OAuth flow.
That state looks like this, and it is normal:

```
accessToken   ""            <- present, empty
refreshToken  (absent)
expiresAt     (absent)
scope         (absent)
serverName, serverUrl, discoveryState, clientId, redirectUri   all present
```

This matters because it is **shape-identical to one letter of I-1's damage table**
([`../docs/overview/05-invariantes.md`](../docs/overview/05-invariantes.md)):

| Observation | I-1 diagnosis |
|---|---|
| same keys, different values | healthy — MCP tokens rotate hourly on their own |
| key absent | damage — this is what `logout` did |
| key present, value empty | **partial damage** — the one a key-list comparison misses |

So how do you tell a healthy unauthorized server from partial damage, given both
show an empty string? **Do not look at one field. Look at whether the whole entry
is degraded, and at what it looked like before.**

* **Healthy unauthorized:** `accessToken` is `""` *and* `refreshToken`, `expiresAt`
  and `scope` are **absent entirely** — the entry was never authorized, so those
  fields were never written. And it looked exactly the same before the operation.
* **Partial damage:** the entry *had* a refresh token and an expiry, and now the
  keys survive with emptied values — or `accessToken` went from a value to `""`
  while `refreshToken` stayed. The give-away is the **transition**, and the
  co-presence of an emptied token beside a key that should have been dropped with it.

A Stage 0 validator trained only on `uniform-…` would reject the real file as
damaged on sight. That is precisely the class of bug this fixture prevents, so
**do not "simplify" the mixed template by uniformising it.** `TestTemplates`
asserts the 4/3 split explicitly and will fail if anyone tries.

---

## The measured shape

Extracted from `~/.claude/.credentials.json` with a `jq` that emits key names,
types and string **lengths** only. **No credential value was ever read**, and the
real server names were deliberately not extracted — the names and URLs below are
synthetic, chosen to match the observed widths. `.test` is a reserved TLD
(RFC 2606), so nothing here can resolve.

Top level has **three** keys, not the two the prose usually mentions:
`claudeAiOauth`, `mcpOAuth`, `organizationUuid`.

### `claudeAiOauth`

| Field | Type | Width |
|---|---|---|
| `accessToken` | string | 108 |
| `refreshToken` | string | 108 |
| `expiresAt` | number | — |
| `refreshTokenExpiresAt` | number | — |
| `scopes` | array | 5 elements |
| `subscriptionType` | string | 3 |
| `rateLimitTier` | string | 22 |

### `mcpOAuth` — seven entries, and they are not uniform

| n | `serverName` | `serverUrl` | `clientId` | `clientSecret` | `accessToken` | `refreshToken` | `scope` |
|---|---|---|---|---|---|---|---|
| 1 | 37 | 39 | 16 | — | 82 | 82 | 60 |
| 2 | 18 | 25 | 22 | 40 | 0 (empty) | absent | absent |
| 3 | 42 | 44 | 16 | — | 82 | 82 | 77 |
| 4 | 35 | 37 | 16 | — | 82 | 82 | 70 |
| 5 | 20 | 26 | 36 | — | 0 (empty) | absent | absent |
| 6 | 32 | 30 | 16 | — | 82 | 82 | **7726** |
| 7 | 6 | 26 | 36 | — | 0 (empty) | absent | absent |

Every entry also carries `redirectUri` (30) and `discoveryState` (an object).
Authorized entries additionally carry `expiresAt` (a number).

**The 7726-character `scope` is kept at full length on purpose.** Shorten it to
something tidy and the fixture stops testing the one thing it uniquely can: a
parser, a diff or a merge that chokes on a multi-kilobyte field would pass the
tests and fail on the real file. The cost is one unavoidably long line — JSON
strings cannot wrap — and it is worth paying. It is built from readable atoms
(`offline_access dataset_0001_read …`) so a diff on it is still legible; the
trailing `pad_000…` atom exists only to land on the measured width exactly.

### What is inferred rather than measured — verify at Stage 0

Three things were not captured and are plausible reconstructions. If Stage 0's
capture disagrees, the fixtures are what changes:

1. **The `mcpOAuth` map keys.** Only the entries' *fields* were measured, not the
   keys of the map holding them. Here each key equals that entry's `serverName`,
   which is what makes `jq '.mcpOAuth | keys'` — the command I-1 prescribes —
   meaningful.
2. **The field names inside `discoveryState`.** It was measured only as "an
   object". The contents here are plausible OAuth 2.0 authorization-server
   metadata (`issuer`, `authorizationEndpoint`, `tokenEndpoint`,
   `registrationEndpoint`, `codeChallengeMethodsSupported`, `discoveredAt`).
3. **`scope` for servers 2, 5 and 7 in the uniform template.** Those servers are
   unauthorized on the real file, so they have no scope to measure. The values
   there are invented; only servers 1, 3, 4 and 6 carry measured scope widths.

---

## Where the real shape comes from — the Stage 0 capturer

Do **not** hand-write another probe, and do **not** port the existing one to Go.
The harness that captures and compares a live credential safely already exists:

**[`../docs/briefing/scripts/credential-probe/`](../docs/briefing/scripts/credential-probe/)**

Read its [`README.md`](../docs/briefing/scripts/credential-probe/README.md) first.
It is referenced from here, never copied. What it already gets right, and what a
re-implementation would have to re-earn:

* It compares credentials **by key list and value length**, never by hash of the
  content — because a renewed MCP token is *health*, and a hash comparison reports
  it as change (I-1's explicit warning).
* It runs against a **disposable `CLAUDE_CONFIG_DIR`** with a fake credential. The
  real file is never read.
* It strips `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and
  `CLAUDE_CODE_OAUTH_TOKEN` from the environment on every run. Any one of them set
  makes Claude Code skip OAuth entirely, turning the whole run into a silent false
  positive.
* Its capture servers record a **boolean and a hostname**, never a header value.

Its measured conclusion is the reason `refreshToken` is *absent* rather than empty
on this directory's unauthorized entries: a **facade** refresh token is worse than
no refresh token at all. With an invalid value present, Claude Code refuses to send
the request and rewrites the credential, zeroing `accessToken`, `expiresAt` and
`refreshToken` while leaving every key in place. That is I-2, and it is also the
partial-damage row of the table above.

---

## Rules for editing anything in this directory

1. **Never paste a real value**, not even an expired one, not even briefly. The
   account-token prefix must not appear anywhere under `testdata/`;
   `TestTemplates` scans the raw bytes for it, and the pre-push gate scans the
   whole tree.
2. **Never add a `testdata/` entry to `.gitleaks.toml`.** `gates_test.go` fails if
   anyone does.
3. **Keep the widths.** They are the fixture's reason to exist. If a measurement is
   corrected, correct the table above in the same commit.
4. **Document every new placeholder here.** `TestTemplates` fails on a placeholder
   this file does not name verbatim.
5. **ASCII only**, and formatted so a human can diff it: two-space indent, one
   field per line, trailing newline.
