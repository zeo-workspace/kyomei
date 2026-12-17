# Report 7 — Complete feature catalogue and development schedule

> **Date:** 2026-08-04 (second session) · Consolidates [R1](01-initial-comparison.md),
> [R2](02-in-depth-dossier.md), [R3](03-feature-matrix.md), [R5](05-empirical-tests.md).
> **New requirement in this session:** the account pool is now used by **different people, each
> on their own computer**, sharing the same subscriptions.

---

## 1. The new requirement changes the architecture — and the reason is technical, not legal

The decision of [R6](06-handoff-and-project-brief.md) was a **local credential swap, without a proxy**. It
does not survive the team requirement, and the reason has nothing to do with terms of use.

### 1.1 The single-use refresh token makes copies mutually destructive

Anthropic **rotates the refresh token on every use**: renewing consumes the current token and issues another. That
is a fact verified by three independent sources in R5, and the issues collected from the projects describe the
consequence precisely:

> *"Anthropic rotates the refresh token on use, so N stale 401s rotate the family N times."*
>
> *"They race, only the last one's tokens land on disk, and the other accounts keep the refresh tokens
> that were just rotated away. On the next restart those stale tokens are rejected with
> `invalid_grant`."*
>
> *"Both hold one refresh token; […] rotates it on every refresh, so **whichever refreshes second is
> left with a dead one**."*

Translating to the team scenario:

```
Ana and Bruno have the same account.  t0   both with refresh token R1
Ana renews   → receives R2            t1   Ana: R2 (alive) · Bruno: R1 (dead)
Bruno renews → R1 already consumed    t2   Bruno: invalid_grant, the account drops
```

It is not a rare race or bad luck: it is the normal behaviour of the protocol. **Two copies of the same credential
on different machines kill each other**, and the frequency is that of renewal (every 5–8 h per
machine). claude-swap records this in issue #164 — *"accounts shared between machines died
simultaneously"*.

### 1.2 There are only two ways out, and both are a central service

| Way out | How it works | Becomes, in practice |
|---|---|---|
| **A — Relay** | Nobody holds the credential. A central service holds the tokens, does all the renewals, and the machines talk to it | a proxy — which is what CRS is |
| **B — Credential coordinator** | The machines have a copy, but only the central service may renew; on every rotation it pushes the new token to everyone | a relay with an extra step, and a window of inconsistency on every rotation |

There is no third option. The **local file lock**, which is the defence of the current design, does not cross
machines — it coordinates processes on the same file system.

**Consequence for the project:** the "credential swap" core remains valid and remains the
first thing to build, but it stops being the whole product. It becomes the **local client** of a
coordination service.

### 1.2.1 [rev.3] The real cost of each way out, corrected

Way out A reintroduces the proxy that R6 had discarded. Tested empirically
([R5, Test 10](05-empirical-tests.md)), the cost is lower than had been assumed:

| | Way out A · relay | Way out B · coordinator |
|---|---|---|
| Latency | +1.5% to +71% | **zero** — the traffic does not detour |
| MCP tool search | ~~lost~~ → **preservable** with `ENABLE_TOOL_SEARCH=true` | preserved |
| **Remote Control** | **lost, for good** (v2.1.196+) | preserved |
| If the service goes down | nobody works | everyone carries on until the token expires |
| Already exists off the shelf | yes (CRS) | **no, nowhere** |

The caveat on way out A: preserving search requires the relay to forward the `tool_reference` blocks
**byte for byte**. The protocol reference is explicit — a gateway that inspects or rewrites bodies
breaks this the same way as removing them.

**The asymmetry that decides the design of way out B.** Only the *refresh token* is single-use; the *access token*
does not rotate and is valid for 5–8 h. So the coordinator can keep **only the refresh token** and distribute
**only access tokens** — and the machines become unable to destroy each other, because they never
receive what rotates.

~~⚠️ **Not verified:** Claude Code expects to find a refresh token in the file. Without it, when getting
close to expiry, it will try to renew on its own and fail. The local agent needs to replace the access token
before that. **It is the first test of phase 3** and takes about two hours.~~

✅ **[rev.4] · 2026-08-06 — verified, and the assumption was wrong.** Claude Code does **not** expect
to find a refresh token: with the field absent, it sends the request normally and does not try to renew
at any point. **There is no advance margin to respect.**

What exists is the opposite: with a **fake** refresh token instead of none, it tries to renew, fails, and
**erases the freshly delivered access token**. The local agent must **omit the field**, never write a
placeholder value. See [R9](09-credential-without-refresh-token-experiment.md).

### 1.3 What this means for the risk

A factual record, once, not repeated further on:

- **Consumer Terms §2** — *"You may not share your Account login information, Anthropic API key, or
  Account credentials with anyone else."* In R2 this clause was marked as not applicable, with the
  literal justification *"you are the only user"*. It is that premise that the new requirement removes.
- **The only confirmed bans** in the whole survey (CRS #587 and #1048) are of this profile.
  In #1048, **five accounts fell on the same night** — the enforcement hit the whole pool, not one account.
- The most cited technical diagnosis in those threads is **not** "swapped too fast", but
  **fingerprint**: clients of different versions behind the same relay look, from the server side, like a
  single device in continuous upgrade/downgrade. Add to that the **persistent 256-bit Device ID**
  in `~/.claude.json`, sent with `account_uuid` and `organization_uuid`.

The decision belongs to the subscription owner. What this document does is plan the requested work and be
explicit about what it will not build (section 5).

---

## 2. Complete feature catalogue

**13 projects.** Ten from R3's matrix (claude-swap, caam, claude-code-profiles, ccs, teamclaude,
better-ccflare, ccflare, CC-Router, CRS, CliGate) plus three that only showed up in R5's tests
(**clauth**, **teamclaude-rs/`tcr`**, **clankermux**).

Each feature has a code (`R-nn`) used by the schedule in section 4.
Complexity: **S** = days · **M** = weeks · **L** = months.

### A. Swap mechanism

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-01 | Rewrite `.credentials.json` + the `oauthAccount` of `.claude.json` | claude-swap, caam | S |
| R-02 | `CLAUDE_CONFIG_DIR` per account (complete isolated directory) | claude-code-profiles, ccs, clauth | S |
| R-03 | Proxy at `ANTHROPIC_BASE_URL` with credential injection | teamclaude, ccflare, better-ccflare, clankermux, CC-Router, CRS, CliGate, tcr | M |
| R-04 | MITM with its own CA (catches Claude Desktop, not just the CLI) | teamclaude, CC-Router | L |
| R-05 | CA trusted only by the child process, never in the system trust store | teamclaude | M |
| R-06 | Shallow profile — a `$HOME` with real auth and the rest symlinked | caam | M |
| R-07 | Account pinning by URL (`/tc-acct/<email>/v1/messages`) | teamclaude | S |
| R-08 | Account pinning by environment variable (`TC_ACCT`) | teamclaude | S |

### B. Vault and credential

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-09 | Local credential vault per slot | claude-swap, caam, clauth | S |
| R-10 | **Lock protocol compatible with Claude Code's** (3 locks, in order) | **claude-swap only** | M |
| R-11 | Atomic write (temp + `rename`) | claude-swap, clauth | S |
| R-12 | **Preserve `mcpOAuth` in the merge** (do not replace the file) | claude-swap, clauth | S |
| R-13 | Encryption at rest | **CRS only** (AES-256-CBC in Redis) | M |
| R-14 | Encrypted bundles for transport (AES-256-GCM + Argon2id) | **caam only** | M |
| R-15 | Detection of the active account by content hash (no state file) | **caam only** | S |
| R-16 | Import without a browser, from the existing credential | teamclaude, caam, CC-Router, CliGate | S |
| R-17 | Own OAuth login with PKCE | better-ccflare, clankermux, CRS, CliGate, clauth | M |

### C. Token renewal

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-18 | Renew on use (N min before expiry) | almost all | S |
| R-19 | **Renew idle accounts** (prevents rotting) | claude-swap, better-ccflare, CliGate | M |
| R-20 | Coalescing of concurrent renewals | teamclaude | M |
| R-21 | **Synthetic keepalive that opens a new 5 h window at reset** | **better-ccflare only** | M |
| R-22 | Quarantine of an account with `invalid_grant` | claude-swap, teamclaude | S |
| R-23 | Persist the rotated token in the vault after renewing | claude-swap | S |

### D. Rotation and strategies

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-24 | **Stickiness / session affinity** (preserves the prompt cache) | ccflare, better-ccflare, CRS, ccs, teamclaude, tcr | M |
| R-25 | Round-robin | CC-Router, ccs, caam, CliGate, tcr | S |
| R-26 | Choose whoever has the most headroom (`best` / `least-used`) | claude-swap, better-ccflare, CC-Router | S |
| R-27 | Spend first what resets sooner (`consume-first`) | claude-swap, teamclaude, better-ccflare | M |
| R-28 | Fixed priority defined by you | CRS, teamclaude, better-ccflare, ccs | S |
| R-29 | `smart` strategy — cooldown + health + recency + tier + jitter | **caam only** | L |
| R-30 | **Combos** — fallback chains (account, model) per family | **better-ccflare only** | L |
| R-31 | Switch strategy live, without restarting | better-ccflare | S |
| R-32 | Trigger by quota threshold (90% / 98%) | claude-swap, teamclaude | S |
| R-33 | Trigger by a 429 received | CC-Router, CRS, CliGate, better-ccflare, caam | S |
| R-34 | Separate handling of 529 (overload) | better-ccflare, CRS | S |
| R-35 | Circuit breaker per account | **better-ccflare only** | M |
| R-36 | Cooldown TTL per error class, adjustable per account | **CRS only** | M |
| R-37 | **Storm control** — concurrency rises from 1 after the swap | **teamclaude only** | M |
| R-38 | `holdSeconds` — hold the client waiting for quota instead of a 429 | **teamclaude only** | M |

### E. Quota and observability

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-39 | Read quota from the `/api/oauth/usage` endpoint (polling) | claude-swap, caam | S |
| R-40 | **Read quota passively from the response headers** (zero cost) | teamclaude, better-ccflare | M |
| R-41 | **Measured polling policy** (~28–30 req/h, AIMD, jitter) | **claude-swap only** | M |
| R-42 | **Quota per model family** (Fable/Sonnet/Opus separate) | **teamclaude only** | M |
| R-43 | **Weekly projection** (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) | **claude-swap only** | M |
| R-44 | Forecast and session planner (`limits --forecast`, `precheck`) | **caam only** | L |
| R-45 | `stream_terminal_state` — exposes the 200 that died midway | **better-ccflare only** | M |
| R-46 | Request history and analytics | better-ccflare, CRS, ccflare, CliGate | M |
| R-47 | Health score per account (🟢🟡🔴) with penalty decay | **caam only** | M |

### F. Selection and binding

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-48 | Swap account manually by number/e-mail | claude-swap, caam, ccs, CliGate | S |
| R-49 | Aliases per account | claude-swap | S |
| R-50 | Directory → account binding | claude-swap (`map`), caam (cascade) | S |
| R-51 | **Committable `.claude-profile` — the account follows the folder, the team inherits it** | **claude-code-profiles only** | S |
| R-52 | Automatic swap on `cd` (shell hooks) | claude-code-profiles | S |
| R-53 | Run as another account only in that terminal (`run`) | claude-swap, caam | M |
| R-54 | `disable`/`enable` — hold an account out of the rotation | claude-swap, teamclaude, CRS | S |

### G. Interfaces

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-55 | CLI with versioned JSON output | claude-swap (`schema 1`), caam, clauth | S |
| R-56 | **Streamed NDJSON events** (`poll`, `switch`, `no-switch`…) | claude-swap, caam (`robot watch`) | S |
| R-57 | Exit codes as the result (0/1/2/3) | claude-swap | S |
| R-58 | TUI / terminal dashboard | claude-swap, caam, teamclaude, ccflare, CC-Router, clauth | M |
| R-59 | Web dashboard | ccs, better-ccflare, ccflare, CRS, CliGate | L |
| R-60 | Management REST | caam, better-ccflare, CC-Router, CRS, CliGate, teamclaude | M |
| R-61 | SSE / live events | better-ccflare, CliGate | M |
| R-62 | **MCP server exposing the accounts to the live session** | **clauth only** | M |
| R-63 | **`delegate` — send a prompt to another account from inside the session** | **clauth only** | L |
| R-64 | `delegate_result` — fetch the result of a background delegation | **clauth only** | M |
| R-65 | `robot` interface designed for agents | **caam only** | M |
| R-66 | `env --ide vscode\|cursor\|windsurf` | **ccs only** | S |
| R-67 | Menu bar / desktop mascot | claude-swap (macOS), CliGate | M |

### H. Service and operation

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-68 | systemd unit (`--user`) | teamclaude (PR), CC-Router, better-ccflare | S |
| R-69 | **Daemon with a single-instance lock + atomic `status.json`** | **clauth only** | M |
| R-70 | Docker deployment | ccs, CRS, better-ccflare | M |
| R-71 | Remote deployment over SSH | **ccs only** | M |
| R-72 | PostgreSQL for multi-pod / Kubernetes | **better-ccflare only** | L |
| R-73 | `--doctor` / `--repair-db` | **better-ccflare only** | S |
| R-74 | Auto-update with SHA-256 verification and downgrade refusal | **claude-code-profiles only** | S |
| R-75 | ARM64 documented | **better-ccflare only** | S |

### I. Multi-user and team

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-76 | **API key per person, over an account pool** | **CRS only** | L |
| R-77 | **Individual quota per person** | **CRS only** | M |
| R-78 | **Daily/total cost limit per person** | **CRS only** | M |
| R-79 | **Usage attribution per person** | **CRS only** | M |
| R-80 | LDAP integration | **CRS only** | L |
| R-81 | Quota redemption cards (credits) | **CRS only** | M |
| R-82 | `weeklyOpusCostLimit` — budget per model | **CRS only** | S |
| R-83 | Authentication on the management API (JWT / token) | CRS, caam, better-ccflare | M |
| R-84 | The credential stays on the server; the client only has a short key | **better-ccflare only** (remote mode) | M |

### J. Risk and security

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-85 | **Ban detection by parsing the upstream error, with auto-pause** | **ccs only** | M |
| R-86 | Account deduplication across providers | **ccs only** | S |
| R-87 | Concurrent session warning | **ccs only** | S |
| R-88 | Scheduled health test per account | **CRS only** | S |
| R-89 | HTTP/SOCKS5 proxy per account (isolates IP) | **CRS only** | M |
| R-90 | Outbound IP rotation (residential proxy) | **teamclaude only** | M |

### K. Breadth

| # | Feature | Who does it | Cx |
|---|---|---|---|
| R-91 | Several model providers (14+) | ccs, better-ccflare | L |
| R-92 | Several CLIs besides Claude Code | ccs (5 runtimes), caam (5), CRS (5), CliGate (4) | L |
| R-93 | Live model discovery (`GET /v1/models`) | **CC-Router only** | S |
| R-94 | Anthropic-Messages ↔ OpenAI-Responses translation | CC-Router, CliGate | L |
| R-95 | Injection of tools (WebSearch etc.) into CLIs that lack them | **ccs only** | L |
| R-96 | Per-profile context: `isolated` vs `shared` with `context_group` | **ccs only** | L |
| R-97 | Chat channels (Telegram, Feishu, DingTalk) | **CliGate only** | L |
| R-98 | Batch login via WezTerm panes | **caam only** | S |

---

## 3. What the team scenario requires and **nobody** has

Crossing section 2 with the problem of section 1:

| Missing | Why it is necessary | Who comes close |
|---|---|---|
| **F-1 · Renewal with a single owner** | Only one process in the world may renew each account, or the copies kill each other (§1.1) | CRS (by being central), nobody in the distributed model |
| **F-2 · Distributed lock** | R-10 coordinates processes on one machine; between machines it is worth nothing | nobody |
| **F-3 · Secure credential distribution** | Take a token to another machine without exposing it in plaintext | caam (R-14), but manual and without revocation |
| **F-4 · Revoking one person's access** | Someone leaves the team and their access has to drop without bringing down the others | CRS (key per person, R-76) |
| **F-5 · View of who is using what right now** | Two people on the same account blow the 5 h window without noticing | teamclaude (per session), none across machines |
| **F-6 · Client version uniformity** | Different versions behind the same pool is the fingerprint diagnosis of the ban threads | nobody |

**F-1 and F-2 are not optional.** Without them, the pool destroys itself within days — regardless of
any Anthropic policy.

---

## 4. Schedule

Ordered by **value ÷ complexity**, with each phase delivering something usable. Phases 0–2 hold
for any design; the fork in the road starts at phase 3.

### Phase 0 — Verifiable foundation · ~1 week

Goal: prove that the local swap is correct before anything distributed.

| Deliverable | Features |
|---|---|
| `mcpOAuth` invariance test as the first test case | R-12 |
| Merge by key + atomic write (`temp` → `fsync` → `rename`) | R-11, R-12 |
| Claude Code's lock protocol, the 3 locks in order | R-10 |
| Local vault per slot | R-09 |
| Import of the existing credential, without a browser | R-16 |
| Swap account by number/e-mail; aliases | R-48, R-49 |
| CLI with versioned JSON and exit codes | R-55, R-57 |

**Definition of done** — **[rev.3] corrected**: `jq -S '.mcpOAuth | keys'` identical after 100 swaps in a
loop, with a Claude Code session open during the test. No server may disappear, and no
entry may be left without `refreshToken`.

Compare **keys, not bytes**: MCP tokens renew on their own (1 h TTL on the Cloudflare servers), so
a `sha256sum` test over the whole block fails healthy runs. See anti-pattern 1 of
[R6](06-handoff-and-project-brief.md).

**[rev.4] Keys are not enough.** [R9 §3](09-credential-without-refresh-token-experiment.md) measured
damage that the list of keys does not detect: all six keys present and **the values zeroed** (file going from
317 to 174 bytes). The criterion becomes **identical keys *and* no empty value**.

### Phase 1 — Not losing accounts · ~1 week

The most reported problem in the whole survey: idle accounts rot.

| Deliverable | Features |
|---|---|
| Renew on use + persist the rotated token | R-18, R-23 |
| **Renew idle accounts** | R-19 |
| Quarantine of an account with `invalid_grant` | R-22 |
| Detection of the active account by hash (no state file) | R-15 |

### Phase 2 — Deciding with information · ~2 weeks

| Deliverable | Features |
|---|---|
| Read quota, with a measured polling policy | R-39, R-41 |
| Weekly projection | R-43 |
| Quota per model family | R-42 |
| Choose an account by headroom and by soonest reset | R-26, R-27 |
| `disable`/`enable` | R-54 |
| NDJSON event stream | R-56 |
| **Suggest the swap instead of performing it** — gap no. 2 of R3 §7 | new |

> From here on the product already surpasses claude-swap for individual use. **If the team does not go
> ahead, stop here.**

### Phase 3 — The coordination service · ~4 weeks · ⚠️ turning point

Where the team requirement comes in. Without this phase, the pool destroys itself (§1.1).

| Deliverable | Features |
|---|---|
| **Renewal with a single owner** — only the coordinator renews | **F-1** |
| **Distributed lock** per account | **F-2** |
| Authentication on the management API | R-83 |
| Credential on the server, client with only a short key | R-84 |
| Encrypted credential distribution | R-14, **F-3** |
| Revoke one person's access without bringing down the others | **F-4**, R-76 |
| Who is using what, right now | **F-5** |

**Design decision to take here** (§1.2): pure relay or credential coordinator. The relay is simpler
to get right and more expensive in latency; the coordinator preserves MCP tool search but has
a window of inconsistency on every rotation.

### Phase 4 — Operating as a team · ~3 weeks

| Deliverable | Features |
|---|---|
| Individual quota and usage attribution per person | R-77, R-79 |
| Cost limit per person and per model | R-78, R-82 |
| Ban detection with auto-pause | **R-85** |
| Concurrent session warning | R-87 |
| Scheduled health test per account | R-88 |
| Daemon with a single instance + `status.json` | R-69 |
| systemd unit | R-68 |

### Phase 5 — Surfaces · ~3 weeks, parallelisable

None blocks the others; each one is a USE flag of the ebuild.

| Deliverable | Features |
|---|---|
| **MCP server with `delegate`** — the most valuable feature of the survey | R-62, R-63, R-64 |
| TUI | R-58 |
| Committable `.claude-profile` — the account follows the folder | R-51, R-52 |
| Directory → account binding | R-50 |
| `env --ide` for VSCode/Cursor | R-66 |
| REST + SSE | R-60, R-61 |

### Phase 6 — Refinements · no deadline

R-21 (window keepalive), R-24 (stickiness — mandatory if it becomes a proxy), R-35 (circuit breaker),
R-37 (storm control), R-40 (passive quota from headers), R-45 (`stream_terminal_state`), R-47 (health),
R-73 (`--doctor`), R-93 (model discovery).

### Summary

| Phase | Duration | Deliverable |
|---|---|---|
| 0 · Foundation | 1 wk | correct and tested local swap |
| 1 · Not losing accounts | 1 wk | renewal, idle ones included |
| 2 · Deciding | 2 wk | quota, projection, suggestion — **already surpasses claude-swap** |
| 3 · Coordination | ~~4 wk~~ **3 wk** | **makes the team possible** |
| 4 · Operating | ~~3 wk~~ **2 wk** | quota per person, ban detection |
| 5 · Surfaces | 3 wk | MCP `delegate`, TUI, IDE |
| **Total** | ~~~14 weeks~~ **~12 weeks** | **[rev.4]** after rescoping to <10 people (§7) |

---

## 5. What this project will **not** build

Decided here so it does not become a discussion at every phase.

| Do not do | Why |
|---|---|
| **R-90 · outbound IP rotation / residential proxy** | The purpose is to look like someone else. That does not reduce the risk — it changes the violation from "sharing" to "concealing" |
| **Faking the Device ID, TLS fingerprint or client version** | Same reason. Note that R2 has the opposite as its conclusion: **keeping telemetry on** makes the traffic less anomalous, not more |
| **R-04 · MITM over Claude Desktop** | Large surface, small benefit, and claude-swap's own maintainer refused to ship MITM |
| Autonomous 24/7 rotation with no human | It is the only pattern present in every documented bad outcome (R2 §1.5) |
| Reselling, billing or distributing the pool outside the team | Consumer Terms §3.2, explicit |

**What really reduces risk**, and is in the schedule: making the client version uniform across the
machines (**F-6**), detecting a ban early and pausing (**R-85**), warning about concurrent sessions (R-87), and
keeping the swap decision with a human.

---

## 6. ~~The three open decisions~~ · ✅ [rev.4] all three closed

| # | Decision | Resolution · 2026-08-06 |
|---|---|---|
| 1 | **Language** | **Go** — derived from the 98 features in [R10](10-language-decision.md). Go's advantages fall in phases 1–4 (critical path); Rust's falls in phase 6 |
| 2 | **Relay or coordinator** | **Coordinator (keyring)** — the experiment in [R9](09-credential-without-refresh-token-experiment.md) removed the uncertainty that made the relay likely |
| 3 | **Team size** | **3 today, fewer than 10** — above the threshold; phase 3 remains code, not convention. Rescoping in §7 |

---

## 7. [rev.4] Rescoping for 3–10 people

The number does not change **what** needs to exist, it changes **what size**. F-1 and F-2 remain mandatory —
the pool destroys itself without them with two people or with two hundred.

What shrinks:

| Feature | How it ends up with <10 people |
|---|---|
| R-76 · key per person | stays, but 10 keys fit in a versioned file — no user database |
| R-77/78/79 · quota, cost and attribution per person | becomes a **report**, not a billing system with blocking |
| **R-80 · LDAP** | ❌ cut — identity for 10 known people does not justify a directory |
| **R-81 · redemption cards** | ❌ cut — it is reselling mechanics, and reselling is already out (§5) |
| **R-72 · multi-pod PostgreSQL** | ❌ cut — SQLite will do; it comes back if there is more than one node |
| R-83 · auth on the management API | stays, and becomes **simpler**: a static token per person is enough |
| F-4 · revoking one person | remains mandatory — it is what lets someone leave the team without bringing down the others |

What **grows** in importance: **distributing the binary**. With N heterogeneous machines, cross-compilation
and a static binary go from a detail to a requirement — it is one of the arguments that decided the
language in [R10 §3](10-language-decision.md).

**Effect on the schedule:** phase 3 from ~4 to **~3 weeks**, phase 4 from ~3 to **~2**. Total from ~14 to
**~12 weeks**.
