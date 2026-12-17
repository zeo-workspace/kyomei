# Report 5 — Empirical tests run

> **Date:** 2026-08-04 · All the results below come from real execution on this machine.
> Claude Code CLI 2.1.221 · claude-swap 0.24.1 · teamclaude 1.1.11 · Linux, node 24.19.0

---

## 1. The method: testing without risk

The discovery that made everything possible: **the `.enc` files in claude-swap's vault are base64 of
readable JSON**, with complete `accessToken` and `refreshToken`.

```bash
base64 -d < ~/.local/share/claude-swap/credentials/.creds-2-EMAIL.enc | jq keys
# → ["claudeAiOauth","mcpOAuth"]
```

That makes it possible to feed any tool with the two accounts **without any browser login**, and to
test everything in isolated directories.

**Proof that the method is safe:** the `mtime` of `~/.claude/.credentials.json` stayed at
`16:11:54` from the start to the end of the test battery, and the 7 MCP servers are still present. No
test touched the live credential.

---

## 2. Test 1 — Isolation by `CLAUDE_CONFIG_DIR`

**Question:** does the mechanism of the claude-code-profiles / ccs family work in the CLI?

**Result: yes, but it requires TWO files.**

| Seeding of the directory | `claude auth status` reports |
|---|---|
| only `.credentials.json` | `loggedIn=true`, `subscriptionType=max`, **`email=null`** |
| `.credentials.json` **+** `.claude.json` | correct and distinct e-mail per directory |

In other words: **the credential proves who you are, but does not say who you are.** The identity lives in the
`oauthAccount` block of `.claude.json`. That is exactly why claude-swap touches both files, and
why a swap that only copies the credential leaves the state half broken.

Secondary discovery: with `CLAUDE_CONFIG_DIR` set, Claude Code looks for `.claude.json`
**inside** the config directory, not in the home directory.

**Real API calls, with the two accounts in parallel:**

| Directory | Account | exit | Time |
|---|---|---|---|
| `cfg-1` | account-a@example.invalid | 0 | 5309 ms |
| `cfg-2` | account-b@example.invalid | 0 | 5338 ms |

Both answered correctly. **Parallel accounts in the CLI work.**

---

## 3. Test 2 — teamclaude as a proxy

**Isolated installation** (`npm i -g` failed for lack of permission, which turned out to be better):

```bash
npm i --prefix <scratch>/tc @karpeleslab/teamclaude    # 1 package, 498 ms
export TEAMCLAUDE_CONFIG=<scratch>/teamclaude.json     # isolated config
export TEAMCLAUDE_DISABLE_AUTOUPDATE=1
```

**Import without a browser — it worked for both accounts:**

```
Detected Claude Max account: account-a@example.invalid    → Added account
Detected Claude Max account: account-b@example.invalid      → Added account
```

**Server up in 1 second**, port 3456 (8080 was taken by another service).

### Measured results

| Metric | Value |
|---|---|
| Direct latency (baseline) | **5309 ms** |
| Latency through the proxy | **5581 ms** |
| **Proxy overhead** | **+272 ms (~5%)** |
| Latency with a pinned account | 5722 ms |
| Requests per `claude -p` | **3** (the CLI makes more than one call per prompt) |

### Account pinning — the decisive test for the selector in VSCode

Pointing `ANTHROPIC_BASE_URL` at `http://127.0.0.1:3456/tc-acct/<email>`:

```
before: [conta1] req=3   [conta2] req=0
after:  [conta1] req=3   [conta2] req=3     ← account 2 answered
```

**It works.** A VSCode extension can force a specific account just by changing the base URL — without
touching a credential, without restarting anything.

### Real quota captured from Anthropic's headers

| Account | 5h | 7d |
|---|---|---|
| account-a@example.invalid | 36% | **82%** |
| account-b@example.invalid | 1% | 2% |

The proxy reads this passively from the traffic, with no extra API call — unlike claude-swap, which
polls the `/api/oauth/usage` endpoint.

---

## 3b. Test 3 — CC-Router as a round-robin proxy

Installed in isolation (`npm i --prefix <scratch>/ccr ai-cc-router`), version **0.6.2**.

**Caution discovered:** `cc-router setup` **rewrites `~/.claude/settings.json` automatically**.
It was avoided — the test used `start --accounts <path> --port 3457`, which allows total isolation. The md5 of
`settings.json` was checked before and after: **unchanged**.

**Format of `accounts.json`:** a **plain array**, not an object with an `accounts` key. Discovered the
hard way — the first attempt broke with `TypeError: records.map is not a function`. Fields per account:
`id`, `label`, `provider` (`anthropic_subscription`), `enabled`, `accessToken`, `refreshToken`,
`expiresAt`, `sessionLimitPercent`, `weeklyLimitPercent`.

**Result — round-robin works and distributes evenly:**

```
2 prompts  →  acct-1 requests=2 errors=0 healthy=true
              acct-2 requests=2 errors=0 healthy=true
```

A relevant difference in behaviour: teamclaude sends **everything to one account** until it reaches 98%
of quota, while CC-Router **alternates on every request**. They are opposite philosophies — and teamclaude's
preserves the prompt cache, CC-Router's does not.

### Latency comparison (same prompt, same machine)

| Route | Time | Overhead |
|---|---|---|
| Direct to `api.anthropic.com` | **5309 ms** | baseline |
| Through **teamclaude** | 5581 ms | **+272 ms (+5%)** |
| Through **CC-Router** | 6041 ms | **+732 ms (+14%)** |

teamclaude is almost three times lighter. Likely explanation: it uses HTTP/1.1 transport with a socket
pool (a change made in issue #106), while CC-Router adds layers of protocol translation.

---

## 3c. Test 4 — does claude-swap preserve the MCP logins?

**Origin of the question:** the README of `MAbbasRaza/claude-code-multi-account-manager` documents that swapping
`.credentials.json` wholesale **destroys the MCP logins**, because the file keeps `mcpOAuth` next to
`claudeAiOauth`. It proposes an acceptance test: check that the `mcpOAuth` block remains
byte-identical after a swap.

**Applied to claude-swap 0.24.1, with 7 MCP servers:**

```
BEFORE          account=account-a@example.invalid   mcp=7  hash=786d3c8f9cbb7161
after → 2       account=account-b@example.invalid     mcp=7  hash=786d3c8f9cbb7161
back → 1        account=account-a@example.invalid   mcp=7  hash=786d3c8f9cbb7161
```

**PASSES.** Identical hash in the three readings. claude-swap swaps the account without touching a byte of the
`mcpOAuth` block.

**This settles the doubt in section 8 of [Report 4](04-vscode-feasibility.md):** the damage to the MCP refresh
tokens was **not** caused by claude-swap. It was `claude auth logout`. The two hypotheses I
could not separate are now separated by evidence.

> **Use this test as an acceptance criterion** for any credential swap tool, before
> trusting it with MCPs configured:
> ```bash
> jq -Sc '.mcpOAuth' ~/.claude/.credentials.json | sha256sum   # before and after the swap
> ```

### ⚠️ [rev.3] This criterion has a false positive — corrected

**The hash above only holds within a short window.** Discovered on 2026-08-04, in the second session: the MCP tokens
**renew on their own**. The four Cloudflare servers on this machine have a TTL of **1 hour** and rewrite
their entries in `mcpOAuth` without anyone doing anything.

Measured: the hash changed from `786d3c8f…` to `664fc713…` between two checks, with the credential's `mtime`
at 21:19:08 — **while no account swap was happening**. Only Cloudflare's natural renewal.

A test that compares bytes flags damage where there was health. What matters is not whether the content changed, but
whether **some server vanished**:

```bash
# CORRECT — compares presence, not content
jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json    # before and after the swap
```

| Observation | Diagnosis |
|---|---|
| Same keys, different values | **healthy** — natural renewal |
| Key missing afterwards | **damage** — this is what `logout` caused |
| Key present but without `refreshToken` | **partial damage** — worth checking too |

The raw hash is still useful as a **quick check**, as long as the two readings are seconds
apart. As an **automated test**, use the key comparison.

---

## 3d. Test 5 — teamclaude-rs (`tcr`), and the cost of the default

Compiled from source (`cargo install --root <scratch>/rust-tools --git ... --locked`), version **0.1.0**.
There is no prebuilt binary; cargo 1.97.1 was already on the machine.

**It reused the Node teamclaude config unchanged** — it is drop-in compatible. `tcr --config <path>`
and `--port` give total isolation (`--config` only applies in server form, not to the subcommands).

### Finding 1 — it has no management API

Probes at `/teamclaude/status` were **forwarded to Anthropic's real API** (HTTP 404), one per
account, alternately. Unlike Node teamclaude, `tcr` **does not expose a control endpoint** — the
state only comes out through the `status` / `accounts` subcommands, which read the default config path.
**That makes it worse for a selector in VSCode**, which would need an HTTP surface.

### Finding 2 — the default costs 47% in latency

With the default config, it does **strict round-robin, alternating account on every call** — even within
a single `claude -p`. Since Anthropic's prompt cache is scoped to the account, every call gets a cold
cache.

| Configuration | Latency | Accounts that answered |
|---|---|---|
| default (`sessionAffinity` off) | **9063 ms** | alternating 0,1,0,1… |
| `"sessionAffinity": true` | **6150 ms** | all on the same account |

**A single configuration flag cuts 32% of the time.** It is the clearest empirical demonstration of why
stickiness matters — and the project's default is on the wrong side of it.

### Consolidated latency table (same prompt, same machine)

| Route | Latency | Overhead |
|---|---|---|
| Direct to `api.anthropic.com` | **5309 ms** | baseline |
| teamclaude (Node) | 5581 ms | +5% |
| CC-Router | 6041 ms | +14% |
| tcr **with** `sessionAffinity` | 6150 ms | +16% |
| tcr **default** | 9063 ms | **+71%** |

Node teamclaude is still the lightest — probably because of the HTTP/1.1 transport with a socket pool
adopted in its issue #106, added to its 98% stickiness by default.

---

## 3e. Test 6 — clauth (partial, because of an interface limitation)

Compiled from crates.io, version **0.14.0**. Rich surface: `start` (profile with its own `CLAUDE_CONFIG_DIR`),
`which`, `list`, `status --json`, `daemon`, `resume`, and an **MCP server** (`clauth mcp`) that
exposes the profiles to a live Claude Code session.

**It was not possible to run the acceptance test.** Registering an account requires the TUI (action
"+ new from current profile") or `clauth login`, which opens the browser. There is no import path via the CLI —
`login` only accepts `--base-url`/`--api-key` for API key accounts.

**What could be verified, by reading the code:**

- It **knows about and protects `mcpOAuth` explicitly**. Comments in `src/claude.rs`:
  *"deleting the live file (and its unrelated `mcpOAuth`) outright"* (as a risk to avoid) and
  *"keeping unrelated keys like `mcpOAuth`"*. In `src/keychain.rs`: *"`account = "unknown"` holds MCP
  tokens (`mcpOAuth`), not the login"*.
- It documents the scope of the swap: *"A swap replaces those two in place and leaves the rest of `~/.claude/`
  intact"* — the two being `.credentials.json` and the `env` block of `settings.json`.
- **Unresolved point of attention:** the code uses a symlink (`symlink_metadata`,
  `force_link_profile_credentials`). Claude Code issue #76561 reports that credential writes
  **replace symlinks** — worth checking before trusting it.

**Partial verdict:** a design aware of the right risks, and the MCP plugin is the most interesting feature
of the whole survey (swapping accounts from inside the session, without an extension). But the acceptance test
remains pending an interactive session.

---

## 3f. Test 7 — better-ccflare (with browser login)

Compiled from source (`bun install` + `bun run build`; the binary comes out in `apps/cli/dist/`, not in
`dist/`). Run with `BETTER_CCFLARE_DB_PATH` pointing at a throwaway database.

**Account registration:** it required OAuth in the browser. The path of least friction was
`POST /api/oauth/init` → the user opens the URL and authorises → `POST /api/oauth/callback` with
`{sessionId, code}`, accepting the code in the `code#state` format.

⚠️ **The OAuth session lives 10 minutes.** Two attempts expired before completing. The code also
burns along with it, because it is tied to that session's PKCE challenge.

### Latency — the lightest of all

Measured with the baseline redone **on the same account and at the same moment**, to be fair:

| Route | Measurements | Average |
|---|---|---|
| Direct (account 2, now) | 4615, 5478 ms | **5047 ms** |
| Through better-ccflare | 5082, 5166 ms | **5124 ms** |

**Overhead of ~77 ms (+1.5%)** — within the noise. It is the lightest proxy of the tested set.

### Four strategies, all functional

`GET /api/strategies` returns `["session","least-used","session-affinity","session-drain-soonest"]`, and
all of them switch live via `POST /api/config/strategy`. **The original ccflare had only `session`** — the author
had removed the others citing ban risk. The fork restored the range, confirming in practice
that that removal was opinion, not a technical constraint.

### Other findings

- **`/health` returns HTTP 503 when the pool is empty.** Whoever puts that endpoint behind a
  supervisor or container healthcheck will get a restart loop before the first registration.
- It reads the real rate limit from the headers: `allowed_warning (2076m)`, with `rateLimitReset` in ISO.
- It counts ~6 requests per `claude -p`, against teamclaude's 3 — different granularities.
- **`mcpOAuth` acceptance test: passes trivially** (hash `786d3c8f9cbb7161` before and after).
  Expected: proxies do not touch `~/.claude/`.

---

## 3g. Correction to the risk model: new grant ≠ revocation

**Empirical discovery of this round.** After minting a completely new token family for
account 2 via OAuth in the browser, I checked claude-swap's vault:

```
2: account-b@example.invalid
   • stored backup: fresh, refresh token yes, expires 23:53
```

**The stored copy remained valid.** In other words:

| Action | Effect on the other copies |
|---|---|
| `claude auth logout` | **revokes** the family — all copies die |
| New OAuth login (browser) | **parallel grant** — the existing copies survive |
| Use of the refresh token | rotates: whoever holds the old copy becomes obsolete |

That corrects the warning I had given. The real danger of registering an account in several tools
**is not the registration itself** — it is two of them *renewing* the same token concurrently. Registering is
safe; leaving two proxies active over the same accounts is what is not.

---

## 3h. Test 8 — clauth, complete (seeding the profile, without TUI and without browser)

The TUI and `clauth login` required interaction. **Worked around by seeding the storage directly**, after
discovering the structure in the source:

```
~/.clauth/profiles.toml              →  profiles = ["conta2"]
~/.clauth/profiles/conta2/credentials.json  →  copy from claude-swap's vault
~/.clauth/profiles/conta2/config.toml       →  empty (all fields are Option/default)
```

Immediate recognition, with the plan read from the credential: `conta2  Max`.

### JSON interface — the best in the survey

`clauth status --json` returns `schema: 1`, with `active_profile`, `pending_switch`, `wrap_off`,
`refresh_interval_ms` and, per profile: `name`, `active`, `provider`, `tier`, `has_live_session`,
`auth_status`, `fetch_status`, `stale`, `fetched_at`, `next_refresh_at`, `auto_start`,
`bell_threshold`, `fallback`, `windows`, `third_party`.

### MCP server — the most original feature in the survey

`clauth mcp` answers JSON-RPC and exposes **five tools**:

| Tool | What it does |
|---|---|
| `list_profiles` | cached usage, **zero quota** |
| `which` | which profile owns the session's credential |
| `switch` | re-points the global active profile |
| **`delegate`** | **sends a headless prompt to another account** — spends its window, depth lock of 1 |
| `delegate_result` | fetches the result of a background `delegate` |

`delegate` makes the account swap unnecessary: you use the other account's quota **from inside the current session**.
It is a better answer to the original problem than a selector.

### Third source on the live session

The MCP's instructions state, about `switch`:

> *"repoints the global `~/.claude` credentials THIS session reads; **Claude Code reloads them on its
> next token refresh**, so this session would start acting as the switched profile mid-task."*

It is the most precise statement I found, because it says **when**: at the next token renewal, not
instantly. It lines up with claude-swap issue #47.

---

## 3i. Test 9 — clankermux

A third-generation fork (ccflare → better-ccflare → clankermux). Compiled with bun; isolated by
`CLANKERMUX_DB_PATH` and `CLANKERMUX_CONFIG_PATH`. Registration by browser OAuth, the same flow
`POST /api/oauth/init` → authorise → `POST /api/oauth/callback`.

| Metric | Value |
|---|---|
| Latency | 4905, 5567 ms → average **5236 ms** |
| Overhead over the baseline (5047 ms) | **+189 ms (+3.7%)** |
| Strategies | **2** — `session`, `least-used` |
| `/health` | identical shape to better-ccflare's (same lineage) |

**It has fewer strategies than better-ccflare** (2 against 4), despite being the most recent fork.

---

## 3j. Final latency table

All measurements with the same prompt. The baseline was redone on account 2 in the same period as the
proxy tests, for a fair comparison.

| Route | Average | Overhead |
|---|---|---|
| **Direct** (recent baseline, account 2) | **5047 ms** | — |
| better-ccflare | 5124 ms | **+1.5%** |
| clankermux | 5236 ms | +3.7% |
| teamclaude (Node) | 5581 ms | +5%¹ |
| CC-Router | 6041 ms | +14%¹ |
| tcr **with** `sessionAffinity` | 6150 ms | +16%¹ |
| tcr **default** | 9063 ms | **+71%**¹ |

¹ measured against the earlier baseline (5309 ms, account 1); the difference between the two baselines is ~5%, within the
noise, but it is worth knowing they were not simultaneous.

---

## 3k. [rev.3] Test 10 — MCP tool search behind a proxy

**Question:** does a proxy in `ANTHROPIC_BASE_URL` really eliminate MCP tool search? That
claim supported the "do not use a proxy" decision of [Report 6](06-handoff-and-project-brief.md).

**Answer: it does not eliminate it. It comes off by default and can be turned back on.**

### What the official documentation says

Literal text from the `env-vars` page, about `ANTHROPIC_BASE_URL`:

> *"When set to a non-first-party host, MCP tool search is disabled by default. **Set
> `ENABLE_TOOL_SEARCH=true` if your proxy forwards `tool_reference` blocks.** As of v2.1.196, Remote
> Control is disabled when this points at a host other than `api.anthropic.com`."*

These are **two different restrictions**, and only one can be undone.

### Method — without risk to the credential

1. Isolated `CLAUDE_CONFIG_DIR`, seeded with a **fake** credential (the real token never leaves)
2. Synthetic stdio MCP server exposing **60 tools**
3. Local HTTP server that **only captures** the `tools` field of the body and returns 400
4. The same question in both scenarios, varying only `ENABLE_TOOL_SEARCH`

Claude Code 2.1.222.

### Result

| Metric | Default | `ENABLE_TOOL_SEARCH=true` |
|---|---|---|
| Tools sent in the body | **81** | **10** |
| Of the 60 synthetic ones, how many were sent | 60 | **0** |
| `ToolSearch` tool present | no | **yes** |
| `DeferredToolPlaceholder` present | no | **yes** |
| Body size | **116,970 bytes** | **73,048 bytes** |

With the variable on, the 60 tools were kept behind the search and the body shrank **37%** — the same
behaviour as a direct connection.

### Conclusion, and the condition it imposes

Search **works** behind a proxy, but with a hard requirement: the proxy has to forward the
`tool_reference` blocks **without modifying them**. The gateway protocol reference is explicit — *"a gateway
that rewrites or redacts request bodies for content inspection breaks the pairing the same way
stripping does, so inspect without modifying."*

**What remains lost for good: Remote Control.** Since v2.1.196, disabled under a custom base URL,
with no escape variable.

---

## 4. What can be tested automatically

| Tool | Automatable? | How |
|---|---|---|
| **claude-code-profiles** / config-dir family | ✅ **proven** | seed `CLAUDE_CONFIG_DIR` with both files |
| **teamclaude** | ✅ **proven** | `teamclaude import --from <vault file>` |
| **CC-Router** | ✅ likely | its `setup` reads `~/.claude/.credentials.json` on Linux |
| **caam** | ✅ likely | imports auth files (`caam auth import`) |
| **ccs** | ⚠️ partial | detects a native login, but the surface is large |
| **better-ccflare** | ⚠️ partial | Claude accounts require OAuth in the browser |
| **CliGate** | ⚠️ partial | has `/accounts/import`, but requires Node ≥24 and Electron |
| **CRS** | ❌ | requires Redis and manual pasting of an authorization code |

**The only non-automatable one — now resolved by the user:** ✅ **the swap takes in an already open VSCode
session.** Verified on 2026-08-04 with the panel open, swapping accounts from outside and testing one after the
other, **without reloading the window**. See [Report 4 §4](04-vscode-feasibility.md).

---

## 5. Conclusions

1. **The `CLAUDE_CONFIG_DIR` mechanism is solid in the CLI** — and it is still the path documented by
   Anthropic. Its problem is only inside the VSCode extension (issue #30538).
2. **Identity and credential are separate things.** Any tool that swaps only one of the two
   leaves the state inconsistent.
3. **The overhead of a proxy is small**: 272 ms, ~5%. It is no reason to discard the approach.
4. **Account pinning by URL works** and is the cleanest path for a selector in VSCode — much
   better than swapping the credential, because there is no contested file and no race risk.
5. **A `claude -p` spends 3 requests**, not one. Relevant for whoever calculates consumption.
6. **Account 1 is at 82% of the week** and account 2 at 2%. claude-swap's automatic swap threshold is
   90%, teamclaude's is 98%.

---

## 5b. Conclusion of the investigation

With the confirmation that the swap applies in a live session, the decision closes:

**Use claude-swap, and only it.** It passes the `mcpOAuth` acceptance test, renews idle accounts,
implements Claude Code's own lock protocol (important with several editors open), and the
swap is picked up by the VSCode session without a reload. No proxy is needed — and proxies cost from 1.5%
to 71% in latency, besides disabling MCP tool search when they use `ANTHROPIC_BASE_URL`.

> **[rev.3] Correction to the last sentence.** MCP tool search is **not** lost: it comes off by
> default and comes back with `ENABLE_TOOL_SEARCH=true`, as long as the proxy forwards the `tool_reference` blocks
> intact. Measured in [Test 10](#3k-rev3-test-10--mcp-tool-search-behind-a-proxy).
> What a proxy really loses, for good, is **Remote Control** (v2.1.196+).
>
> The conclusion of this section remains valid **for individual use** — the latency argument is enough. It
> does not survive the team requirement, for the technical reason in section 1 of
> [Report 7](07-feature-catalogue-and-schedule.md).

**The VSCode extension we imagined at the start does not need to exist.** What would remain of it — a selector —
is already solved by `cswap switch` in a terminal. If you want something more integrated, the path is **clauth's
MCP plugin**, whose `delegate` tool lets you use the other account's quota from inside the conversation,
without swapping anything.

**Operating rules that came out of the incidents:**
1. Never `claude auth logout` with managed accounts — it revokes the token family.
2. Close the editors before `cswap add` — the capture cannot compete with a live session.
3. Check with `cswap list --token-status`, not with `cswap list`.
4. Never two credential managers at the same time, nor two proxies over the same accounts.
5. Make the backup first: `cp ~/.claude/.credentials.json ~/.claude/.credentials.json.bak-$(date +%F)`.

---

## 6. Cleanup done

- teamclaude server shut down.
- Seed files with plaintext tokens **erased with `shred`**.
- What remains in the scratchpad, **containing tokens**: `cfg-1/`, `cfg-2/` and `teamclaude.json`.
  To purge: `rm -rf <scratchpad>/{cfg-1,cfg-2,teamclaude.json,tc}`
- Nothing was installed on the system: teamclaude lives only in `<scratchpad>/tc/node_modules`.
- State checked at the end: live account intact, both in the vault `ok`, 7 MCPs present,
  the credential's `mtime` unchanged.
