# Competitors — revised survey, kyōmei 0.8.0

> **The feature comparison is updated by [`competitors-2026-12-19.md`](competitors-2026-12-19.md)**
> (kyōmei 0.12.0, 32 features against eight projects). This file remains the source for the ban-risk
> axis (§1), the claudectl source review (§4) and the projects not listed there. The kyōmei column
> (§3) and the import list (§7) are those of 0.8.0.

> **Date:** 2026-12-12 · **Supersedes:** [`competitors-2026-12-03.md`](competitors-2026-12-03.md),
> kept as the dated record. That survey compared against kyōmei **0.4.0**; four releases later most of
> its kyōmei row and part of its import list were stale.
>
> **What changed in method:**
> - **claudectl was read in its source**, not its README — commit `ae617cf` (2026-12-12), clone in
>   `/tmp/claudectl-review-20261212/claudectl`, nothing built or run. Every claudectl claim below carries
>   the code's evidence.
> - **A new web sweep** for tools active since 2026-08 added twelve projects. Those are **README only**,
>   like the seven of 12-03; none was installed or tested.
> - **A ban-risk column**, from the 19 cases in [briefing 13 §1](../briefing/13-community-findings.md).
>   It classifies *topology*, not quality — it says how close a tool's intended use is to the pattern
>   that preceded every documented ban.
> - "Not in docs" is still established by keyword search over `docs/` and the ROADMAP; a mention under
>   other wording may have escaped it.

## 1. The risk axis, stated once

Briefing 13 §1.3: the only trait the three long survivors shared, and none of the banned accounts had,
was **one person · an account of one's own · a coherent jurisdiction**. The clearest case (#1147) had
every CRS mitigation on, its own account, residential bandwidth, under US$10 of use — and fell the day
a **second person** joined. Clean networking looked necessary and clearly insufficient. All reports are
self-declared; they show association, not cause.

So the column reads:

| Risk | Topology |
|---|---|
| **Low** | one person, own accounts, official client talking to Anthropic directly |
| **Medium** | one person but traffic rewritten by a proxy, or one person's accounts spread across hosts |
| **High** | several people on one account, or a relay hosted on a VPS — the topology of every CRS ban |

**kyōmei 0.8.0 spans two rows.** Local use is Low. The team coordinator — members on other machines and
networks drawing badges for the same accounts — is **High by topology**, exactly #1147's. The
mitigations the ROADMAP planned for that mode (4.1 ban detection with auto-pause, 4.2 the
concurrent-session warning: *"the axis that separated banned from surviving"*) are **still open** while
the mode itself shipped. That is the main finding of this revision.

## 2. Three mechanism families (unchanged)

| Family | What it does | Open session |
|---|---|---|
| **A · credential swap** | rewrites `~/.claude/.credentials.json` (Keychain on macOS) | picks up the new account on Linux, by `mtime` |
| **B · config directory** | one `CLAUDE_CONFIG_DIR` per account | only sessions launched afterwards |
| **C · proxy** | a server between Claude Code and Anthropic picks the account per request | per request |
| **E · env token** *(new)* | `CLAUDE_CODE_OAUTH_TOKEN` per launch | **never** — the variable cannot change inside a running Claude; changing it means restart |

kyōmei is A, done **under Claude Code's own three locks**, plus a coordinator. claudectl's server mode is
E, which is why its whole restart machinery exists (§4).

## 3. kyōmei today

| Column | 12-03 said (0.4.0) | 0.8.0 |
|---|---|---|
| Auto rotation | ❌ planned | ✅ `policy` + `tick`: most room across watched windows, ≥ 10 points better, ≥ 5 min apart, **in place** — the next request uses it, mid-turn included (0.5.0; probes `inplace-swap-probe/`, `midturn-swap-probe/`) |
| Real quota | ❌ planned | ✅ `kyomei quota`: 5 h, weekly, per model, extra usage, pace and projected full time; one reader per account per machine (0.5.0/0.5.1) |
| Encrypted credential | passphrase export | + member secrets in the desktop keyring (0.8.0, M1) |
| Multi-user | pairing code | one-line invite with a spoken code, Cloudflare Access token made by `team invite`, coordinator pinned by signature, `revoke` ends badges, renewal baton (one renewer by lease), mixed team/own folders (0.8.0) |
| Setup-token | — | an account kind of its own, with its warning (0.7.0) |
| Ban risk | — | Low local · **High** team, mitigations 4.1/4.2 open |

**A contradiction to settle in the ROADMAP:** §2.5 still says *"`suggest` — propose, never execute …
Autonomous account switching is the one pattern present in every documented bad outcome … DO NOT add a
`--yes` flag that turns this into automatic account switching"*. 0.5.0 shipped automatic swap, and no
plan-review row records the change of decision.

## 4. claudectl, verified in code

claudectl ([Sawmills/claudectl](https://github.com/Sawmills/claudectl), Rust, Apache-2.0, ~868 tests,
CI with a PostgreSQL two-replica job) remains the closest competitor in architecture — **and the code
shows it is not the same product.**

| Question | Code says |
|---|---|
| Who holds refresh tokens | the server (`src/server/engine.rs:113-118`); machines get `Access` without one (`engine.rs:238-249`) |
| How a session gets a new account | **env var `CLAUDE_CODE_OAUTH_TOKEN`**, which *"cannot change inside a running Claude"* (`src/central_session.rs:1-4`). Every renewal or failover is a kill + `--resume`. A PATH shim (`~/.local/claudectl/bin/claude`, `central_shim.rs:164`) routes plain `claude` |
| Local profiles | rewrites `.credentials.json` / Keychain / `oauthAccount`, but locks only its own `auth-state.lock`, **not Claude Code's** (`auth_store.rs:48-66`) |
| Controlled restart | all README steps real: hooks injected via `--settings` detect turn end (`central_renew.rs:123-184`); 600 s quiet window incl. TTY atime (`central_restart_gate.rs:885-958`); 120 s after a cron fire, detected from transcript `wakeupSource`/`turnOrigin` (`central_renew.rs:541-555`); SIGTERM, SIGKILL after 20 s; `--resume` + `--model` of the last assistant turn (`central_renew.rs:563-610`); ≤ 3 restarts/h. Also reads Sawmills-internal fleet files (`central_restart_gate.rs:1332-1409`) |
| `hold` | per supervised run, blocks every automatic restart of it (`central_restart_gate.rs:864-873`). Does **not** freeze server refresh or selection; a dead owner leaves a `StaleHold` never cleared |
| Selection | earliest weekly reset, then most weekly headroom, then name (`accounts.rs:183-209`); skips ≥ 95 % weekly, stale data, any full window; prefers < 80 % 5 h; **skips accounts that may bill extra usage**: `extra_usage.is_enabled != Some(false)` — missing data counts as billed (`central.rs:908-926`) |
| Renewal | server only; per-account mutex + 120 s leased row across replicas, writes fenced (`engine.rs:1089-1110`); **never early**, only when expired or reported rejected; an uncertain exchange is never replayed — body stored before parsing (`engine.rs:982-993`) |
| Quota | `GET /api/oauth/usage?cedar_ember=1`, one poller by lease, 300 s reuse, 429 → 300 s × 2ⁿ⁻¹ capped 1 h or `Retry-After` (`server/engine/usage.rs`) |
| **Reset offer** (12-03's main unknown) | an undocumented `cedar_ember` object in the usage response (`eligible`, `grants[]`, `at_limit`, `exhausted`); redeemed by `POST /api/organizations/{org}/reset_rate_limits` `{program:"cedar_ember", grant_id, request_id}`, idempotent and audited (`engine.rs:1284-1330`). Gated by Anthropic on the CLI user-agent version; claudectl's server keeps it **off** unless `CLAUDECTL_CENTRAL_BROWSER_RESETS=1` |
| Multi-user | **no sharing between people**: an account belongs to one company user (`account_id = H(user, alias)`, `engine.rs:107-109`); OIDC enrollment + e-mail allow list; encrypted audit log; CI service-account machine |
| Revocation | per machine (`/v1/devices/revoke`) and per user. An access token already issued **stays valid** until it expires |
| Weaknesses | machine bearer never expires and sits in plaintext (`central.rs:298-305`); `/metrics` unauthenticated (`app.rs:51-52`); any machine can force a refresh with `previous_revision`, killing every other session's token; vault key a plain file; plain HTTP, TLS left to a proxy; embedded Python "qualification" harnesses run on unknown Claude builds |

**Where kyōmei is ahead:** in-place swap with no restart, under Claude Code's locks; badges with a
revocation that ends them (`team revoke` renews the member's accounts). **Where claudectl is ahead:**
per-machine revocation, extra-usage exclusion, HA store with fenced leases, OIDC enrollment, the reset
redemption, a much larger test suite. **Ban risk:** Medium — several hosts, one person per account.

## 5. The 13 surveyed projects (2026-08) and the seven of 12-02

Their rows are unchanged from [the 12-03 survey](competitors-2026-12-03.md); only the risk column is new.

| Project | Mech. | Risk | Why |
|---|---|---|---|
| claude-swap · caam · claude-code-profiles · clauth · CliGate | A / B | Low | one person, official client direct. **claude-swap 1.6.0** (2026-12-11) adds `cswap auto`, `import-usage` (one machine polls, others reuse), a menu-bar app, `add-token` for setup-tokens and API keys |
| teamclaude · tcr · better-ccflare · clankermux · ccflare · CC-Router · ccs · maxpool · claude-rotate | C | Medium | one person, but requests rewritten in transit (teamclaude rewrites `metadata.user_id`) |
| **CRS** (claude-relay-service) | C, hosted relay | **High** | multi-person relay on a VPS — source of all 19 cases |
| claudectl | E + server | Medium | see §4 |
| cc-switch · ccauth · c2switcher | A / E | Low | one person |
| Meridian | API bridge for other clients | out of scope (catalogue group K) | |

## 6. New since 12-03 — README only

| Project | Mech. | Lang · licence · last release · ★ | Open session follows | Rotation rule | Quota source | Encrypted | Multi-user | Risk |
|---|---|---|---|---|---|---|---|---|
| [limitbreak](https://github.com/radu2lupu/limitbreak) | C, local, reads `~/.claude-<name>` dirs, never rewrites credentials | Go · MIT · 0.1.0 2026-10-25 · 5 | replays a window-rejected request on the next account before Claude Code sees the error | only on rejection | response headers | macOS Keychain; else 0600 | per user; companion "Coffer" syncs logins with a **refresh lease** | Medium |
| [cux](https://github.com/inulute/cux) | A + hooks | Go · GPL-3.0 · 0.4.1 2026-09-23 · 91 | restart + `--resume` | drain / balanced / manual; seats bound to projects | 5 h + 7 d | Keychain / Credential Manager; Linux 0600 | no | Low |
| [ccdaddy](https://github.com/Kweiza/ccdaddy) | A (`CLAUDE_SECURESTORAGE_CONFIG_DIR`) | Go · MIT · 0.31.0 2026-11-12 · 1 | claims yes | headroom / consume-first / **hover** / manual; 80 %, 5 min cooldown | 5 h, 7 d, scoped; 429 backoff | no | `own` assigns accounts to machines, no cross-host lock | Low |
| [claude-pool](https://github.com/unsafe9/claude-pool) | A + plugin hooks | Go · MIT · 0.8.1 2026-11-10 · 0 | no | headroom, soonest weekly reset; pin with expiry | `/api/oauth/usage`; failure = unknown, not exhausted | AES-GCM, key from machine id (self-described obfuscation) | no | Low |
| [ccswitch](https://github.com/zach-source/ccswitch) | A | Go · MIT · 2.8.0 · 1 | n/s | Claude: none | `/api/oauth/usage` | n/s | sync via 1Password / Vault | Low |
| [dario](https://github.com/askalf/dario) | C, localhost | JS · MIT · 6.29.5 2026-12-12 · 602 | sticky seat; 429 mid-request fails over | headroom / fill-first / expiring-first / by plan, per model | headers | no | named keys with preferred seat, model allowlist, daily budget; **overage guard** halts on a non-subscription bill | Medium (High if shared) |
| [Sub2API](https://github.com/Wei-Shaw/sub2api) | C, hosted gateway | Go · LGPL-3.0 · 0.2.29 2026-12-12 · **47.3k** | sticky | "smart scheduling" | n/s | n/s | per-user keys, billing, paid top-ups, "carpool" | **High** — CRS's author, same topology at scale; its README warns of ToS |
| [claude-code-hub](https://github.com/ding113/claude-code-hub) | C, hosted gateway | TS · MIT · 0.9.8 · 3.4k | 5 min session cache | weight / priority / circuit breaker | own spend caps | n/s | users, limits, Kubernetes | High |
| [OCP](https://github.com/dtzp555-max/ocp) | spawns the official CLI behind an OpenAI API; one subscription | JS · MIT · 3.45.0 · 149 | n/a | none | CLI rate-limit events | n/s | LAN device keys with quotas | High if several people |
| [cchost](https://github.com/allenhack638/cchost) · [ccam](https://github.com/jatinkrmalik/ccam) | B | JS / Rust · MIT | no | none | n/s | — | ccam: committed `.ccamrc` maps projects to accounts | Low |
| [Claude Switcher](https://github.com/Symbioose/claude-account-switcher) | A (Keychain) | Python · MIT · 0.4.3 · 106 | n/s | at 100 % | 5 h + 7 d | Keychain | no | Low |

Rejected for inactivity or no substance: shunt, ccswap, claude-switch, cc-relay-proxy, claudewho,
claude-code-mux, vibeproxy, ccacct, claude-switcher-v2, ccsw, mcc, swapdex.

**The market shape:** the many small tools converge on what kyōmei already does locally (A, quota,
headroom/reset strategies). Team sharing at scale lives in hosted relays (Sub2API, claude-code-hub, CRS)
— the High-risk row. kyōmei's team mode is the only one that shares across people **without** a relay,
with the official client talking to Anthropic directly; that removes the request-rewriting signals but
not the people-per-account one.

## 7. Import list, revised

Status of the 12-03 list, plus new candidates. **None is implemented.** Items marked → ROADMAP were
added there as TODOs on this date.

| # | Feature | From | Status / why |
|---|---|---|---|
| 1 | Controlled restart of an open session | claudectl (verified) | **Downgraded.** It exists because claudectl's E mechanism cannot swap in place; kyōmei's swap reaches the next request, mid-turn included. Keep only for what a badge cannot change |
| 2 | `hold`: freeze automatic swaps for a folder | claudectl (verified, per run) | **Raised** — auto swap now exists to be frozen. Learn from claudectl's `StaleHold`: a hold needs an expiry → ROADMAP 2.10 |
| 3 | Exclude accounts that may bill extra usage | claudectl (verified: `extra_usage.is_enabled != false`, missing = billed) | **Raised** — `quota` already reads extra usage; selection ignores it → ROADMAP 2.11 |
| 4 | Revoke one machine, not the whole member | claudectl (verified) | open → ROADMAP 3.15 |
| 5 | Snapshot before every switch, one-command undo | ccauth | open → ROADMAP 2.12 |
| 6 | Warn before the ~30-day login expires | ccauth | open → ROADMAP 1.8 |
| 7 | Validate with `claude auth status --json`, reject duplicate e-mail | cc-switch | open, not added |
| 8 | Key profiles by account + organization | ccauth | open, not added |
| 9 | Score = remaining quota ÷ time to reset | maxpool; dario "expiring-first", ccdaddy "hover" | **Raised** — refines the shipped "most room" rule → ROADMAP 2.13 |
| 10 | Weigh selection by live sessions per account | c2switcher | **Raised**, and it is also the ban axis → ROADMAP 2.13 |
| 11 | Reset offer redemption (`cedar_ember`) | claudectl (verified) | **Investigate, high risk.** Undocumented endpoint gated on client version; claudectl itself ships it off. Not added |
| 12 | `PATH` launcher | claudectl | open (ROADMAP 5.9 `run` covers most of it) |
| 13 | API-price equivalent in usage reports | claude-rotate, dario ledger | open, label as estimate |
| 14 | Renew through the official client (`claude -p`) | ccauth, limitbreak | open, low priority |
| 15 | **Ban detection + concurrent-person warning before more team members** | ROADMAP 4.1/4.2 | **Top priority** — the team mode shipped without them (§1) |
| 16 | Treat a failed usage read as *unknown*, never *exhausted* | claude-pool; claudectl skips stale data | check `tick` behaviour |
| 17 | Overage guard: stop handing out an account whose response billed outside the subscription | dario | joins #3 |
| 18 | Never refresh early; store the refresh response before parsing it | claudectl (verified) | compare with kyōmei's renewal path |
| 19 | Do **not** copy: never-expiring plaintext machine bearer; unauthenticated metrics; any client able to force a refresh | claudectl weaknesses | design checks for `kyomeid` |

## Sources

- claudectl source: `Sawmills/claudectl` at `ae617cf04f85c7eb9aca0776da4b31cf69421b5d`
- New projects: the links in §6; metadata from the GitHub, npm, PyPI and crates.io APIs, 2026-12-12
- claude-swap 1.6.0: PyPI, 2026-12-11
- Ban cases: [briefing 13 §1](../briefing/13-community-findings.md)
- Earlier surveys: [12-03](competitors-2026-12-03.md), [briefing 01](../briefing/01-initial-comparison.md),
  [03](../briefing/03-feature-matrix.md), [12](../briefing/12-technical-sheets-and-catalogue.md)
