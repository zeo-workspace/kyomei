# Competitors — feature survey and what kyōmei can import

> **Superseded on 2026-12-12 by [`competitors-2026-12-12.md`](competitors-2026-12-12.md)** — kyōmei
> 0.8.0, claudectl read in code, a ban-risk column and twelve newer projects. Kept as the dated record.

> **Date:** 2026-12-03 · **Sources:** the 13-project survey in
> [`../briefing/03-feature-matrix.md`](../briefing/03-feature-matrix.md) and
> [`../briefing/12-technical-sheets-and-catalogue.md`](../briefing/12-technical-sheets-and-catalogue.md)
> (2026-08-04/07, README + code + tests on this machine), plus seven projects found on 2026-12-02 and
> read **from their README only** (claude-rotate from its author's article). None of the seven was
> installed or tested.
>
> **Purpose:** one table per group of competitors, and a list of features kyōmei could import that
> are **not** already in `docs/` (briefing catalogue R-01…R-98, gaps F-1…F-6, ROADMAP, team
> coordinator proposal). "Not in docs" was established by keyword search; a mention under other
> wording may have escaped it.

## Three mechanism families

The mechanism decides almost everything else, above all what happens to a Claude Code session that
is already open.

| Family | What it does | Open session |
|---|---|---|
| **A · credential file swap** | rewrites `~/.claude/.credentials.json` | picks up the new account (Linux, by `mtime`) |
| **B · config directory** | one `CLAUDE_CONFIG_DIR` per account | only sessions launched afterwards |
| **C · proxy** | a local server between Claude Code and Anthropic chooses the account per request | picks it up, per request |

kyōmei is family A on the client, plus a coordinator none of the three families has.

## The 13 surveyed projects (2026-08)

✅ has · ⚠️ partial · ❌ no

| Project | Mechanism | Language | Open session picks up the switch | Renews idle accounts | Auto rotation | Real quota | Parallel accounts | Interface | Encrypted credential | Multi-user | Maintenance |
|---|---|---|---|---|---|---|---|---|---|---|---|
| **claude-swap** (`cswap`) | A | Python | ✅ (Linux) | ✅ | ✅ | ✅ | ✅ | TUI + JSON | ❌ | ❌ | ✅ |
| **caam** | A | Go | ⚠️ may break | ❌ (Claude) | ✅ | ✅ | ✅✅ | TUI + JSON + REST | ⚠️ export only | ❌ | ✅ |
| **claude-code-profiles** | B | Shell | ❌ | n/a | ❌ | ❌ | ✅ | CLI (directory binding ✅✅) | ❌ | ❌ | ✅ |
| **ccs** | B + proxy | TS/Bun | ❌ | ⚠️ | ✅ | ✅ | ✅ | web | ❌ | ❌ | ✅ |
| **clauth** | B + daemon | Rust | ❌ (at next renewal) | ⚠️ | ✅ | ✅ | ✅ | TUI + JSON + **MCP `delegate`** | ❌ | ❌ | ✅ |
| **teamclaude** | C | Node | ✅ | ⚠️ on use | ✅ | ✅ | ✅ | TUI + HTTP | ❌ | ❌ | ✅ |
| **tcr** (teamclaude port) | C | Rust | ✅ | ⚠️ | ✅ | ⚠️ | ✅ | — | ❌ | ❌ | ⚠️ 0.1.0 |
| **better-ccflare** | C | TS/Bun | ✅ | ✅ (+ keepalive) | ✅ | ✅✅ | ✅ | web + REST/SSE | ❌ | ⚠️ | ✅ |
| **clankermux** | C (better-ccflare fork) | TS/Bun | ✅ | ✅ | ✅ (2 strategies) | ✅ | ✅ | REST (unauthenticated) | ❌ | ❌ | ✅ |
| **ccflare** | C | TS/Bun | ✅ | ⚠️ | ⚠️ | ⚠️ | ❌ | TUI + web | ❌ | ❌ | ❌ abandoned |
| **CC-Router** | C (MITM) | Node/TS | ✅ | ⚠️ | ✅ | ⚠️ | ✅ | TUI + REST | ❌ | ⚠️ | ⚠️ stalled |
| **CRS** (claude-relay-service) | C (relay) | Node | ✅ | ❌ | ✅ | ✅ | ✅ | web + authenticated REST | ✅ AES | ✅✅ | ✅ (the only confirmed bans) |
| **CliGate** | C | Node/Electron | ✅ | ✅ | ✅ | ✅ | ⚠️ | web + REST | ❌ | ❌ | ⚠️ weak |
| **kyōmei 0.4.0** (for comparison) | A + coordinator | Go | ✅ (Linux) | ✅ **single owner per refresh token** | ❌ planned (ROADMAP 2.4–2.5) | ❌ planned (2.1–2.3) | ✅ | CLI + Zeo (patches 0218/0219) | ✅ passphrase export, badge sealed to the member key | ✅ team coordinator with pairing code | ✅ |

## Seven newer projects (README only, 2026-12-02)

n/s = not stated in the README

| Project | Mechanism | Language · last activity | Open session picks up the switch | Renews idle accounts | Auto rotation | Real quota | Interface | Encrypted credential | Multi-user |
|---|---|---|---|---|---|---|---|---|---|
| **claudectl** (Sawmills) | **account server**: it holds the refresh token, machines receive access tokens only; a launcher on `PATH` | Rust, Apache-2.0 · 2026-11-27 | ⚠️ controlled restart (see import #1) | ✅ on the server | ✅ earliest weekly reset first; skips ≤ 5% weekly headroom and accounts that may bill extra usage | ✅ (+ cached read, + apply a reset offer) | CLI + JSON + web dashboard on the server | n/s | ✅ company-wide, **revoke per machine** |
| **cc-switch** (eighteyes) | swaps `CLAUDE_CODE_OAUTH_TOKEN` (a `setup-token` token) | Shell, MIT · 2026-04, idle | ❌ | n/a | ❌ | ❌ | CLI | ✅ OS keyring | ❌ |
| **ccauth** (blutarche) | A, macOS only (Keychain) | TS, MIT · 2026-07 | ❌ asks for a restart | ⚠️ a throwaway `claude -p` lets the official client renew | ❌ | ✅ 5 h / weekly | CLI | ✅ Keychain | ❌ |
| **c2switcher** (gmh5225) | A + `c2claude` wrapper | Python, MIT · 2025-10, idle | n/s | n/s | ⚠️ best account at launch only | ✅ 5 h / 7 d / Opus, 30 s cache | CLI + JSON + **KDE Plasma widget** + PNG reports | n/s | ❌ |
| **maxpool** | C (proxy) | Node, zero deps · npm 1.24.132, 2026-12-02 | ✅ | ✅ | ✅ remaining quota weighted by time to reset | ✅ 90% threshold | TUI | n/s | ❌ ("owned accounts only") |
| **claude-rotate** (doxaras) | C (proxy) with a device key per machine | Python, MIT · article revised 2026-11-11 | ✅ | n/a (`setup-token`) | ✅ consume-first with hysteresis | ✅ passive, from response headers | panel + audit log | n/s | ⚠️ several devices of one owner |
| **Meridian** (rynfar) | API bridge over the Agent SDK for *other* clients (Pi, OpenCode) | TS, MIT · ★2.2k · active | — | n/s | ⚠️ account profiles | ✅ | web + Mac app | n/s | ⚠️ |

**claudectl is the closest competitor.** It reached the same architecture as kyōmei's team
coordinator independently: one place holds the refresh tokens, members get access tokens only,
and access is revocable. **Meridian** is a different category (it serves the API to non-Claude-Code
clients) and, with maxpool's GLM/Kimi fallback, falls under catalogue group K — out of scope.

## Features to import — not yet in `docs/`

Ordered by value to kyōmei.

| # | Feature | From | Why it matters |
|---|---|---|---|
| 1 | **Controlled restart of an open session.** Wait for the turn to end and the session to go quiet, wait 2 min after the last cron fire, SIGTERM with 20 s before SIGKILL, resume with `--resume` on the model of the last assistant turn | claudectl | Addresses "the account changed and the live adapter did not follow", still open in Zeo 0.42.2. The docs only cover the client re-reading the file, not a restart |
| 2 | **`hold`: freeze every switch and restart** until `hold end`, with a notice when a hold blocks an overdue renewal | claudectl | Not the ROADMAP §2.6 TODO (take an account out of rotation): a hold protects a long task in flight |
| 3 | **Exclude accounts that may bill extra usage** from automatic selection, alongside a minimum weekly headroom | claudectl | The docs record the extra-usage problem (briefing R2, R13) but no selection rule that avoids it |
| 4 | **Revoke per machine**, not only per person (`server devices`, `revoke MACHINE_ID`) | claudectl | `team revoke ana` drops all her machines; a lost laptop calls for revoking that one device |
| 5 | **`_autosave` before every switch**, so one command undoes it | ccauth | No undo is planned; cheap, and it guards against a wrong switch |
| 6 | **Early warning before the ~30-day login expires**, per account | ccauth | Briefing R8 measures that lifetime, but kyōmei only reports *after* a failure (`needsLogin`) |
| 7 | **Validate an account with `claude auth status --json` before accepting it**, and reject a duplicate e-mail | cc-switch | Proves with the official client that the token works; never stores one account twice |
| 8 | **Key profiles by account + organization** | ccauth | One e-mail in two organizations becomes two profiles; the docs do not cover the case |
| 9 | **Score = remaining quota ÷ time to reset** | maxpool | Refines "spend first what resets first" (R-27, ROADMAP §2.4.3) into a single score combining both policies |
| 10 | **Weigh selection by active sessions per account** | c2switcher | ROADMAP §4.2 only *warns* about concurrent sessions; using them in selection keeps two sessions off the same 5 h window |
| 11 | **Apply a quota "reset offer"** (`resets`, `reset <account>`) | claudectl | Unknown to briefing R13. **Investigate first**: the README does not say where the offer comes from |
| 12 | **A `PATH` launcher** so plain `claude` runs on the chosen account | claudectl | Complements `deliver` and `run` (ROADMAP §5.9/§5.11) for people who launch `claude` straight from a shell |
| 13 | **API-price equivalent** in the per-person, per-model, per-account report | claude-rotate | Adds a readable number to ROADMAP §4.3; must be labelled an estimate |
| 14 | **Renew through the official client** (a throwaway `claude -p`) as an alternative mode | ccauth | Generates no renewal traffic of kyōmei's own, so no non-official-client fingerprint. Low priority: kyōmei already reproduces the client byte for byte |

**Left out because the docs already cover them:** quota per model family and Opus (R-42),
projection and burn rate (R-43/R-44), hysteresis and 429 with `retry-after` (briefing R1, R13),
serialized failover (R-37), deduplication (R-86), tray widget (R-67 + zeo-systray), session
affinity (R-24), `setup-token` (briefing R9, ROADMAP §3.8), graceful drain and hot sync (proxy-only).

## Sources

- claudectl — <https://github.com/Sawmills/claudectl>
- cc-switch — <https://github.com/eighteyes/cc-switch>
- ccauth — <https://github.com/blutarche/ccauth>
- c2switcher — <https://github.com/gmh5225/c2switcher>
- maxpool — <https://cdn.jsdelivr.net/npm/maxpool@1.20.2/README.md> (npm `maxpool`, repository `2solarmax/maxpool`)
- claude-rotate — <https://wavect.io/blog/claude-rotate-multi-account-proxy/> (repository `doxaras/claude-rotate`)
- Meridian — <https://github.com/rynfar/meridian>
- The 13 surveyed projects — see the briefing reports linked at the top
