# Report 13 — Community findings: issues, PRs and code of the 13 projects

> **Date:** 2026-08-07 · Survey by **six research agents** in parallel, with an authenticated `gh` CLI
> and a shallow clone of each repository. Every claim carries an issue/PR number, a file path
> or a constant — so that nothing needs to be researched again.
>
> **Scope:** what the community reports and what the code does, **beyond** what reports 1–3 and 5 already
> recorded. Complements [R12](12-technical-sheets-and-catalogue.md), which is each project's data sheet.
>
> **Organised by theme, not by project** — the problems cut across projects, and that is how they
> reach whoever builds.

---

## Index

| § | Theme |
|---|---|
| 1 | [Enforcement: 19 cases, and what separates those who fell from those who did not](#1) |
| 2 | [Fingerprint: what Anthropic observes, measured](#2) |
| 3 | [The token life cycle: how accounts die](#3) |
| 4 | [Renewal coalescing: four implementations, one pattern](#4) |
| 5 | [The credential on disk: locks, writing, merge](#5) |
| 6 | [Windows](#6) |
| 7 | [Authentication and distribution](#7) |
| 8 | [Reusable code patterns](#8) |
| 9 | [Operational traps](#9) |
| 10 | [Corrections to earlier reports](#10) |

---

<a id="1"></a>
## 1. Enforcement: 19 cases, and what separates those who fell from those who did not

Source: `Wei-Shaw/claude-relay-service` (CRS), the only repository in the survey with confirmed
bans. All reports are **self-declared by users**; none has confirmation from Anthropic.
They prove temporal association, not cause.

### 1.1 The table of cases

| Issue | Date | Accounts lost | Time until it fell | Declared topology | People | Recovery |
|---|---|---|---|---|---|---|
| **#587** (`viktorcao`) | 2025-10-17 | 2 Max 20x, one after the other | — | — | — | Automatic refund only via Stripe/web; App Store/Google Play requires a manual request and Apple denies repeat cases |
| **#587** (`fenbie`) | 2025-10-20 and 2025-11-16 | multiple, over weeks | "a few days", then "Max falls the next day" | (a) VPS with a static IP → banned · (b) several US residential IPs → **also banned** | "multi-person, high frequency" | none |
| **#587** (`CaesarC`, `wangxiaobo775`) | 2025-10/11 | +1 each | — | — | — | — |
| **#1048** (`liliie`) | 2026-03-03 | **5 accounts on the same night** | 4 accounts with 3 days of use, 1 with 1 day | — | — | none |
| **#1048** (`WooHao`) | 2026-03-18 | 3 one after the other | — | ruled out "rotating IP / foreign login" as the cause | multi-person | none |
| **#1048** (`Yifan-D`) | 2026-04-03 | 1 | **a few hours** | followed the "stable" tutorial (Cloudflare + Vultr) | — | account bought on Taobao |
| **#1048** (`zen010101`, `GreatAuk`) | 2026-03-03/04 | +1 each | — | — | — | — |
| **#1147** (`taoso`) | 2026-04-12 | 1 | **1 day**, right after the 2nd person | registered by a real person abroad, residential broadband, **all 4 CRS mitigations on** | **2** | none. Consumption **< US$ 10** |
| **#1147** (`xyz-zz`) | 2026-04-16 | 2 | 5 days without paying OK; fell on activating 5x and running code | residential broadband | — | — |
| **#1115** (`butler-85`) | 2026-04-03 | 1+ | **1 day** | "clean" US residential IP bought on Xianyu + anti-fingerprint browser | — | **appealed, denied without justification**. > US$ 200/day |
| **#1115** (`xxvcxxvc`) | 2026-03-27 | 1 | "used it one day and it fell" | AWS Lightsail | — | — |
| **#1115** (`sgyy`) | 2026-03-27 | **0** | — | AWS Lightsail | — | **contradicts the previous one, same provider, 24 h apart** |
| **#1108** | 2026-03-21 | 1 | **stable > 6 months**, fell suddenly | — | "I only write code" (`AndrewC776`) | `zlove2017`: "fell right after Claude updated its version" |
| **#927** | 2026-01-27 | 2+ (`lucasofxxf` confirms 2) | **seconds** | register → chat 20 min → authorise OAuth + upgrade → **banned at the moment of payment** | 1 | none |
| **#917** | 2026-01-22 | 1 | 1 day (error 400) | `wangxinxx`: banned **between payment and the login redirect**. US/UK/SG proxies, all of them | — | none |
| **#907** | 2026-01-18 | **the whole pool, simultaneously** | — | — | — | none |
| **#1116** | 2026-03-26 | 1 | 2 days after the purchase | — | — | — |
| **#1052** (`qsirwyk`) | 2026-03-04 | 1 (Codex/OpenAI) | "2 messages, the next day it did not work" | US VPS | — | — |
| **#1052** (`RedBlackTreei`) | 2026-04-28 | 2 | — | attributes it to **switching VPN node** | — | — |
| **#804** | 2025-12-15 | recurring | — | own US credit card | — | — |
| **#1245** | 2026-07-29 | **0** — 403 `限流控制` | — | — | — | not a ban, it is a rate limit |

**Discard as evidence:** issue **#1134** and the long comment by `AlvinTorres4` in **#587**
(2026-06-17) are **VPN affiliate spam**. The text about "KYC Persona" that appears there has no
corroboration in any other report in the repository.

### 1.2 The three cases of long survival

| Who | Duration | Configuration |
|---|---|---|
| `yunjun199321` (#587, #1048) | **~8 months** (2025-10 to 2026-04), consuming the weekly Max quota **in full** | Vultr Singapore + **Cloudflare orange cloud** (hides the server's real IP) + **Nginx stripping the headers that leak the real IP** + CRS. **No CF WARP** — the protection is only on the client→VPS leg, not VPS→Anthropic (confirmed by him in #587, 2026-03-20). **A single person**, but from 3 regions (mainland China, Singapore, Hong Kong) and up to **5 simultaneous terminals**. Credits it to "the server IP being clean" and recommends adding a clean residential IP (#587, 2026-04-02) |
| `Pyroflux` (#1147, 2026-04-15) | 6 months | **SG account + SG card + SG VPS** — total jurisdictional coherence between registration, payment and network egress |
| `xxvcxxvc` (#1115, 2026-04-03) | survived after having fallen before | paid with a **US App Store iOS gift card**, US account, and **all traffic leaving through the same IP** |

### 1.3 What the data rules out

| Explanation | Counterexample |
|---|---|
| **Infrastructure** | AWS Lightsail appears in #1115 as "very stable" (`sgyy`) **and** "I fell on the first day" (`xxvcxxvc`), 24 h apart |
| **Badly done fingerprint** | the author of **#1147** had **all four CRS mitigations on**, a real account registered abroad, residential broadband, **less than US$ 10 of consumption** — and fell on the day they added the **second person** |
| **A clean network is enough** | `Yifan-D` (#1048) followed the longest survivor's tutorial and fell within a few hours — but the account was **bought on Taobao**. The variable that changed was the **account's provenance** |

**The only axis that the three survivors share and none of the fallen cases has:**

> **a single person · an account of one's own provenance · coherent jurisdiction**

A clean network seems **necessary and clearly insufficient**.

### 1.4 The volume theory

`WooHao` (#1048, 2026-03-18), who burned three accounts:

> *"Pro, x5 and x20 are all **personal** accounts. If you consume more than ~US$ 100/day in a
> sustained way, you are not 'one person'."*

His rule of thumb: a ceiling of **US$ 80–100/day per account**, divided by the number of API keys
(`80 ÷ no. of keys`); deliberate days off after exceeding it; and

> *"**Buy x5 for one person instead of x20 for several**, because Pro almost never falls — one person
> *can* exhaust a Pro."*

Corroborated by: `butler-85` (#1115), banned on the day they went past US$ 200; and `fenbie` (#587), who observes
a **higher probability of falling on Saturdays and Sundays** — a usage pattern that never sleeps.

### 1.5 Recovery

**A single documented appeal in the whole repository** (#1115, `butler-85`), **denied without
justification**. No account reactivated. The refund, discussed only in #587, is about billing and not
about reactivation.

### 1.6 The second vector, from ccs

Independent of CRS, and about Google/Antigravity — not about Anthropic. Recorded because the mechanics are
transferable.

**ccs issue #509** (opened 2026-02-11, closed 2026-02-21, resolved in v7.47.0):

- **Cause:** concurrent use of Gemini and Antigravity **on the same Google account**. Literal upstream error:
  `Failed to login. Message: Gemini has been disabled in this account for violation of Terms of Service.`
- **Second vector, from the maintainer himself (`kaitranntt`):**
  > *"When an account hit 0% quota (429 error), please pause it and wait for the quota to be back then
  > resume. **Keep requesting when quota already exhausted will get your account marked by upstream.**"*
- **How to tell a ban from a verification** (comment by `CwithW`): open the Output panel → Antigravity.
  If it says *"disabled … contact Google Cloud Support"* → banned. If it says *"click this link to verify
  your account"* → just an account verification.
- **Scale:** `josephyooo` — *"~300 requests and 16M tokens with Sonnet 4.6 in 3 days and my account was
  disabled"*. `ruan-cat` (contributor) — 3 accounts. `anaughtyboy` — 2 accounts.

**Issue #524** (2026-02-11) formalises it:

> *"Community reports confirm a **second** account ban vector beyond cross-provider overlap: repeated
> rate limit hits without backing off cause the provider to interpret usage as abuse."*

**Issue #622** (2026-02-24 → 2026-02-26), *"[CRITICAL] Do not use Agr OAuth in CCS"*: Antigravity
officially withdrew support for third-party OAuth. The project's response was **not** to remove the
provider — it was a **responsibility gate**: `src/cliproxy/auth/antigravity-responsibility.ts`,
an interactive 4-step confirmation ending in typing exactly `I ACCEPT RISK`, a versioned ack
(`ANTIGRAVITY_ACK_VERSION = '2026-02-24-antigravity-oauth-v2'`), bypass via `CCS_ACCEPT_AGY_RISK=1` or
`--accept-agr-risk`.

### 1.7 Zero bans in the credential-swap projects

In `claude-swap`, a search for `ban|banned|suspend|enforce|terms of service|ToS|violat|flagged|account
closed` across **217 issues and 398 comments** returns only #31 and #58 (questions) and one ToS comment.
**No incident.**

In `CliGate`, no mention of ban/封号/风控 — but the user base is tiny (271 npm downloads/month),
so the absence is not evidence.

In `better-ccflare`, no real incident — but two **preventive warnings** from the project itself:

- `bcf/README.md:403` — Claude OAuth accounts are **automatically excluded** from Codex CLI traffic
  because *"Anthropic bans these when used outside Claude CLI"*.
- `bcf/docs/api-http.md:1124` and `docs/index.md:27` — *"⚠️ **WARNING:** Only use the session strategy.
  Other strategies can trigger Claude's anti-abuse systems and result in account bans."*

---

<a id="2"></a>
## 2. Fingerprint: what Anthropic observes, measured

### 2.1 The community's most cited diagnosis

`qyb` (CRS #1048, 2026-03-06):

> *"Fighting risk control has no future. **The point where CRS most clearly loses to
> sub2api is that the header fingerprint was not normalised.** With several CC clients of different
> versions served by CRS, from the server side it looks like the *same device/account* upgrading and
> downgrading CC repeatedly. […] I think the correct use of CRS today is to split an Ultra account among
> a few people, **strictly tying one CC client to one server OAuth client**."*

An important note: this comment is from **March 2026**, **three months after** CRS implemented
normalisation (commit `49645e8`, 2025-11-28) — either he did not know about the feature, or he considers it
insufficient.

### 2.2 The client version travels in the request body

Discovered by accident (CRS #913 → commit `645ab43` of 2026-01-22; also #1103 and #972). From
Claude Code **2.1.76** on, in `-p` mode, the client injects a text entry into the `system` array:

```
x-anthropic-billing-header: cc_version=2.1.76.b57; cc_entrypoint=cli; cch=00000;
```

**The exact client version does not travel only in the User-Agent — it travels in the body.** CRS removes it before
forwarding (`_removeBillingHeaderFromSystem`, `claudeRelayService.js:1250`), but `cc_version` is
**hardcoded as `2.1.15.c5a`** in the validator — the author of #972 points out that this does not scale.

In #913, `next68` mentions `CLAUDE_CODE_ATTRIBUTION_HEADER: "0"`, an **undocumented** variable extracted
from CC's code, and asks whether it affects risk control. **No answer.**

### 2.3 The exact User-Agent buys a more permissive rate limit

`realiti4` (claude-swap #103, 2026-07-11):

> *"If we send the exact User-Agent used by Claude Code, we don't seem to have this rate-limit problem.
> **Anything other than that exact Claude Code User-Agent gets a much stricter limit.**"*

He **refused to implement it**, over *"possible ToS concerns"*, and shipped adaptive polling in v0.20.0.
Long tests: the stricter limit behaves like a **sliding request budget on an hourly
scale**, not like a short retry penalty.

### 2.4 What CRS actually normalises

`src/services/requestIdentityService.js`, applied **unconditionally** in
`_applyRequestIdentityTransform()` (`claudeRelayService.js:1596`, **no toggle**):

**(1) Pinning of the Stainless headers per account.** The 8 headers of the Anthropic SDK —
`x-stainless-{retry-count, timeout, lang, package-version, os, arch, runtime, runtime-version}` — of the
**first** client to use the account are written to Redis with `SET key NX`
(`fmt_claude_req:stainless_headers:<accountId>`, line 165).

> `NX` = write-once-only, **no TTL, never updated**.

All following requests have these headers **overwritten** by the stored set
(`applyFingerprintToHeaders`). Requires ≥ 4 fields (`MIN_FINGERPRINT_FIELDS`); below that it passes raw with
a warning. Re-emits with the correct capitalisation (`X-Stainless-OS` etc.) via `STAINLESS_HEADER_CASE_MAP` —
Node lowercases incoming headers, and restoring the casing matters.

**Practical effect:** a single OS/architecture/runtime pair per account, **frozen at the first user**.

**(2) Normalisation of `metadata.user_id`.** `rewriteUserId()` (line 303): keeps the client's `deviceId`,
injects the account's **real** `account_uuid`, and replaces the session with
`sha256(accountId + '::' + sessionId)` formatted as a UUIDv4 (`formatUuidFromSeed`). Supports both
formats — the old `user_{deviceId64hex}_account_{uuid}_session_{uuid}` and the JSON
`{"device_id","account_uuid","session_id"}` of CC v2.1.78+ (`metadataUserIdHelper.js`).

> **Hole:** the client's `deviceId` **passes through intact**. N users = N device IDs on the same account.
> Only the **opt-in** toggle `useUnifiedClientId` closes this — and it was precisely the one the author of #1147
> already had on when they fell.

**(3) A header whitelist, not a blacklist.** `headerFilter.filterForClaude()`
(`src/utils/headerFilter.js`) lets **18 headers** through. Everything else is dropped, including
`x-forwarded-for`, `x-real-ip`, `cf-ray`, `cf-connecting-ip`, `cf-ipcountry`, `true-client-ip`,
`cdn-loop` — exactly what `yunjun199321` had Nginx strip. `accept-encoding` is
deliberately **not** passed on (the client's `zstd` breaks axios on Node 18).

**(4) UA fallback:** `unifiedUA || headers['user-agent'] || 'claude-cli/1.0.119 (external, cli)'`
(`claudeRelayService.js:1645`). Defaults in `claudeCodeHeadersService.js:16-30`:
`claude-cli/1.0.57 (external, cli)`, `x-stainless-os: Windows`, `arch: x64`,
`runtime-version: v20.19.2`, `package-version: 0.55.1`.

### 2.5 What nobody has dealt with

- **HTTP/1.1 downgrade** — CRS #654 (`GongLe`, 2025-11-18): *"One option is to downgrade the upstream connection
  to HTTP/1.1 and erase as much fingerprint as possible."* **Never implemented.**
- **TLS / JA3 / JA4 — nothing, in any project.** No issue, PR or line of code in CRS. CRS uses
  axios/Node, so the TLS signature is Node's, which is not the real Claude Code's. Nobody raised it.
  (teamclaude **lost** the TLS fingerprint deliberately in PR #65 — see [R12 §2.5](12-technical-sheets-and-catalogue.md).)
- **Geo:** teamclaude PR #151 (merged 2026-08-04) was born because the upstream answers
  **403 `Request not allowed`** to a request from an unexpected region, citing `anthropics/claude-code#30318`
  (a direct request redirected to `app-unavailable-in-region`, the same one via a proxy succeeding).
  **Anthropic keys something on the source IP** — it is a geographic check, not a throttle, but it is the closest
  hard data point.

### 2.6 Segregation by model

CRS #1199 (2026-06-01, 11 comments): the upstream returns
`anthropic-ratelimit-unified-overage-disabled-reason: org_level_disabled` and constant 429s; the reporter
concludes that CRS's request is being classified as an **external tool call**.

The commenters' finding (`liugang`, `zhaozhonglei`): choosing **Sonnet with a 1M context** triggers an immediate
429, while default/Sonnet/Haiku work. A sign that Anthropic **segregates treatment by
model/window** for OAuth traffic.

### 2.7 The mitigations CRS built, in chronological order

| Date | Commit | What it does |
|---|---|---|
| 2025-07-22 | `dabf3bf` | `claudeCodeHeadersService` — captures the headers of a real Claude Code **per account** and reapplies them. `claude_code_headers:<accountId>`, 7-day TTL. **Monotonic version ratchet**: only overwrites if the UA version is *higher* (`compareVersions(...) <= 0 → return`), preventing the "client goes up and down in version" effect |
| 2025-09-03 | `39c49fe` | `useUnifiedUserAgent` — global cache `claude_code_user_agent:daily` (25 h TTL) with the **newest** UA ever seen. `captureAndGetUnifiedUserAgent()` in `claudeAccountService.js:3249` |
| 2025-09-08 | `e824858` | `useUnifiedClientId` — replaces the **deviceId** part of `metadata.user_id` with a fixed ID per account. `_replaceClientId()`, `claudeRelayService.js:1302`. Preserves the session part for sticky |
| 2025-11-28 | **`49645e8`** | **The central one** — creates `requestIdentityService.js`, replacing a closed binary addon (`runtimeAddon.emitSync('fmtClaudeReq')`) with open code |
| 2025-12-09 → 12-19 | `f5d1c25`, `3b9c96d`, `638d2ff` | **Serial queue of user messages** — serialises requests whose last message is genuine human input (`isUserMessageRequest()` **excludes `tool_result`**), with a **delay between requests**. `638d2ff` brings the per-account toggle |
| 2025-12-21 | `8ec8a59` | `interceptWarmup` — answers low-value requests locally. Literal detection in `warmupInterceptor.js:56`: text `=== 'Warmup'` or containing `Please write a 5-10 word title for the following conversation:` |
| 2026-02-18 | `ce7df12` (issue #990, PR #991) | Recognises **403 + `permission_error`** as a permanent ban. Before, `_isOrganizationDisabledError` only looked at HTTP 400 and the generic 403 branch came first in the `else if` → a banned account went into an **infinite loop** of "unavailable for 1800 s → comes back → 403" |
| 2026-03-18 | `4b34717` | Compatibility with the new JSON format of `metadata.user_id` in CC v2.1.78+ |

**All the anti-ban toggles ship off by default:** `useUnifiedUserAgent = false`,
`useUnifiedClientId = false`, `interceptWarmup = false`, `maxConcurrency = 0`,
`USER_MESSAGE_QUEUE_ENABLED = false`. **Only Stainless pinning is unconditional.**

**There is no per-account concurrency limit for official OAuth accounts in CRS.** The request is issue **#459**
(2025-09-20), **open and unanswered**. `maxConcurrentTasks` exists only for Claude
**Console** accounts (`unifiedClaudeScheduler.js:897`). And the counter leaks: **#744** — parallel
Claude Code subagents do not release the slot, the account locks at 5/5 and **survives a restart** (it stays in
Redis); the reporter's workaround was to clear Redis by cron.

---

<a id="3"></a>
## 3. The token life cycle: how accounts die

### 3.1 The real OAuth parameters, confirmed by three implementations

| Parameter | Value | Source |
|---|---|---|
| Token endpoint | `https://platform.claude.com/v1/oauth/token` | claude-swap `oauth.py:18`; clauth `src/oauth.rs:25` |
| Client ID | `9d1c250a-e61b-44d9-88ed-5944d1962f5e` | claude-swap `oauth.py:19`; clauth `src/oauth.rs:125` |
| Body | **JSON**, not form-encoded: `{grant_type, refresh_token, client_id[, scope]}` | claude-swap; clauth `refresh_body` `:337` |
| User-Agent (clauth) | `axios/1.15.2` + `Accept: application/json, text/plain, */*` | clauth `TOKEN_USER_AGENT` `:83` |
| Scopes (clauth) | reordered into a **fixed canonical order** of 6 tokens, only to match the client byte for byte | clauth `CANONICAL_SCOPE_ORDER` `:96` |
| Expiry buffer | **5 min** — treats it as expired earlier | claude-swap `OAUTH_EXPIRY_BUFFER_MS = 5*60*1000` (`oauth.py:17`) |

clauth arrived at these values by traffic capture against versions **2.1.209 / 2.1.219**,
referenced in a `docs/wire-parity.md` that **is not in the public repository**.

> **The refresh token rotates**, confirmed in the code: claude-swap `oauth.py:135-138` (`if
> resp_data.get("refresh_token"): oauth["refreshToken"] = resp_data["refresh_token"]`), teamclaude
> `oauth.js:86` (falls back to the old one if the upstream does not return one), CC-Router
> `token-refresher.ts:71` (*"CRITICAL: refresh_token ROTATES — save the new one immediately or lose
> access permanently"*).

**An unexplored bonus:** the refresh response may carry `account`/`organization` — **a source of
identity with no extra request** (claude-swap `_parse_token_account`, `oauth.py:163-188`; requires
`account.uuid` as a non-empty string, the rest normalised to str-or-None).

### 3.2 Why caam gave up on renewing — and why that is not evidence

Commit **`1ca325c`**, *"caam-g8mv: Disable Claude token refresh (CLAUDE-006)"*, 2026-01-21. Doc:
`docs/CLAUDE_AUTH_INVENTORY.md`, entry **CLAUDE-006**, from the "caam-nqjf" audit.

**It was never really tried.** The removed code carried `TODO: Reverse engineer or find official
docs`, and the two constants are marked in the file itself
(`internal/refresh/claude.go:26-31`):

```go
ClaudeTokenURL = "https://api.anthropic.com/oauth/token"  // SPECULATIVE - do not use
ClaudeClientID = "claude-code-cli"                        // SPECULATIVE - do not use
```

The grant was **form-encoded** (`url.Values` + `application/x-www-form-urlencoded`).

**Both are wrong** — wrong host and wrong client ID, and the wrong body. clauth renews in production
with the values from §3.1.

Stated reason (`internal/refresh/refresh.go:99-113`): an undocumented endpoint, Claude Code refreshes
internally, and an external refresh *"may cause auth corruption or undefined behavior"*. What remained was the
sentinel `ClaudeRefreshDisabled = true`. It became policy in issue #53 (commit `65f1e17`): caam does not
drive Claude Code's authentication.

Context from the same audit: **CLAUDE-002** removed because *"Claude tokens are OPAQUE, not JWTs"*;
**CLAUDE-001** because `email`/`accountId` disappeared from the `claudeAiOauth` block.

### 3.3 The clauth #52 case — the most important of all six reports

**Three accounts died one after another in two days.** Issue #52, closed by PR #53.

**Diagnosed mechanism:**

> A **long Claude Code session holds the account's token chain in memory** and only re-reads the store
> at token boundaries (~8 h). After a switch, it keeps rotating the chain of the **old**
> account for up to a whole cycle, writing to the live slot, while clauth's refresher rotates
> the stored copies. **Two writers, one single-use chain: whoever refreshes second kills it for
> both.**

**Solution adopted — split the credential:**

```
claude setup-token  →  static token of ~1 year, WITHOUT a refresh token
                    →  THIS is what the switches install in the live slot
                    →  the sessions run on something that CANNOT rotate

the rotating OAuth pair →  stays private to clauth, only for usage polling
                        →  single writer restored
```

**Critical detail, verified live:** `setup-token` **does not replace the OAuth pair** — it carries only
`user:inference` and `user:sessions:claude_code`, so **`/api/oauth/usage` answers 403** for it.

> This fits with the finding in §5.6: a minimal request to `/v1/messages` returns the rate
> limit headers anyway. A 1-year token on the machines + quota via a minimal request is a coherent pair.

### 3.4 The caam #19 case — the guard is not enough

We already recorded that issue #19 showed a Codex account permanently revoked. **The follow-up is
new, and it is the lesson:**

> The reporter **broke an account again with the fix already applied.** The guard only inspects the single live file
> that caam is going to overwrite; **it does not see other processes holding divergent copies of the same
> token family.**

The invariant that comes out of it:

> **A rotating chain needs exactly one in-process holder.**
> Copies of one login are the danger; distinct logins are not.

### 3.5 The architectural objection: caam #66, open

The author's conclusion, and it is a direct objection to a central coordinator:

> Convergence by **mtime/expiry is unsafe** for rotating OAuth used on two machines.

It proposes three modes, chosen **by authentication method, not by provider name**:

| Mode | What it does |
|---|---|
| `replicate` | syncs everything — only for a credential that does not rotate |
| `host-local` | syncs **metadata, never the payload** — **proposed default for rotating OAuth** |
| `handoff` | exclusive transfer in **two phases**, with a lease and rollback |

And it **explicitly rejects a central refresh coordinator**, on the argument that *Claude Code
owns its own refresh life cycle, and serialising that would mean leasing the entire process*.

**Read before closing the server design.**

### 3.6 A long-running process caches the credential in memory — three independent instances

| Case | What happens |
|---|---|
| `codex app-server` (caam #21) | a correct swap on disk is a **silent no-op for days** |
| Claude Code's Agent View supervisor (caam #49) | a daemon outside any profile HOME, leaks requests to the wrong account. The fix injects `CLAUDE_CODE_DISABLE_AGENT_VIEW=1` |
| a long CC session (clauth #52) | re-reads only at token boundaries (~8 h) |

> **The local agent cannot assume that writing the file is the same as swapping the account.**

### 3.7 How a dead account presents itself — and why 403 does not count

**clauth PR #25:** a dead account **often returns 429, not 401**. A poller that treats every 429
as "endpoint busy, I serve the cache" **hides a dead login forever**. A 429 on a token already
expired by the clock now chases the refresh; a confirmed revocation puts the account in the `auth_broken`
quarantine — because **installing a dead token logs out every running `claude` session**.

**clauth #47 (open)** proposes a tri-state probe:

- **Only 401 means a dead token.**
- **403 stays indeterminate** — WAF and the geographic check answer 403 for live tokens.
- **A probe failure is never memoised.**
- If the confirmation refresh succeeds, **the new pair has to be written back immediately** (the probe
  consumed the single-use refresh), via a **surgical JSON update preserving foreign keys such as
  `mcpOAuth`**.

The same issue documents a **deadlock on a headless machine**: while the live link classifies as
`Diverged`, the rotation write is (correctly) refused **and** every auto-switch defers to a TUI that
nobody is going to open. If the live login dies, the machine gets stuck.

### 3.8 Classifying `invalid_grant` — claude-swap's narrow rule

`oauth.py:144-158`. Permanent **only if** `code ∈ {400, 401, 403}` **AND** the body contains `invalid_grant`
or `invalid_client`. Any ambiguity stays **transient**.

> *"A misclassified transient costs one retry, a misclassified permanent would wrongly quarantine a
> live token."*

better-ccflare does the equivalent with a regex, but with two defences against false positives worth
copying (`bcf/packages/proxy/src/handlers/token-manager.ts:130-210`):

```
DEFINITIVE_AUTH_FAILURE_RE = /invalid_grant|invalid_refresh_token|refresh_token_reused/i
```

applied **only to the OAuth error-code segment**, never to the whole message, plus:

- `stripAccountFraming()` — an account named `test_invalid_grant` would take itself down on any failure
- `extractCodeSegment()` — a non-conforming `error_description` cannot fabricate a match

### 3.9 The correct health rule — caam #22

| State | Diagnosis |
|---|---|
| expired timestamp **+ non-empty refresh token** | **healthy / renewable** |
| expired timestamp **without** a refresh token | **critical** |

caam forced critical solely on a `TokenExpiresAt` in the past (`internal/health/status.go`) and issued a re-login
warning without checking `HasRefreshToken` (`internal/warnings/warnings.go`).

### 3.10 The "windowless" 429 — better-ccflare #301

Instrumented by a user, with measurements. **It is a 429 scoped to the request, not to the account.**

| Observation | |
|---|---|
| Headers | **only** `x-robots-tag: none` and `x-should-retry: true`. **Zero** `anthropic-ratelimit-*`, no `retry-after` |
| The same account | served **HTTP 200 two seconds before and 38 seconds after**, same model |
| Retry | 3 attempts in 11.2 s → **3 byte-identical 429 responses**. Not one ever passed |
| Swapping accounts | **does not help** — 85 lines with `failover_attempts=1`; the next account rejects **the same request** |
| Who is rejected | the requests **without project attribution**, arriving seconds after the client's startup `/api/hello` ping — **session initialisation requests**. Normal turns go through |
| Trap | `x-should-retry: true` does **not** work as a discriminator — a genuinely exhausted 5 h window also sends it |

**It looks like an anti-proxy signal in the session handshake.** The real damage was not the failed request (the
client copes) — it was each attempt **benching an account until the pool emptied**, until normal traffic
hit `All accounts are temporarily unavailable`. Fix (PR #375, commits `aef70165`/`99d7ad33`):
stop applying a cooldown in this case (`windowless_429`).

### 3.11 The 529 is a third case, and nobody handles it

**teamclaude #156** (opened 2026-08-04, **zero comments**): a **529 Overloaded** is surfaced
to the client instead of triggering failover. The request is explicit:

- mark a transient failure **at account level**
- **bounded** exponential backoff
- rotate to the next available one
- limit internal retries
- **keep the transient state observable and separate from the quota state**

It cites a fork (`jung-wan-kim/teamclaude`) that already implements it, and PR #21 closed without a merge.

### 3.12 The rule of the two 429s, repeated in three projects

From the teamclaude maintainer, said literally to the author of tcr (issue #111, 2026-07-27):

> *"**The two kinds of 429 need opposite responses**, and getting that wrong burns through every account
> on what was only a momentary throttle."*

| Kind | Scope | Reaction |
|---|---|---|
| **Quota rejection** (`unified-…-status: rejected`) | unequivocally **per account** | **rotate** |
| **Transient rate-limit 429** (RPM/ITPM/OTPM bucket) | **doubtful** — see §3.13 | **never rotate**: absorb and retry on the same account |

Implementation: `pauseAccount(index, retryAfterSeconds)` sets `pausedUntil` **without** setting
`status='throttled'`, so `_isAvailable()` stays true and the selection **never leaves the account**.

The fork `pondzikk/teamclaude` has the other side, in a commit of 2026-07-20: *"don't bench a healthy account
on a low-utilization 'rejected' 429"*.

### 3.13 Per account or per IP? The question remains open

**Nobody has run the decisive test.** Verified via `gh api repos/KarpelesLab/teamclaude/issues/137/timeline`:
after the body there are exactly **two events** — the maintainer's comment on **2026-07-27** and a
cross-reference on 2026-08-04 (issue #156, which only cites #137 to delimit scope). **Total
comments: 1. Reactions: 0.** No PR references #137 or `failoverOnRateLimit`. The issue remains
**open**, with 11 days of silence as of 2026-08-07.

The reporter (`@lawrns`) never came back; runs the patch as an ESM source transform via `module.register()` and
offered a PR. The maintainer would accept it, with `failoverOnRateLimit` **off by default**.

**Attribution correction:** the per-IP scope theory **is not in issue #84**. #84 (`@roderik`,
closed 2026-07-08) has three sentences — 30 agents at full throttle, one account ran out, they were all thrown onto
the next one at the same time, throttle, cascade; answer: *"I'll see to add a storm detection / ramp up."*
**The per-IP scope argument lives in the body of PR #90 and in `docs/proxy-modes.md`.** What #84
supports is the **cache** argument: *"Rotating just moves the same burst to the next account
(thundering herd, #84) and throws away the first account's KV cache."*

**Internal documentation contradiction:** `docs/proxy-modes.md:82` states per-IP scope **as fact** —
*"Some transient 429s key on the proxy's outbound IP, not the account, so rotating accounts doesn't
help"* — and `:91` (sx.org mode) reinforces it: *"on a 429 (**which is IP-based**), immediately retry that
request through sx.org's fresh egress IP."* Meanwhile the maintainer, in #137, says to *"no longer
treat it as settled — it was last confirmed here in June"*.

**The test curl still works.** The `/tc-acct/` path form is deprecated in favour of `TC_ACCT`
(`docs/routing.md`), but it remains implemented for direct calls to the proxy.

---

<a id="4"></a>
## 4. Renewal coalescing: four implementations, one pattern

### 4.1 What `singleflight` alone does not solve

**teamclaude** — `src/account-manager.js:1157-1215` (`ensureTokenFresh`) + `src/oauth.js:37-102`
(`refreshAccessToken`). Three layers:

**A · Gates, before any lock**
- `:1164` — exits if the account does not exist, `type !== 'oauth'`, or there is no `refreshToken`
- `:1166` — if `!force && !isTokenExpiringSoon(expiresAt)` → exits. Threshold of **5 min** (`oauth.js:118-121`)
- `:1178-1181` — **forced-refresh floor**: `force && Date.now() - account._lastRefreshAt < FORCED_REFRESH_FLOOR_MS` (**10 000 ms**, `:13`) → returns without renewing

**B · Coalescing**
- `:1184` — `if (account._refreshPromise) return account._refreshPromise;`
- `:1186` — the leader assigns `account._refreshPromise = (async () => {...})()` **synchronously**; Node's single-threaded event loop makes the check-then-set atomic. **A Go port cannot copy this** — it needs a mutex or a `singleflight.Group`
- `:1210` (`finally`) — `_refreshPromise = null` **unconditionally**, success or failure

**C · Applying the result**
- Success `:1190-1195` — writes `credential`, `refreshToken`, `expiresAt`, **then** `_lastRefreshAt = Date.now()` (arms the floor), then `_onTokenRefresh(idx, tokens)` → persistence
- Failure `:1196-1208` — `err.status ∈ {400,401,403}` → `status = 'error'` (out of rotation until re-login). Any other (network, 5xx after retries, timeout) → **keeps the current token, status untouched**, retries on the next request. **No backoff on the transient path** — a gap

**Retry, inside `refreshAccessToken`:**
- `maxRetries = 2` (up to 3 attempts), `baseDelayMs = 500`, delays 0 / 500 / 1000 ms. Exponential, **no jitter**
- Per-attempt timeout: `AbortSignal.timeout(TEAMCLAUDE_REFRESH_TIMEOUT_MS || 30_000)`. Comment `oauth.js:40-43`: since callers coalesce on a single `_refreshPromise`, **a stuck refresh stalls every request for that account until restart**
- Retries **only** on 5xx (`:69`) and network errors (`:90-97`: `TimeoutError`, `AbortError`, `fetch failed`, `ECONNRESET`, `ECONNREFUSED`, `ETIMEDOUT`, `UND_ERR_CONNECT_TIMEOUT`). **4xx is never retried**
- **Each retry re-POSTs the SAME refresh token.** It is only safe because 5xx/network probably did not consume it. **No idempotency key**

**The gap, stated in the body of PR #139** (merged 2026-07-27):

> `if (account._refreshPromise)` only merges renewals that **overlap in time**. When the token turns over,
> the 401s of in-flight requests arrive **staggered**; B's 401 arrives after A has finished and
> cleared `_refreshPromise` → B sees no promise, forces its own renewal, **rotates the family
> again**. N stale 401s → **N rotations**.

**The 10 s floor is a temporal patch over that hole, not a fix to the coalescing.**

### 4.2 Persistence needs its own serialisation

**teamclaude PR #96** (merged 2026-07-09), `src/config.js:120-146`. `atomicConfigUpdate` is a
read-modify-write of `~/.config/teamclaude.json`. Before the PR **nothing serialised it**:

> when several accounts renewed together, each one read the same file and saved in turn → **only the last
> writer persisted its rotated refresh token**; the others were left with already-rotated tokens and
> failed with `invalid_grant` on restart.

Fix: a module-level promise chain (`configUpdateChain`). **A detail to copy:**
`configUpdateChain.then(run, run)` — a failure **does not block the queue**.

> **Singleflight on the refresh is not enough; the persistence write needs its own serialisation.**

### 4.3 The correct pattern — tcr `src/manager/refresh.rs`

- `Arc<tokio::sync::Mutex<()>>` **per account** in `Manager.refresh_locks` (`mod.rs:386`)
- `refresh_plan(idx, force, now)` (`refresh.rs:132-163`) decides **before** the lock and returns
  `(refresh_token, access_before)` — **a snapshot of the access token it intends to replace**
- After acquiring the lock (`:36`), it **re-checks**:
  ```rust
  if self.access_token(idx) != Some(access_before) { return false; }   // :43-45
  ```
  It is the **compare-and-swap** that teamclaude lacks: a follower queued behind the leader sees a
  *different* token and **skips the whole upstream call** — so it never re-POSTs the already-rotated
  refresh token. **It closes the staggered-401s hole structurally, not by a timer.**
  (tcr calls this "bug #10" in `DESIGN.md`'s internal numbering; the repo has zero issues.)
- **A guard for the case the CAS does not catch:** a **transient** failure of the leader leaves the access token
  *unchanged*, so the CAS passes. That is why the leader stamps
  `refresh_retry_after_ms = now + REFRESH_RETRY_COOLDOWN_MS` (**2000 ms**, `mod.rs:88`) **while still
  holding the lock**, and the followers check it **after** the CAS (`:51-58`). It self-expires
- A **forced success re-arms** the same cooldown (`cooldown_after = force.then(Self::cooldown_deadline)`,
  `:82`), collapsing a herd of force-refreshes on 401 into one rotation. **Folded into the same atomic
  write** as the token installation (`apply_refresh`, `:178-194`), so that clear-vs-rearm cannot
  be overwritten by an ordering slip
- `refresh_plan:159` lets `force && is_expired` **override** the cooldown — a dead token in hand is never
  stuck unable to renew
- Auth rejection (400/401/403) → `status = Error` **plus `grow_error_backoff`** (`:201-214`): the first
  rejection arms `ERROR_REPROBE_BASE_MS = 60 s`, each following one **doubles up to `ERROR_REPROBE_CAP_MS = 30 min`**.
  A transient failure deliberately does **not** back off (it proves nothing)
- **`ensure_fresh_force` returns a `bool`** — `true` only if a new token was really applied. `false`
  (coalesced / suppressed by cooldown / failed) tells the proxy's 401 arm to **rotate account
  instead of retrying a dead token** (`proxy.rs:1084`, `:3683`). teamclaude's equivalent returns
  nothing, and the 401 path retries blindly
- `oauth.rs:236-249` — an **offline refresher** that never contacts the endpoint, used by `tcr status`,
  because a second process renewing **would rotate and therefore revoke** the running server's
  copy. **Directly relevant: only ONE process can hold the refresh token**

### 4.4 The other two implementations

**better-ccflare** — `refreshAccessTokenSafe`
(`bcf/packages/proxy/src/handlers/token-manager.ts:~310-415`) uses
`ctx.refreshInFlight: Map<accountId, Promise<string>>` (`proxy-types.ts:15`, instantiated in
`apps/server/src/server.ts:1106`). Constants: `TOKEN_SAFETY_WINDOW_MS = 30 min`,
`TOKEN_REFRESH_BACKOFF_MS = 60 s`, `MAX_BACKOFF_RETRIES = 10`.

**Its own aggravating factor:** the database write is **asynchronous** (`ctx.asyncWriter.enqueue(...)`, `~330`) and
accounts are re-read from the database **per request** (`account-selector.ts:191`, `getAllAccounts()`):

```
1. Req A renews → Anthropic rotates (providers/anthropic/oauth.ts:162)
                → .finally() deletes the Map entry
                → the database write is QUEUED
2. Req B arrives ms later, reads the accounts from the database — still with the OLD refresh token
3. Req B fires a second rotation with an invalidated token → invalid_grant / refresh_token_reused
4. setRequiresReauth(true) persisted, the account leaves routing (core/src/strategy.ts:57)
```

The code itself documents an adjacent race as an *"accepted race (documented, not synchronized)"*.

**clankermux closes that window** (`cm/packages/proxy/src/handlers/token-manager.ts:118-172, 302-337`):

- `recentRefreshes: Map<accountId, {accessToken, expiresAt, at}>`, `REFRESH_COALESCE_WINDOW_MS = 10_000`,
  `RECENT_REFRESH_MIN_HEADROOM_MS = 60_000`
- **Deliberate order:** joins the in-flight one **first**, only then consults the coalescing cache (the
  in-flight one is always fresher)
- **A guard against serving a dead token:** `getCoalescibleRecentRefresh` only returns a token **different**
  from the one the caller already has — so whoever just took a 401 with their own token still forces a real refresh
- A comment naming the cause: *"two near-simultaneous refresh triggers each holding a stale `account`
  snapshot would race: the first wins and rotates, the second runs with the now-invalidated old token
  and fails with invalid_grant / refresh_token_reused."*
- **`pauseAccountIfActive(accountId, reason, expectedRefreshToken)`** — compare-and-swap on the refresh
  token, so as not to overwrite a just-done re-auth. It is the race that the parent declares accepted
- `OAUTH_REACTIVE_REFRESH_PROVIDERS` — an **allowlist** (`anthropic`, `claude-oauth`, `codex`) for the
  reactive post-401 refresh, because OpenAI-compatible providers inherit a `refreshToken()` that just echoes the
  refresh token as the access token (the Qwen case); a **forgotten denylist would corrupt the credential**

**CC-Router** — `src/proxy/token-refresher.ts:25-44`: the naive form.
`const refreshLocks = new Map<string, Promise<boolean>>()` per `account.id`, `.get` / create+`.set` /
`.delete` in the `finally`. The same overlap-only weakness, **without** a temporal floor and **without** CAS.

**CliGate** — `src/account-manager.js:33` has `refreshInFlight` per e-mail (`:457-471`) **only for
ChatGPT/Codex**. Claude (`src/claude-account-manager.js:256`) and Antigravity
(`src/antigravity-account-manager.js:225`) **have no guard at all**: two concurrent requests
fire two POSTs and two `writeFileSync` (**non-atomic, no temp+rename**) over a rotating
refresh token. That the author has already been burned is in the code: `src/account-manager.js:429-450` handles
`refresh_token_reused`. A 10-min auto-refresh timer
(`src/claude-account-manager.js:335-346`) runs in parallel with the request path, **widening the
window**.

### 4.5 CRS's distributed lock — correct, with two holes

`src/services/tokenRefreshService.js` (143 lines), called from `claudeAccountService.js:280`.

**Correct:**
- `SET token_refresh_lock:claude:<accountId> <uuid> NX EX 60` — atomic, a unique value per attempt,
  60 s TTL (line 23)
- Release by a compare-and-delete **Lua script** (lines 52-58): only deletes if the value matches, preventing
  a slow process from deleting another's lock
- `finally` guarantees the release (line 465)
- The same mechanism for `gemini` and `openai`, separate namespaces

**Hole 1 — the loser does not wait, it guesses** (`claudeAccountService.js:282-304`):

```js
if (!lockAcquired) {
  await new Promise((resolve) => setTimeout(resolve, 2000))
  const updatedData = await redis.getClaudeAccount(accountId)
  if (updatedData && updatedData.accessToken) {
    return { success: true, accessToken: this._decryptSensitiveData(updatedData.accessToken), ... }
  }
  throw new Error('Token refresh in progress by another process')
}
```

No polling, **no check of `expiresAt`**. If the winner's refresh takes > 2 s, the loser reads the
**old access token** and returns it as a success — it does not check whether it is still valid, only whether it exists. **A
60 s lock against a 2 s wait: a 30× mismatch.**

**Hole 2 — `this.lockValue` is an in-memory `Map` of the process** (line 12). If the process dies between
acquiring and releasing, the lock only goes away through the 60 s TTL, and **no other instance can release it**,
because only the original process knows the UUID.

**An inconsistency nobody noticed:** CRS's refresh POST goes to `platform.claude.com` with a
**hardcoded** UA `claude-cli/1.0.56 (external, cli)` + `Referer: https://claude.ai/` +
`Origin: https://claude.ai` (lines 313-321) — a frozen 2025 version, which **follows neither the
unified UA nor the Stainless pinning**. Two identity profiles for the same account.

### 4.6 Nobody solves multi-process

**better-ccflare #351** (closed) enumerates 7 categories of per-process state; item 5 is literally the
refresh mutex:

> *"Two instances can refresh the same account's OAuth token concurrently. **That is a token-refresh
> race against the provider.**"*

**The resolution was to make it noisy, not safe:** PR #376 (heartbeat in `instance_heartbeats`, 5 s
tick, 30 s expiry, `BETTER_CCFLARE_MULTI_INSTANCE=refuse` to fail hard) + PR #377 (docs). Published operational
rule: **one instance per database.**

**And the implementation became a chained bug** (`bcf/docs/reports/guard-phantom-heartbeat.md`): the cleanup of the
`refuse` path **swallows `DELETE` failures** (it only logs a warning). The orphan row carries the `instance_id` of the
previous process, and the filter is `WHERE instance_id != THIS_INSTANCE_ID` — so the new process
**sees its own corpse as a live peer and refuses to start for 30 s**. It chains with #383 (§9.1): the
crash loop generates the orphans that the cleanup cannot remove.

### 4.7 The recipe for Go

```
sync.Mutex per account                     ← not singleflight alone
  ↓ before locking: snapshot of the access token
  ↓ acquire
  ↓ RE-COMPARE: did the token change? → return without touching the network
  ↓ it did not change (transient failure of the leader)? → respect the short cooldown
     that the leader stamped WHILE STILL HOLDING the lock
  ↓ force + expired OVERRIDES the cooldown
  ↓ auth rejection → exponential backoff 60 s → 30 min
  ↓ transient → NO backoff
return bool: false = "I did not renew, rotate account"

+ a separate persistence queue, which does not stall when one item fails
```

`golang.org/x/sync/singleflight` covers **only** layer B. It has `Forget()`, **it does not have CAS** — the CAS is
yours.

---

<a id="5"></a>
## 5. The credential on disk: locks, writing, merge

### 5.1 Claude Code's lock protocol — exact semantics

Single source: `src/claude_swap/claude_locks.py` (187 lines). Origin: commit `55b21ae` / **PR #167**
(merged), **verified against the Claude Code 2.1.218 bundle**, helpers `uKi` (options) and `CKi`
(double acquisition).

> **The three artefacts are DIRECTORIES. The atomicity of `mkdir` is the mutex** — compatible with
> npm's `proper-lockfile`, which is what Claude Code uses.

| # | Function | Path | Staleness |
|---|---|---|---|
| 1 | `oauth_refresh_lock_dir()` | `<config_home>/.oauth_refresh.lock` | **60 s** |
| 2 | `credentials_lock_dir()` | `home.parent / (home.name + ".lock")` → `~/.claude.lock` | **60 s** |
| 3 | `config_lock_dir()` | `<global_config_path> + ".lock"` → `~/.claude.json.lock` | **10 s** |

`config_home` = `CLAUDE_CONFIG_DIR` or `~/.claude`. Lock 3 follows the legacy path if
`<config_home>/.config.json` exists.

**Constants** (`claude_locks.py:46-61`):

```python
CREDENTIALS_STALENESS_S = 60.0   # CC uses stale: 60000
CONFIG_STALENESS_S      = 10.0
TOUCH_INTERVAL_S        =  3.0   # CC touches every 5000 ms; cswap touches faster for margin
DEFAULT_TIMEOUT_S       =  9.0   # PER LOCK → claude_credentials_lock has a worst case ≈ 18 s
```

**Acquisition loop** (`claude_locks.py:102-129`), exact order:

1. `lock_dir.parent.mkdir(parents=True, exist_ok=True)`; `start = time.monotonic()`
2. `os.mkdir(lock_dir)` → success = acquired, leaves the loop
3. `FileExistsError` → **checks the timeout BEFORE the staleness**; if `monotonic() - start > timeout` →
   raises `ClaudeCodeLockTimeout`
4. `os.stat(lock_dir).st_mtime`. `FileNotFoundError` → **immediate** `continue`, without sleeping (the owner
   released between the `mkdir` and the `stat`)
5. If `time.time() - held_mtime > staleness` → `os.rmdir(lock_dir)`; if the `rmdir` raises `OSError`,
   `sleep(0.05)` so as not to spin hot; `continue`. Losing the `rmdir`/`mkdir` race to another
   contender just means another round
6. Otherwise, `sleep(0.25 + random()*0.25)` — 250–500 ms of jitter — and back to step 2

> ⚠️ **Trap:** the staleness uses **`time.time()` (wall clock)** while the timeout uses
> **`time.monotonic()`**. An NTP jump or a suspend distorts the dead-lock judgement.

**While held:** a daemon thread doing `os.utime(lock_dir)` every **3.0 s**, controlled by a
`threading.Event`; on `OSError` the thread returns silently (lock stolen or removed).

**Release** (`claude_locks.py:144-154`): sets the event, `toucher.join(timeout=1.0)`, `os.rmdir`.
`FileNotFoundError` → warning *"Lock %s vanished while held (taken over as stale?)"*. Any other `OSError` →
warning. **The release never raises an exception.**

**`claude_credentials_lock()`** (`claude_locks.py:157-180`): acquires `.oauth_refresh.lock`
**first**, then the legacy `~/.claude.lock`, both at 60 s. Mirrors Claude Code's `CKi`, which under
contention on the legacy one **releases the primary and retries** (telemetry
`tengu_oauth_refresh_legacy_lock_contended`). **Mirroring the pair and the order is what prevents a
cswap ↔ Claude Code deadlock.** Tests: `tests/test_claude_locks.py:134-158`.

**Claude Code's behaviour under contention:** it retries a held credentials lock **5 times** with
jittered sleeps of 1–2 s before giving up (`claude_locks.py:16-17`). Holding briefly is entirely
cooperative.

**Why hold it** (`claude_locks.py:19-25`): Claude Code's refresh reads credentials → POST → saves,
all under the two credential locks. A swap inside that window would be **overwritten by the refreshed token
of the old account**, and the backup just taken would be left with a pre-rotation refresh token. **Under the
lock, Claude Code's own double-checked re-read sees the swapped (non-expired) credential and aborts the
refresh.**

### 5.2 The lock timing trap, measured on Windows

PR #210, comment `a966b0d`. With an acquisition budget of 9.0 s against a staleness of 10.0 s, the Windows
runner spends > 1 s between the `os.mkdir` and the first attempt, and **the wait itself ages the
directory up to the threshold** — the contender **steals a live lock** instead of refusing.

| Budget | Lock age at the start | Result |
|---:|---:|---|
| 4.5 s | 0.0 s | refused after 4.5 s |
| 4.5 s | 1.5 s | refused after 4.5 s |
| 9.0 s | 0.0 s | refused after 9.0 s |
| **9.0 s** | **1.5 s** | **STOLEN after 8.8 s** |

> **Derived rule:** the takeover happens **if and only if** `initial_age + timeout > staleness`.
> The per-lock timeout needs a generous margin against the staleness, **and Windows is where the margin disappears**.

### 5.3 claude-swap's own lock — a separate axis

`locking.py:FileLock` over `<backup_dir>/.lock` (`switcher.py:291`).

| | |
|---|---|
| POSIX | `fcntl.flock(LOCK_EX \| LOCK_NB)` — **advisory** |
| Windows | `msvcrt.locking(fd, LK_NBLCK, 1)` — 1 byte, **MANDATORY** (`locking.py:46-48`) |
| Timeout | 10 s, polling every 0.1 s |
| Reentrancy | **NOT reentrant** (`switcher.py:846`, `1225-1228`, `1689`) — re-acquiring in the same process deadlocks |
| Error | `__enter__` raises `LockError` on timeout |

> **A semantic divergence to handle explicitly in Go:** advisory on POSIX, mandatory on Windows.

### 5.4 The lock order, invariant across the whole code

```
FileLock  →  claude_credentials_lock()  →  claude_config_lock()
```

- **Full switch:** `with FileLock(self.lock_file), claude_credentials_lock(), claude_config_lock():`
  (`switcher.py:5092`). **No network I/O under the locks** (`switcher.py:5090`)
- **Refresh of the active token:** only `FileLock + claude_credentials_lock()` (`switcher.py:2915-2916`); the
  **config lock is narrowed** to wrap only the `_write_credentials` call (`switcher.py:3175`).
  Reason in `switcher.py:2907-2914`: Claude Code holds only the credential locks during its POST, and the
  config lock protects a local read-modify-write with a retry budget of ~10 s on its side —
  holding it through a slow POST would exhaust those retries
- The POST on this path runs **under the locks**, but with an **explicit `timeout_s = 6.0`**, within the
  10 s budget of a concurrent switch's `FileLock` (`switcher.py:3113-3117`)
- **Session profile:** `session.py:863` uses `proper_lockfile(<session>/.claude.json.lock)` on the
  `mcpServers` splice, with a **re-read of both sides after acquiring**, so that a contender does not
  overwrite with its pre-lock snapshot

### 5.5 The TOCTOU guards of the locked refresh

`switcher.py:2900-3200`. **Copy literally:**

1. **Claude Code's own sequence:** locks → re-read → decide → POST → **persist
   unconditionally** → release
2. **Two independent TOCTOU guards under the lock**, because rotation and switch move different
   markers:
   - **identity** — `oauthAccount` from `~/.claude.json`, comparing **e-mail *and* `organizationUuid`**
     (two slots may share an e-mail in different organisations)
   - **lineage** — fingerprint of the refresh token
3. **Refuse to adopt a live blob with an `accessToken` but no `refreshToken`**: a Claude Code `invalid_grant` wipe
   empties the token fields while keeping the metadata (observed in **2.1.181**)
4. **After the POST the grant is consumed**, so the successor **has** to survive in at least one
   store: it tries backup and live, tolerates either failing on its own; if the **live** one fails, it returns
   the sentinel `token expired` instead of serving usage from a credential Claude Code cannot use
5. **Short network timeout under the lock** (6 s), so as not to blow the acquisition budget of a concurrent
   switch

**Credential fingerprint** (`oauth.py:43-59`):

```python
"sha256:"      + sha256(refreshToken)   # when there is a refresh token
                                        # survives access token rotation,
                                        # so two generations of the same lineage compare equal
"sha256-full:" + sha256(content)        # when there is none
```

### 5.6 The `mcpOAuth` merge — there are FIVE keys, and a sixth on the slot side

Origin: **claude-swap #135** (closed) — *"Account switch clobbers live MCP OAuth tokens (`mcpOAuth`)
with the target slot's stale snapshot"*, **PR #145** merged (#144 superseded). Code:
`credentials.py:115-198` + `switcher.py:_prepare_credentials_for_activation` (~line 545). Tests:
`tests/test_switcher.py:7520-7770`.

```python
# credentials.py:125-138
SHARED_CREDENTIAL_KEYS = {
    "mcpOAuth", "mcpOAuthClientConfig", "mcpXaaIdp", "mcpXaaIdpConfig", "pluginSecrets"
}   # THE MACHINE'S OAuth integrations — they rotate independently of any slot;
    # on activation, the LIVE copy is authoritative

ACCOUNT_CREDENTIAL_KEYS = { "claudeAiOauth", "trustedDeviceToken" }
    # the slot's. trustedDeviceToken is enrolled per (device, account)
    # and re-enrolled on every /login
```

**The merge** (`merge_shared_credential_fields`, `credentials.py:168-198`):

```python
composed = {k: v for k, v in target.items() if k not in SHARED_CREDENTIAL_KEYS}
composed.update(shared_fields)   # shared_fields comes from the LIVE credential
```

In other words: the target slot provides **everything except** the five shared keys; the live credential provides
**the five, presence *and* absence** — a shared key the machine no longer has **is not
resurrected** from the slot's snapshot.

**Escape cases:**

- `shared_credential_fields(live)` returns `None` if the live credential is not a JSON credential
  object (absent, malformed, or a raw `sk-ant-api…` API key) → the stored blob is activated
  **verbatim, unchanged** (`switcher.py:558-566`)
- `merge_shared_credential_fields` returns the target untouched if the target is not a JSON object with
  `claudeAiOauth` — managed API keys and opaque legacy formats remain activatable literally
- **Unknown sibling keys stay with the slot (fail-safe)**, but with a debug-level log
  (*"a newer Claude Code?"*), so that a new shared key is noticed instead of silently reintroducing the
  bug (`credentials.py:154-166`)

**Rationale** (`credentials.py:115-122`): restoring an old shared key merely asks for
authentication again; carrying a live field **tied to the account** through a switch would present one account's
credential under another.

**clauth protects `mcpOAuth` structurally, not by a special case:** it never rewrites the live
file field by field — it either replaces it whole with a store, or adopts it whole. The mentions in the code
(`src/claude.rs:271`, `:363`, `src/keychain.rs:147`) are guards against *deleting* the live file (which
would take `mcpOAuth` with it) and against reading the macOS `-a "unknown"` entry, **which holds `mcpOAuth` and not
the login**.

### 5.7 Hot reload: the mtime is the trigger

`credentials.py:692-700`:

> *"Claude Code invalidates its memoized OAuth token only when this file's **mtime changes** or the file
> is absent."*

Confirmed by the maintainer in #47 and #37 (*"Windows and Linux actually don't even need to restart the
extension"*) and in `README:202`. **`os.replace` bumps the mtime even with identical content.**

### 5.8 Claude Code REPLACES the file, it does not write through it

clauth **#9** (closed, rejecting hardlinks): Claude Code **does not write through** the path — it
does an **unlink + a fresh write, with a new inode**, both on re-login and on the Keychain mirror.
Hardlinks were rejected precisely because **a clobbered symlink is visible and re-adoptable, whereas a broken
hardlink silently stops tracking**.

**Consequence for any file watcher** (`src/watchdog.rs` + `src/runtime.rs:2607`):

> **Watch the parent directory, never the file.** Every publish is a `rename(2)`, which unlinks the watched
> inode; inotify then drops the watch (`IN_DELETE_SELF` / `IN_IGNORED`) with nothing re-arming it —
> **a file watch survives exactly one write**.

**How to know the write has finished:** parse and **skip if `claudeAiOauth` is `None`` — `{}`
deserialises without error because the field is optional, so **requiring presence is the test for "Claude
Code's write has finished"**.

**Who wins when the two sides diverge** (`resolve_credential_winner`, `:2702`):

> **mtime is the primary signal; `expires_at` only breaks ties.**
>
> Documented rationale: *expiry is a property of the token, not of which login the user made last* — a
> forced rotate-all would stamp a marginally larger `expires_at` and **silently discard Claude Code's fresh
> login**, burning its chain.

**Exception:** if the installation source is `session-token.json` (the static ~1-year mint from
`claude setup-token`), **a divergent runtime is never adopted** — it keeps the canonical one and relinks.

**clauth's production timings:** 200 ms debounce · 500 ms cooldown measured **from the end** of the last
reconcile (otherwise the reconcile re-triggers itself, because it writes inside the watched directory) ·
30 s fallback. In no-symlink mode, a byte-for-byte mirror with a **1 s** poll — and the comment says
why 1 s: *every extra second is another window in which a 401 could revoke an already-rotated
chain*.

**Refusal on installation** (`src/claude.rs:445`, under the state lock): if the live path is a regular file and
the bytes **differ** from the target:

```
bail!("refusing to replace .credentials.json: live file differs from profile '{name}'; resolve in TUI first")
```

**It never overwrites blindly.**

**A classification that tolerates the clobber** (`src/claude.rs:212`, `classify_link_at`): if it is not a symlink,
it does **not** call it divergence — it compares the live file's OAuth **access token** against the stored one.
Equal → considered linked. That was the fix in PR #4 (macOS asked for "credentials not captured" on every
switch). `live_login_is_stored` (`:318`) formalises both sides: a **structural** half (a symlink in the live
slot belongs to clauth by construction) + a **content** half (token equal to one of the stores) — and the
comment says that **the content half is what carries Windows**, where the live slot is always a copy.

### 5.9 The atomic write fails 44 % of the time on Windows

**claude-swap PR #158.** 4000 cycles of `tmpfile → replace` in a directory scanned by Defender:

| | |
|---|---|
| **Failures** | **1779 of 4000 (~44 %)** |
| Codes | 5× `ERROR_ACCESS_DENIED` · 32× `ERROR_SHARING_VIOLATION` · 33× `ERROR_LOCK_VIOLATION` |
| Worst-case latency | 33 ms |
| Correlation | with machine load |

**Fix** (`fsutil.py:22-58`, `replace_with_retry`): 10 attempts, a 2 ms backoff doubling up to a ceiling
of 250 ms, **on win32 only**; genuine errors (missing source, cross-device) surface on the first attempt.
Follow-up commit `c6ce266` extended it to the transfer.

> **Still open there:** the `os.replace` of **directories** in `switcher.py` were not covered (PR #158,
> "Deliberately out of scope"). Go's `os.Rename` has exactly the same problem.

### 5.10 `~/.claude.json` is a trap in both directions

- **Volatile fields break identity by whole-file hash.** `changelogLastFetched` is rewritten
  on every session (caam #11 / #13). Fix `c4d61bc`: hash **only `oauthAccount` / `userID` + the
  tokens**
- **A cached `oauthAccount` block makes Claude Code report the wrong account *after* a correct
  switch** (clauth #17). Fix `f3b754a`: **delete the block on every switch** so that CC re-derives it
- **claude-swap #43:** swapping only the token was not enough — the extension reads `oauthAccount` from `~/.claude.json`,
  saw a divergence and **opened the login screen, reverting to the previous slot**. cswap's current
  answer is to splice the `oauthAccount` block into `~/.claude.json` (`switcher.py:5227` and `5483`)
  **under `claude_config_lock()`**. For Windows + VSCode this is mandatory: **credential and identity in the
  same locked step**
- **In Claude Code v2.1.81, `~/.claude/.credentials.json` may not exist** — authentication lives in
  `~/.claude.json`, which is "optional" (reporter of caam #11)
- **caam #16:** `.credentials.lock` **has to be a real file per profile** — symlinking it makes two
  Claude sessions flock the same path and serialise, defeating the purpose. And `.claude.json`
  **has to be real** because Claude Code rewrites it on every run

### 5.11 claude-swap's open holes worth inheriting already solved

| Issue | What nobody solved | What to do on day 1 |
|---|---|---|
| **#218** (open) | **A dead-token strike with no way out**, node-local and tied to the fingerprint. Two nodes with a byte-identical credential gave opposite verdicts. The condemning node does not recover: the strike only clears on a fingerprint change, the fingerprint only changes on a refresh, and a struck slot never refreshes. `cswap import --force` from a good copy did **not** clear it. Only a re-login broke it — and that rotates the lineage the other nodes were using | **An explicit verb to clear a strike.** A strike with a TTL and a re-test, never permanent; an operator import overrides it |
| **#187** (open) | The session profile holds a **newer** refresh generation than the backup (claude rotates inside the profile without syncing back). On expiry with no live process the collector falls back to the backup, that old refresh returns `invalid_grant`, and the account is marked dead **without the profile's lineage ever having been tested** | Record **which store holds the newest lineage**; never condemn lineage A with evidence from store B |
| **#217** + **#206** + **#161** (all open) | The active slot is probed with the "live" credential; when the active one is a `CLAUDE_CONFIG_DIR` profile, that resolves to the **default** profile's token — one account's quota is shown and decided under another's name. **Measured: 10 %/25 % shown for slot 3 belonged to slot 1; the real value was 22 %/9 %.** The lockstep guard did not fire because the `resets_at` differed by microseconds. And #206 is the write side: `switch` writes to the default profile's Keychain and to the session profile's seed file — *"when either side later refreshes, the OAuth rotation invalidates the other's copy"* | Resolve the credential per profile **on read and on write**; validate every sample against the slot's `email + organizationUuid` and **discard the divergent ones** |
| **#208** (open) | A value frozen by a 429 is consumed as an exact measurement; the active account at 96 % **never fires the threshold** | **Attach age and confidence** to any value used in a threshold test. A monotonic lower bound is safe for "is it a good target?" and **unsafe** for "should I leave here?" |
| **#220** (open) | The `/api/oauth/usage` limiter keys on the **account**, not on (token × UA) | Do not plan the polling budget as per-token; have a manual `refresh` that ignores plans and TTL |
| **#165** (open) | No explicit recovery for an expired token held by a live process | A `recover` verb that **asks the owner itself to refresh**, with a re-read and an identity check afterwards |
| **#90** (open) | No supervision as a service. **On Windows it is Task Scheduler, and nothing exists** | A service installer from the start |
| **#107** | No `login` of its own; still requires the logout/login/add dance | A coordinator that does the browser OAuth by itself eliminates the dance **and the risk of #117** |
| **#194** | Accounts with extra-usage headroom treated as exhausted | Model extra-usage as a **last-resort target**, not as exhaustion |
| **#157** (closed, PR #160) | The 10 s cross-process claim (`lastAttemptAt`) was **shorter than the path it protected** (5 s usage + 10 s refresh + 5 s retry, plus a 250 ms/account stagger). Two collectors raced for the same row | Their fix, copyable: a separate `claimUntil` lease of **90 s** + **a random `claimId` as a fencing token**; accept a result only if **the slot identity AND the claimId** still match **under the file lock**; an atomic commit of the measurement + the next plan; clear the lease on success, failure **and** sentinel; **revoke the claim when the credentials are refreshed** |
| **#117** / PR #121 | The backup at the moment of the switch can capture the **wrong** account when a live session writes its token midway | An ownership check that **fails open** when it cannot verify |
| **#95** | The same account on several PCs + long hibernated sessions + repeated "2 → 2" switches, each logging "Backed up / Wrote / Updated" | A **self-switch that re-does the backup** is exactly the slot-poisoning shape of #79/#117 — detect it and turn it into a no-op |
| **#96**, **#105**, **#192** (closed) | usage freezes when claude rotates inside the profile · accounts with a dead refresh froze and retried forever with no "re-login needed" signal · shared session items pointing at an unresolved path, and **Claude Code's single-hop atomic write silently detached dotfile-managed settings** | — |

---

<a id="6"></a>
## 6. Windows

### 6.1 Where the credential lives — solved, and in the best way possible

`credentials.py:635-690` (`_write_oauth_credentials`), literal comment: *"Linux/WSL/Windows always
write the file"*. Path in `paths.py:80-82`:

```
<CLAUDE_CONFIG_DIR or %USERPROFILE%>\.claude\.credentials.json
```

- **DPAPI: nothing.** A grep for `DPAPI|CryptProtectData|win32security|icacls|ACL` in claude-swap returns
  zero
- **Credential Manager: tried and abandoned.** Issue #45 — `CredWrite` fails with **error 1783** ("The
  stub received bad data") because Credential Manager stores in **UTF-16** and the limit is ~2500 **bytes**
  = ~1250 characters; a 1510-character `.credentials.json` = **3020 bytes** and overflows. Migrated to
  base64 `.enc` files in **PR #46 / v0.11.0**; write→verify→delete migration in
  `migrations.py:133-260` (`migrate_windows_keyring_to_files`)
- **An easy asymmetry to get wrong:** `paths.py:42-53` → `%USERPROFILE%\.claude.json` — in the **home**, not
  inside `.claude\`. **Except** if `<config_home>\.config.json` exists (legacy takes precedence)
- cswap's backup root on Windows: `~/.claude-swap-backup`, **no XDG** (`paths.py:90-108`)

### 6.2 The hole nobody closed: permissions

**In claude-swap, *every* `os.chmod(0o600)` sits behind `if sys.platform != "win32"`** — nine places:
`credentials.py:471,487` · `session.py:591,596,614` · `mappings.py:123,132` · `settings.py:470,479` ·
`migrations.py:92` · `transfer.py:119`. The file inherits the parent directory's ACL and nothing more.

**In clauth, `.mode(0o600)` and `mkdir_700` are `#[cfg(unix)]`**; on Windows they degrade to
`std::fs::write` + rename **with no ACL restriction at all**. Their README is precise in saying "0600
permissions **on Unix**".

> **A concrete opportunity:** a DACL restricted to the user's SID, and/or DPAPI (`CryptProtectData`) for the
> vault at rest. It would be the **first project in the survey** to do so.

### 6.3 `claude` on Windows is a shim, and three projects tripped over it

| Project | Symptom | Solution |
|---|---|---|
| claude-swap | `subprocess` with a bare `"claude"` does not resolve — **PATHEXT is not applied** | `shutil.which` (`session.py:644`, issue #54 / v0.13.1) |
| clauth | Rust's `Command::new` likewise — *"npm installs `claude` as a `.cmd` shim that Rust's bare `Command::new` can't resolve (no PATHEXT search)"* | the `which` crate, **preferring the `.exe` candidate** (`Cargo.toml` `[target.'cfg(windows)'.dependencies]`, used in `src/runtime.rs:2060-2076`) |
| ccs | `escapeShellArg` emitted **PowerShell** quoting, but `spawn(shell: true)` uses **cmd.exe** → `claude.cmd` never started | issue **#465**, a v7.36.0 regression |

> In Go, `exec.LookPath` considers PATHEXT on Windows — **but confirm it before relying on it**, and prefer
> resolving the absolute path once instead of passing the raw name to every spawn.

### 6.4 Opening the browser for the OAuth login — the costliest trap

clauth's `src/platform.rs` uses **`rundll32 url.dll,FileProtocolHandler`, not `cmd /C start`**.
Comment verified on a real Windows machine:

> `cmd.exe` **re-tokenises the command line**, so every `&` in the query string breaks the URL into separate
> commands (the standard library only quotes arguments containing a space, tab or quote), and the `%xx` of
> percent-encoding **risk variable expansion even inside quotes**.

**This is directly the OAuth login flow on Windows** — the authorisation URL is full of `&` and `%`.

For comparison, teamclaude uses only `start` vs `open`/`xdg-open` (`src/oauth.js:427`), without this
protection.

### 6.5 Symlinks, junctions and the `rmtree` that destroys the target

- **A symlink on Windows requires Developer Mode or the `SeCreateSymbolicLink` privilege.** ccs failed without
  it and **`ccs sync` reported success with 0 of 3 installed** (issue #45)
- **clauth decides by a runtime probe, not by `#ifdef`** (`detect_link_mode`,
  `src/runtime.rs:2108`): it writes `.clauth-probe-target`, tries `symlink_file` to
  `.clauth-probe-link`, and any failure falls back to copy mode. Consequences in copy mode: the tree
  becomes `copy_tree`; the session suffix disappears and **all of the profile's sessions share a single tree**;
  a per-session credential swap is **structurally refused** (`SwapUnsupported::SharedRuntimeTree`,
  `src/runtime.rs:920`); and the reconcile becomes a 1 s byte-for-byte mirror
- clauth's `create_symlink` tries `symlink_file` and **falls back to `std::fs::copy`** (`src/claude.rs:425`)
- **Junctions are invisible to `islink()`** — claude-swap PR #159 (open): a junction is a reparse
  point that `os.path.islink()` reports as `False`, so **`shutil.rmtree` recurses *through* it and
  would delete the real `~/.claude/projects`**. Requires `_is_reparse_link()` + `safe_rmtree()`
- ccs uses a **junction** for symlinks on Windows (`src/management/shared-manager/symlink-helpers.ts:76`)

> **In Go: check `FILE_ATTRIBUTE_REPARSE_POINT` before any recursive removal.**

### 6.6 Console encoding — two hard crashes

- **claude-swap #12:** `UnicodeDecodeError` reading `.claude.json` — `Path.read_text()` without an encoding uses the
  ANSI code page (cp1252)
- **claude-swap #113:** `UnicodeEncodeError` writing `●`, `→`, `├─└` to a cp1252 console. **The worst case
  crashes *after* the destructive slot move in `add_account`, leaving the vault partially
  migrated.** Fixed by PR #114: reconfigure stdout/stderr to UTF-8 at the start of `main()`

### 6.7 Locks and process liveness

| | |
|---|---|
| **claude-swap** | `msvcrt.locking(fd, LK_NBLCK, 1)` — 1 byte, **mandatory**. PID liveness via `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION=0x1000)` + `CloseHandle` (`process_detection.py:73-86`). Path normalisation as a key: `os.path.normcase` (`mappings.py:29-38`) |
| **caam** | `internal/health/lock_windows.go` is a **no-op that returns `nil`** — literal comment: *"No-op for Windows to allow compilation without complex syscall logic"*. **No serialisation between processes.** And `isProcessAlive` **always returns `false`** (`internal/signals/process_windows.go`), with the comment *"treat as unknown/dead so stale pid files do not block startup"* — **two daemons can run simultaneously** |
| **clauth** | aware that Windows locks are **mandatory** (`LockFileEx`), which changes how the lock file itself is handled (`src/daemon/mod.rs:69`) |

### 6.8 CI and distribution

| Project | Windows runner in CI? | Distribution |
|---|---|---|
| **claude-swap** | ✅ **yes** — `.github/workflows/ci.yml`, job `test-windows`; ~1545 tests pass, 41 skipped (against 3 on Linux) | — |
| **caam** | ❌ only a `GOOS=windows GOARCH=amd64` cross-build (arm64 excluded), `.github/workflows/ci.yml:153-179`. **Only possible because there is no cgo** (`modernc.org/sqlite`) | `caam_<version>_windows_amd64.zip`, Scoop documented. Issue #26: the README pointed to a name the release never published |
| **better-ccflare** | ❌ all jobs on `ubuntu-latest`; the `.exe` comes out of Bun's cross-compile (`release.yml:383`) | **`.exe` signed with Authenticode via SignPath** (`.signpath/artifact-configuration.xml`) — only the PE; ELF/Mach-O go unsigned. **No SmartScreen friction** |
| **CC-Router** | ✅ `windows-latest`, Node 20 and 22 (`.github/workflows/ci.yml:17`) — build, type-check, tests and a CLI smoke test | — |
| **teamclaude** | ❌ none | `serviceKind()` returns `null` on Windows; installing a service returns `{ok: false, error: 'No service integration for win32'}`. **PR #153 explicitly excludes Windows** |
| **tcr** | ❌ **no `*-pc-windows-*` target** in `dist-workspace.toml`. The "enable windows longpaths" step in `release.yml:116` is cargo-dist boilerplate, it does **not** mean a Windows artefact | — |
| **CRS** | ❌ **zero** `.bat`/`.ps1`/`.cmd` files. `package.json` calls bash directly. `scripts/manage.js` and `cli/index.js` **have no `process.platform` check at all**. Redis is a hard dependency | — |
| **CliGate** | **Windows is the primary platform** — `electron-builder --win`, `CliGate.Setup.<ver>.exe` in every release, 22 references to `win32`. Desktop control is **Windows-only** (a Python agent with `uiautomation`/`ctypes.user32`; macOS is a stub and the Swift helper *"was written blind on Windows, never compiled"*). **No Dockerfile** | — |

### 6.9 Interception on Windows costs a kernel driver

**CC-Router** is the only one with real interception: the registry Run key
`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value `CC-Router-Interceptor`
(`src/interceptor/mitmproxy-manager.ts:38-39, 580-620`), launching `mitmdump --mode local:Claude.exe`.

**Per-process scope on Windows is WinDivert — a WFP kernel driver** (comment `:10`), which requires
**driver installation and admin elevation** (`:172`: *"sudo on macOS/Linux, admin on Windows"*). CA via
`certutil` (`:189-190`). And `cc-router service` does **not** have a native service — it points to `pm2-installer`.

> **It is the process-scoped MITM that forces the driver.** Writing the credential file needs
> none of that.

### 6.10 Shell hooks on Windows

From `claude-code-profiles` (`claude-profile-init.ps1:318-338`):

| Shell | Mechanism |
|---|---|
| **PowerShell 6+** | `$ExecutionContext.InvokeCommand.LocationChangedAction` — a real directory-change hook, chained to any previous handler |
| **Windows PowerShell 5.1** | does not have that hook → **wraps `function global:prompt`**, saving `$Script:CPPrevPrompt` and calling it |
| **cmd.exe** | ❌ **no `cd` hook and no transparent wrapper** — requires `call claude-profile.cmd`; automatic mode is documented as "not on cmd.exe" |

Guarded by `$Script:CPLocationHookInstalled` so that re-dot-sourcing does not chain the handler onto
itself. `Invoke-CPAutoSwitch` (`265-312`) short-circuits when the directory has not changed (which also
limits the warnings to 1 per directory entry, not 1 per prompt), **ignores non-FileSystem providers**
(`Registry:`, `Cert:`), and is all inside a try/catch — *"Never let auto-switching break the prompt"*.

Paths: installation in `%LOCALAPPDATA%\claude-profile`, profiles in `%LOCALAPPDATA%\claude-profiles\`.
**Git Bash/MSYS2 shares the same directory** and converts with `cygpath -w` before handing over to the native
`claude.exe` (issue #3, closed).

Precedence (`ps1:276`): an explicit `use` wins over `.claude-profile` —
`if ($env:CLAUDE_CONFIG_DIR -and ($env:CLAUDE_CONFIG_DIR -ne $env:CLAUDE_PROFILE_AUTO_SET)) { return }`.
`CLAUDE_PROFILE_AUTO_SET` is **an environment variable, not a script one**, on purpose: so that nested
shells know whether the value came from an auto-switch or an explicit choice. Name validation:
`^[A-Za-z0-9_-]+$` (`ps1:293`).

### 6.11 `ccs env` in PowerShell

`src/commands/env-command.ts`: `type ShellType = 'bash' | 'fish' | 'powershell'`; accepted inputs
`auto|bash|zsh|fish|powershell` (`zsh` is remapped to `bash`). `detectShell()` (`27-35`):

```ts
if (shell.includes('pwsh') || process.platform === 'win32') return 'powershell'
```

**It auto-selects PowerShell on win32, with no flag needed.** The powershell branch emits
`$env:KEY = 'value'`, escaping `'` → `''`.

**Gotcha:** every example in the help uses `eval $(ccs env ...)`, which is bash. In PowerShell it would be
`ccs env x --shell powershell | Invoke-Expression` — and that **is not documented anywhere**.

### 6.12 Other Windows traps, one line each

- **better-ccflare #63:** `npm i -g` generates a `.cmd` with a double backslash (`nodejs\\node_modules`); the cause is an
  npm bug (`npm/cli#969`), not the project's. Workaround: `npx`, a precompiled `.exe`, or `bun install -g`
- **better-ccflare #44:** `--add-account` fails **silently** for two independent causes — a
  fake adapter that returns an empty string when `--mode` is passed, and **`prompt()` not working in a
  compiled binary**. The second is a **binary** problem, not an operating-system one, and reappears on
  native Windows
- **ccs #85:** `ccs update` fails in PowerShell · **#871:** Codex detection prefers `codex.cmd`, requires
  `CCS_CODEX_PATH=codex.ps1` · **#990:** v7.69.1 rewrote MCP `args` as a TOML string via a PowerShell
  wrapper
- **claude-swap #44** (`styris-ame`, Win 11): switch to account 1 + `claude --resume` of a session from
  account 2 → `Please run /login · API Error: 401`. **Never reproduced by the maintainer; closed without
  a fix**
- **claude-swap `session.py:468-472`:** `os.exec*` detaches from the console confusingly on Windows —
  cswap remains as the parent process
- **caam:** PTY is an `ErrNotSupported` stub (`internal/pty/controller_windows.go`) — **ConPTY never
  implemented**, so `caam run`/`exec` with auto-handoff, the monitor and batch login are **inert**.
  Signals: only `os.Interrupt`. `getSysProcAttr()` returns an empty struct, with a comment admitting there is no
  equivalent. Codex daemon detection explicitly "unsupported"
- **better-ccflare `retry.ts:85-93`:** the synchronous sleep fallback uses
  `spawnSync("timeout", ["/t N"], {shell: true})` on win32

### 6.13 What exists in tray/UI on Windows today

**claude-swap #215:** a tray prototype in **PowerShell 5.1 + WinForms** (`dosxnjos/claude-usage-tray`),
**strictly read-only**, which delegates the switch to `cswap`. The author himself removed his
switch logic, with the sentence that sums up anti-pattern no. 3 of [R6](06-handoff-and-project-brief.md):

> *"Two engines over the same credentials is a race."*

There is also `countzero/windows_switch_claude_account` (a standalone PowerShell script, cited in #38) and
`John1106John/teamclaude-vscode-windows` (PowerShell, 2026-07-27, zero stars, unaffiliated).

### 6.14 The VSCode extension and `CLAUDE_CONFIG_DIR` — issue #30538, open

Created 2026-03-03, labels `bug` / `platform:macos` / `area:ide` / `platform:vscode`. **Last comment
2026-06-19, no answer from a maintainer.**

Root cause traced by `pasrom` in the minified `extension.js` (extension 2.1.70, comment of
2026-03-06):

```js
IG() = process.env.CLAUDE_CONFIG_DIR ?? path.join(os.homedir(), ".claude")
```

**The extension reads the variable correctly.** The problem is that the **extension host process never
receives it**:

- `terminal.integrated.env.*` only reaches terminal processes
- `claudeCode.claudeProcessWrapper` only applies when spawning the CLI
- `claudeCode.environmentVariables` does **not** propagate to the host's `process.env`

**Result:** the spawned `claude` runs in the right config dir, but **the session picker, `settings.json`,
MCP/plugin persistence, file history and plans all read `~/.claude`**.

**Windows-specific confirmation** — `kdsrc`, extension 2.1.178 and then 2.1.181 (2026-06-19): on
Windows 11 `claudeCode.environmentVariables` **reaches the spawned CLI** (verified with a disposable
`--user-data-dir` and no variable in the environment), but the host half keeps reproducing:
*"older sessions open empty and plugins/MCP don't persist across sessions."* He wrote a small
extension that injects the config dir into the host and **confirmed that it solves it** — the fix would be a single
setting (`claudeCode.configDir`) read by both sides. `wildan2711` (Windows 11 + WSL) confirms the
same.

**The only workaround that works:** launch VS Code from a shell with the variable exported **and with no other
VS Code instance already open** (otherwise the launch merges into the existing instance and inherits its
environment). `Piotr1215` adds that `~/.claude/plugins/` is also hardcoded, affecting
`installed_plugins.json`.

Related: #4739 (locked — `/ide` fails with `CLAUDE_CONFIG_DIR` set), #12719, #13840, #261
(added the support in the CLI), #24963.

> **The decision that comes out of this, and it is firm:** kyōmei **writes and swaps `~/.claude/.credentials.json` at the
> default path**. Isolation by config dir is only half real inside VSCode, which is the target.

---

<a id="7"></a>
## 7. Authentication and distribution

### 7.1 better-ccflare's remote mode — the closest relative of our design

**Where the credential lives:** in **clear text in the database**.
`accounts.refresh_token TEXT / access_token TEXT / api_key TEXT`
(`bcf/packages/database/src/migrations.ts:116-118`). The project's only encryption at rest is
`PAYLOAD_ENCRYPTION_KEY` (AES-256-GCM), and it covers **request/response payloads**, not credentials
(`payload-encryption.ts:4-12`).

> **Whoever reads the SQLite file has all the refresh tokens.**

**How the client authenticates:** `ANTHROPIC_BASE_URL=https://servidor:8080` + `ANTHROPIC_AUTH_TOKEN=btr-…`
(`bcf/README.md:338-374`, Option 3). The key is extracted from `x-api-key` or `Authorization: Bearer`
(`extract-api-key.ts`). **There is no handshake, no nonce, no binding to a machine — it is pure bearer.**

**Format of the `btr-` key** (`bcf/packages/types/src/api-key.ts:88-95`):

```
randomBytes(32) → base64url → remove non-alphanumerics → substring(0,32) → prefix "btr-"
= 36 characters, ~190 bits
```

Stored as `scrypt(key, salt16B, 64B)` in the `salt:hash` format, compared with `timingSafeEqual`
(`:97-125`).

> ⚠️ **`prefixLast8`** — the key's last 8 characters — sits **in clear text in the database**, used as a
> pre-filter to avoid scrypt on keys that do not match. **It is exposed in every response of the listing
> API.** It reduces the search space for a partially leaked key.

**Roles:** `admin | api-only` (`api-key.ts:4`). `api-only` only reaches `/v1/*` and `/messages/*`;
`/api/debug/*` is admin-only **because heap snapshots contain secrets**.

### 7.2 The three authentication flaws, all in `auth-service.ts`

**(1) Authentication is implicit and reversible by accident.**

```
isAuthenticationEnabled() = countActiveApiKeys() > 0
```

> Disabling or deleting the last key **does not lock the door — it removes the door.** The server goes back to
> accepting any request without a key.

**(2) A trust race at bootstrap.** `POST /api/api-keys` is **exempt from authentication while no
key exists** (`auth-service.ts:360-366`), and the handler **accepts `role: "admin"` in the request
body** (`handlers/api-keys.ts:39-54`). Whoever reaches the port before the operator creates the first
key **mints an administrator key**.

**(3) No brute-force throttle.** No attempt counter in `auth-service.ts` nor in
`handlers/api-keys.ts`.

**Certificate pinning: does not exist.** No reference to fingerprint/pinning in the code. The
self-signed path is to install the CA on the client + `NODE_OPTIONS="--use-system-ca"` (`README:~440-470`). The only
`rejectUnauthorized: false` is in the keepalive self-loop, restricted to
`localhost/127.0.0.1/::1` (`cache-keepalive-scheduler.ts:170-177`).

**Revocation is immediate:** `getActiveApiKeys()` goes to the database on every request, **with no cache**
(`database-operations.ts:1756`). The price is **1 scrypt per proxied request** — **19.1 ms measured** on the
agent's machine (the documentation claims "< 10 ms"; **it does not match**).

**Out-of-band internal secrets** (partial fix of #216): `x-better-ccflare-internal-probe-secret`
(per process, marks auto-refresh/keepalive) and `x-better-ccflare-local-control-secret` (persisted in the
config, so that the CLI can notify its own server). **Both fail closed.** Logs SSE token: 32 bytes
hex, 60 s TTL, **single use** (`mintLogsStreamToken`).

**Gap for our case:** **#232** (open) — **there is no way to tie a key to a subset of
accounts**. A key reaches the whole pool.

### 7.3 The clankermux model — what not to copy

`cm/packages/http-api/src/services/auth-service.ts` has **118 lines against the parent's 400+**. The whole
policy:

```
/health            → public
/api/*             → PUBLIC       ← the whole management API, without authentication
/v1/*, /messages/* → api_key
the rest           → public
```

Explicit comment in the code: *"The management surface (`/api/*`, `/health`) is unauthenticated —
trust boundary is 'can you reach the port.'"* **The `admin`/`api-only` roles were eliminated.**

For 3–10 people with remote access, this means that **any key holder — and anyone who
reaches the port — administers accounts**.

**A latency regression along with it:** it removed the `prefixLast8` pre-filter, so `validateApiKey` runs scrypt
against **every** active key until it matches. At 19.1 ms per scrypt, 10 users = **up to 190 ms of authentication
per request**.

> **For us this is irrelevant and even good:** the badge is fetched 3 to 5 times a day per machine, not on
> every request. Expensive scrypt is acceptable — and desirable.

### 7.4 The fork's origin, and what it consolidated

clankermux was born from a **documented disagreement**: `d4rken` opened better-ccflare's issue **#216**
(*"Enabling API keys breaks internal ccflare routines"*), proposing to collapse the
authentication model; `tombii` disagreed with opening up the dashboard. The fork's README concludes: *"After 30+ upstream PRs
I decided to have my own bespoke solution."*

**Correct repo: `d4rken/clankermux`** (6 stars, CalVer `2026.8.16`, push 2026-08-06, very active).
`nuromancer/clankermux` is a stalled mirror (2026-07-24). No issues, 3 PRs, **zero releases**.

**"Fewer strategies" is not less capability — it is consolidation.** `StrategyName` dropped from 4 to 2
(`Session`, `LeastUsed`), and `session-affinity.ts` / `session-drain-soonest.ts` were **deleted**. But the
logic moved into `cm/packages/load-balancer/src/strategies/index.ts` as **unconditional**
behaviour:

- FEFO selection with `CAPACITY_BUCKET { HARVEST=0, UNKNOWN=1, NEAR_LIMIT=2 }`
- per-project affinity with `AFFINITY_REASSIGN_MIN_COOLDOWN_MS = 15 min` — **below that it treats it as a
  transient throttle and preserves the prompt cache**
- `MAX_AFFINITY_ENTRIES = 10_000`

> **The parent lets you choose the policy; the fork chose one and built it in.**

**Amputations:** `apps/cli`, `packages/cli-commands`, `packages/agents`. No CLI, no Docker, no
binaries. Installation = `git clone` + `bun install` + `bun run build` + systemd (`cm/deploy/systemd/`,
with `hardening.conf` and `stop-timeout.conf`) + **an optional Caddy in front to hold new connections
while streams drain between restarts** (`cm/deploy/caddy/`). **It keeps compatibility:** the
`btr-` prefix, the `BETTER_CCFLARE_*` variables and the `x-better-ccflare-account-id` header.

### 7.5 CliGate, as a security counterexample

A single Node process (Express, port 8081) that holds refresh tokens for ChatGPT/Codex, Claude and
Antigravity/Gemini.

| | |
|---|---|
| Authentication | **none.** The README's `ANTHROPIC_API_KEY=any-key` is **literal** |
| Bind | `app.listen(port)` **with no host argument** → **`0.0.0.0`**; dashboard and proxy exposed on the LAN |
| Credentials | **plain JSON, no encryption** (`~/.cligate/claude-accounts.json`, mode 0600). The project's only `crypto` is `randomBytes`/`randomUUID` |
| Side effect | **writes renewed tokens back into the user's real `~/.claude/.credentials.json`** |
| Fingerprint | `grep -rni "stainless"` → **zero**. `src/claude-api.js:261-270` builds the upstream request with only `Authorization`, `anthropic-version`, `anthropic-beta`, `Content-Type` — **no User-Agent at all**, so undici's default UA goes out. No device ID |
| Sticky | **does not exist** — `sticky` and `round-robin` are legacy aliases **silently remapped to `sequential`** (`src/account-rotation/strategies/index.js:14-17`), which rotates on every request |
| Codex | passes `x-codex-installation-id` on **verbatim** — one installation-id spread across all the rotated accounts |

**Project state:** v1.4.2, AGPL-3.0, 119★/17 forks, created 2026-03-24 (formerly "ProxyPool Hub").
**Dormant** — last commit 2026-06-28, last issue activity 2026-07-05 with no answer, 271
npm downloads in the last month, ~700 binary downloads summed over 19 releases. 7 issues + 1 PR + 1
discussion in 4.5 months, and **three of the seven issues come from the same person**.

**Reported failure modes:** #5 (open, the most substantive) — `No active account found` on Codex's
`/responses` with `apikey-first` priority, **the fallback to the API key does not take over**; same
reporter: *"model mapping gets lost frequently"*, and the in-app update notifier
**never fired**, leaving the user on v1.0.9 with v1.2.2 already released. #2 (closed but **not
resolved**) — Antigravity OAuth fails with `400 invalid_request: client_secret is missing`; the owner
closed it saying it was fixed, and another user replied 3 days later that it **is still broken on
Windows**. #10 (open) — `codex: at least one binding is required`, a blocking error with no explanation, no
answer for a month. #8 and #3 (open) — model mapping unusable unless CliGate writes
the client's CLI config, which conflicts with cc-switch/OpenCode.

### 7.6 Per-person quotas: only CRS, and every toggle on the wrong side

CRS is the only truly multi-user one (a key per person, individual quota, daily/total cost
limit, LDAP, usage attribution, redemption cards, AES-256-CBC in Redis, per-account SOCKS5 proxy,
cooldown TTL per error class, cron health test, `weeklyOpusCostLimit`).

See [R12 §2.9](12-technical-sheets-and-catalogue.md) for the data sheet. What this report adds is in
§1, §2.7 and §4.5.

---

<a id="8"></a>
## 8. Reusable code patterns

### 8.1 Atomic write — caam's good variant

`internal/authfile/authfile.go:1344` (`writeJSONFileAtomic`) and `:1380` (`copyFile`):

```go
os.MkdirAll(dir, 0700)
f, _ := os.CreateTemp(dir, filepath.Base(path)+".tmp.*")   // RANDOM suffix
defer os.Remove(f.Name())
f.Write(data)
f.Chmod(0600)
f.Sync()
f.Close()
os.Rename(f.Name(), path)
```

> **`CreateTemp`'s random suffix is the point:** two concurrent writers do not collide.
>
> **It lacks an `fsync` of the directory** — the rename is not durable against a power failure. Add it.

**The weak variant, which exists in the same repository and must not be copied:** a **fixed** temp name
(`path + ".tmp"`) in `internal/health/storage.go` (`saveLocked`), `internal/refresh/claude.go`
(`writeAuthFile`), `internal/refresh/gemini.go:141`, `internal/sync/{state,pool,csv,identity}.go`. Worse:
`internal/provider/cursor/cursor.go:340` and `internal/provider/opencode/opencode.go:262` do
copy+rename **without `Sync()`**.

> **An anti-pattern to avoid from day 1:** caam has **six or more duplicated implementations** of the same
> helper (`internal/sync/algorithm.go:546`, `internal/provider/gemini/gemini.go:679`,
> `internal/testutil/extended_harness.go:796`…). **There is no `internal/atomicfile`.** Make a single
> package.

**clauth's version** (`src/profile.rs:1206`, `atomic_write_600`): `mkdir_700` on the parent → removes a stale
temp → `OpenOptions::create_new(true).mode(0o600)` — **mode applied at creation, never inherited from a
looser file** → write → rename → on rename failure, removes the temp. Also **no fsync**.

### 8.2 Locks — the best idea of the six repositories

**clauth's `src/lock.rs`:** an advisory flock on `~/.clauth/.lock` for every mutation of shared
state, with:

- **a wait bounded at 25 s** and **its own error type** (`StateLockTimeout`) that the caller
  recognises and retries. Documented rationale: *a blocking flock has no deadline, and a fetcher holding a
  lease that waited forever would silently freeze the whole TUI, with no watchdog covering the
  scheduler thread*
- **reentrant per thread** (a thread-local `DEPTH` counter), serialising threads of the same process with
  a static `Mutex`

**`src/lockorder.rs`: a sealed rank system.** Each lock carries a compile-time rank;
`RankGuard::enter` does a `debug_assert` that you only take a **strictly higher** rank; **it all compiles
out in release**. `RotationGuard` (per profile, held **across the OAuth HTTP round trip**) is the
outermost rank.

> This solves **by construction** the class of bug that dominated claude-swap's history — the wrong
> acquisition order. In Go: a type with a rank + a test, at no runtime cost.

**caam's pattern** (`internal/health/storage.go`): an **in-process** `sync.RWMutex` + `flock` on
`<path>.lock` (`os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)`), **taken together around the whole
read-modify-write cycle** (`UpdateProfile`, `RecordError`, `SetTokenExpiry`, `ClearErrors`,
`DecayPenalties`) — a repeated comment: *"Hold lock for entire read-modify-write cycle to prevent TOCTOU
race"*. Pure reads take only the RWMutex. But `internal/health/lock_unix.go` uses a **blocking**
`syscall.Flock(LOCK_EX)`, **with no timeout and no context** — do not copy that part.

### 8.3 Guards worth copying as they are

**Path traversal** (`internal/authfile/authfile.go:1837` `safeProfileDir` + `:1869`
`validateVaultSegment`): rejects empty/`.`/`..`, an allowlist `[alnum _ - . @]`, `filepath.Abs` on both
sides, and requires `strings.HasPrefix(fullAbs, baseAbs+os.PathSeparator)`.

**SSRF on the token endpoint** (`internal/refresh/url_guard.go`): only `https` (`http` only on loopback),
the host must be **equal to or a subdomain** of an allowlist. Called **before every token request**.

**Freshness on restore — the anti-brick pattern, the most important one**
(`internal/authfile/authfile.go:824-841`):

> Before overwriting the live file with a snapshot: if it is the **same identity** and the live one has a
> **more recent** `last_refresh`/`iat`, **skip the copy and preserve the live one**. A different identity, a missing live
> one or an older live one fall through to the normal verbatim copy.

> ⚠️ **And the limitation, from the follow-up of caam #19:** this guard **does not see other processes holding
> divergent copies** of the same token family. See §3.4.

### 8.4 Local HTTP server and SQLite — from caam

**`internal/api/server.go`:** a bearer token generated with `crypto/rand`, persisted in
`$CAAM_HOME/.api_token` (or `~/.config/caam/.api_token`), compared with
**`crypto/subtle.ConstantTimeCompare`**; default port 7891; SSE via `map[chan Event]struct{}` +
`sync.RWMutex`; `shutdownOnce sync.Once` + `closed atomic.Bool`.

**`internal/db/db.go`:** uses **`modernc.org/sqlite` — pure Go, no cgo**, which is exactly what allows
`GOOS=windows go build` without a cross toolchain (confirms the argument of
[R10 §3](10-language-decision.md)). **Corruption recovery:** renames to
`<path>.corrupt.<RFC3339>` + the `-wal`/`-shm` sidecars and recreates (`OpenAt`, `isCorruptSQLiteError`). WAL
with an explicit `Checkpoint()` before file backups.

**Path cascade, repeated in three places** (`DefaultVaultPath()` `:377`, `DefaultHealthPath()`,
and the DB):

```
CAAM_HOME/data/vault  >  XDG_DATA_HOME/caam/vault  >  ~/.local/share/caam/vault
```

**Vault layout:** `vault/<tool>/<profile>/<basename of the live file>` (`ProfilePath` `:394`,
`BackupPath` `:400`). **Plain file copies, no encryption at rest** — the AES-GCM bundles are
only the **export** format. System profiles use a `_` prefix (`IsSystemProfile` `:359`).

**caam's libraries** (`go.mod`, Go 1.24), as a stack reference:

```
cobra · bubbletea/bubbles/lipgloss · modernc.org/sqlite · fsnotify · creack/pty
chromedp · pkg/sftp · x/crypto · x/term · google/uuid · yaml.v3 · testify
logging with log/slog
```

### 8.5 clauth's `delegate` — the full mechanics

Files: `src/mcp/mod.rs` (tool defs + `run_delegate` at `:1099`), `src/mcp/jobs.rs` (on-disk job
store), `src/runtime.rs:1681` (`ProfileRuntime::acquire`).

1. **Resolution and refusal** — `load_config()` → `config.find(profile)`; refuses a disabled profile
   (`:1107`); validates that `cwd` exists (`:1111`)
2. **Locks** — `RotationGuard::acquire(name)` (**the outermost rank**, held across the OAuth HTTP round
   trip) and then `with_state_lock` inside
   `ProfileRuntime::acquire(target, isolation, active_env_keys, follows_chain=false)`. The RAII guard stays
   alive during spawn+wait; **`follows_chain=false` is deliberate — a delegate never changes account in the
   middle of the prompt**
3. **Isolated runtime** — `~/.clauth/<profile>/runtime-<sid>/` as a mirror of `~/.claude` by symlink
   (or copy), with a per-session PID file under flock
4. **Binary** — `claude_command()` (`src/runtime.rs:2060-2076`), see §6.3
5. **Environment** — `apply_delegate_env` (`:1073`), in this order:
   `scrub_profile_env(command, active_env_keys)` removes the env of the **globally active** profile so it does not
   leak → applies the caller's `env` → default `CLAUDE_CODE_MAX_OUTPUT_TOKENS=64000` (above CC's 32k,
   so a long build does not die at the cap) → and finally, **always and with no possibility of override**,
   `CLAUDE_CONFIG_DIR=<runtime dir>` and **`CLAUTH_MCP_DEPTH=depth+1`** — the **recursion cap at
   depth 1**: a delegate cannot delegate again (subagents *inside* it run, on the same
   delegated profile)
6. **Command** —
   `claude -p <prompt> --output-format stream-json --verbose --include-partial-messages`, stdout/stderr
   `piped`, **stdin `null`**. Plus `--strict-mcp-config` **only when isolated** (a shared delegate
   inherits the config-dir's MCP servers, so it can navigate code), `--model`, `--resume`, and last the
   caller's `args`. Notes from the code: **`stream-json` refuses to run under `-p` without `--verbose`**;
   `--include-partial-messages` is what makes a long generation count as **progress instead of
   silence**
7. **cwd** — the resume's workspace > the caller's `cwd` > the MCP server's cwd. If it resolves to the real
   `$HOME`, it applies `guard_home_project_settings`
8. **Draining the pipes in dedicated threads from the instant of the spawn** (`:1210-1223`). The comment is the
   finding: *a `try_wait` loop that never reads makes the child block on a full pipe (> ~64 KiB) and never
   exit — **a false timeout that discards a valid result***
9. **Two deadlines** — `timeout_secs` (wall clock, default = maximum = **3600 s**) and **`idle_secs` (default
   300 s)**. It kills only after the child has emitted **nothing** for `idle_secs`; **any stream event
   resets it**. In other words: a delegate that is working is never cut off; the wall clock is only a backstop.
   ⚠️ **Pinning `--output-format` via `args` switches off the idle deadline**
10. **Death with salvage** — `child.kill()` + `wait()` closes the write ends, the readers reach
    EOF, and `timeout_envelope` returns **the tail of the assistant text already written** (cap **8 KiB**,
    `PARTIAL_TEXT_CAP`) as `partial_result`, together with the `session_id`. The caller passes that id in
    `resume` and continues **instead of paying for the work again**
11. **Envelope parsing** — `parse_delegate_envelope` (`:1343`) collapses three shapes (a single object, a
    `--verbose` array, NDJSON) into the terminal `type:"result"` event. Reason in the doc comment: a
    caller's `--output-format json --verbose` **would dump the whole transcript into the
    caller's context** — *"a multi-minute run leaks ~1000x the envelope"*
12. **Side effects** — `throughput::record_success(profile, model, output_tokens, duration_api_ms)`;
    **`rate_limit_hint()` sweeps stderr + stdout + envelope for `rate limit|rate_limit|429|overloaded`** and
    writes `record_rate_limit` — **it is the only way clauth can see an inference 429**;
    `sessions::stamp_run_sessions` stamps the transcripts with the profile; and `start::rescue_teardown`
    (opt-in `auto_rescue`, isolated only) lifts the transcript from the disposable runtime into the global store
    **before** the drop
13. **Background** — `background: true` → `jobs::new_job_id` (`d-<epoch_ms>-<atomic counter>`),
    `write_running`, runs in a detached `spawn_blocking`, **returns `{job_id}` immediately**. The result goes
    to **disk**, `~/.clauth/jobs/<job_id>.json` via `atomic_write_600`, and `src/mcp/jobs.rs` explains
    why: **the result must survive the tool call AND be readable by another process** (the
    `PostToolUse` hook `mcp-await-job` that delivers the result automatically). `is_safe_job_id` (an alphanumeric
    allowlist, ≤ 128) guards the path join. **GC at boot:** `done` TTL 1 h, `running` TTL 4200 s (maximum
    timeout + slack), a ceiling of 256 files, sweeps orphan `.tmp`
14. **`delegate_result(job_id, wait_secs 0..=60)`** long-polls; with `monitor: true` on the original
    delegate, a poll on a running job returns `elapsed_secs` + the **target's live quota**

**Cost:** it burns the **target account's real 5h/7d usage window** (`README.md:279` and the tool's own
description: *"SPENDS that account's real usage window"*). On an API key profile these are billed tokens. An
**isolated** delegate **costs fewer tokens** because it does not carry the operator's memory, plugins or hooks in
its context. **`list_profiles`, `which`, `switch` and `delegate_result` are all zero cost.**

### 8.6 teamclaude's storm control — the mechanics and what to do better

Files: `src/account-manager.js` — `_beginRamp:155`, `_rampCap:159-171`, `admit:180-197`,
`release:200-203`, `pauseAccount:211-222`. Called in `src/server.js:789`. Tests:
`test/storm-control.test.js`. Doc: `docs/routing.md#storm-control`. Origin: PR #89 (ramp) + **PR #90**
(429 policy).

**Mechanics:**
- Per account: an `inFlight` counter and a `rampStartedAt` timestamp. **`_beginRamp` stamps `rampStartedAt`
  every time an account becomes the current one** — six call sites (`:532, :851, :937, :955, :991`)
- `_rampCap = startConc + floor(elapsed/stepMs) * stepConc`, and **`Infinity` when
  `elapsed >= windowMs`** (which also zeroes `rampStartedAt`)
- Defaults (`:125-135`): `startConc 1, stepConc 1, stepMs 250, windowMs 30_000, pollMs 50` →
  **concurrency 1 at the instant of the swap, +1 every 250 ms (≈ 4 req/s), unlimited after 30 s**
- **`admit(index, isAborted)` is a polling loop, not a queue:** (1) if `pausedUntil` is in the future, it sleeps
  `min(remaining, pollMs*4)` and iterates; (2) otherwise if `inFlight < cap`, `inFlight++`; (3) otherwise it sleeps
  `pollMs` and iterates. Returns **false only if `isAborted()`** (the server passes `() => res.destroyed`).
  ⚠️ **No fairness, no FIFO** — the order under contention is arbitrary
- **The slot is held only until the response headers arrive**, not for the whole stream — a
  multi-minute completion does not occupy ramp concurrency
- `_rampCap` clamps `elapsed >= 0` because `pauseAccount` arms `rampStartedAt` **in the future** (= the end of the
  pause)
- **`pauseAccount` extends, never shortens:** `pausedUntil = Math.max(existing, new)`
- **It releases through a new ramp.** Evidence measured in PR #90: 8 queries arriving during a pause
  of ~300 ms were admitted at **300, 422, 513, 543, 623, 666, 727 and 758 ms** — staggered, not as a
  second herd
- **Fail-open by construction:** `admit` always ends up returning true (the pause ends, the cap becomes
  Infinity). *A gate capable of freezing the fleet would be worse than the storm*
- **Inline absorption before surfacing:** a rate-limit 429 with `retry-after <= 60 s`
  (`TEAMCLAUDE_RATE_LIMIT_ABSORB_MAX_SECONDS`) is **slept on and retried on the same account**; only longer
  waits become a 429 to the client (`server.js:900-907`)
- **It is ON by default** (`ramp.enabled: true`, `:126`)

**A free lesson, `makeAccount` `:44-48`:** a divergence between the constructor's account shape and
`addAccount`'s left accounts added at runtime **without `inFlight`**, which **hung every request
in `admit()`**. In Go: **a single constructor for the account struct.**

**The architectural lesson:**

> **The ramp is armed on the account, not per client.** Three people converging on the same fresh account
> share one window and one counter. **So a per-process ramp — which is what each would have running their
> own proxy — does not solve the storm.** It is a technical argument in favour of a shared
> coordinator, independent of the refresh token problem.

**tcr has no equivalent ramp** — its "storm" work (`mod.rs:2275-2414`, tests U1/U2a-e) is
entirely about the **refresh** storm, not the request storm; it has a separate "anti-storm valve"
only for revalidation-serve above the threshold (`mod.rs:476`). **If you port tcr's refresh design,
you still need teamclaude's admit/ramp.**

### 8.7 claude-code-profiles' auto-update with SHA-256

`claude-profile.sh:159-275` · `claude-profile-init.ps1:62-70` and `703-780` · `claude-profile.cmd:568,
651-673`. **An identical sequence in the three implementations:**

1. `GET {api}/releases/latest` — timeouts 10 s connect / 30 s total
2. Extraction and **strict validation** of the tag: regex `"tag_name"\s*:\s*"([^"]*)"`, removes the `v`, and
   **must match `^[0-9]+\.[0-9]+\.[0-9]+$`** or it aborts
3. **Downgrade refusal:** `if force==0 && installed != unknown && ! version_lt(installed, latest)` →
   dies with "already up to date". `_cp_version_lt` (`sh:110-130`) is a hand-written numeric comparison,
   with `case "$x" in ''|*[!0-9]*) x=0` sanitising each component; PowerShell uses `[version]` in a
   try/catch, with `'unknown'` lower than everything
4. **Temp dir created INSIDE the install dir** — `mktemp -d "${install}/.update.XXXXXX"`. Explicit
   comment (`ps1:729-731`): **the same volume, so that the final move is an atomic rename and not a
   cross-volume copy+delete**
5. Downloads **3 assets** from `{assetBase}/v{version}/`: `SHA256SUMS`, `VERSION`, and **only the script of the
   running runtime**. Timeouts 30 s / 60 s
6. Verifies **both** against `SHA256SUMS`. `_cp_verify_checksum`: `grep -F " ${name}" | awk '{print $1}'
   | head -n1`, compared with `sha256sum` or `shasum -a 256` (**dies if neither exists**). PowerShell:
   `Get-FileHash -Algorithm SHA256`, case-insensitive comparison. cmd: `certutil -hashfile ... SHA256`
7. **Tag ↔ content cross-check:** the content of the downloaded `VERSION` must equal the release tag,
   otherwise it aborts. **It catches a mis-tagged or partially updated release**
8. Atomic installation: `mv -f` / `Move-Item -Force`, the script and then VERSION. The temp dir is removed at
   **every** return point — and **the shell avoids `trap ... EXIT` on purpose** (`sh:176-181`): the file
   is *sourced* into a long-lived interactive shell, so a trap would persist for the whole session and
   fire at the wrong time
9. **It does not hot-reload** — it instructs to re-source

**A passive check, separate from the command:** a cache `{installDir}/.update-check`, 3 lines
(`timestamp\nversion\nnotified`), default interval 86400 s, atomic write. Network failure → **silence**,
keeps the cached version. **A persistent local write failure → a rate-limited diagnostic on stderr,
via a separate marker file (`.update-check-diag`)** — so that a broken cache does not also suppress
the warning about itself.

**Release side:** `.github/workflows/release.yml`, triggered on a `v*.*.*` tag. **It fails the release if the
`VERSION` file ≠ the tag.**

**Three caveats before copying it into F-6:**

- ⚠️ **`SHA256SUMS` is not signed** and comes through the same channel and the same release as the artefact. It protects
  against corruption, partial downloads and CDN mangling — **not against a compromised release**. Add
  cosign/minisign, or pin the expected digest in the coordinator
- ⚠️ The workflow uses `actions/checkout@v4` — **a mutable tag, not SHA-pinned**, contrary to the project's supply
  chain rule
- ⚠️ The update constants still point to `pegasusheavy/claude-code-profiles` (`sh:134-135`,
  `ps1:59-60`) while the repository is `quinnjr` — that is **issue #9, open**. If you fork, change both
  constants or the auto-update pulls from a third party's repository

### 8.8 ccs's ban detection — exact mechanics

A single file: **`src/cliproxy/accounts/account-safety.ts`** (787 lines, the header cites `issues/509`).
**There is no HTTP code parsing** — all detection is a lowercase `String.includes` over the error
message.

**`isBanResponse(errorMessage, provider?)`** — lines 620-645, **the only one that pauses**:

```
SHARED_BAN_PATTERNS (all providers):
  'disabled in this account' · 'violation of terms of service' · 'account has been disabled'
  'account is disabled' · 'account has been suspended' · 'account has been banned'

ANTHROPIC_BAN_PATTERNS (only when provider === 'claude'):
  'your account has been blocked' · 'account is blocked'
```

The **per-provider gate is deliberate** (comment 629-631): it avoids false positives on Google/Codex errors that
mention "policy". The test `src/cliproxy/__tests__/account-safety-ban-copy.test.ts` locks this in —
`'Request exceeds usage policy limits for your plan'` **must** return `false` for all of them.

**`isPossible403BanSignal(errorMessage)`** — lines 363-366, literally
`lower.includes('403') || lower.includes('forbidden')`. **A substring in the error string, not a numeric
status.** `warnPossible403Ban()` (`372-394`) **only prints, never pauses**, and only for
`BAN_WARNING_PROVIDERS = ['gemini','agy']`.

**The auto-pause** (`handleBanDetection()`, `657-675`): if `isBanResponse` is false it returns with no effect;
otherwise it prints a warning (masked e-mail, error truncated at 120 chars) and calls `pauseAccount()`.

> **How long it pauses: indefinitely.** There is no timer, no auto-resume, no expiry record
> for a ban. The output instructs `ccs <provider> --resume <accountId>`. **It is the opposite of the quota
> pause, which is timed.**

**A single call site:** `src/cliproxy/executor/retry-handler.ts:63`, inside
`handleTokenExpiration()`.

> ⚠️ **An important consequence for copying: ban detection only fires when the OAuth token refresh
> fails — never on inference traffic.** The child process's `stdio` is `'inherit'`, and the decision not to
> intercept streams is justified in issue #524 (*"risks breaking interactive features (colors,
> ctrl+c, terminal resize)"*).

**Ban and quota are two subsystems that never cross.** There is no code path in which a 429 becomes a
ban pause:

| | Ban | Quota / rate limit |
|---|---|---|
| Signal | the 6+2 substrings above | **a quota percentage by polling**, not HTTP 429 |
| Where | `account-safety.ts` ← `retry-handler.ts:63` | `src/cliproxy/quota/quota-manager.ts` |
| Action | `pauseAccount()` **indefinite** | `pauseAccountForQuotaCooldown()` **with `until`** |
| Coming back | **manual only** | automatic `restoreExpiredQuotaPauses()` |

**Defaults** (`src/config/schemas/quota.ts`): `exhaustion_threshold: 5` (%), `warn_threshold: 20` (%),
`cooldown_minutes: 5`, `normal_interval_seconds: 300`, `critical_interval_seconds: 60`, `mode: 'hybrid'`.

**The safeguard worth copying** (`restoreExpiredQuotaPauses()`, `435-474`): **it only resumes if
`account.pausedAt === entry.pausedAt`** — so a **manual** pause is never undone automatically. And
on a resume failure it **keeps the record** for another attempt, instead of leaving the account stuck with no
metadata.

**State on disk** (files 0600, directory 0700): `~/.ccs/cliproxy/auto-paused.json` (cross-provider
isolation, indexed by PID) and `~/.ccs/cliproxy/quota-paused.json` (timed cooldowns).

### 8.9 Concurrent-session warning — ccs's two primitives

**A · Live PID registry** (`account-safety.ts`):
- `isPidAlive(pid)` (`166-173`) = `process.kill(pid, 0)` in a try/catch. **A caveat documented in the code
  itself:** a PID recycled by the OS delays the cleanup; it self-heals on the next launch
- Session record: `{ initiator, pid, pausedAt, accounts: [{provider, accountId}] }`
- `enforceProviderIsolation()` (`523-591`):
  `otherActive = sessions.filter(s => s.initiator !== provider && isPidAlive(s.pid))`. **If another session
  of a different provider is alive, it returns 0 and yields** — it does not pause on top of it
- `cleanupStaleAutoPauses()` (`402-429`): dead PID → `resumeAccount()` for all accounts of that
  session. Runs at launch **before** the enforcement
- `restoreAutoPausedAccounts()` (`598-616`) on `process.on('exit')` — with the detail worth copying:
  **it skips the restore if `account.pausedAt > mySession.pausedAt`**, that is, if the ban handler re-paused the
  account midway, the exit **does not resurrect it**
- Wiring: `src/cliproxy/executor/account-resolution.ts:69-84` (`applyAccountSafetyGuards`)

**B · E-mail overlap between lanes** — `src/cliproxy/accounts/account-safety-cross-lane.ts`
(164 lines). **It is the closest thing to our F-5:**
- Compares the e-mail of the newly registered account with that of **every native Claude Code lane**: the
  ambient `~/.claude` login and each isolated profile lane
- E-mail read **directly from `<configDir>/.claude.json` → `oauthAccount.emailAddress`**. A pure file
  read, **no CLI spawn**. The comment explains: the `profiles.json` v3.0 schema removed the e-mail field,
  so the per-lane config became the source of truth
- **Advisory only** — writes to stderr, **never blocks**. A corrupt/missing file is skipped
  silently (*"a corrupt profile must never block or crash auth"*)
- **A single call site:** `src/cliproxy/auth/oauth-handler.ts:1387`, right after registering the account.
  **It does not run at session launch**
- The header names the vector precisely: *"CLIProxy refreshes tokens server-side while the native
  profile may be logged in via the same account, creating concurrent token usage patterns that
  Google/Anthropic treat as suspicious."*

> **The agent's conclusion, which I endorse:** *"the design is single-machine and best-effort; for 3-10 people on
> different machines it does not survive — you need a real lease in the coordinator."*

**Cross-provider deduplication** (same file): `GOOGLE_OAUTH_PROVIDERS = ['gemini', 'agy', 'codex']`
(line 22) — ⚠️ **`codex` is in the "Google OAuth" group, probably incorrect (Codex is OpenAI); do not
copy without reviewing**. **Identity = a lowercase e-mail string, and nothing else** — no `sub`, no
account-id, **no Gmail dots/plus normalisation**. `detectCrossProviderDuplicates()` (`182-212`)
builds a `Map<email, provider[]>` **skipping accounts with no e-mail or already paused**. TOCTOU explicitly accepted
for a single-user CLI (comment `566-567`): it re-reads the file immediately before writing to
narrow the window, and counts on self-healing at the next launch. `maskEmail()` (`678-682`) =
`local.slice(0,3) + '***@' + domain`, applied to **every** output.

---

<a id="9"></a>
## 9. Operational traps

### 9.1 Postgres is a second-class citizen — four breakages, one pattern

> **The pattern:** SQLite is dynamically typed, so CI passes and Postgres blows up in production.

| Issue | State | What |
|---|---|---|
| **#383** | **open** | `instance_heartbeats.started_at/last_heartbeat` created as `INTEGER` (int4) but receive `Date.now()` in ms (~1.79e12) → `PostgresError: integer out of range` → **crash loop at startup in v3.5.47**. Workaround: `ALTER COLUMN ... TYPE bigint` + `DELETE FROM instance_heartbeats` |
| **#326** | closed | v3.5.40 crashed on PG: the `auth_failure` alert used `INSERT OR IGNORE` (**SQLite syntax**) |
| **#284** | closed | `/context` triggered `ERR_POSTGRES_UNSUPPORTED_INTEGER_SIZE` |
| **#384** | **open** | Retention runs a **non-batched** `DELETE`; with `statement_timeout` (default on managed PG), once the table grows too big **every future cleanup fails forever** — and **it only logs**. **24 GB and 61 GB of `request_payloads` observed, they filled the host's disk.** No telemetry for retention success |

> **#384 is the dead-timer lesson once again:** a subsystem that fails silently and keeps
> reporting health. It also reinforces the liveness item — proving that the thing **did the work**, not that the
> process is alive.

It also reinforces the cut of R-72 in [R7 §7](07-feature-catalogue-and-schedule.md): **SQLite will do.**

### 9.2 Memory and timeouts in better-ccflare

- **#382** (open, v3.5.46 in Docker): **an RSS of 11,325 MB with a JS heap of 26 MB** — a **native** leak,
  not a heap one. A closed antecedent: **#273**, a leak in Bun's `fetch()` on an aborted stream
  (`oven-sh/bun#32659`) — **upstream, not fixable in the project**
- **#348** (open): a **30-minute** timeout outlives most clients; abandoned requests
  stay **invisible and never fail over**

### 9.3 A dangerous release cadence

`bcf/DEPLOYMENT.md`: the pipeline **auto-bumps the version on every merge into `main`**. Measured cadence:
**v3.5.44 → v3.5.47 in about a week**, with the Postgres crash loop (#383) slipping in midway.

> **Pin the tag; do not use `:latest`.**

`claude-swap` has the same profile: ~1 release a week, the 0.2x line, and **v0.24.0 swapped the whole lock
protocol**.

### 9.4 Daemons: singleton, queue and reaping

**clauth #57** — an unbounded standby queue piled up **~25 parked daemons**, and there was no way to
*ask* whether a daemon was running. **The fix is the model to copy:**

- a queue of **depth 1**
- `clauth daemon --status` that **creates nothing**
- `--replace` that **checks whether the PID really is a `clauth daemon`** before sending SIGTERM (PID
  recycling)
- **the singleton lock is taken *before* the GC and the permissions walk**, so that a redundant
  instance does not touch the live daemon's tree on its way to parking itself

**caam #48** — `cmd.Wait()` reaps **only the direct child**; grandchildren keep writing. Fix: `Setpgid` +
SIGTERM → SIGKILL **on the whole group**.

### 9.5 Silence instead of an error — five instances of the same pattern

| Case | What used to happen |
|---|---|
| **caam #58** | `eval "$(caam env ...)"` **swallows the exit code** — an empty command returns 0 and the launcher runs **on the wrong account**. And the broken idiom was the one in `--help` itself. Fix: emit `false` on stdout |
| **caam #60** | `filepath.Walk` does not descend into a root that is a symlink, but caam printed **"Auth files: copied"** |
| **clauth #1** | reading a non-existent `.credentials.json` on macOS and **saving an empty profile** |
| **caam #59** | **cosign verification failing open** and installing an unsigned build |
| **caam #16** | a symlinked `.credentials.lock` makes two sessions flock the same path and **serialise, defeating the purpose** |

### 9.6 Two protocol findings, from the clauth #27 review

- A `snapshot` with **pretty-printed JSON in a newline-delimited protocol** — a client that reads by line
  receives truncated JSON. **The test did not catch it because the fixture was compacted by hand**
- `SECURITY.md` documenting `security -w` (secret in **argv**) after the code had already migrated to
  `security -i` (**stdin**) — security documentation out of date with respect to the code

### 9.7 CI practices worth copying

- **tcr PR #2:** **ThreadSanitizer + miri + a concurrent stress harness in CI.** Notable given that we are going to
  port concurrency from two languages into a third. The Go equivalent is `go test -race` with a
  stress test of N goroutines renewing the same account
- **tcr PR #17:** *"take config persistence **out of the request path's mutex**"* — a direct
  contention lesson for the port
- **tcr PR #18:** *"refuse to write a credential on a guessed input"*
- **tcr PR #23:** *"remove a lying floor, stop fabricating a healthy fleet, desync parked accounts"* — the
  title is the lesson
- **claude-swap:** CI on `ubuntu-latest`, `windows-latest` and `macos-latest`; **Linux is a first-class
  target** and Windows has its own job

### 9.8 Signs of change on the server side

- **~2026-07-16:** the `/api/oauth/usage` endpoint changed behaviour (claude-swap #146, open,
  corroborated in #152: *"it appears to have changed server-side around July 16"*). **Since then the
  server sometimes sends 5 h windows without `resets_at`** — a real shape observed in production
- **claude-swap #152:** three probes from the same episode had `Retry-After` counting down to the **same
  wall-clock deadline** — **probing does NOT re-arm the block**. And: *"I made agent scan Claude Code
  2.1.215 binary — the stale-fallback behavior you cite is real, but **it's bounded at exactly 1h there
  too**"*
- **claude-swap #152** (field report, `codeslake`): `Retry-After: 3600` honoured, **4 consecutive
  blocks in 32 h**, no 429 storm and no flapping; the 429s were **self-inflicted by a
  debug proxy**

### 9.9 The quota fallback that replaces polling

**claude-swap #220.** A minimal `/v1/messages` — **`claude-haiku-4-5`, `max_tokens: 1`, ~10 tokens** —
returns in its headers:

```
anthropic-ratelimit-unified-5h-utilization · -5h-reset
anthropic-ratelimit-unified-7d-utilization · -7d-reset
anthropic-ratelimit-unified-status · -representative-claim
```

**They arrive even on a 429.** Limitations: **only the unified 5h/7d windows** — no model-scoped
`limits[]`, no `extra_usage`. **It consumes the account's own quota.**

And what is worst about polling the dedicated endpoint (same issue, measured on 2026-08-04):

- the limiter **keys on the account**, not on (token × UA)
- 429 `Retry-After: 0` for a token that **had not polled for 22 h**
- 429 for a **freshly issued token of the same account, which had never touched the endpoint**
- 429 both with the UA `claude-swap/1.0` and with the **first-party** `claude-cli/...`
- an **idle** account answered 200 from the same IP at the same instant
- **it correlates with the account's inference load, not with polling volume**

> Combined with the finding in §3.3 (`setup-token` gets a **403** on `/api/oauth/usage` for lack of
> scope), the minimal request stops being an alternative and becomes **the path**.

---

<a id="10"></a>
## 10. Corrections to earlier reports

Applied in the source documents; recorded here for traceability.

| # | Where | What we said | What it is | Source |
|---|---|---|---|---|
| **C-1** | [R3 §6](03-feature-matrix.md), [R12 §2.3](12-technical-sheets-and-catalogue.md) | claude-code-profiles has "~100 lines of shell" | **3,013 lines** across three runtimes: `.sh` 1031 · `.ps1` 862 · `.cmd` 824 · `install.sh` 161 · `install.ps1` 134. With release CI, checksums and a full updater. VERSION 1.2.1 | direct reading of the repository |
| **C-2** | [R2 §5](02-in-depth-dossier.md), [R12 §2.3](12-technical-sheets-and-catalogue.md) | "on macOS the Keychain is not keyed by the config dir" (cc-profiles issue #8) | **Issue #8 was retracted by the author himself and closed as completed with no code change.** By instrumenting `/usr/bin/security` with a shim, he showed that Claude Code **derives the service name per config dir**: `Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`. Empirical proof: `~/.claude` → `…-affa1db3`; `~/.claude-personal` → `…-540b45ef`. And **`CLAUDE_SECURESTORAGE_CONFIG_DIR` exists** to override it. What he was seeing was stale state from an earlier migration. **`CLAUDE_CONFIG_DIR` alone is enough on macOS** | comments on issue #8 |
| **C-3** | [R12 §2.5](12-technical-sheets-and-catalogue.md) | teamclaude has "all defaults off" | **Storm control ships ON by default** (`ramp.enabled: true`). What ships off is `distributeSessions`, `holdSeconds`, keep-warm and the quota probe | `src/account-manager.js:126` |
| **C-4** | [R10 §3](10-language-decision.md) | `singleflight` "is literally the primitive R-20 describes", Go wins "comfortably" | **Incomplete.** `singleflight` covers only coalescing by temporal overlap — which is exactly what teamclaude has and still fails (PR #139). The correct pattern requires **compare-and-swap under the lock**, which `singleflight` does not offer. See §4. **The decision for Go is not reversed** (the arguments of cross-compilation, a static binary and SQLite without cgo still stand), but argument no. 1 loses its comfort margin | teamclaude PR #139 · tcr `refresh.rs:43-45` |
| **C-5** | [R3 §1](03-feature-matrix.md), [R12 §2.2](12-technical-sheets-and-catalogue.md) | "caam **cannot** renew Claude tokens" | **It never really tried.** The two constants are marked `// SPECULATIVE - do not use` in the code itself, and **both are wrong** (host and client ID). clauth renews in production with the correct values. See §3.2 | commit `1ca325c` · `internal/refresh/claude.go:26-31` |
| **C-6** | [R12 §1](12-technical-sheets-and-catalogue.md) | clankermux with no identified owner | **`d4rken/clankermux`.** `nuromancer/clankermux` is a stalled mirror. It was born from the disagreement documented in better-ccflare's issue #216. See §7.4 | — |
| **C-7** | [R8 §2](08-credential-anatomy-and-architectures.md) | "days until the refresh token expires" would be a new feature, "the best return per line of code in the project" | **It is native since v2.1.203** of Claude Code: a warning at startup when the login is 3 days from expiring, and a `Login` line in `/status` since 2.1.210. It is still useful to **aggregate** it in the coordinator's panel; the individual alert already exists | [R14](14-claude-code-native-surfaces.md) |
| **C-8** | [R12 §4.2](12-technical-sheets-and-catalogue.md) | "with the keyring the server observes nothing" (R-40 impossible) | **Partially wrong.** The `StopFailure` hook delivers the API error, and the minimal ~10-token request delivers the rate limit headers. See §9.9 and [R14](14-claude-code-native-surfaces.md) | claude-swap #220 · hooks doc |

---

## Appendix · Traceability

**Shallow clones used by the agents** (ephemeral, under the session's scratchpad):
`cswap` · `teamclaude` · `tcr` · `ccrouter` · `bcf` (better-ccflare) · `cm` (clankermux) · `crs` ·
`ccs` · `ccp` (claude-code-profiles) · `caam` · `clauth`.

**claude-swap HEAD at the time of reading:** `b872b73`, of 2026-08-04.

**Issues and PRs cited, by repository:**

| Repository | References |
|---|---|
| **claude-swap** | #12 · #37 · #38 · #43 · #44 · #45 · #47 · #54 · #56 · #58 · #79 · #87 · #90 · #95 · #96 · #103 · #105 · #107 · #113 · #114 · #117 · #121 · #124 · #135 · #144 · #145 · #146 · #152 · #153 · #157 · #158 · #159 · #160 · #161 · #164 · #165 · #167 · #169 · #179 · #182 · #187 · #189 · #192 · #193 · #194 · #198 · #206 · #207 · #208 · #210 · #215 · #217 · #218 · #220 · #14 · #15 · #31 |
| **teamclaude** | #9 · #19 · #46 · #57 · #65 · #72 · #83 · #84 · #89 · #90 · #95 · #96 · #98 · #104 · #106 · #108 · #110 · #111 · #116 · #117 · #120 · #128 · #137 · #139 · #146 · #151 · #153 · #154 · #155 · #156 · #157 · #159–#163 |
| **better-ccflare** | #44 · #63 · #135 · #216 · #232 · #273 · #301 · #326 · #348 · #351 · #375 · #376 · #377 · #382 · #383 · #384 |
| **CRS** | #459 · #583 · #587 · #654 · #744 · #804 · #907 · #913 · #917 · #927 · #972 · #990 · #991 · #1048 · #1052 · #1103 · #1108 · #1115 · #1116 · #1134 · #1147 · #1199 · #1245 |
| **ccs** | #45 · #85 · #465 · #509 · #524 · #619 · #622 · #871 · #990 |
| **caam** | #11 · #13 · #16 · #19 · #21 · #22 · #26 · #48 · #49 · #53 · #58 · #59 · #60 · #66 |
| **clauth** | #1 · #4 · #9 · #17 · #25 · #27 · #47 · #52 · #53 · #57 |
| **claude-code-profiles** | #3 · #8 · #9 |
| **CliGate** | #1 · #2 · #3 · #5 · #8 · #10 |
| **CC-Router** | #3 · #4 · #7 |
| **anthropics/claude-code** | #261 · #4739 · #12719 · #13840 · #24963 · #30318 · #30538 · #76561 |
| **external** | `npm/cli#969` · `oven-sh/bun#32659` |

**Commits cited:** claude-swap `55b21ae`, `c6ce266`, `b872b73` · CRS `dabf3bf`, `39c49fe`, `e824858`,
`49645e8`, `f5d1c25`, `3b9c96d`, `638d2ff`, `8ec8a59`, `ce7df12`, `4b34717`, `645ab43` · caam `1ca325c`,
`65f1e17`, `c4d61bc` · clauth `f3b754a` · better-ccflare `aef70165`, `99d7ad33` · ccflare `3526bd2d`,
`00c01a0a`.

