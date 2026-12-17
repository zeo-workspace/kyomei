# Index of the reports — the briefing

> **This is the investigation, not the direction.** What we decided to build is in
> [`../overview/`](../overview/README.md), distilled from these reports. When the two diverge,
> **this one is the fact** and the overview has an error to fix.
>
> **[rev.7]** On 2026-08-07 this folder became `docs/briefing/`, and `research/` and `scripts/` came along —
> which is why the links to them are relative to this directory, no longer to `../`.
>
> **Translated from Portuguese on 2026-12-17,** file names included. Quotes from English sources
> that the reports had rendered in Portuguese were translated back, so their wording may differ from
> the source; the linked issue, PR or page holds the exact text.

An investigation into using several Claude Code accounts without stopping to log in, and the brief for
our own project that came out of it. All produced on **2026-08-04**, in two sessions.

## Where to start

**Just arriving?** Read [06](06-handoff-and-project-brief.md) → [08](08-credential-anatomy-and-architectures.md) → [07](07-feature-catalogue-and-schedule.md).
They are, in that order: the summary and the operating rules, how the credential works, and what to build.

**Going to write code?** ~~Start with section 6 of [08](08-credential-anatomy-and-architectures.md) — it is the
two-hour experiment that can bring the architecture down before you invest weeks in it.~~
~~**[rev.4]** The experiment was run and passed — read [09](09-credential-without-refresh-token-experiment.md)
(the architecture survives, and there is a counter-intuitive rule about `refreshToken`) and
[10](10-language-decision.md) (the language is Go). Then, phase 0 of
[07 §4](07-feature-catalogue-and-schedule.md).~~

~~**[rev.6] Going to write code? Do not start yet.** Read [14](14-claude-code-native-surfaces.md)
first — **three of our gaps are already native features**, and there are two authentication doors that
may eliminate half of phase 0. Then **run tests A, B and C** (§9 there, ~1 h 40 min). Only then
[07 §4](07-feature-catalogue-and-schedule.md), with the scope already reduced.~~

**[rev.7] Going to write code? Now you can.** Tests A, B and C were run on 2026-08-07 —
[R15](15-the-three-doors-measured.md). The scope did **not** shrink: the two authentication doors do not
serve the editor, so phase 0 stays whole. What changed is that the **keyring is measured** and
phase 3 has a precise justification. Read [15 §1](15-the-three-doors-measured.md) and go to
[phase 0 of 07 §4](07-feature-catalogue-and-schedule.md).

**Going to design the server?** Read all of [13 §3](13-community-findings.md) first — especially
**§3.3** (clauth lost three accounts and how it solved it) and **§3.5** (caam #66's objection to a
central coordinator).

**Going to decide whether the project should exist?** [13 §1](13-community-findings.md) — 19 ban cases,
with the topology of each one.

## The reports

| # | Document | What it answers |
|---|---|---|
| 1 | [Initial comparison](01-initial-comparison.md) | What tools exist? |
| 2 | [In-depth dossier](02-in-depth-dossier.md) | Issues, PRs, ban risk, VSCode ecosystem. **Section 1 is the risk analysis.** |
| 3 | [Feature matrix](03-feature-matrix.md) | 10 projects × 22 dimensions, and what each one has that is unique |
| 4 | [Feasibility in VSCode](04-vscode-feasibility.md) | Does the swap take in a live session? (yes) · the incident and its fixes |
| 5 | [Empirical tests](05-empirical-tests.md) | 10 tests with real execution: latencies, `mcpOAuth`, tool search |
| 6 | [Handoff and brief](06-handoff-and-project-brief.md) | Decisions, the 10 anti-patterns, state of the machine |
| 7 | [Catalogue and schedule](07-feature-catalogue-and-schedule.md) | 98 catalogued features and the 6-phase plan |
| 8 | [Anatomy and architectures](08-credential-anatomy-and-architectures.md) | How the credential works · relay vs keyring |
| 9 | [Experiment with the credential without a refresh token](09-credential-without-refresh-token-experiment.md) | Is the keyring viable? (yes) · and the counter-intuitive rule that came out of it |
| 10 | [Language decision](10-language-decision.md) | Go or Rust, derived from the 98 features |
| 11 | [Long session and the margin](11-long-session-and-renewal-margin.md) | There is no background timer · the margin is **5 minutes** |
| 12 | [Technical sheets and catalogue](12-technical-sheets-and-catalogue.md) | **Reference.** Sheet for the 13 projects + the 98 features with the phase of each · and the **40 unallocated** |
| 13 | [Community findings](13-community-findings.md) | **Reference, the largest.** Issues, PRs and code of the 13 projects: 19 ban cases · measured fingerprint · the correct coalescing pattern · locks · Windows · pitfalls |
| 14 | [Native surfaces of Claude Code](14-claude-code-native-surfaces.md) | **Reference.** 31 hooks · authentication precedence · `setup-token` and `apiKeyHelper` · where the credential lives per platform · managed settings |
| 15 | [The three doors, measured](15-the-three-doors-measured.md) | Tests A, B and C run · why `apiKeyHelper` fails and `ANTHROPIC_AUTH_TOKEN` passes · **the keyring is viable** · and the F-4 that kills `setup-token` as the main path |

## Decisions in force

| Decision | Where |
|---|---|
| A credential-swap core, **not** a proxy — for individual use | [6 §3.1](06-handoff-and-project-brief.md) |
| Team use **forces** a central architecture | [7 §1](07-feature-catalogue-and-schedule.md) |
| Between the two central ones, the **keyring** — now with an experiment in its favour | [8 §8](08-credential-anatomy-and-architectures.md), [9](09-credential-without-refresh-token-experiment.md) |
| **Language: Go** | [10 §6](10-language-decision.md) |
| **Omit `refreshToken`; never write a placeholder value** | [9 §3](09-credential-without-refresh-token-experiment.md) |
| **Deliver a badge with more than 5 min of life** — below that the client tries to renew on its own | [11 §3](11-long-session-and-renewal-margin.md) |
| Never `claude auth logout` with managed accounts | [6 §3.3](06-handoff-and-project-brief.md), anti-pattern 2 |
| The invariant is the **list of keys** of `mcpOAuth`, not the hash — **and non-empty values** | [6 §3.3](06-handoff-and-project-brief.md) anti-pattern 1, [9 §3](09-credential-without-refresh-token-experiment.md) |
| **Keyring measured**: one credential serves two simultaneous origins | [15 §4](15-the-three-doors-measured.md) |
| **Subscription badge as the main path; `setup-token` only as an escape hatch** — because F-4 (revoking one person) is impossible with a one-year token | [15 §3.4](15-the-three-doors-measured.md) |
| **Delivery by environment variable serves CLI/CI, not the editor** — phase 0 survives whole | [15 §2.3](15-the-three-doors-measured.md) |
| **Leader election: lease + epoch with fencing**, not quorum | [15 §3.4](15-the-three-doors-measured.md) |

## Where we stopped — end of session 2 (2026-08-05)

### The requirement changed halfway

The whole investigation (reports 1 to 6) started from **one person, several accounts**. In session 2 the
requirement became **several people sharing the same accounts**, each on their own computer.

That invalidated the central decision of [6 §3.1](06-handoff-and-project-brief.md) — "no proxy" — for a
technical reason, not a legal one: the refresh token is single-use, so two copies on different machines
destroy each other within days ([7 §1](07-feature-catalogue-and-schedule.md)). The ToS risk of this model is
recorded in [7 §1.3](07-feature-catalogue-and-schedule.md); the choice was made with it in view.

### What was built

| Item | State |
|---|---|
| Automatic rotation (`cswap-auto.timer`) | ✅ **validated in production** — see below |
| Account aliases | ✅ fixed (slot 1 = `proton`, slot 2 = `gmail`) |
| Scratchpad material | ✅ 1.3 MB rescued into `research/` |
| Reports 7 and 8, and this index | ✅ written |
| [rev.2] and [rev.3] corrections in reports 5 and 6 | ✅ applied |
| **Project code** | ⬜ **zero lines** |

### The automatic rotation worked on its own

```json
{"event":"switch","ts":"2026-08-05T01:32:28Z","trigger":"proactive",
 "from":{"number":1,"email":"account-a@example.invalid"},
 "to":{"number":2,"email":"account-b@example.invalid"},"dryRun":false}
```

The poll immediately before showed account 1 at **90.0%** of the weekly limit — exactly the threshold.
In 164 runs there was 1 swap and 163 "nothing to do". The mechanism is calibrated.

Note that **there is no cron on this machine**: this runs as a systemd user timer
([6 §4.5](06-handoff-and-project-brief.md)).

### State of the machine

| | |
|---|---|
| Active account | `account-b@example.invalid` (slot 2, alias `gmail`) |
| Slot 1 (`proton`) | 91% of the weekly — reset at **2026-08-06 04:59** |
| Slot 2 (`gmail`) | 8% of the weekly — reset at 2026-08-09 10:59 |
| MCP servers | 7, present |
| Pre-incident backup | `~/.claude/.credentials.json.bak-2026-08-04` — **do not delete** |

### ~~The first step of the next session~~ · ✅ done on 2026-08-06

**The two-hour experiment of [8 §6](08-credential-anatomy-and-architectures.md).** It answers whether
Claude Code accepts a credential with an access token and **without** a refresh token.
→ **Result: yes.** [R9](09-credential-without-refresh-token-experiment.md), in ~1 h.

It is the question that decides between the two architectures, and the answer costs an afternoon. Finding it out now is worth
more than any code written before it.

## Where we stopped — end of session 3 (2026-08-06)

| Item | State |
|---|---|
| Experiment of 8 §6 | ✅ **run and passed** — [R9](09-credential-without-refresh-token-experiment.md) |
| Language decision | ✅ **Go** — [R10](10-language-decision.md) |
| Team size | ✅ **3 today, <10** — rescoped in [7 §7](07-feature-catalogue-and-schedule.md), total dropped to ~12 weeks |
| Rotation timer | ✅ **fixed** — it had been stopped for 36 h; see below |
| OAuth grants | ⚠️ **no revocation UI** — they expire on their own ~2026-09-03 |
| **Project code** | ⬜ **zero lines** — but the three decisions that were blocking it have fallen |

### The timer was dead and nobody knew

The rotation validated in session 2 **stopped on 2026-08-05 at 10:51** and went 36 h without measuring anything. Three defects in the
unit, all fixed:

| Defect | Effect |
|---|---|
| `OnBootSec=` in a `--user` manager | anchored to system boot; the manager restarts at login, the timer becomes `elapsed` with `Trigger: n/a` and never fires again |
| `Persistent=true` with a monotonic timer | **inert** — `systemd.timer(5)` says it only applies with `OnCalendar=` |
| `Linger=no` | everything dies at logout, precisely when R-19 (renew an idle account) matters |

The third was solved on 2026-08-06 with `loginctl enable-linger otaku` — without root and without a password, because
this machine's polkit grants `set-self-linger` with `allow_active=yes`. The rotation now survives
logout and starts at boot.

Changed to `OnCalendar=*:0/5`, which also makes `Persistent=` take effect — the
catch-up run fired on its own and measured: account 1 **reset** (91% → 4%), account 2 at 62%.

**Linger enabled** on 2026-08-06 — the rotation now runs 24/7.

## Where we stopped — end of session 4 (2026-08-07)

A **scope debate** session, with no code. Six research agents swept the 13 projects; the
official Claude Code documentation was surveyed in parallel.

| Item | State |
|---|---|
| Project name | ✅ **kyōmei** — technical identifier `kyomei` (Go module paths are ASCII) |
| Platform target | ✅ **native Windows 11** (VSCode and PowerShell), **not** WSL2 |
| Field survey | ✅ [R13](13-community-findings.md) — 6 agents, ~900 thousand tokens of research |
| Native surfaces | ✅ [R14](14-claude-code-native-surfaces.md) |
| Corrections to the reports | ✅ **eight**, marked `[rev.6]` — index in [R13 §10](13-community-findings.md) |
| **Project code** | ⬜ **zero lines** |

### The five things this session changed

1. **The enforcement risk stopped being "unmeasured".** 19 cases in the CRS, and the axis that separates those who fell
   from those who survived **is neither infrastructure nor fingerprint** — it is **how many people per account**. Case
   #1147 had all four defences on, its own account, residential broadband, **< US$ 10 of
   usage**, and fell on the day the second person joined. **Documented recovery: one appeal,
   denied.** [R13 §1](13-community-findings.md)
2. **Three of our gaps became native features** — error detection (`StopFailure`), version
   uniformity (managed settings), and who-is-using-what (`~/.claude/sessions/`).
   [R14 §9](14-claude-code-native-surfaces.md)
3. **There are two authentication doors that none of the 13 projects uses**, and one of them — the
   **one-year** token from `claude setup-token` — **is already used in production by clauth**, precisely to solve
   the problem of two writers on a single-use chain. If it holds here, **F-1 and F-2 stop being
   mandatory**. [R14 §2](14-claude-code-native-surfaces.md), [R13 §3.3](13-community-findings.md)
4. **`singleflight` does not solve R-20** — argument no. 1 that decided the language was incomplete. The
   correct pattern requires **compare-and-swap under the lock**, and four projects converged on it. The
   decision for Go is not reversed. [R13 §4](13-community-findings.md), [R10 §3 rev.6](10-language-decision.md)
5. **Native Windows is viable and mapped** — the credential is a file in the same format, `CLAUDE_CONFIG_DIR`
   works, and there are **13 specific pitfalls** already catalogued. [R13 §6](13-community-findings.md)

### Design decisions taken in this session

| Decision | Reason |
|---|---|
| **Write to `~/.claude/.credentials.json` at the default path**, without `CLAUDE_CONFIG_DIR` | Claude Code issue #30538 is real and confirmed on Windows 11: the VSCode extension **reads the variable**, but the extension host does not receive it — session picker, MCP, plugins and history read `~/.claude` |
| **Decentralisation: designated coordinator + mesh, not Raft** | badly resolved consensus over a single-use refresh token **kills the account permanently**; with 3 nodes a quorum gives *less* availability; and the problem lasts at most 5–8 h. A monotonic epoch in the state from day 1, so that manual promotion is an addition |
| **Audit propagates metadata, never content** | preserves reason no. 1 for having chosen the keyring; the anti-model is ccflare, with a full prompt history in SQLite without authentication |
| **UI: TUI → local web served by the daemon → Wails** | Tauri would imply a Rust backend; the local web has no desktop toolchain and works the same on all three systems |
| **Mesh: Tailscale, not Headscale** | Headscale **requires a server with a public IP** — it does not eliminate the cloud, it only changes who operates it |

### ⚠️ The first step of the next session

**Run tests A, B and C — ~1 h 40 min in total, and they may cut weeks of scope.** The full table
of the eight tests is in [R14 §9](14-claude-code-native-surfaces.md).

| # | Test | What it decides |
|---|---|---|
| **A** | Does `apiKeyHelper` accept a subscription access token? | **eliminates R-10, R-11, R-12** and the 5-min margin |
| **B** | `claude setup-token` — does the 1-year token work? Scopes? Does billing come from the subscription? | **eliminates F-1 and F-2** |
| **C** | Does the same token serve **two simultaneous origins**? | **whether the keyring is viable** — it remains the fundamental one |

The apparatus for test C is designed (two `CLAUDE_CONFIG_DIR` with distinct `machineID`, order
C0→C1→C2→C3, `refreshToken` omitted) and was never run.

### The question the subscription owner needs to answer before the code

The data in [R13 §1](13-community-findings.md) point out that **the lowest-risk configuration for three
people is three subscriptions, one per person** — and the advice of those who got burned is literally *"buy
x5 for one person instead of x20 for several"*. In that world kyōmei still has value: it becomes the
tool each person uses to rotate between their **own** accounts — the individual case of
[R6](06-handoff-and-project-brief.md), **without F-1, F-2 or F-4**, with low risk.

The decision belongs to the subscription owner, as [R7 §1.3](07-feature-catalogue-and-schedule.md) already
recorded. What changed is that now there is data.

## Where we stopped — end of session 5 (2026-08-07)

First session with **execution, not survey**: the three blocking tests were run in ~1 h.

| Item | State |
|---|---|
| Tests A, B and C | ✅ **run** — [R15](15-the-three-doors-measured.md) |
| Apparatus | ✅ [`scripts/auth-doors-probe/`](scripts/auth-doors-probe/), `shellcheck` clean |
| Keyring | ✅ **viable, measured** — 22 shots, 2 origins, 0 failures |
| Order of the surfaces | ✅ CLI → TUI → Web → Wails, confirmed; Wails at the end |
| Leader election | ✅ **lease + epoch with fencing** (not quorum) |
| The machine's credential | ✅ intact — invariant checked 3× |
| **Project code** | ⬜ **zero lines** — but no decision blocks it any more |

### The three things this session changed

1. **Phase 0 did not shrink, and now we know why.** `apiKeyHelper` does **not** accept a subscription
   badge — the `X-Api-Key` it adds makes the server judge the token as an API key. The
   doors that send only `Bearer` accept the same token unchanged, but they are environment variables, and
   the environment of the VSCode extension host is fixed at startup. Swapping accounts in a live session
   still requires writing to the file. [R15 §2](15-the-three-doors-measured.md)
2. **`setup-token` works — and that is why it must not be the main path.** It eliminates F-1 and
   F-2, as R14 predicted. But a **one-year token without a revocation UI** makes **F-4 impossible**:
   whoever leaves the team takes the access with them. The trade-off was hidden.
   [R15 §3.4](15-the-three-doors-measured.md)
3. **The keyring stopped being a bet.** Two origins with distinct `machineID`, temporal overlap
   measured at 3.2 s and 5.2 s, 22 shots without a single failure. [R15 §4](15-the-three-doors-measured.md)

### ⚠️ The first step of the next session

**Write phase 0** — [07 §4](07-feature-catalogue-and-schedule.md), with the `mcpOAuth` invariance
test as the first case. There is no test blocking any more.

## Open

0. ⚠️ **The one-year token leaked into this session's transcript** ([15 §7.1](15-the-three-doors-measured.md)).
   Grant created on 2026-08-07 on the `proton` account, valid until ~08/2027, **without a revocation UI**.
   The only mitigation is *"Log out of all devices"*, which requires `/login` on both accounts.
   **Decision pending from the subscription owner.**
1. **Revoke the 3 extra OAuth grants** ([6 §5](06-handoff-and-project-brief.md), item 6).
   Checked on 2026-08-06 in the browser: `claude.ai/settings/account` lists 10 sessions, **all from a browser
   or Claude Desktop** — there is no per-grant revocation UI. The only global action is *"Log out of all
   devices"*, which would bring down the credential that works. **They expire on their own around 2026-09-03**,
   by the ~30 days of `refreshTokenExpiresAt` measured in [R8 §2](08-credential-anatomy-and-architectures.md).
2. ~~**Long session**~~ ✅ **done on 2026-08-07** — [R11](11-long-session-and-renewal-margin.md). There
   is no background timer; the margin is 5 minutes.
3. **`downloads.claude.ai` ignores both variables** that should turn off non-essential traffic
   ([R11 §6](11-long-session-and-renewal-margin.md)) — relevant to F-6.

## Outside `docs/`

| Path | Contents |
|---|---|
| [`scripts/watch-claude-account.sh`](scripts/watch-claude-account.sh) | Credential watcher, without printing secrets |
| [`scripts/tool-search-test/`](scripts/tool-search-test/) | Reproduces Test 10 — **frozen**, its capturer always answers 400 |
| [`scripts/credential-probe/`](scripts/credential-probe/) | Apparatus of [R9](09-credential-without-refresh-token-experiment.md) — 10 scenarios, raw evidence in `summary.2026-08-06.ndjson` |
| [`research/`](research/) | Raw material rescued from the scratchpad — see the README there |

## Convention

Corrections made after the original writing are marked with **[rev.2]** (revision of the brief) and
**[rev.3]** (after Test 10). The original text is preserved, struck through when wrong — so that the
correction remains readable as a correction.
