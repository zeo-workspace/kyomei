# Competitors — feature parity table, kyōmei 0.12.0

> **Superseded on 2026-12-24 by [`competitors-2026-12-24.md`](competitors-2026-12-24.md)**, read in the
> source code of all eight projects. Kept as the dated record.
>
> **Date:** 2026-12-19, rows 13, 15 and 16 updated 2026-12-20 with 0.12.0 · **Updates:** the comparison in
> [`competitors-2026-12-12.md`](competitors-2026-12-12.md) (kyōmei 0.8.0). That file remains the
> source for the ban-risk reasoning, the claudectl source review and the projects not listed here.
>
> **How each column was filled**
> - **kyōmei:** as of 0.11.0. The first pass read the 0.10.0 CLI help, CHANGELOG, ROADMAP index and, for the swap rules,
>   `internal/strategy/decide.go`; rows 8 and 11 were updated with 0.11.0.
> - **Competitors:** README and selected docs on each default branch, read today. Nothing was
>   installed or run. claudectl also carries over the 12-12 source review (`ae617cf`).
> - **`?` means "not found in what was read"**, not "absent". `❌` is used only when the docs say so,
>   the design excludes it, or an earlier survey recorded it.

## 1. Who is compared

| Project | Version · date | ★ | How it works | Ban risk (12-12 axis) |
|---|---|---|---|---|
| **kyōmei** | 0.12.0 · 12-20 | — | credential swap + team coordinator | Low alone · **High** as a team |
| [claude-swap](https://github.com/realiti4/claude-swap) | 1.7.0 · 12-14 | 5.5k | credential swap | Low |
| [clauth](https://github.com/uwuclxdy/clauth) | 0.18.2 · 11-03 | 369 | credential swap + config dirs | Low |
| [ccdaddy](https://github.com/Kweiza/ccdaddy) | 0.31.0 · 11-12 | 1 | credential swap; proxy for Codex | Low |
| [caam](https://github.com/Dicklesworthstone/coding_agent_account_manager) | 0.1.28 · 12-14 | 223 | credential swap + isolated homes | Low |
| [claudectl](https://github.com/Sawmills/claudectl) | 0.1.71 · 12-19 | 0 | account server + token in the environment | Medium |
| [teamclaude](https://github.com/KarpelesLab/teamclaude) | 1.1.36 · 12-19 | 569 | local proxy | Medium |
| [dario](https://github.com/askalf/dario) | 6.33.0 · 12-19 | 605 | local proxy | Medium (High if shared) |
| [Sub2API](https://github.com/Wei-Shaw/sub2api) | 0.2.30 · 12-17 | 47.8k | hosted relay | **High** |

## 2. Parity table

✅ has · ⚠️ partial (see notes) · ❌ no · ? not found · — does not apply

| # | Feature | kyōmei | claude-swap | clauth | ccdaddy | caam | claudectl | teamclaude | dario | Sub2API |
|---|---|---|---|---|---|---|---|---|---|---|
| | **Switching** | | | | | | | | | |
| 1 | Open session follows, no restart | ✅ | ✅ | ⚠️ | ✅ | ❌ | ❌ | ✅ | ✅ | ✅ |
| 2 | Writes under Claude Code's own locks | ✅ | ✅ | ? | ✅ | ? | ❌ | — | — | — |
| 3 | Suppresses the "another account" dialog | ❌ | ✅ | ? | ? | ? | ? | — | — | — |
| 4 | Parallel accounts | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 5 | Account bound to a folder | ✅ | ✅ | ? | ? | ✅ | ? | ? | ? | — |
| | **Automatic swap** | | | | | | | | | |
| 6 | Swaps on quota | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 7 | Choice of strategy | ❌ | ✅ | ✅ | ✅ | ✅ | ❌ | ⚠️ | ✅ | ? |
| 8 | Spends first what resets first | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ? |
| 9 | Per-model limits | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ? |
| 10 | Burn rate can trigger the swap early | ❌ | ❌ | ✅ | ✅ | ? | ? | ? | ? | ? |
| 11 | Guard against paid extra usage | ✅ | ? | ✅ | ✅ | ? | ✅ | ✅ | ✅ | ? |
| 12 | Take one account out of rotation | ✅ | ✅ | ✅ | ✅ | ? | ? | ✅ | ⚠️ | ? |
| 13 | Freeze one session or folder (`hold`) | ✅ | ? | ? | ⚠️ | ? | ✅ | ⚠️ | ? | ? |
| 14 | Banked limit resets | ❌ | ? | ⚠️ | ? | ⚠️ | ✅ | ✅ | ? | ? |
| | **Login health** | | | | | | | | | |
| 15 | Renews idle accounts | ✅ | ✅ | ✅ | ? | ✅ | ⚠️ | ✅ | ? | ? |
| 16 | Login expiry date, before it fails | ✅ | ✅ | ? | ? | ⚠️ | ? | ⚠️ | ? | ? |
| 17 | Setup-token accounts | ✅ | ✅ | ✅ | ✅ | ✅ | ? | ✅ | ? | ? |
| | **Protection** | | | | | | | | | |
| 18 | Credentials encrypted at rest on Linux | ✅ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ⚠️ | ❌ | ? |
| 19 | Encrypted backup | ✅ | ❌ | ? | ❌ | ✅ | ? | ? | ? | ? |
| 20 | Signed releases | ❌ | ? | ✅ | ✅ | ✅ | ? | ? | ? | ? |
| | **Team** | | | | | | | | | |
| 21 | Several people share an account | ✅ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ✅ |
| 22 | Refresh token stays in one place | ✅ | — | — | — | — | ✅ | — | — | ✅ |
| 23 | Revoking kills a token already issued | ✅ | — | — | — | — | ❌ | — | — | — |
| 24 | Revoke one machine, not the person | ⚠️ | — | — | — | — | ✅ | — | — | — |
| 25 | Usage per person or key | ❌ | — | — | — | — | ? | — | ✅ | ✅ |
| 26 | High availability | ⚠️ | — | — | — | — | ✅ | — | — | ? |
| | **Reach** | | | | | | | | | |
| 27 | Own interface (TUI, web or menu) | ⚠️ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 28 | JSON or HTTP for scripts | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 29 | MCP server | ❌ | ? | ✅ | ✅ | ? | ? | ✅ | ? | ? |
| 30 | Codex or other providers | ❌ | ❌ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ✅ |
| 31 | macOS | ❌ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 32 | Native Windows | ❌ | ✅ | ✅ | ✅ | ✅ | ❌ | ? | ? | ? |

### Notes on the partial and contested cells

- **1** clauth: the 2026-08 survey measured "at the next renewal"; not re-measured. caam: its FAQ warns
  of auth errors in a running session. claudectl: restarts the session with `--resume`.
- **3** claude-swap sets Claude Code's `disableAccountDialog`. In kyōmei it is accepted as an opt-in
  and waits for the operator's context
  ([proposal §7](../ACTIVE-AUTO-SWAP-PROPOSAL.md)).
- **5** claude-swap: the mapping works only through `cswap run`, and `auto` never moves it. A kyōmei
  folder with its own account can still swap under its own policy.
- **7, 8** kyōmei has one rule, the room left per hour to the weekly reset. claudectl has one
  rule too, earliest weekly reset. teamclaude: earliest reset plus a priority per account.
- **10** kyōmei and claude-swap compute the pace and show it, but do not act on it.
- **11** kyōmei: the automatic swap skips an account with it on, or not known to be off. It guards the
  target only: a folder already on such an account stays there.
- **12** dario documents `pause` for ChatGPT seats only.
- **13** kyōmei: per folder, with an expiry (0.12.0). ccdaddy: the `manual` strategy, global. teamclaude:
  conversation pins.
- **14** claudectl and teamclaude redeem them; caam and clauth only show them. The 12-12 survey knew
  only claudectl's.
- **15** kyōmei renews every account in the vault: reading its usage, which the timer does, renews a
  token about to end. The first version of this table said an unused account was not renewed; that was
  wrong, and a test now proves it. caam now renews through the official client (`caam keepalive`), which
  **replaces the "caam cannot renew Claude" of the earlier surveys**. claudectl: the server renews
  only when a token has expired or was rejected.
- **16** kyōmei: a desktop notice from three days before, and `loginExpiresAt` (0.12.0). teamclaude
  warns only for setup tokens; claude-swap exposes `loginExpiresAt`. caam
  warns only for sessions without renewal credentials.
- **18** claudectl: the server vault is encrypted, local profiles are files. teamclaude: opt-in
  (`encryption.enabled`, AES-256-GCM, off unless set). The others use files
  readable by the owner only.
- **19** caam: scheduled encrypted bundles. kyōmei: a copy after each renewal, plus a restore drill.
- **21** teamclaude rules sharing out in its README. dario has named keys with budgets. claudectl gives
  each account to one person.
- **24** A kyōmei member is one machine (one key pair), so `team revoke` already drops one machine. What is
  missing is the person: nothing groups the machines of one member.
- **26** kyōmei has the renewal baton (A1); a second coordinator (A2–A4) is not built. claudectl:
  several replicas on PostgreSQL.
- **27** By decision (2026-12-02) Zeo is kyōmei's interface; rows 27 and 29 are not debts.

## 3. Reading the table

**Where kyōmei leads.** It is the only one here that shares an account between people without a relay
and whose revocation kills a token already issued. It is also the only credential-swap tool with an
encrypted store on Linux.

**Where it trails, and the gap is owed**

| Order | Gap (row) | Why this order | ROADMAP |
|---|---|---|---|
| 1 | The rest of ban detection | 0.11.0 pauses a refused account and warns when machines share one. It does not read `StopFailure` nor count live sessions. No row: competitor coverage was not checked | 4.1.1, 4.2 |
| 2 | Dialog that pauses the session (3) | Cancels part of the in-place swap's benefit on the host | proposal §7 |
| 3 | Machines grouped by person (24) | Already possible when each machine joined under its own name; the missing part is grouping machines by person | 3.15 |
| 4 | Signed releases (20) | Three competitors have it | 3.12 |

**Needs a decision, not just work**

- **Other providers (30):** six of eight competitors cover Codex or more. The operator set kyōmei as
  multi-provider on 2026-12-03, but the ROADMAP still defers it indefinitely (6.1).
- **macOS and Windows (31, 32):** releases are Linux amd64 only; native Windows waits for spike S1.
- **Banked resets (14):** now in two competitors, so less exotic than on 12-12, but still an
  undocumented endpoint.

## 4. Changes since 2026-12-12

- **kyōmei 0.8.0 → 0.10.0:** account per folder (`bind`), an active account that folders follow,
  `disable`/`enable`, `status` that fails when a badge expired, `restore --host`, `move-dir`.
- **kyōmei 0.11.0:** guard against paid extra usage, reset-first selection, pause of a refused
  account, warning on shared accounts.
- **kyōmei 0.12.0:** `hold`, the login-expiry notice, `prune`.
- **claude-swap 1.7.0:** a security release; long macOS logins no longer pass on the command line.
- **claudectl:** 33 commits. Failover now also leaves an account that lost its login.
- **teamclaude** is being renamed TeamRouter.

**Stale text found in kyōmei's own docs, not edited here:** the ROADMAP index still lists 2.6
`disable`/`enable` as owed (shipped in 0.9.0), and the README's Status section still says `kyomeid`
only prints its version.

## Sources

The repositories linked in §1, read 2026-12-19; versions and stars from the GitHub API, and PyPI for
claude-swap. Earlier surveys: [12-12](competitors-2026-12-12.md), [12-03](competitors-2026-12-03.md),
[briefing 03](../briefing/03-feature-matrix.md).
