# Competitors — feature parity table, kyōmei after 0.12.0

> **Date:** 2026-12-24 · **Supersedes the table in** [`competitors-2026-12-19.md`](competitors-2026-12-19.md).
> The ban-risk reasoning and the projects not listed here stay in
> [`competitors-2026-12-12.md`](competitors-2026-12-12.md).
>
> **What changed in method:** the 12-19 table came mostly from READMEs and left many cells as `?`.
> This one was read in the **source code** of all eight projects, so no `?` is left. Nothing was built
> or run: a ✅ means the code does it, not that it was seen working. A ❌ means the search of the code
> found nothing, or the project rules it out.
>
> **kyōmei:** its column is the code after 0.12.0, **built and tested on this date and not released**. 0.12.0 itself has
> ❌ in rows 3, 10, 14, 20 and 25, and ⚠️ in row 24.

## 1. Who is compared

| Project | Version · date | ★ | How it works | Ban risk (12-12 axis) |
|---|---|---|---|---|
| **kyōmei** | 0.12.0 · 12-20 | — | credential swap + team coordinator | Low alone · **High** as a team |
| [claude-swap](https://github.com/realiti4/claude-swap) | 1.8.0 · 12-24 | 5.5k | credential swap | Low |
| [clauth](https://github.com/uwuclxdy/clauth) | 0.19.0 · 12-22 | 371 | credential swap + config dirs | Low |
| [ccdaddy](https://github.com/Kweiza/ccdaddy) | 0.31.0 · 11-12 · **discontinued** | 1 | credential swap; proxy for Codex | Low |
| [caam](https://github.com/Dicklesworthstone/coding_agent_account_manager) | 0.1.28 · 12-14 | 223 | credential swap + isolated homes | Low |
| [claudectl](https://github.com/Sawmills/claudectl) | 0.1.74 · 12-24 | 0 | account server + token in the environment | Medium |
| [teamclaude](https://github.com/KarpelesLab/teamclaude) | 1.1.37 · 12-22 | 576 | local proxy | Medium |
| [dario](https://github.com/askalf/dario) | 6.34.5 · 12-24 | 607 | local proxy | Medium (High if shared) |
| [Sub2API](https://github.com/Wei-Shaw/sub2api) | 0.2.32 · 12-22 | 48.1k | hosted relay | **High** |

## 2. Parity table

✅ has · ⚠️ partial (see notes) · ❌ no · — does not apply. Judged for Claude accounts, row 30 aside.

| # | Feature | kyōmei | claude-swap | clauth | ccdaddy | caam | claudectl | teamclaude | dario | Sub2API |
|---|---|---|---|---|---|---|---|---|---|---|
| | **Switching** | | | | | | | | | |
| 1 | Open session follows, no restart | ✅ | ✅ | ✅ | ✅ | ❌ | ❌ | ✅ | ✅ | ✅ |
| 2 | Writes under Claude Code's own locks | ✅ | ✅ | ❌ | ✅ | ❌ | ❌ | — | — | — |
| 3 | Suppresses the "another account" dialog | ✅ | ✅ | ❌ | ❌ | ❌ | ❌ | — | — | — |
| 4 | Parallel accounts | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 5 | Account bound to a folder | ✅ | ✅ | ❌ | ❌ | ✅ | ❌ | ❌ | ❌ | ❌ |
| | **Automatic swap** | | | | | | | | | |
| 6 | Swaps on quota | ✅ | ✅ | ✅ | ✅ | ⚠️ | ✅ | ✅ | ✅ | ✅ |
| 7 | Choice of strategy | ❌ | ✅ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ⚠️ |
| 8 | Spends first what resets first | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ⚠️ |
| 9 | Per-model limits | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 10 | Burn rate can trigger the swap early | ✅ | ❌ | ✅ | ✅ | ❌ | ❌ | ⚠️ | ❌ | ❌ |
| 11 | Guard against paid extra usage | ✅ | ❌ | ✅ | ✅ | ❌ | ✅ | ⚠️ | ⚠️ | ❌ |
| 12 | Take one account out of rotation | ✅ | ✅ | ✅ | ✅ | ⚠️ | ❌ | ✅ | ❌ | ✅ |
| 13 | Freeze one session or folder (`hold`) | ✅ | ⚠️ | ⚠️ | ⚠️ | ⚠️ | ✅ | ✅ | ⚠️ | ⚠️ |
| 14 | Redeems banked limit resets | ⚠️ | ❌ | ✅ | ❌ | ⚠️ | ✅ | ✅ | ❌ | ✅ |
| | **Login health** | | | | | | | | | |
| 15 | Renews idle accounts | ✅ | ✅ | ✅ | ✅ | ⚠️ | ⚠️ | ⚠️ | ✅ | ✅ |
| 16 | Login expiry date, before it fails | ✅ | ✅ | ⚠️ | ❌ | ⚠️ | ❌ | ✅ | ✅ | ❌ |
| 17 | Setup-token accounts | ✅ | ✅ | ✅ | ✅ | ⚠️ | ❌ | ✅ | ❌ | ✅ |
| | **Protection** | | | | | | | | | |
| 18 | Credentials encrypted at rest on Linux | ✅ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ⚠️ | ❌ | ❌ |
| 19 | Encrypted backup | ✅ | ❌ | ❌ | ❌ | ✅ | ❌ | ❌ | ❌ | ❌ |
| 20 | Signed releases or attested origin | ⚠️ | ✅ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ❌ |
| | **Team** | | | | | | | | | |
| 21 | Several people share an account | ✅ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ✅ |
| 22 | Refresh token stays in one place | ✅ | — | — | — | — | ✅ | ✅ | ✅ | ✅ |
| 23 | Revoking cuts access at once | ✅ | — | — | — | — | ❌ | ✅ | ✅ | ✅ |
| 24 | Revoke one machine, not the person | ✅ | — | — | — | — | ✅ | ✅ | ✅ | ✅ |
| 25 | Usage per person or key | ✅ | — | — | — | — | ❌ | ✅ | ✅ | ✅ |
| 26 | High availability | ⚠️ | — | — | — | — | ✅ | ❌ | ⚠️ | ✅ |
| | **Reach** | | | | | | | | | |
| 27 | Own interface (TUI, web or menu) | ⚠️ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 28 | JSON or HTTP for scripts | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 29 | MCP server | ❌ | ❌ | ✅ | ✅ | ❌ | ❌ | ✅ | ✅ | ✅ |
| 30 | Codex or other providers | ❌ | ❌ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ✅ |
| 31 | macOS | ❌ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| 32 | Native Windows | ❌ | ✅ | ✅ | ✅ | ✅ | ❌ | ⚠️ | ✅ | ✅ |

### Notes on the partial and contested cells

- **1** clauth: a switch updates the credential file's modification time so that an open session re-reads it
  (`src/claude.rs:10717`). The 08 survey's "at the next renewal" is outdated.
- **2** The proxies and the relay do not swap Claude Code's login, so rows 2 and 3 do not apply to them.
- **3** claude-swap, opt-in: it writes `CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1` into Claude Code's settings
  (`cli.py:1496`). kyōmei: the same variable, also opt-in (`claude-settings --account-dialog=skip`).
- **5** claude-swap: only through `cswap run`. caam: applied by `caam activate`, not by entering the folder.
- **6** caam: only through `caam run`, on a headless retry or a check before launch. Open interactive
  Claude sessions are not swapped.
- **7, 8** Sub2API: fixed order for Claude; "soonest reset" is off by default and looks at the 5 h
  window. The rule is opt-in in clauth, ccdaddy, caam and dario. kyōmei and claudectl have one rule.
- **10** Opt-in in clauth and in kyōmei (`policy --early`). teamclaude: only for new conversations. claude-swap, claudectl, caam and
  dario compute a pace or a forecast but do not act on it.
- **11** kyōmei: guards the target only; a folder already on such an account stays. teamclaude: does not
  spend extra usage unless allowed, but still picks accounts that have it on. dario: stops everything
  **after** the first billed answer. ccdaddy: accounts marked `primary` bypass the guard.
- **12** caam: only a timed cooldown. dario: pause exists for ChatGPT accounts only.
- **13** kyōmei: per folder, with an expiry. claudectl: per run, without expiry. teamclaude: per session, lost on
  restart or after 1 h idle. claude-swap, clauth, ccdaddy and caam: only a session launched on its own
  account. dario: an account pinned per request. Sub2API: sticky sessions that still move.
- **14** kyōmei: by hand only, asking first, and never tried for real. The endpoint is reported to answer only Claude
  Code; the other tools send its name and kyōmei sends its own, so it may be told of no reset. caam only shows them. teamclaude can also redeem on its own, if told to.
- **15** kyōmei: the usage timer renews every account. teamclaude: only through a probe that is off by
  default. caam: only accounts with a live isolated home. claudectl: only when the token has expired and
  someone reads its usage. clauth needs its TUI or daemon running.
- **16** kyōmei: desktop notice from 3 days before. claude-swap: 7 days, in its list and TUI. teamclaude: 5
  days, no desktop notice. dario: from day 21, estimated from the login date. clauth: setup tokens only.
  caam: only sessions without renewal credentials.
- **17** caam: supplied at each launch, never stored.
- **18** claudectl: the server vault is encrypted, local profiles are not. teamclaude: off by default.
  claude-swap's `.enc` files are base64, not encryption. Sub2API: plain JSON in the database.
- **19** caam: opt-in encryption. Sub2API has scheduled backups, not encrypted.
- **20** kyōmei: the scripts that sign and check exist, but no release is signed until the operator makes the
  key. claude-swap: PyPI attestation, checked for 1.8.0. teamclaude: npm provenance and an attested
  container image. dario: Sigstore bundle. clauth, ccdaddy and caam: minisign.
- **21** teamclaude rules sharing out in its docs. dario calls itself a single-owner proxy, but has named keys.
- **22, 23** Reworded on this date, so that the proxies can be compared. They hand out keys of their own, and
  a revoked key is refused; the Claude token never leaves the proxy. kyōmei hands out real access tokens and
  revocation kills them. claudectl's stay valid until they expire. teamclaude and dario have opt-in modes that copy
  refresh tokens to other installs.
- **24** teamclaude, dario and Sub2API: one key per machine. kyōmei: each machine is a member of its own, now
  grouped by person.
- **25** kyōmei: only from the machines that choose to report it; accounts nobody reports show nothing.
- **26** kyōmei: a chosen member can stand in for the coordinator, built on this date and never run on
  Cloudflare; until it is, the coordinator is one machine. dario: replicas,
  with budgets and the billing stop kept per instance.
- **27, 29** By decision (2026-12-02) Zeo is kyōmei's interface; these are not debts.
- **32** teamclaude: code paths for Windows, but no service and no Windows CI.

## 3. Seen in competitors, covered by no row

Only what was found is listed; the projects not named were not checked for it.

| Feature | Seen in | kyōmei |
|---|---|---|
| Spread live sessions across accounts | claudectl, teamclaude, Sub2API | since this date, for folders with a `policy` |
| Know that a plan was cancelled: spend it first, or leave it out | clauth, ccdaddy, teamclaude | both since this date: `plan-ends` and Claude's own answer |
| Forecast for the whole pool: when every account is out | ccdaddy, teamclaude | since this date, per plan, in `quota` |
| A limit per account, not per folder | claude-swap, teamclaude | per folder only (`policy`) |
| Start the 5 h windows ahead of need | clauth, ccdaddy | none, not in the ROADMAP |
| Move one running session by hand | clauth, teamclaude | per folder (`bind`, `deliver`) |

## 4. Reading the table

**Where kyōmei leads.** It is the only one that shares an account between people without a proxy or relay
in the path. It is the only one with credentials encrypted at rest on Linux by default. Among the
credential-swap tools, only it and claude-swap both follow an open session and bind an account to a folder,
and claude-swap has no guard against paid extra usage.

**Where it trails: suggested order**

| Order | Gap (row) | Why here | Size | ROADMAP |
|---|---|---|---|---|
| 1 | A first signed release (20) | The scripts are ready. It needs the operator's key pair and a place outside GitHub for its fingerprint | small | 3.12 |
| 2 | A second coordinator, running (26) | Built, never deployed. It needs the Worker, a tunnel for each machine, and a day with the coordinator off | small | 3.2 |
| 3 | A limit per account (§3) | Two projects have it. An account used by several folders needs the same limit written in each | small | new |

**Needs a decision, not just work**

- **macOS and Windows (31, 32):** all eight have macOS, six have Windows. kyōmei ships Linux amd64 only.
- **Other providers (30):** six of eight. Set as a direction on 2026-12-03, still deferred in ROADMAP 6.1.
- **Choice of strategy (7):** six of eight. kyōmei has one rule by design so far.

## 5. Changes since 2026-12-19

**In the projects**

- **ccdaddy** is discontinued: no more releases, fixes or security updates (commit of 12-17, missed on 12-19).
- **clauth 0.19.0** came out on 12-22.
- **claude-swap 1.8.0:** a leftover lock folder no longer blocks every switch; live sessions are rechecked before
  an automatic swap.
- **claudectl 0.1.72 to 0.1.74:** hardening of the controlled restart, no new command.
- **teamclaude 1.1.37:** with every account spent, Claude Code now sees a real limit with its reset time.
- **dario 6.34:** a spent account stays out until its window resets; budgets count aborted answers.
- **kyōmei:** 0.12.0 gained a `.deb` and an `.rpm`. After it, unreleased: rows 3, 10, 14, 24 and 25, the scripts of row
  20, sessions spread over accounts, Claude Code's `StopFailure` read as a signal (ROADMAP 4.1.1), ended plans, a
  forecast for the whole pool, and a second coordinator (row 26).

**Verdicts of 12-19 that the code contradicts**

| Project | Row: before → now |
|---|---|
| clauth | 1: ⚠️ → ✅ · 14: ⚠️ → ✅ |
| caam | 6, 15, 17: ✅ → ⚠️ |
| teamclaude | 7, 13, 16: ⚠️ → ✅ · 11, 15: ✅ → ⚠️ |
| dario | 11: ✅ → ⚠️ · 12: ⚠️ → ❌ |

## Sources

The repositories linked in §1, default branches read 2026-12-24: claude-swap `b01817b`, clauth `9c18830`, ccdaddy
`fade1aa`, caam `13a669a`, claudectl `9fd15f9`, teamclaude `644ab8d`, dario `aa3c32e`, Sub2API `7c874ac`. Some are a few
commits past the release in §1. Versions and stars from the GitHub API; the claude-swap attestation from PyPI.
