# kyōmei — Development Roadmap

## Overview

This roadmap is the **executable plan**: what gets built, in what order, and which gate must be green
before the next thing starts. It does **not** restate *why* — that lives in the rest of
[this folder](README.md), and every task below points back to it.

| Document | Answers |
|---|---|
| [`07-roadmap.md`](07-roadmap.md) | **What** each phase delivers and **why** it is ordered that way |
| **This file** | **In what order**, with **dependencies**, **risks** and the **gate that closes each stage** |
| [`05-invariants.md`](05-invariants.md) | The rules under which none of this destroys someone's credential |

> **This was the one document in `docs/overview/` written in English from the start.** The other
> eight and the 15 briefing reports were written in Portuguese and translated to English on
> 2026-12-17. This one is read while implementing, next to code and commit messages
> ([`04-structure.md §4`](04-structure.md)).

**There is no time axis.** No weeks, no dates, no velocity. Sequencing here is expressed as
*dependencies* and *gates*: task B blocks on task A, and a stage does not open until the previous
stage's success criteria produce pasted execution output. The `~11 weeks` in the phase plan ([`07-roadmap.md`](07-roadmap.md)) is retained
there as a sizing signal and is deliberately absent here.

**Stage numbering matches the phase plan's phases 0–6**, so the invariant-to-phase contract keeps
holding. Stage **B** (bootstrap) is new: it is real work the phase plan does not cover, because the
phase plan starts at the first line of production code and there is no repository yet.

---

## Plan review — 2026-12-02

The plan was re-read against what shipped since it was written: a local keyring Zeo consumes
(`0218`/`0219`, `claude_home`), the team coordinator (`kyomeid serve`, [the proposal](../TEAM-COORDINATOR-PROPOSAL.md)),
and three incidents that measured risks the plan had only predicted. The operator's decisions are
below. The [Epic Story Index](#epic-story-index) and the stage sections carry them; this table is why.

| Decision | Items | Why |
|---|---|---|
| **Next: close `switch-atomic-sequence`, then a story for the shared-refresh-token risk** | 0.8, 0.10, then a new story | The switch probe (`3159d82`, Claude Code 2.1.332) passed, and showed that a running Claude Code rotates its own chain and writes the full login back over the badge (briefing 13 §3.3, clauth #52). A first `switch` that *adopts* the host login while such a session runs leaves one single-use refresh token in two holders — whoever renews first logs the other out |
| **Raised: vault migration and version uniformity** | S3, 4.7 | No longer hypothetical: 0.3.0 drops 0.4.0's `epoch`, `members` and `exportedAt` when it writes. Today "every writer moves together" is a rule in prose; members on other machines make it unenforceable by hand |
| **Changed: kyōmei becomes the one reader of quota** | 2.1, 6.3, 6.4 | Zeo 0.41 gave each project its own config dir, so N projects on one account each polled `/api/oauth/usage` and got **429** (Plus 0.41.2 works around it with a per-account cache). One reader per account per machine, with a measured budget and passive reading where possible, removes the cause and feeds 2.2–2.5 (Zeo §6.70) |
| **Kept: `logout` alarm** | 1.6, S2 | It is the sensor for the overwrite the switch probe saw |
| **Windows: native, WSL as the fallback** | S1, 0.2.3, Windows half of 0.4 | Kept. S1 decides: if the three locks cannot be held natively with Claude Code's semantics, kyōmei on Windows runs inside WSL2, like Zeo's sandbox there |
| **Dropped: kyōmei's own surfaces** | 5.1, 5.2, 5.3, 5.4, 5.10 | Zeo is the interface (Claude Accounts page, `0219`); MCP, skills and plugins reach a Zeo session only through Zeo. What stays is the CLI's JSON contract, `kyomeid`'s HTTP API (5.5), 5.8 for CI and 5.9 `run` outside Zeo |
| **Dropped: per-model cost limit** | 4.4 | A subscription has no per-token cost; 4.3's per-person usage report covers the team question |
| **Narrowed: directory binding** | 5.6, 5.7 | Zeo's `claude_home` already binds an account to a project. Outside Zeo, 5.9 `run` covers the need |
| **Retired: measured by practice or replaced** | S4, S5 | S4: story 003 ran the switch live. S5: replaced by the coordinator proposal's P0 probes ([02 §5](02-architecture.md#5-the-mesh)) |
| **Adopt, not build** | 2.8 | The `redeliver` timer and `kyomeid.service` exist; the story adopts them and closes the gate |
| **Deferred indefinitely** | 6.1 | Triage of the 40 unallocated features — most are other providers and CLIs |
| **Changed (recorded 2026-12-12): automatic swap adopted in 0.5.0** | 2.5 | `policy` + `tick` move a folder whose account reached a threshold, in place, with hysteresis (≥ 10 points better, ≥ 5 min apart) and a pool per folder. The "never execute" rule predated two measurements: a swap in place reaches the next request with no restart (`inplace-swap-probe/`, `midturn-swap-probe/`), and kyōmei became the one quota reader per account. What stays from the old rule: renewal never decides an account, a swap typed by hand is a human decision, and the ban axis is people per account (4.2), not swapping itself. Written down only on 2026-12-12, when the [competitor survey](../research/competitors-2026-12-12.md) found §2.5 still forbidding what shipped |

---

## Legend

- **Doc/Context7?**: needs documentation lookup or Context7 for API validation
- **Perplexity?**: needs research on practices, strategies or comparisons
  - When Doc/Context7? = "✅ Yes", Perplexity? becomes "⚠️ Conditional" (only if docs are insufficient)
  - When Doc/Context7? = "❌ No", Perplexity? can be "✅ Yes" or "❌ No" independently
- **Tests?**: Unit, Integration, Distributed, E2E, Property, or ❌ None
- **Invariant**: the rule from [`05-invariants.md`](05-invariants.md) this task proves.
  A task carrying an invariant is **not done** until that invariant's test passes.
- **Risks/Blockers**: what can delay or complicate the task
- **Dependencies**: tasks that must be complete first

### Test levels

| Level | What it covers |
|---|---|
| **Unit** | merge, lock ordering, renewal CAS, state machines |
| **Integration** | 100 switches in a loop **with a live Claude Code session** — the Stage 0 criterion |
| **Distributed** | 3 nodes in containers, killing the coordinator mid-flight; epoch and fencing verified |
| **E2E** | 3 real machines, one week, counting `invalid_grant` |
| **Property** | generated inputs — bencode-style edge cases, merge under arbitrary key sets |

### Spikes

`S1`–`S6` are **measurements, not code**. Each one exists because a document marks something
`⚠️ não medido`, and each **blocks** a named task. A spike's deliverable is a written number plus the
removal of the `⚠️` from the source document. A spike that reports "we assumed correctly" still had
to run.

---

## Task Complexity Levels

The time column of the usual template is dropped — there is no time axis. **Scope** replaces it as the
sizing signal.

| Complexity | Scope | ANALYZE Depth | TEST Depth | OVERVIEW Depth |
|------------|-------|---------------|------------|----------------|
| **Trivial** | one file, no branching decision | Mental note | Skip | One-liner |
| **Simple** | one file, one decision | Brief notes | Unit only | Short format |
| **Medium** | one package, or two packages at a seam | Written plan | Unit + Integration | Standard format |
| **High** | crosses package boundaries, or touches an irreversible operation | Full analysis doc | Full test suite | Detailed format |

> **One escalation rule that overrides the table:** anything that can *write a credential file* or
> *call the token endpoint* is **High**, regardless of how few lines it is. Those are the two
> operations where a bug is not a bug — it is a lost account.

---

## Task Overview Table

| Stage | Task | Complexity | Doc/Context7? | Perplexity? | Tests? | Invariant | Risks/Blockers | Dependencies |
|-------|------|------------|---------------|-------------|--------|-----------|----------------|--------------|
| **B** | **Bootstrap** | | | | | | | |
| B.1 | Repository initialization | Simple | ❌ No | ❌ No | ❌ None | — | Wrong name enters import path | None |
| B.1.1 | `git init` under the `kyomei` name | Simple | ❌ No | ❌ No | ❌ None | — | A non-ASCII name leaks into URLs | None |
| B.1.2 | Create `.gitignore` with `.epic` | Trivial | ❌ No | ❌ No | ❌ None | — | No `.gitignore` exists — create it, then verify | B.1.1 |
| B.1.3 | `go mod init` with ASCII module path | Simple | ✅ Yes | ❌ No | ❌ None | — | Macron in path breaks Go tooling | B.1.1 |
| B.2 | Package skeleton | Simple | ❌ No | ❌ No | Unit | — | Layout drift from `04-structure` | B.1 |
| B.2.1 | Create `cmd/` trees | Simple | ❌ No | ❌ No | ❌ None | — | Three binaries, not one | B.1.3 |
| B.2.2 | Create `internal/` packages | Simple | ❌ No | ❌ No | ❌ None | — | Package per responsibility | B.1.3 |
| B.2.3 | Boundary enforcement test | Medium | ❌ No | ❌ No | Unit | — | Import-graph assertion in Go | B.2.1, B.2.2 |
| B.3 | Local quality gates | Simple | ❌ No | ⚠️ Conditional | ❌ None | — | Gate that never runs is no gate | B.1 |
| B.3.1 | `vet` + `staticcheck` + `test -race` runner | Simple | ❌ No | ❌ No | ❌ None | — | Must run from clean checkout | B.2 |
| B.3.2 | `gitleaks` + `opengrep` wiring | Simple | ❌ No | ❌ No | ❌ None | **I-9** | Secret scan over the whole tree | B.3.1 |
| B.3.3 | Pre-push hook invoking the gates | Simple | ❌ No | ❌ No | ❌ None | — | Bypassable by design; document it | B.3.1, B.3.2 |
| B.4 | Synthetic fixtures | Simple | ❌ No | ❌ No | ❌ None | — | A real token in `testdata/` is a leak | B.2 |
| B.4.1 | Format-accurate synthetic credentials | Simple | ❌ No | ❌ No | ❌ None | I-9 | `sk-ant-oat01-` + 95 chars | B.2.2 |
| B.4.2 | `mcpOAuth` fixture with 7 servers | Simple | ❌ No | ❌ No | ❌ None | I-1 | Must mirror the real shape | B.4.1 |
| B.4.3 | Adopt the existing probe harness | Simple | ❌ No | ❌ No | ❌ None | — | Lives in `../briefing/scripts/` | B.4.1 |
| B.5 | Observability foundation | Medium | ✅ Yes | ❌ No | Unit | **I-9** | Redaction at the wrong layer | B.2 |
| B.5.1 | `slog` handler with redaction **in the logger** | Medium | ✅ Yes | ❌ No | Unit | **I-9** | One forgotten `Info` leaks an account | B.2.2 |
| B.5.2 | Event catalog + exhaustiveness test | Medium | ❌ No | ❌ No | Unit | — | Stringly-typed events drift | B.5.1 |
| B.5.3 | NDJSON encoder, one event per line | Simple | ❌ No | ❌ No | Unit | I-17 | Never a secret in the stream | B.5.2 |
| **0** | **Verifiable foundation** | | | | | | | |
| S1 | **SPIKE** — the three locks on Windows | Medium | ✅ Yes | ⚠️ Conditional | Integration | **I-3** | ⚠️ unmeasured; Windows locks are mandatory, not advisory | B.4 |
| 0.1 | `mcpOAuth` invariance test — **written first** | High | ❌ No | ❌ No | Unit/Integration | **I-1** | Written before the code it tests | B.4.2 |
| 0.1.1 | Key-set and non-empty-value comparator | Medium | ❌ No | ❌ No | Unit | **I-1** | `sha256` comparison gives false positives | B.4.2 |
| 0.1.2 | 100-switch loop harness with live session | High | ❌ No | ⚠️ Conditional | Integration | I-1, I-3 | Needs a real editor session open | 0.1.1 |
| 0.2 | Atomic credential write | High | ✅ Yes | ❌ No | Unit/Property | **I-5** | Truncated file on mid-write death | 0.1 |
| 0.2.1 | temp → `fsync` → `rename` in the same dir | High | ✅ Yes | ❌ No | Unit | **I-5** | Cross-dir rename is not atomic | 0.1.1 |
| 0.2.2 | Refuse symlink and junction targets | High | ✅ Yes | ⚠️ Conditional | Unit | **I-7** | Junction handling destroys the target | 0.2.1 |
| 0.2.3 | Explicit permission tightening on Windows | Medium | ✅ Yes | ⚠️ Conditional | Unit | I-9 | Profile ACL is not `0600` | 0.2.1 |
| 0.3 | Key-wise merge | High | ❌ No | ❌ No | Unit/Property | **I-1** | Whole-file replacement wipes 7 MCP servers | 0.2 |
| 0.3.1 | Replace `claudeAiOauth`, preserve everything else | High | ❌ No | ❌ No | Unit | **I-1** | Unknown keys must survive untouched | 0.2.1 |
| 0.3.2 | Property test over arbitrary key sets | Medium | ❌ No | ❌ No | Property | **I-1** | Generated shapes, not fixtures only | 0.3.1 |
| 0.4 | The three locks, in Claude Code's order | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | **I-3** | Wrong order deadlocks a live session | 0.2, S1 |
| 0.4.1 | Acquire/release ordering with `flock` | High | ✅ Yes | ❌ No | Unit | **I-3** | Release in reverse order | 0.2.1, S1 |
| 0.4.2 | Timeout and stuck-lock reporting as exit 3 | Medium | ❌ No | ❌ No | Unit | — | Blocked ≠ failure ≠ nothing-to-do | 0.4.1 |
| 0.5 | Re-read live credential before archiving | High | ❌ No | ❌ No | Unit/Integration | **I-4** | In-memory snapshot invalidates the new token | 0.4 |
| 0.6 | Identity-only archive from `.claude.json` | Medium | ❌ No | ❌ No | Unit | **I-8** | Swapping 232 KB swaps someone's project history | 0.2, 0.5 |
| 0.7 | Local per-slot vault, encrypted at rest | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | **I-9** | Key handling; versioned format from day 1 | 0.2, B.5.1 |
| 0.7.1 | Vault format with an explicit `version` field | Medium | ❌ No | ❌ No | Unit | I-9 | Adding it later is a migration | 0.2.1 |
| 0.7.2 | Encryption at rest, key outside the vault file | High | ✅ Yes | ⚠️ Conditional | Unit | **I-9** | Plaintext tokens on disk — the observed antipattern | 0.7.1 |
| 0.8 | The atomic switch sequence, end to end | High | ❌ No | ❌ No | Integration | **I-5** | Eight ordered steps; step 7 is the one forgotten | 0.3, 0.4, 0.5, 0.6, 0.7 |
| 0.9 | Import existing credential, no browser | Medium | ❌ No | ❌ No | Unit/Integration | — | Must not trigger a renewal | 0.7 |
| 0.10 | `switch` by number, e-mail or alias | Simple | ❌ No | ❌ No | Unit | — | Ambiguous resolution order | 0.8, 0.9 |
| 0.11 | CLI contract: exit codes and versioned JSON | Medium | ❌ No | ❌ No | Unit | — | `2` and `3` conflated breaks systemd later | B.5.3 |
| 0.11.1 | Exit codes `0/1/2/3` | Simple | ❌ No | ❌ No | Unit | — | `3` must stay red | B.5.3 |
| 0.11.2 | Global `--json` with `schemaVersion` | Simple | ❌ No | ❌ No | Unit | — | Consumers break without it | 0.11.1 |
| 0.11.3 | `stdout` is data, `stderr` is diagnostics | Simple | ❌ No | ❌ No | Unit | — | Nothing in `internal/` writes stdout | 0.11.2 |
| 0.12 | `list` and `which` | Simple | ❌ No | ❌ No | Unit | — | `activeAccountNumber` is the single source | 0.11 |
| 0.13 | `alias` | Trivial | ❌ No | ❌ No | Unit | — | — | 0.12 |
| **1** | **Do not lose accounts** | | | | | | | |
| S2 | **SPIKE** — `SessionStart` ordering vs credential read | Simple | ✅ Yes | ⚠️ Conditional | Integration | — | ⚠️ unmeasured; decides whether seeding lands on the first session | Stage 0 |
| S3 | **SPIKE** — vault format migration policy | Medium | ❌ No | ⚠️ Conditional | Unit | I-9 | ⚠️ undecided; an upgrade without policy loses credentials | 0.7.1 |
| 1.1 | Renew on use + persist the rotated token | High | ✅ Yes | ❌ No | Unit/Integration | **I-12** | Not persisting means the vault holds a dead token | Stage 0 |
| 1.1.1 | Token endpoint client with `context` timeout | Medium | ✅ Yes | ❌ No | Unit | — | A hung renewal holds the account lock | Stage 0 |
| 1.1.2 | Rewrite the archived profile after renewal | High | ❌ No | ❌ No | Integration | **I-12** | Renewal *rotates*; the vault must follow | 1.1.1, 0.7 |
| 1.2 | Compare-and-swap under the lock | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | **I-11** | `singleflight` alone does **not** solve this | 1.1 |
| 1.2.1 | Snapshot **before** locking, compare after | High | ❌ No | ❌ No | Unit | **I-11** | N stale 401s → N rotations without it | 1.1.1 |
| 1.2.2 | Serialized persistence queue | High | ❌ No | ⚠️ Conditional | Unit | **I-11** | Coalescing the renewal is not enough | 1.2.1 |
| 1.2.3 | Self-expiring short cooldown | Medium | ❌ No | ❌ No | Unit | I-11 | Must emit its **own** event | 1.2.1 |
| 1.3 | Idle-account renewal | Medium | ❌ No | ❌ No | Integration | **I-12** | Where persisting the rotation is forgotten | 1.1, 1.2 |
| 1.4 | `invalid_grant` quarantine | Medium | ❌ No | ❌ No | Unit | — | Silent failure is the antipattern | 1.1 |
| 1.5 | Active-account detection by content hash | Medium | ❌ No | ❌ No | Unit | — | No state file to go stale | 0.3 |
| 1.6 | `kyomei-hook` + `logout` alarm | Medium | ✅ Yes | ❌ No | Unit/Integration | **I-6** | 1.5 s shared across all `SessionEnd` hooks | B.2.1, S2 |
| 1.6.1 | Minimal binary, fast return | Medium | ✅ Yes | ❌ No | Unit | I-6 | Heavy work goes to the daemon | B.2.1 |
| 1.6.2 | `SessionEnd` matcher `logout` → alarm | Simple | ✅ Yes | ❌ No | Integration | **I-6** | `logout` revokes the whole token family | 1.6.1, S2 |
| 1.6.3 | Merge into the user's `hooks` key, never overwrite | Medium | ❌ No | ❌ No | Unit | I-1 | Same discipline as `mcpOAuth` | 1.6.2 |
| 1.7 | `renew [<n>\|--idle]` | Simple | ❌ No | ❌ No | Unit | — | — | 1.3 |
| 1.8 | Warn before an account's login expires | Simple | ❌ No | ❌ No | Unit | — | Lifetime measured in briefing R8 (~30 days); added 2026-12-12 from ccauth | 1.3 |
| **2** | **Decide with information** | | | | | | | |
| S4 | **SPIKE** — switch latency budget | Medium | ❌ No | ⚠️ Conditional | Integration | — | ⚠️ unquantified; "catches a live session" is qualitative | 0.8 |
| 2.1 | Quota reading with a measured polling budget | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | **I-15** | 429 after ~12 reads in minutes, measured | Stage 1 |
| 2.1.1 | `/api/oauth/usage` client | Medium | ✅ Yes | ❌ No | Unit | — | Needs `user:profile` scope | Stage 1 |
| 2.1.2 | AIMD with jitter, ~28–30 req/h/token | High | ✅ Yes | ⚠️ Conditional | Unit | **I-15** | Never poll on a user-action path | 2.1.1 |
| 2.1.3 | 429 backoff + `poll-throttled` event | Medium | ❌ No | ❌ No | Unit | I-15 | Backoff must be observable | 2.1.2 |
| 2.1.4 | `usageAgeSeconds` on every reading | Simple | ❌ No | ❌ No | Unit | — | Hiding staleness makes the UI lie | 2.1.1 |
| 2.2 | Weekly projection | Medium | ❌ No | ⚠️ Conditional | Unit | — | Projection math must degrade early in a window | 2.1 |
| 2.3 | Quota per model family | Simple | ✅ Yes | ❌ No | Unit | — | `scoped` array shape | 2.1 |
| 2.4 | Strategy table + exhaustiveness test | High | ❌ No | ❌ No | Unit | — | Stringly-typed strategies — the accepted Go debt | 2.2 |
| 2.4.1 | Single strategy table | Medium | ❌ No | ❌ No | Unit | — | One table, every call site | 2.2 |
| 2.4.2 | Exhaustiveness test that fails CI | Medium | ❌ No | ❌ No | Unit | — | New strategy untreated must go red locally | 2.4.1 |
| 2.4.3 | Selection by headroom and nearest reset | Medium | ❌ No | ⚠️ Conditional | Unit | — | Two policies, one table | 2.4.1 |
| 2.5 | Automatic swap by policy (`policy`, `tick`) — shipped 0.5.0 | Medium | ❌ No | ❌ No | Unit | — | Superseded "propose, never execute" (plan review, recorded 2026-12-12) | 2.4 |
| 2.6 | `disable` / `enable` | Simple | ❌ No | ❌ No | Unit | — | `poolStatus`, not `usageStatus` | 2.4 |
| 2.7 | `watch` — NDJSON event stream | Simple | ❌ No | ❌ No | Unit | I-17 | Never a secret, not even redacted | B.5.3 |
| 2.8 | systemd `--user` unit | Medium | ✅ Yes | ❌ No | Integration | — | Three settings that silently killed rotation for 36 h | 0.11.1, 1.7 |
| 2.8.1 | `SuccessExitStatus=0 2` — **without** the `3` | Simple | ✅ Yes | ❌ No | Integration | — | Absolving `3` makes a permanent quarantine green | 0.11.1 |
| 2.8.2 | `OnCalendar=`, never `OnBootSec=` | Simple | ✅ Yes | ❌ No | Integration | — | `OnBootSec` in a `--user` manager never fires | 2.8.1 |
| 2.8.3 | `loginctl enable-linger` for 24/7 | Trivial | ✅ Yes | ❌ No | ❌ None | — | Without it, logout stops the timer | 2.8.2 |
| 2.9 | `doctor` — basic diagnosis | Medium | ❌ No | ❌ No | Unit | — | Full version deferred to Stage 6 | 2.8 |
| 2.10 | `hold` — freeze automatic swaps of a folder, with an expiry | Simple | ❌ No | ❌ No | Unit | — | claudectl's hold never clears when its owner dies; added 2026-12-12 | 2.4 |
| 2.11 | Exclude accounts that may bill extra usage from selection | Simple | ❌ No | ❌ No | Unit | — | Missing data must count as billed (claudectl); added 2026-12-12 | 2.1, 2.4 |
| 2.12 | Snapshot before every swap, one-command undo | Simple | ❌ No | ❌ No | Unit | I-5 | Undo goes through the same atomic sequence; added 2026-12-12 from ccauth | 0.8 |
| 2.13 | Selection score: room ÷ time to reset, weighed by live sessions | Medium | ❌ No | ⚠️ Conditional | Unit | — | Live sessions per account is also the ban axis (4.2); added 2026-12-12 | 2.4.3, 3.11 |
| 2.14 | When a plan ends: the operator's date, and Claude's own answer | Medium | ❌ No | ❌ No | Unit | — | What is unused when a cancelled plan ends is lost; added 2026-12-24 | 2.13 |
| 2.15 | When every account of a plan is full | Medium | ❌ No | ❌ No | Unit | — | No measured speed means no forecast, never "it lasts"; added 2026-12-24 | 2.14 |
| **3** | **Coordination — the pivot** | | | | | | | |
| S5 | **SPIKE** — Tailscale mesh | High | ✅ Yes | ✅ Yes | Distributed | — | ⚠️ nothing probed: NAT traversal and latency both unmeasured | Stage 2 |
| S6 | **SPIKE** — backup frequency and retention | Simple | ❌ No | ⚠️ Conditional | ❌ None | **I-19** | ⚠️ undecided; the 8 h window is fixed, the cadence is not | Stage 2 |
| 3.1 | Mesh transport | High | ✅ Yes | ⚠️ Conditional | Distributed | I-17 | Blocked on S5 | S5 |
| 3.1.1 | Node-identity authenticated transport | High | ✅ Yes | ⚠️ Conditional | Distributed | — | Identity per node, not per user | S5 |
| 3.1.2 | Metadata-only payloads, `cwd` hashed | Medium | ❌ No | ❌ No | Unit/Distributed | **I-17** | A real path on the wire is the ccflare antipattern | 3.1.1 |
| 3.2 | Designated coordinator: epoch, fencing, startup guard | High | ❌ No | ⚠️ Conditional | Distributed | **I-10** | The irreversible operation; sub-gate G3a | 3.1 |
| 3.2.1 | Epoch in state **from the first commit** | Medium | ❌ No | ❌ No | Unit | **I-10** | Adding it later is a refactor | 3.1.2 |
| 3.2.2 | Read-and-increment epoch on start | Medium | ❌ No | ❌ No | Unit/Distributed | **I-10** | `coordinator-start` + `epoch-bump` events | 3.2.1 |
| 3.2.3 | Client-side fencing of lower epochs | High | ❌ No | ❌ No | Distributed | **I-10** | Rejects *lower*, never *equal* | 3.2.2 |
| 3.2.4 | Startup guard: ask the mesh, exit 3 | High | ❌ No | ❌ No | Distributed | **I-10** | Best-effort by design; an isolated zombie asks nobody | 3.2.3 |
| 3.3 | Vault backup with rehearsed restore | High | ❌ No | ⚠️ Conditional | Integration | **I-19** | Worst loss in the project; sub-gate G3b | S6, 0.7 |
| 3.3.1 | Encrypted, dated, automatic backup | High | ❌ No | ⚠️ Conditional | Integration | **I-19** | Key must not live on the designated machine | S6, 0.7.2 |
| 3.3.2 | Out-of-band delivery, **not** over the mesh | Medium | ❌ No | ❌ No | Integration | **I-19** | Keeps "refresh token never travels" literal | 3.3.1 |
| 3.3.3 | Restore drill with recorded date | High | ❌ No | ❌ No | Integration | **I-19** | Date surfaces in `doctor`; documentation does not count | 3.3.2 |
| 3.4 | Manual failover procedure, written and rehearsed | Medium | ❌ No | ❌ No | Distributed | **I-19** | Step 1 is human: disable the old coordinator | 3.2, 3.3 |
| 3.5 | Badge issuance with `refreshToken` omitted | High | ❌ No | ❌ No | Unit/Integration | **I-2** | A placeholder **deletes** the badge just delivered | 3.2 |
| 3.5.1 | Omit the field — never a facade value | High | ❌ No | ❌ No | Unit | **I-2** | Measured: 317 → 174 bytes, `accessToken` emptied | 3.2.2 |
| 3.5.2 | 30-minute issuance floor | Medium | ❌ No | ❌ No | Unit | **I-18** | A near-dead badge lands inside the client's renewal margin | 3.5.1 |
| 3.6 | Proactive re-issuance — the client has no timer | High | ❌ No | ❌ No | Integration | **I-18** | Full I-5 sequence every 5–8 h per machine | 3.5, 0.8 |
| 3.6.1 | 60-minute re-issuance threshold | Medium | ❌ No | ❌ No | Unit | **I-18** | Late means the user loses one turn | 3.5.2 |
| 3.6.2 | Re-issuance goes through the atomic sequence | High | ❌ No | ❌ No | Integration | I-5, I-18 | It is not a cheaper special case | 3.6.1, 0.8 |
| 3.7 | Invitation, distinct from the badge | Medium | ❌ No | ⚠️ Conditional | Unit/Integration | — | If invitation == badge, removing one person drops everyone | 3.5 |
| 3.8 | Revoke one person without dropping the rest | High | ❌ No | ❌ No | Distributed | — | The capability `setup-token` cannot provide | 3.7 |
| 3.9 | Management API authentication | Medium | ❌ No | ❌ No | Unit | — | Static per-person token is sufficient at this size | 3.7 |
| 3.10 | Encrypted credential distribution | High | ✅ Yes | ⚠️ Conditional | Integration | **I-9** | Badges only — never the refresh token | 3.5, 3.1 |
| 3.11 | Who is using what, right now | Medium | ✅ Yes | ❌ No | Integration | **I-17** | Reads `~/.claude/sessions/`; hash the `cwd` | 3.1.2 |
| 3.12 | Signed release, fail-closed verification | High | ✅ Yes | ⚠️ Conditional | Integration | **I-16** | Fail-open verification equals no verification; sub-gate G3d | Stage 2 |
| 3.12.1 | SHA-256 manifest over all four targets | Medium | ✅ Yes | ❌ No | Integration | I-16 | `CGO_ENABLED=0`, 4 targets | Stage 2 |
| 3.12.2 | Signature with `cosign` or `minisign` | Medium | ✅ Yes | ⚠️ Conditional | Integration | **I-16** | A cosign key pair, never keyless (2026-12-24) | 3.12.1 |
| 3.12.3 | Installer **refuses** on missing/bad signature | High | ❌ No | ❌ No | Integration | **I-16** | Test the negative case, not the positive one | 3.12.2 |
| 3.13 | `setup-token` escape hatch, with its warning | Simple | ✅ Yes | ❌ No | Unit | — | Kills revocation (3.8); document at the call site | 3.8 |
| 3.14 | `serve`, `join`, `team ...` | Medium | ❌ No | ❌ No | Integration | — | CLI surface for everything above | 3.8, 3.9 |
| 3.15 | Revoke one machine, not the whole member | Medium | ❌ No | ❌ No | Distributed | — | Badges already issued to it must end too, unlike claudectl; added 2026-12-12 | 3.8 |
| **4** | **Operate as a team** | | | | | | | |
| 4.1 | Ban detection with auto-pause | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | — | 403 is indeterminate; only 401 is conclusive | Stage 3 |
| 4.1.1 | `StopFailure` matchers → `kyomei-hook` | Medium | ✅ Yes | ❌ No | Integration | — | Output and exit code are ignored by the platform | Stage 3, 1.6 |
| 4.1.2 | Auto-pause on 401 only | Medium | ❌ No | ⚠️ Conditional | Unit | — | Pausing on 403 produces false positives | 4.1.1 |
| 4.2 | Concurrent-session warning | Medium | ❌ No | ❌ No | Integration | I-17 | The axis that separated banned from surviving | 3.11 |
| 4.3 | Per-person usage report | Medium | ❌ No | ❌ No | Unit | **I-17** | Report, not billing — resale is out of scope | 3.11 |
| 4.4 | Cost limit per person and per model | Medium | ❌ No | ❌ No | Unit | — | Limit, not charge | 4.3 |
| 4.5 | Scheduled per-account health test | Simple | ❌ No | ❌ No | Integration | — | Must respect the polling budget | 2.1.2 |
| 4.6 | Daemon: single-instance lock + atomic `status.json` | High | ❌ No | ❌ No | Unit/Integration | **I-13** | 503 on an empty pool causes a supervisor restart loop | 3.14 |
| 4.6.1 | Single-instance lock | Medium | ❌ No | ❌ No | Unit | — | Two daemons on one machine | 3.14 |
| 4.6.2 | Atomic `status.json` write | Medium | ❌ No | ❌ No | Unit | I-5 | Same rename discipline as the credential | 4.6.1, 0.2.1 |
| 4.6.3 | Health returns **200 degraded** on empty pool | Medium | ❌ No | ❌ No | Integration | **I-13** | Healthy service, empty pool — different things | 4.6.2 |
| 4.7 | Version uniformity: distribute **and verify** | Medium | ✅ Yes | ⚠️ Conditional | Integration | — | Both disabling env vars were measured not to work | 3.12 |
| 4.7.1 | `managed-settings.json` with min/max version | Simple | ✅ Yes | ❌ No | Integration | — | No code needed for the mechanism | 3.12 |
| 4.7.2 | Windows policy under `HKLM` | Simple | ✅ Yes | ❌ No | Integration | — | Registry path and JSON value | 4.7.1 |
| 4.7.3 | Verify the version actually reported per machine | Medium | ❌ No | ❌ No | Integration | — | The mechanism is not trustworthy alone | 4.7.2 |
| **5** | **Surfaces** | | | | | | | |
| 5.1 | MCP server with `delegate` | High | ✅ Yes | ⚠️ Conditional | Unit/Integration | — | The most valuable item in the whole survey | Stage 4 |
| 5.2 | Claude Code plugin | Medium | ✅ Yes | ❌ No | Integration | — | Packages hooks + MCP + commands + skills | 5.1, 1.6 |
| 5.3 | TUI | Medium | ✅ Yes | ❌ No | Unit | — | Consumes the CLI's JSON contract | Stage 4 |
| 5.4 | Local web served by the daemon | Medium | ✅ Yes | ❌ No | Integration | — | Same on all systems, no desktop toolchain | 5.3, 4.6 |
| 5.5 | REST + SSE | Medium | ✅ Yes | ❌ No | Integration | — | Same contract as `--json` and `watch` | 5.4 |
| 5.6 | `.claude-profile` and directory binding | Medium | ❌ No | ❌ No | Unit | — | Env isolation serves the CLI only, not the editor | Stage 4 |
| 5.7 | `env --ide vscode\|cursor` | Simple | ✅ Yes | ❌ No | Unit | — | The extension host env is fixed at editor startup | 5.6 |
| 5.8 | `ANTHROPIC_AUTH_TOKEN` delivery for CLI/CI | Simple | ✅ Yes | ❌ No | Integration | — | Writes no file at all | 3.5 |
| 5.9 | `run <n> -- <cmd>` | Simple | ❌ No | ❌ No | Unit | — | Scoped to that terminal only | 5.8 |
| 5.10 | Wails desktop build | High | ✅ Yes | ⚠️ Conditional | Integration | — | Last, by decision — avoids Rust | 5.4 |
| 5.11 | Badge delivery into a Claude Code config dir (`deliver`, `redeliver`) | High | ❌ No | ❌ No | Unit/Integration | I-2, I-5, I-18 | A renewal revokes the previous access token, so every directory is redelivered at once (live probe, 2026-11-28); Zeo's `0218`/`0219` call it | 3.5, 0.2 |
| **6** | **Refinements — no gate** | | | | | | | |
| 6.1 | Triage the 40 unallocated features | Medium | ❌ No | ⚠️ Conditional | ❌ None | — | Mostly group K — breadth, not this problem | Stage 5 |
| 6.2 | Full `doctor` | Medium | ❌ No | ❌ No | Unit | — | — | Stage 5 |
| 6.3 | Keepalive, circuit breaker, storm control | Medium | ❌ No | ⚠️ Conditional | Unit | — | — | Stage 5 |
| 6.4 | Passive quota, live model discovery, health score | Medium | ✅ Yes | ⚠️ Conditional | Unit | — | — | Stage 5 |
| 6.5 | Session stickiness | High | ❌ No | ⚠️ Conditional | Integration | **I-14** | **Conditional** — only exists if a request path ever exists | 6.3 |

---

## Cross-stage rules

These apply to every task above and are not repeated per stage.

1. **Local is the evidence.** No task is reported done without pasted execution output. `go vet`,
   `staticcheck`, `go test -race`, `gitleaks`, `opengrep` — all of them, from a clean checkout, before
   any push.
2. **Anything touching credentials is High complexity.** See the escalation rule above the overview
   table.
3. **`internal/credential` knows nothing about the network.** File, lock and merge only. It is the
   module where a bug destroys someone's credential; the smaller its surface, the better it tests.
4. **`internal/refresh` is the only package that renews.** One irreversible operation, one owner in
   the code.
5. **Nothing in `internal/` writes to stdout.** stdout is CLI data; diagnostics go to stderr.
6. **Everything written in the repository is English** — code, comments, identifiers, error messages,
   commits, README, and the documents under `docs/overview/` and `docs/briefing/`, which were in
   Portuguese until their translation on 2026-12-17.

---

## Stage B: Bootstrap

This stage produces a repository that can be trusted to fail loudly.

**1. Repository initialization**

1.1 **`git init` under the `kyomei` name**
- **TODO**: Initialize the repository with the working directory already named `kyomei`
- **WHY**: The earlier name carried *proxy*, precisely what was **not** chosen. Renaming after the
  first commit means fixing the import path, the README and every URL
- **DO NOT**: Use `kyōmei` anywhere machine-readable — a Go module path is ASCII

1.2 **Create `.gitignore` with `.epic` in it**
- **TODO**: Create the file — the repository has none — with `.epic/` as an entry, then verify the
  ignore rules actually resolve it
- **WHY**: Epic artifacts are working state, never history. An earlier draft of this line claimed the
  entry was already present; it was not, and a "verify" step over a file that does not exist passes by
  finding nothing
- **DO NOT**: Add a second entry once it is there — from then on, verify rather than duplicate

1.3 **`go mod init` with an ASCII module path**
- **TODO**: Initialize the module as `<host>/<owner>/kyomei`, and commit `go.sum` from the start
- **WHY**: Locks dependency versions from the first build; `go mod verify` becomes meaningful
- **DO NOT**: Add any dependency published less than 7 days ago

**2. Package skeleton**

2.1 **Create the `cmd/` trees**
- **TODO**: `cmd/kyomei` (CLI), `cmd/kyomeid` (daemon), `cmd/kyomei-hook` (hook executable)
- **WHY**: Three binaries with three lifetimes — the hook one has 1.5 s shared with every other
  `SessionEnd` hook and must stay tiny
- **DO NOT**: Merge the hook into the CLI; startup cost is the whole point of separating it

2.2 **Create the `internal/` packages**
- **TODO**: `credential`, `vault`, `refresh`, `quota`, `strategy`, `coordinator`, `mesh`, `sensor`,
  `platform`, `observability` — empty, with a doc comment stating each one's single responsibility
- **WHY**: The layout is already decided in [`04-structure.md`](04-structure.md); creating
  it upfront stops it from drifting under implementation pressure
- **DO NOT**: Create a consensus package. There is none in the layout, and that is on purpose

2.3 **Boundary enforcement test**
- **TODO**: A test that walks the import graph and fails when `internal/credential` imports anything
  network-shaped, when `runtime.GOOS` appears outside `internal/platform`, or when `surface/*` reaches
  into `internal/*` without passing through the application facade
- **WHY**: Boundaries stated in a document erode; boundaries with a red test do not
- **DO NOT**: Enforce this in review only — review is where tired people say yes

**3. Local quality gates**

3.1 **Single runner for `vet`, `staticcheck` and `test -race`**
- **TODO**: One script or `Makefile` target that runs all three and returns non-zero on any failure
- **WHY**: A gate spread across three commands is a gate someone runs two thirds of
- **DO NOT**: Assume a warm working tree — the runner must pass from a clean checkout

3.2 **Wire `gitleaks` and `opengrep`**
- **TODO**: `gitleaks --no-git` over the whole tree, plus `opengrep` with the `p/` registry rules
- **WHY**: Real access and refresh tokens were found in plaintext on this machine, written by
  proxy-shaped tools without warning. **I-9** is not theoretical here
- **DO NOT**: Scope the scan to changed files — the leak that matters is the one already committed

3.3 **Pre-push hook invoking the gates**
- **TODO**: Install a `pre-push` hook that runs 3.1 and 3.2
- **WHY**: Pushing shares finished, locally-verified work — not work you hope passes elsewhere
- **DO NOT**: Pretend it is unbypassable. Document that `--no-verify` exists and when it is legitimate

**4. Synthetic fixtures**

4.1 **Format-accurate synthetic credentials**
- **TODO**: `testdata/` credentials whose tokens follow the real shape — `sk-ant-oat01-` plus 95
  characters — but are generated, never captured
- **WHY**: Format validation must see what it expects, or the tests validate a strawman
- **DO NOT**: Ever place a real credential in `testdata/`, not even expired

4.2 **`mcpOAuth` fixture with 7 servers**
- **TODO**: Mirror the real shape observed on this machine: 7 MCP servers alongside the account block
- **WHY**: **I-1**'s whole danger is that whole-file replacement silently deletes these
- **DO NOT**: Simplify to one server — the bug only shows at realistic width

4.3 **Adopt the existing probe harness**
- **TODO**: Reuse `../briefing/scripts/credential-probe/` (a local capturer answering 400 or 401
  without talking to Anthropic) and `auth-doors-probe/`
- **WHY**: It already exists and already measured the findings this roadmap rests on
- **DO NOT**: Point tests at `api.anthropic.com` — a test suite that burns real tokens is a liability

**5. Observability foundation**

5.1 **`slog` handler with redaction in the logger**
- **TODO**: A handler that redacts secret-shaped values centrally, preserving prefix and length —
  `sk-ant-ort01…REDACTED…(108 chars)`
- **WHY**: Redaction at the call site fails on the first forgotten `Info`. Redaction in the logger
  cannot be forgotten
- **DO NOT**: Log secrets at debug level "temporarily". There is no temporarily

5.2 **Event catalog with an exhaustiveness test**
- **TODO**: One typed table of every event the system emits — `switch`, `renew`, `renew-skipped-cas`,
  `renew-skipped-cooldown`, `quarantine`, `coordinator-start`, `epoch-bump`, `stale-epoch-rejected`,
  `startup-guard-blocked`, `badge-issued`, `badge-denied`, `vault-backup`, `vault-restore-drill`,
  `poll`, `poll-throttled` — with a test that fails when a new one is added untreated
- **WHY**: The Stage 1 gate counts `renew-skipped-cas` specifically. If the CAS branch and the
  cooldown branch share an event name, the test cannot tell "the CAS worked" from "the CAS never ran"
- **DO NOT**: Collapse `-cas` and `-cooldown` into one event, however similar they look

5.3 **NDJSON encoder, one event per line**
- **TODO**: One JSON object per line on the event stream
- **WHY**: A log a human can grep but a machine cannot parse is half a log
- **DO NOT**: Put a secret on this stream. Not redacted — simply not present

**Success Criteria (Stage B)**:
- `go build ./...` succeeds for all three binaries, `CGO_ENABLED=0`
- The boundary enforcement test passes, and fails when deliberately violated
- `go vet`, `staticcheck`, `go test -race` all clean from a fresh clone
- `gitleaks --no-git` and `opengrep` report zero findings
- The event exhaustiveness test fails when a new event is added untreated

---

## Stage 0: Verifiable foundation

Prove the local switch is correct **before** anything distributed exists. This stage is where a bug
costs a credential, so its first artifact is a test, not code.

**S1. SPIKE — the three locks on Windows** · blocks 0.2.3, 0.4.1

- **TODO**: Verify on real Windows 11 that Claude Code uses the **same three lock files, in the same
  order, with the same semantics** as observed on Linux
- **WHY**: [`03-technology.md §6`](03-technology.md) marks this `⚠️ não medido`, and
  Windows locking is **mandatory**, not advisory. The cost of guessing wrong is a deadlock or a
  corrupted credential with a live session
- **DO NOT**: Ship any Windows target before this number exists. Delete the `⚠️` from the source
  document when it does

**1. `mcpOAuth` invariance test — written first**

1.1 **Key-set and non-empty-value comparator**
- **TODO**: Compare the `mcpOAuth` key list **and** assert no value is empty, before and after
- **WHY**: The key list alone misses partial damage — key present, value emptied
- **DO NOT**: Compare `sha256sum` of the block. It was observed changing from `786d3c8f…` to
  `664fc713…` with no account switch at all, purely from hourly MCP token renewal. That test fails
  healthy runs

1.2 **100-switch loop harness with a live session**
- **TODO**: A harness that performs 100 switches with a Claude Code session **open throughout**, then
  asserts 1.1 plus "no server vanished" and "no entry lost its `refreshToken`"
- **WHY**: This single test covers I-1, I-3, I-4, I-5 and I-8 at once. It is the Stage 0 gate
- **DO NOT**: Run it with no session open — the race it exists to catch requires a live writer

**2. Atomic credential write**

2.1 **temp → `fsync` → `rename`, in the same directory**
- **TODO**: Write to a temporary file beside the target, `fsync`, then `rename()` over the original
- **WHY**: Without the rename, a process killed mid-write leaves a **truncated credential** instead of
  simply failing
- **DO NOT**: Place the temporary file in `/tmp` or `%TEMP%` — a cross-filesystem rename is not atomic

2.2 **Refuse symlink and junction targets**
- **TODO**: Stat the target; refuse to write unless it is a regular file
- **WHY**: Credential writes replace the symlink, so any arrangement depending on it breaks silently.
  On Windows, treating a junction as an ordinary directory **destroys the target** — it happened to
  Claude Code itself and to claude-swap
- **DO NOT**: Follow the link "just this once" to be helpful

2.3 **Explicit permission tightening on Windows**
- **TODO**: Restrict the ACL explicitly after creating the file
- **WHY**: The file inherits the profile ACL, which is **not** equivalent to `0600`
- **DO NOT**: Build the path by string concatenation. `C:\Users\unicorn` already turned into CJK
  through an escape bug — resolve the home directory through the API, never through `HOME`

**3. Key-wise merge**

3.1 **Replace `claudeAiOauth`, preserve everything else**
- **TODO**: Decode, replace only the account block, re-encode with every other key intact
- **WHY**: The file holds `mcpOAuth` next to the account — 7 servers on this machine. Whole-file
  replacement deletes all of them
- **DO NOT**: Round-trip through a struct that drops unknown fields. Unknown keys must survive

3.2 **Property test over arbitrary key sets**
- **TODO**: Generate credential files with arbitrary extra keys and assert the merge is
  identity-preserving outside `claudeAiOauth`
- **WHY**: Fixtures test the shapes you thought of
- **DO NOT**: Skip this because 3.1 "obviously works"

**4. The three locks, in Claude Code's order**

4.1 **Acquire and release ordering**
- **TODO**: Acquire `.oauth_refresh.lock` → `.claude.lock` → `.claude.json.lock`; release in reverse
- **WHY**: It is the only real defence against a race with a live session. A different order
  deadlocks; no lock at all corrupts
- **DO NOT**: Use a different order on Windows without S1 saying you may

4.2 **Timeout, and stuck locks reported as exit 3**
- **TODO**: Bound the wait with `context`; report a stuck lock as exit code `3`
- **WHY**: `3` is *blocked*, and blocked is deliberately excluded from `SuccessExitStatus` later —
  a stuck lock is exactly when a human should look
- **DO NOT**: Map a stuck lock to `2`. `2` means nothing-to-do, and it must stay green

**5. Re-read the live credential before archiving**

5.1 **Read from disk under the lock, never from memory**
- **TODO**: Between locking and writing, re-read the live credential from disk and archive **that**
- **WHY**: Between read and write, the live session may have rotated the refresh token. Since those
  tokens are single-use, archiving a stale snapshot **invalidates the new one**
- **DO NOT**: Reuse the snapshot you already have in memory. It is faster and it is wrong

**6. Identity-only archive from `.claude.json`**

6.1 **Swap only `oauthAccount`**
- **TODO**: Read `.claude.json`, replace only `oauthAccount`, rewrite with the same atomic rename
- **WHY**: The file also holds project history, MRU, UI state and preferences — claude-swap stores
  232 KB per account, most of it not identity. Two harms: switching accounts silently switches your
  work history, and the bigger the file, the wider the window for losing a concurrent write
- **DO NOT**: Archive the file wholesale because it is simpler

**7. Local per-slot vault, encrypted at rest**

7.1 **Vault format with an explicit `version` field**
- **TODO**: Version the on-disk format from the very first write
- **WHY**: The format **will** change between stages. Without a version field, an upgrade becomes a
  credential loss. The migration policy itself is spike **S3**
- **DO NOT**: Defer the field to "when we actually migrate". Adding it later is the migration

7.2 **Encryption at rest, key outside the vault file**
- **TODO**: Encrypt the vault; keep the key out of the vault file itself
- **WHY**: Access and refresh token pairs for two accounts were found in plaintext on this machine,
  written by other tools into the working directory with no warning
- **DO NOT**: Emit a secret through `export`, `--json`, `--debug` or an error message. A pasted
  `export` in an issue leaks the account

**8. The atomic switch sequence, end to end**

8.1 **Wire the eight steps in order**
- **TODO**: locks (I-3) → re-read (I-4) → archive → key-wise merge (I-1) → temp file in the same
  directory → `fsync` → `rename` → release in reverse
- **WHY**: Each piece is already tested in isolation; this is the only place the *order* is asserted
- **DO NOT**: Reorder for readability. Step 7 is the one people forget, and it is the one that turns a
  crash into a clean failure instead of a truncated file

**9. Import the existing credential, no browser**

9.1 **Adopt what is already on disk**
- **TODO**: Read the current credential and store it as a slot in the vault
- **WHY**: Onboarding without a browser round-trip is the difference between "try it" and "set it up"
- **DO NOT**: Trigger a renewal during import. Import observes; it does not rotate

**10–13. CLI surface for Stage 0**

10.1 **`switch <n|alias|email>`**
- **TODO**: Resolve by number, alias or e-mail, in that precedence, and fail loudly on ambiguity
- **WHY**: Three ways to name the same account is convenience; three ways to *guess* is a bug
- **DO NOT**: Silently pick the first match

11.1 **Exit codes `0/1/2/3`**
- **TODO**: `0` acted · `1` error · `2` nothing to do · `3` blocked
- **WHY**: `2` exists so that a systemd unit does not mark the **most common** outcome as failure and
  teach the operator to ignore red
- **DO NOT**: Fold `3` into success anywhere. A permanent quarantine going green forever is the same
  mistake as `2`, in the opposite direction

11.2 **Global `--json` carrying `schemaVersion`**
- **TODO**: Every command supports `--json`, and every payload carries `schemaVersion`
- **WHY**: A consumer that checks the version degrades gracefully; one that cannot, breaks
- **DO NOT**: Version per command. One schema, one version

11.3 **`stdout` is data, `stderr` is diagnostics**
- **TODO**: Enforce it in the CLI and assert it in tests
- **WHY**: It is what makes `kyomei list --json | jq` work without filtering noise
- **DO NOT**: Print progress to stdout, ever

12.1 **`list` and `which`**
- **TODO**: `activeAccountNumber` as the single source of truth; renderers compare
  `number == activeAccountNumber`
- **WHY**: An `active: true` per account is the same fact written twice, and two sources of truth
  diverge at the first bug
- **DO NOT**: Add a per-account `active` field back for convenience

13.1 **`alias <n> <name>`**
- **TODO**: Attach an optional nickname to a numbered vault slot — `slot 1 = proton`
- **WHY**: The slot number is the stable identity; the alias is the human handle on top of it
- **DO NOT**: Let an alias collide with a slot number or an e-mail. Resolution in 10.1 must stay
  unambiguous

**Success Criteria (Stage 0)**:
> **100 switches in a loop, with a Claude Code session open throughout, and at the end: `mcpOAuth`
> keys identical, no empty values, no server missing, no entry without its `refreshToken`.**

Plus:
- Killing the process mid-write leaves the original file intact — never truncated
- A write to a symlinked or junctioned target is **refused**
- `.claude.json` project history is byte-identical after a switch, except `oauthAccount`
- `gitleaks --no-git` clean over the repository and over any `export` artifact
- S1 answered, and the `⚠️` removed from `03-technology.md §6`

---

## Stage 1: Do not lose accounts

The most-reported problem in the whole survey: idle accounts rot. This stage owns the system's only
irreversible operation.

**S2. SPIKE — `SessionStart` ordering** · blocks 1.6.2

- **TODO**: Measure whether `SessionStart` fires before or after Claude Code reads the credential
  (~15 minutes of work)
- **WHY**: It decides whether seeding lands on the first session or only the next one — undocumented
  and unmeasured
- **DO NOT**: Design the hook around a guess and discover the answer in production

**S3. SPIKE — vault format migration policy** · blocks any change to the vault schema

- **TODO**: Decide and write down: how a version bump is detected, how the old file is backed up
  before conversion, and what happens on a downgrade
- **WHY**: [`01-product.md §7.1`](01-product.md) lists this as open. The format changes
  between stages, and without a policy an upgrade becomes a credential loss
- **DO NOT**: Treat this as documentation. It ships with a test that migrates a real old-format vault

**1. Renew on use, and persist the rotated token**

1.1 **Token endpoint client with a `context` timeout**
- **TODO**: All network I/O bounded by `context.Context`
- **WHY**: A hung renewal holds the account lock, and everything queues behind it
- **DO NOT**: Use a bare `http.Client` with no deadline

1.2 **Rewrite the archived profile after renewal**
- **TODO**: On successful renewal, write the new refresh token back into the vault before releasing
- **WHY**: Renewing **rotates**. If the vault is not rewritten, it now holds a dead token and the
  account falls over on next use
- **DO NOT**: Skip this for idle-account renewal. That is exactly where it gets forgotten

**2. Compare-and-swap under the lock**

2.1 **Snapshot before locking, compare after acquiring**
- **TODO**: `snapshot := current` → acquire mutex → if `current != snapshot`, release and **return the
  new token without calling upstream**
- **WHY**: `singleflight` collapses only calls that overlap in time. Stale 401s arrive staggered,
  after the leader cleared the promise, and each straggler forces its own renewal:
  **N stale 401s → N rotations**. `singleflight` has `Forget()`; it has no compare-and-swap
- **DO NOT**: Assume the coordinator being fixed makes this unnecessary. A single vault is what makes
  this CAS *sufficient* — it is still necessary

2.2 **Serialized persistence queue**
- **TODO**: Enqueue the write of the renewal result on a dedicated serialized queue rather than
  writing inline
- **WHY**: Coalescing the renewal is not enough — the *write* of the result needs its own ordering
- **DO NOT**: Write under the account mutex and call it serialized. Different lock, different scope

2.3 **Short self-expiring cooldown, with its own event**
- **TODO**: Arm a short cooldown after renewal; emit `renew-skipped-cooldown`, distinct from
  `renew-skipped-cas`
- **WHY**: The Stage 1 gate requires at least one straggler to exit via the **CAS** branch. Sharing an
  event name makes a green test meaningless
- **DO NOT**: Reuse one event with a `reason` field. One event per branch, always

**3. Idle-account renewal**

3.1 **Renew accounts nobody is using**
- **TODO**: Scheduled renewal of idle slots, going through the same CAS and persistence path
- **WHY**: An account left parked rots — the single most-reported failure in the survey
- **DO NOT**: Give idle renewal a shortcut path. It uses 1.2 and 2.x unchanged

**4. `invalid_grant` quarantine**

4.1 **Quarantine explicitly, outside the rotation**
- **TODO**: On `invalid_grant`, set `poolStatus: quarantined` and emit `quarantine`
- **WHY**: Visible failure, not silent. Quarantine is an **authentication** consequence, so it lives in
  `poolStatus` — never in `usageStatus`
- **DO NOT**: Retry an `invalid_grant` account on a timer. The token is gone; retrying only adds noise

**5. Active-account detection by content hash**

5.1 **Derive the active account, do not track it**
- **TODO**: Identify the active account by hashing the live credential content and matching slots
- **WHY**: No state file means no state file to go stale, and no reconciliation code to write
- **DO NOT**: Persist "which is active" anywhere. It is derivable, therefore it should be derived

**6. `kyomei-hook` and the `logout` alarm**

6.1 **Minimal binary, fast return**
- **TODO**: Keep the hook binary tiny; delegate real work to the daemon over a socket
- **WHY**: `SessionEnd` gives **1.5 s shared across all of its hooks** — yours is not the only one
- **DO NOT**: Do file I/O or network calls inside the hook process

6.2 **`SessionEnd` matcher `logout` → alarm**
- **TODO**: Fire an alarm when the user runs `logout`
- **WHY**: `logout` revokes the **entire token family**, and a later login does **not** revoke back —
  that asymmetry is what makes it irreversible. It is the cheapest damage to detect and the most
  expensive to suffer
- **DO NOT**: Try to *prevent* it from the hook. Output and exit code are ignored — the hook can only
  cause a side effect

6.3 **Merge into the user's `hooks` key**
- **TODO**: Merge the hook registration into `settings.json`, preserving existing entries
- **WHY**: The `hooks` key belongs to the user, and the same discipline as `mcpOAuth` applies
- **DO NOT**: Overwrite the whole `hooks` block

**7. `renew [<n>|--idle]`**

7.1 **CLI entry point for both renewal paths**
- **TODO**: Renew one account by number, or every idle account with `--idle`; exit `2` when there was
  nothing to renew, `3` when the account is quarantined or the lock is held
- **WHY**: This is the command the systemd timer in Stage 2 will call, so its exit codes are what makes
  the unit honest
- **DO NOT**: Return `1` for "nothing to renew". That is `2`, and getting it wrong here teaches the
  operator to ignore red later

**8. Login expiry warning** *(added 2026-12-12, from ccauth — [competitors 12-12](../research/competitors-2026-12-12.md))*

8.1 **Warn before the login dies, not after**
- **TODO**: Track each account's login age and warn (event + `list --json` field) days before the
  measured lifetime ends
- **WHY**: Today kyōmei reports `needsLogin` only after a failure. A warning a few days early turns an
  interrupted session into a planned re-login
- **DO NOT**: Hard-code the lifetime. It is a measurement (briefing R8) and may change; read it from one
  constant with its source next to it

**Success Criteria (Stage 1)**:
- An account left parked for **7 days is still alive**
- **20 concurrent renewals produce exactly 1 rotation**, with the other 19 exiting through a named
  branch — and **at least one of them via `renew-skipped-cas`**. If all 19 exit via cooldown, the CAS
  was never exercised and the test is green by accident
- A deliberate `logout` fires the alarm within the session's 1.5 s budget
- S2 and S3 answered and their `⚠️` removed from the source documents

---

## Stage 2: Decide with information

**From here the product already beats claude-swap for individual use. If the team does not go ahead,
this is where you stop — and the project will have been worth it.**

**S4. SPIKE — switch latency budget** · blocks the Stage 2 gate

- **TODO**: Measure the full atomic switch sequence with a live session and set a ceiling
- **WHY**: "Catches a live session" is qualitative. With no ceiling, the switch can get slow without
  failing anything
- **DO NOT**: Measure with no session open. The locks are the cost

**1. Quota reading with a measured polling budget**

1.1 **`/api/oauth/usage` client**
- **TODO**: Read quota per account
- **WHY**: It is what turns rotation from guesswork into a decision
- **DO NOT**: Expect this to work with a `setup-token`. That scope is `user:inference` only, and the
  endpoint answers 403 without `user:profile`

1.2 **AIMD with jitter, ~28–30 requests/hour/token**
- **TODO**: Additive-increase/multiplicative-decrease polling with jitter, within that budget
- **WHY**: The endpoint is throttled — **429 after roughly 12 reads in a few minutes**, measured
- **DO NOT**: Poll synchronously on the path of a user action. The user waits for a throttle that
  benefits nobody

1.3 **429 backoff with a `poll-throttled` event**
- **TODO**: Back off on 429 and emit the event with `retryAfterS`
- **WHY**: A backoff you cannot see is a backoff you cannot tune
- **DO NOT**: Retry immediately "just once"

1.4 **`usageAgeSeconds` on every reading**
- **TODO**: Every quota payload carries how old it is
- **WHY**: Quota is read on a budget, so it is always somewhat stale. Hiding that makes the UI lie
  confidently
- **DO NOT**: Round it away to look tidy

**2. Weekly projection**

2.1 **`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`**
- **TODO**: Project weekly consumption from the reading and the position in the window
- **WHY**: "75 %" says nothing; "75 %, ahead of pace, exhausts before reset" is a decision
- **DO NOT**: Project confidently from the first hour of a window. Say the projection is weak instead

**3. Quota per model family**

3.1 **`scoped` breakdown**
- **TODO**: Report quota per model family alongside the aggregate
- **WHY**: One family exhausted while another is idle is a switch you would otherwise not see
- **DO NOT**: Sum them into one number

**4. Strategy table with an exhaustiveness test**

4.1 **One table for every strategy**
- **TODO**: A single typed table of selection strategies, referenced from every call site
- **WHY**: The accepted Go debt is that the strategy zoo is stringly-typed. This is the cheap mitigation
- **DO NOT**: Handle a strategy with a `switch` statement somewhere else. That is the second call site
  that will be forgotten

4.2 **Exhaustiveness test that fails locally**
- **TODO**: A test that fails when a strategy is added without being handled everywhere
- **WHY**: So it goes red on this machine, not in production
- **DO NOT**: Rely on a linter that may not run

4.3 **Selection by headroom and by nearest reset**
- **TODO**: Both policies, in the same table
- **WHY**: They answer different questions — most room now versus soonest relief
- **DO NOT**: Switch accounts per request. Round-robin cost **+71 % latency** by destroying prompt
  cache; with affinity the same proxy cost +16 %. *("Rotation" is an overloaded word in this project —
  the refresh token rotates automatically; accounts are **switched**, and never without a human.)*

**5. Automatic swap by policy** *(shipped 0.5.0; this section rewritten 2026-12-12 — it said "`suggest` — propose, never execute")*

5.1 **`policy` thresholds, `tick` moves the folder**
- **DONE**: `kyomei policy --config-dir DIR [--five-hour N] [--weekly N] [--model NAME=N] [--pool REF,...]`;
  `tick` (every minute, from the timer) moves a folder whose account reached a threshold to the pool
  account with the most room, in place under Claude Code's locks. No room → the folder stays and its
  policy is marked exhausted once per episode (`quota-exhausted`); each swap is a `quota-swap` event
- **WHY**: The old rule assumed a swap costs the session. Measured otherwise: the next request uses the
  new account, mid-turn included, with no restart
- **DO NOT**: Drop the hysteresis (≥ 10 points better, ≥ 5 min apart) or swap per request — round-robin
  cost +71 % latency by destroying prompt cache (4.3). Do not let renewal pick an account. Refinements
  are 2.10–2.13; the ban axis is people per account (4.2), which no selection rule fixes

**6–7. `disable`/`enable` and `watch`**

6.1 **`disable` / `enable`**
- **TODO**: Hold an account out of rotation by human choice, distinct from quarantine
- **WHY**: `disabled` is a decision, `quarantined` is a reaction. Same field, different causes, and
  conflating them hides which one you are looking at
- **DO NOT**: Put either in `usageStatus`

7.1 **`watch` — NDJSON stream**
- **TODO**: Stream events, one JSON object per line
- **WHY**: It is what makes the daemon debuggable later
- **DO NOT**: Emit a secret. Not redacted — simply not present

**8. systemd `--user` unit**

8.1 **`SuccessExitStatus=0 2` — without the `3`**
- **TODO**: Absolve `0` and `2`, leave `3` red
- **WHY**: Without it, the most common outcome — nothing to do — is marked as failure and the operator
  learns to ignore red. Absolving `3` makes a permanent quarantine green forever
- **DO NOT**: Add `3` to be tidy

8.2 **`OnCalendar=`, never `OnBootSec=`**
- **TODO**: Schedule with `OnCalendar=`
- **WHY**: In a `--user` manager, `OnBootSec=` anchors on system boot and **never fires**
- **DO NOT**: Test the unit only by running it manually — that path never exercises the timer

8.3 **`loginctl enable-linger` for 24/7 operation**
- **TODO**: Enable linger for the operating user
- **WHY**: Without it, the timer stops when the user logs out
- **DO NOT**: Assume the machine is always logged in

**9. `doctor` — basic**

9.1 **Diagnose the known failure shapes**
- **TODO**: Check lock health, vault readability, quarantine state, timer status
- **WHY**: These are the states that already cost 36 h of silent broken rotation once
- **DO NOT**: Repair automatically without saying what it repaired

**10–13. Refinements of the automatic swap** *(added 2026-12-12 — [competitors 12-12](../research/competitors-2026-12-12.md) §7)*

10.1 **`hold` — freeze a folder's automatic swaps**
- **TODO**: `kyomei hold --config-dir DIR [--for DURATION]` / `hold end`: `tick` leaves the folder on its
  account while held; renewal continues. A hold that blocks a swap the policy wanted emits an event
- **WHY**: A long task in flight should not change account under it by policy. claudectl has the same
  command per supervised run
- **DO NOT**: Make a hold without an expiry or owner. claudectl's hold whose owner died stays as a
  `StaleHold` forever

11.1 **Never pick an account that may bill extra usage**
- **TODO**: Skip, in automatic selection, any account whose last reading shows extra usage enabled — and
  treat a missing or stale reading as *enabled*
- **WHY**: The point of the pool is to stay inside the subscription. claudectl does exactly this
  (`extra_usage.is_enabled != Some(false)`); kyōmei already reads the field (0.5.0) and ignores it
- **DO NOT**: Apply it to a swap typed by hand. A human choosing a billed account is a decision

12.1 **Snapshot before every swap, one command to undo**
- **TODO**: Record the folder's previous account before each swap; `kyomei undo --config-dir DIR` swaps
  back through the same atomic sequence
- **WHY**: A wrong swap, by hand or by policy, is otherwise undone by remembering which account it was
- **DO NOT**: Restore a stored credential file. Undo is a swap to the previous *account*, renewed as any
  other swap — a stored copy holds a refresh token that may already have rotated

13.1 **One score for the selection rule**
- **TODO**: Rank candidates by remaining room ÷ time to its reset, and penalise accounts with live
  sessions on other folders or machines
- **WHY**: The shipped rule (most room, ≥ 10 points better) ignores that room about to reset is cheap to
  spend (maxpool, dario "expiring-first", ccdaddy "hover"). Live sessions per account matter twice: two
  sessions share one 5 h window, and people per account is the ban axis (4.2)
- **DO NOT**: Drop the 10-point margin and 5-minute spacing. They are the hysteresis; the score replaces
  the ranking, not the anti-flap

**Success Criteria (Stage 2)**:
- **One hour of continuous polling with zero 429s**
- The exhaustiveness test goes red when a strategy is added untreated
- The systemd unit shows green on "nothing to do" and **red on blocked**
- ~~`suggest` produces a recommendation and demonstrably changes nothing~~ — superseded by the automatic
  swap (5.1); its proof is a `quota-swap` event and a session that keeps working across it
- S4 answered, with a written latency ceiling

---

## Stage 3: Coordination — the pivot

This is where the team requirement enters. Without it, the pool self-destructs. It is also the
**heaviest gate in the project**: thirteen deliveries, two of which — the vault backup and the signed
release — protect against losses measured in *all N subscriptions*. It is therefore split into four
sub-gates rather than one gate at the end.

| Sub-gate | Covers | Opens |
|---|---|---|
| **G3a** — coordinator safety | 3.1, 3.2 | badge work (3.5+) |
| **G3b** — vault survivability | 3.3, 3.4 | anything that writes to the vault in a team setting |
| **G3c** — badge lifecycle | 3.5, 3.6, 3.7, 3.8 | the one-week E2E run |
| **G3d** — distribution integrity | 3.12 | installing on a second machine at all |

**S5. SPIKE — Tailscale mesh** · blocks 3.1, therefore all of Stage 3

- **TODO**: Measure NAT traversal between the team's **real** machines, and the latency of the
  coordinator round-trip
- **WHY**: **No probe in the entire briefing touched the mesh.** It is a design decision, not a
  result — and it is the transport everything else in this stage sits on
- **DO NOT**: Start coordinator code before this returns. If traversal fails between the real
  machines, the stage's shape changes

**S6. SPIKE — backup frequency and retention** · blocks 3.3.1

- **TODO**: Decide how often the vault is copied and how long copies are kept
- **WHY**: The *deadline* is already fixed at 8 h. The **cadence** is not, and a backup taken once is
  a backup of a state you no longer have
- **DO NOT**: Answer "on every change" without checking what that costs in out-of-band transfers

**1. Mesh transport**

1.1 **Node-identity authenticated transport**
- **TODO**: Per-node identity, NAT traversal and ACL, without operating a server
- **WHY**: Tailscale over Headscale, because Headscale needs a public-IP server — that does not remove
  the cloud, it just changes who runs it
- **DO NOT**: Put the coordinator behind a shared secret. Node identity is the point

1.2 **Metadata-only payloads, with the `cwd` hashed**
- **TODO**: Allow `pid`, session start, client version, **hashed** `cwd`, quota percentage, epoch.
  Nothing else
- **WHY**: Preserving this is the **number one reason** the keyring was chosen over the relay. The
  antipattern is ccflare: complete prompt history in SQLite with no authentication
- **DO NOT**: Send the real path "for debugging". Debug with the hash

**2. Designated coordinator: epoch, fencing, startup guard**

2.1 **Epoch in published state from the first commit**
- **TODO**: Every piece of state the coordinator publishes carries the current epoch
- **WHY**: Manual failover needs it from day one, and adding it afterwards is a refactor of every
  message shape
- **DO NOT**: Add it "when failover is implemented"

2.2 **Read-and-increment the epoch on start**
- **TODO**: On startup, read the epoch from the vault and increment it; emit `coordinator-start` and
  `epoch-bump`
- **WHY**: It is what makes a promoted machine automatically outrank the old one
- **DO NOT**: Derive the epoch from a timestamp

2.3 **Client-side fencing of lower epochs**
- **TODO**: A client rejects state or a badge whose epoch is lower than the highest it has seen; emit
  `stale-epoch-rejected`
- **WHY**: It stops clients from accepting a zombie coordinator
- **DO NOT**: Reject on *equal*. Equal is the normal case — and note the corollary: fencing rejects
  lower, never equal, which is precisely why lease election was discarded

2.4 **Startup guard: ask the mesh, exit 3**
- **TODO**: Before renewing anything, ask the mesh. Seeing a higher epoch, do **not** assume — emit
  `startup-guard-blocked` and exit with code 3
- **WHY**: Fencing protects the *clients*; it does not stop a zombie from calling Anthropic and burning
  a refresh token, because that call passes through no client. This is the step that covers it
- **DO NOT**: Document this as a guarantee. It is **best-effort** — a zombie isolated from the mesh has
  nobody to ask, and the real guarantee is procedural step 1 of the failover: disable the old
  coordinator first

**3. Vault backup with a rehearsed restore**

3.1 **Encrypted, dated, automatic backup**
- **TODO**: Automatic dated backups, encrypted at rest, with the key **not** on the designated machine
- **WHY**: Losing the vault is losing the N subscriptions. Recovery would be a browser login per
  account — the exact opposite of the product's number-one value
- **DO NOT**: Rely on a manual backup. A manual backup is a backup that did not happen

3.2 **Out-of-band delivery, not over the mesh**
- **TODO**: Move backups off the machine by a path that is not the coordination mesh
- **WHY**: It keeps the line "the refresh token never travels the mesh" **literal**
- **DO NOT**: Reuse the mesh because it is already authenticated

3.3 **Restore drill with a recorded date**
- **TODO**: Restore onto a clean machine, start `kyomeid` there, confirm it issues a valid badge; emit
  `vault-restore-drill` with duration, and surface the date in `doctor`
- **WHY**: It is the only step that proves the other four. A backup never restored is not a plan, it is
  a hope
- **DO NOT**: Accept "it is documented". **Without a rehearsed restore, Stage 3 is not done**

**4. Manual failover procedure**

4.1 **Write it, then rehearse it**
- **TODO**: (1) disable the old coordinator — or pull it from the Tailscale ACL if unreachable;
  (2) restore the backup on the new machine; (3) start `kyomeid`, which bumps the epoch;
  (4) repoint clients; (5) confirm the new epoch via `kyomei list` on each client
- **WHY**: This procedure is what replaces the automatic failover the architecture gave up. The
  acceptable window is 8 h — the life of an already-delivered badge
- **DO NOT**: Reorder step 1. Disabling the old coordinator **before** promoting the new one is what
  actually carries the guarantee; epoch and fencing are the safety net for when it is forgotten

**5. Badge issuance with `refreshToken` omitted**

5.1 **Omit the field — never write a facade value**
- **TODO**: Issue the badge with the `refreshToken` key **absent**
- **WHY**: Absent, the client sends requests normally and **never tries to renew**. With an invalid
  placeholder it tries, fails, and **deletes the badge just delivered** — measured: `accessToken` from
  33 to 0 characters, `expiresAt` to 0, file from 317 to 174 bytes, with all six keys still present
- **DO NOT**: Write an empty string, a dummy, or a "safe-looking" value. The placeholder looks more
  complete and is what destroys the credential

5.2 **30-minute issuance floor**
- **TODO**: Never issue a badge with less than 30 minutes of life left
- **WHY**: An almost-dead badge lands inside the ~5-minute margin where the client itself would try to
  renew — and that is exactly where I-2's damage lives. 30 minutes is 6× the measured margin
- **DO NOT**: Lower the floor to squeeze out one more issuance. The token is valid 5–8 h; the slack is
  enormous

**6. Proactive re-issuance**

6.1 **60-minute re-issuance threshold**
- **TODO**: Re-issue when less than 60 minutes remain
- **WHY**: The client has **no timer**. Measured: 2 h 15 min of live session with the badge expiring
  mid-way produced zero events, an intact credential, and an `mtime` that never changed. Keeping the
  badge fresh is kyōmei's job, not the client's
- **DO NOT**: Wait for a 401 to trigger it. `StopFailure` only acts on the **next** message, so the
  user loses a turn

6.2 **Re-issuance goes through the full atomic sequence**
- **TODO**: Route re-issuance through the same I-5 sequence with the I-3 locks
- **WHY**: It is a write like any other, happening with a live session, every 5–8 h per machine
- **DO NOT**: Give it a fast path because "it is only the access token"

**7–9. Team identity**

7.1 **Invitation, distinct from the badge**
- **TODO**: A long-lived, individually revocable invitation proving team membership — separate from
  the short-lived badge proving you may talk to Anthropic
- **WHY**: If the invitation **is** the badge, removing one person drops everybody. That is exactly
  what distributing a `setup-token` does
- **DO NOT**: Derive one from the other

8.1 **Revoke one person without dropping the rest**
- **TODO**: Revoke an invitation; issuance stops immediately, and the bound is the life of a badge
  already handed out
- **WHY**: It is the capability the escape hatch cannot provide
- **DO NOT**: Implement revocation as "rotate the shared secret"

9.1 **Management API authentication**
- **TODO**: A static per-person token is sufficient at this size
- **WHY**: Identity for ten known people fits in a versioned file; it justifies neither LDAP nor a user
  database
- **DO NOT**: Build a directory integration. It is explicitly cut

**10–11. Distribution and visibility**

10.1 **Encrypted credential distribution**
- **TODO**: Distribute badges encrypted in transit over the mesh
- **WHY**: Short-lived does not mean harmless in flight
- **DO NOT**: Ever put a refresh token on this path — not encrypted, not during failover

11.1 **Who is using what, right now**
- **TODO**: Read `~/.claude/sessions/{pid}.json` and publish `pid`, start time, client version, hashed
  `cwd`
- **WHY**: It is the input to the concurrent-session warning in Stage 4, and the whole visibility story
- **DO NOT**: Publish the project name. Metadata, never content

**12. Signed release, fail-closed**

12.1 **SHA-256 manifest over all four targets**
- **TODO**: `CGO_ENABLED=0`, `GOOS={linux,windows}`, `GOARCH={amd64,arm64}`, `-trimpath`, version
  stamped via `-ldflags`; a manifest hashing all four
- **WHY**: ARM64 stops being a refinement the moment one teammate is on a different architecture
- **DO NOT**: Swap `modernc.org/sqlite` for `mattn/go-sqlite3`. That brings cgo and kills the
  cross-compile this stage depends on

12.2 **Sign with `cosign` or `minisign`**
- **TODO**: Sign the manifest; Authenticode on the `.exe` if available
- **WHY**: This is where the binary stops running only on the machine that compiled it
- **DO NOT**: Install either tool without asking first — neither is present on this machine

12.3 **The installer refuses on a missing or bad signature**
- **TODO**: Verification failure means refusal, with a clear message
- **WHY**: The reminder is caam issue #59 — the verification existed and **failed open**, which is the
  same as not existing
- **DO NOT**: Test only the happy path. The test that matters is the tampered binary being rejected

**13. `setup-token` escape hatch**

13.1 **Ship it with its warning attached**
- **TODO**: Support it for a machine outside the mesh, CI, or contingency — and print what it costs
- **WHY**: It dissolves the coordination problem, and it dissolves revocation with it: valid for a
  year, no per-grant revocation UI, and the only action is "log out of all devices", which drops
  everyone. **Whoever leaves the team takes their access with them**
- **DO NOT**: Make it the default path. Its scope is `user:inference` only — the holder cannot even
  read quota

**14. `serve`, `join`, `team ...`**

14.1 **The CLI surface for everything above**
- **TODO**: `serve` runs the daemon in coordinator mode; `join <invitation>` enrols a client;
  `team ...` manages members, invitations and revocation
- **WHY**: The CLI is the reference surface — if a team capability exists only in the daemon's API, the
  other surfaces will each reinvent it
- **DO NOT**: Let `serve` start without running the startup guard (2.4) first. Starting the coordinator
  and *then* checking the mesh is the ordering that burns a refresh token

**15. Revoke one machine** *(added 2026-12-12, from claudectl — [competitors 12-12](../research/competitors-2026-12-12.md))*

15.1 **`team revoke NAME --machine ID`**
- **TODO**: Revoke one of a member's machines; the others keep working. List machines per member
- **WHY**: A lost laptop should not cost the member every other machine. claudectl has it
- **DO NOT**: Let badges already on that machine run to expiry. claudectl's revocation stops new tokens
  only; kyōmei's `team revoke` already renews the accounts so issued badges end — keep that property

**Success Criteria (Stage 3)**:
> **Three machines, one week, zero `invalid_grant`.**

Plus four pointed proofs:
1. **Manual failover rehearsed end to end, timed**: restore the backup on a clean machine, start
   `kyomeid`, issue a valid badge — **within 8 h, with room to spare**. Drill recorded with its date.
   *This is the proof that substitutes for the automatic failover the architecture gave up. "It is
   documented" does not count — it must have been executed, with the date visible in `kyomei doctor`.*
2. **The zombie is blocked**: bring the old coordinator up after a failover — clients reject the stale
   epoch, and it refuses to renew and exits with code 3
3. **An open session crosses badge expiry with zero 401s** — re-issuance arrived first
4. **A binary with a missing or tampered signature is refused** at install time

---

## Stage 4: Operate as a team

**1. Ban detection with auto-pause**

1.1 **`StopFailure` matchers into `kyomei-hook`**
- **TODO**: Match `rate_limit|overloaded|authentication_failed|oauth_org_not_allowed|billing_error`
- **WHY**: These are native sensors — do not build what the platform already provides
- **DO NOT**: Expect the hook to block anything. Output and exit code are ignored, and the request has
  **already failed** when it runs; the effect applies to the next message

1.2 **Auto-pause on 401 only**
- **TODO**: Pause the account on a conclusive 401; treat 403 as a signal to investigate, not to act
- **WHY**: **403 is indeterminate; only 401 is conclusive.** Pausing on 403 alone produces false
  positives
- **DO NOT**: Pause on the first rate-limit either. Rate limiting is normal operation

**2. Concurrent-session warning**

2.1 **Warn when two people are on one account**
- **TODO**: Detect and warn using the session metadata from 3.11
- **WHY**: The axis separating banned accounts from surviving ones was **people per account** — not
  infrastructure, not fingerprint. One documented case had four defences enabled, its own account,
  residential bandwidth, under US$10 of usage, and fell the day a second person joined
- **DO NOT**: Block the second session. Warn — the decision stays human

**3–5. Reporting and health**

3.1 **Per-person usage report**
- **TODO**: Attribute usage per person and report it
- **WHY**: Visibility for a small team
- **DO NOT**: Turn it into billing. Resale is explicitly out of scope

4.1 **Cost limit per person and per model**
- **TODO**: Configurable ceilings with a warning when approached
- **WHY**: A limit is a guardrail, not an invoice
- **DO NOT**: Enforce by switching accounts automatically

5.1 **Scheduled per-account health test**
- **TODO**: Periodic liveness check per account
- **WHY**: Catches rot before someone hits it in a session
- **DO NOT**: Bypass the polling budget. It shares the same ceiling

**6. Daemon hardening**

6.1 **Single-instance lock**
- **TODO**: Refuse to start a second daemon on the same machine
- **WHY**: Two daemons on one host is a self-inflicted split
- **DO NOT**: Detect by PID file alone; PIDs are reused

6.2 **Atomic `status.json` write**
- **TODO**: Same temp → `fsync` → `rename` discipline as the credential
- **WHY**: A partially written status file is read by every surface
- **DO NOT**: Write in place because it is "only status"

6.3 **Health returns 200 degraded on an empty pool**
- **TODO**: 200 with a degraded body when there are zero accounts
- **WHY**: better-ccflare's 503 on an empty pool causes a **supervisor restart loop**. The service is
  healthy; the pool is empty. Different things
- **DO NOT**: Return 5xx for any pool state

**7. Version uniformity**

7.1 **`managed-settings.json` with `requiredMinimumVersion` / `requiredMaximumVersion`**
- **TODO**: Distribute the managed settings file to every machine — `/etc/claude-code/` on Linux,
  `C:\Program Files\ClaudeCode\` on Windows
- **WHY**: It is the mechanism, it outranks every other configuration scope, and it needs no code
- **DO NOT**: Try to pin the version through environment variables

7.2 **Windows policy under `HKLM`**
- **TODO**: `HKLM\SOFTWARE\Policies\ClaudeCode`, value `Settings` containing the JSON
- **WHY**: It is the equivalent surface on the other platform
- **DO NOT**: Assume the Linux path applies

7.3 **Verify the version each machine actually reports**
- **TODO**: Read the `version` field from the session files and compare against policy
- **WHY**: The delivery says *distribute **and verify*** for a measured reason: connections to
  `downloads.claude.ai:443` were recorded in **every** run with both `DISABLE_AUTOUPDATER=1` **and**
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` set. The variables do not deliver what they promise
- **DO NOT**: Trust the policy without the check

**Success Criteria (Stage 4)**:
- A daemon with **zero accounts answers 200 degraded** and the supervisor does not loop
- A simulated 403 does **not** pause an account; a simulated 401 does
- Every machine's reported client version matches policy, verified rather than assumed
- A second concurrent session on one account produces a warning within one poll interval

---

## Stage 5: Surfaces

> **Narrowed on 2026-12-02** ([review](#plan-review--2026-12-02)): Zeo is the interface. 5.1–5.4, 5.6,
> 5.7 and 5.10 are dropped; 5.5, 5.8, 5.9 and 5.11 remain. The text below is the original plan.

Nothing here blocks anything else; each item is a USE flag on the ebuild. **The order is fixed:
CLI (done) → TUI → Web → Wails.** All of them consume the CLI's JSON contract — if a feature exists
only in the TUI, it is in the wrong place.

| # | Delivery | Note |
|---|---|---|
| 5.1 | **MCP server with `delegate`** | The most valuable item in the whole survey. `delegate` spends an idle account's quota **without switching anything**, so the running session is not interrupted. `delegate_result` retrieves a background delegation |
| 5.2 | **Claude Code plugin** | Packages hooks + MCP + slash commands + skills into one installable artifact. For 3–10 machines this replaces "edit your `settings.json`" with "install the plugin" |
| 5.3 | TUI (`bubbletea` + `lipgloss`) | Dashboard for terminal-resident users |
| 5.4 | Local web served by the daemon | No desktop toolchain, identical on every system |
| 5.5 | REST + SSE | Same contract as `--json` and `watch` |
| 5.6 | `.claude-profile` and directory binding | Committable — the account follows the folder. ⚠️ Environment isolation (`CLAUDE_CONFIG_DIR`, a shallow `$HOME`) **serves the CLI only**: the VSCode extension ignores `CLAUDE_CONFIG_DIR` and sees the editor process's `$HOME` |
| 5.7 | `env --ide vscode\|cursor` | Bounded by the same limitation |
| 5.8 | `ANTHROPIC_AUTH_TOKEN` delivery | For CLI, headless and CI. Writes no file at all — and cannot switch a live editor session, because the extension host's environment is fixed at editor startup |
| 5.9 | `run <n> -- <cmd>` | Runs a command as another account, in that terminal only |
| 5.10 | **Wails** | Last, by decision — chosen over Tauri because Tauri would mean a Rust backend |
| 5.11 | **Badge delivery into a config dir** | Writes an access-token-only badge into a Claude Code `CLAUDE_CONFIG_DIR` and keeps it fresh (`redeliver`, systemd timer). Unlike 5.8 it does write a file — the one a sandboxed session reads. Built early, in the 2026-11-28 local slice, because Zeo's `0218` (one login for several jails) consumes it |

**Success Criteria (Stage 5)**: every surface reads the same `schemaVersion`-carrying payload the CLI
produces, and no surface holds state the CLI cannot report.

---

## Stage 6: Refinements — no gate

Deliberately ungated: nothing here blocks anything.

- **6.1** *(deferred indefinitely, 2026-12-02)* Triage the 40 unallocated features. Most belong to group K — breadth across other providers
  and other CLIs — and do not serve this problem. Triage is Stage 6 work, not earlier
- **6.2** Full `doctor`
- **6.3** *(storm control and passive quota fold into 2.1, 2026-12-02)* Keepalive that opens a new 5 h window at reset · circuit breaker · storm control
- **6.4** Passive quota (via a ~10-token minimal request) · `stream_terminal_state` · health scoring ·
  live model discovery
- **6.5** Session stickiness — **conditional**. This is where **I-14** lives, and the invariant only
  comes into existence, and then becomes mandatory, if a request path ever exists

---

## Epic Story Index

Each top-level task maps to one story slug for the `epic` skill. Sub-tasks become that story's tasks.
Pull work with `epic: run <slug>`.

**Status is `✅ Done` only when that story's own gate ran green on this machine and the run was
pasted into a commit.** An implementation that compiles is not a status; the executed evidence is.
Everything else reads `—`, whether it is next or years away — this table sequences work, and a
second shade of *not done* would only invite reading one as progress.

**One exception, and it is named rather than hidden: `◐`.** On 2026-11-28 a *local keyring* was built
without stories, at the operator's request, because Zeo needed it (its `0218`/`0219`, one login for
several sandboxed projects): commits `2b873d7`, `6fb0e3e` and `b179e58`, `make check` green, and a live
probe on Claude Code 2.1.332. It covers some sub-tasks of many rows and the whole of none, so neither
`✅` nor `—` would be true. `◐` means *those listed sub-tasks exist and pass the gate; the rest is owed*,
and each row says which is which. It never becomes `✅` by itself: the row's story adopts the existing
code, writes what is owed, and closes the gate like any other.

**A third mark, from the [2026-12-02 review](#plan-review--2026-12-02): `✗`** — dropped or retired by
the operator's decision, with the reason in that table. A `✗` row is not work owed; reopening one is a
new decision, recorded there.

*Rows brought up to 0.8.0 on 2026-12-13 from the CHANGELOG and `git log`: what shipped between 0.5.0 and 0.8.0 without a story reads `◐`, with its commit; none became `✅`, because no story gate ran for it.*

| Task | Story slug | Status |
|---|---|---|
| B.1–B.5 | `bootstrap-foundation` | ✅ **Done** |
| S1 | `spike-windows-lock-semantics` | — · decides native Windows vs WSL2 (review 2026-12-02) |
| 0.1 | `credential-invariance-test-harness` | ✅ **Done** |
| 0.2 | `credential-atomic-write` | ◐ 0.2.1, 0.2.2 · owed: 0.2.3 (Windows, after S1) |
| 0.3 | `credential-keywise-merge` | ◐ 0.3.1 · owed: 0.3.2 property test |
| 0.4 | `credential-lock-ordering` | ◐ 0.4.1, 0.4.2 on Linux · owed: Windows, after S1 |
| 0.5, 0.6 | `credential-archive-identity-only` | ◐ 0.5, 0.6 used by `import` · owed: their place inside 0.8's sequence |
| 0.7 | `vault-local-encrypted-slots` | ◐ 0.7.1, 0.7.2 · owed: a migration policy (S3) |
| 0.8 | `switch-atomic-sequence` | ✅ **Done** · story 003 validated and archived 2026-12-06 at `9d7a573` (`make check` green, live probe `3159d82`); the shared-refresh-token risk closed without a story at the operator's request (2026-12-06, `fcfb199`: the first switch refuses to adopt a login a running session holds, exit 3) |
| 0.9, 0.10 | `account-import-and-switch` | ◐ 0.9 (`import --config-dir`, `add`), 0.10 `switch` by number, e-mail or alias (story 003's sequence; refuses a held host login, `fcfb199`, 0.6.0) · owed: the story's own gate |
| 0.11–0.13 | `cli-contract-and-listing` | ◐ 0.11, `list`, 0.13 `alias` · owed: `which` |
| S2 | `spike-sessionstart-ordering` | — |
| S3 | `spike-vault-migration-policy` | — · **raised** (review 2026-12-02) |
| 1.1, 1.2 | `refresh-cas-and-persistence-queue` | ◐ 1.1, 1.2 CAS on the vault · owed: 1.2.2 queue and 1.2.3 cooldown, as written |
| 1.3, 1.4 | `refresh-idle-and-quarantine` | ◐ 1.4, plus renewal health on each account (`quarantinedAt`, `lastRenewedAt`, `lastRenewError`, `consecutiveFailures`, `notifiedAt`), `needsLogin` in `list --json`, `renew-failed` and a desktop notice at most daily (2026-12-02, `feat/relogin-notify`) · 1.3 ✅ by the usage poll: `tick` and `kyomeid` read every account, and a read renews a token about to end; proved by a test in 0.12.0 |
| 1.5 | `active-account-detection` | — |
| 1.6, 1.7 | `hook-logout-alarm` | ◐ 1.7 as `renew REF` · owed: 1.6, `--idle` |
| S4 | `spike-switch-latency-budget` | ✗ retired — story 003 ran the switch live |
| 2.1 | `quota-polling-budget` | ◐ 0.5.0/0.5.1 (`c4c26f7`, `3e41889`): one reader per account per machine, cache in `quota.json`, 5 min / 2 min past 70 % / 3 min for an account in use, 429 → 30 min, `usageAgeSeconds`-style staleness · owed: the story's gate (one hour of polling, zero 429s), 2.1.2 AIMD as written |
| 2.2, 2.3 | `quota-projection-and-scoping` | ◐ 0.5.0 (`c4c26f7`, `8c0c132`): `pacePoints`, `projectedFullAt`, per-model weekly limits, extra usage, the terminal view · owed: a weak-projection label early in a window (2.2), the story's gate |
| 2.4 | `strategy-table-exhaustive` | ◐ 2.4.3 in the automatic swap: headroom (`3537e80`, 0.5.0), replaced by room ÷ hours to the weekly reset (`0c1fbcd`, 0.11.0, see 2.13) -- one rule, no choice between them · owed: the strategy table and its exhaustiveness test (2.4.1/2.4.2) |
| 2.5, 2.6 | `suggest-and-pool-control` | ◐ 2.5 rewritten as automatic swap by policy, shipped 0.5.0 (`3537e80`; team folders and mixed pools `f75458d`, `6090c07`, 0.8.0) — slug kept as recorded · 2.6 `disable`/`enable` (0.9.0) · owed: the story's gate |
| 2.7 | `event-stream-watch` | — |
| 2.8, 2.9 | `systemd-unit-and-doctor` | ◐ 2.8: the `kyomei-redeliver` timer runs `tick` every minute (0.5.0) and `kyomeid.service` exists; `kyomeid` warns when linger is off (0.8.0) · owed: adopting both under the story's gate (exit-status checks 2.8.1/2.8.2), 2.9 `doctor` |
| S5 | `spike-tailscale-mesh` | ✗ replaced by the proposal's P0 probes — one run on 2026-12-02 (`3df9112`: a session crossed a real renewal on a member's badge, new badge 0.5 s after it); Access in front of the coordinator measured (`118512f`) · still owed: long-poll under Cloudflare's 100 s |
| S6 | `spike-backup-cadence` | ◐ cadence settled by 0.8.0's design, not by a spike: a backup is taken whenever the vault holds what the last one does not — after every renewal — and the last N are kept (`b0d8f67`) |
| 3.1 | `mesh-transport-metadata-only` | ◐ transport-agnostic HTTP on loopback with signed requests and HPKE badges, published through a tunnel (2026-12-02, `docs/TEAM-COORDINATOR-PROPOSAL.md`) · owed: session metadata (3.1.2), the live probes of the proposal's P0 |
| 3.2 | `coordinator-epoch-and-fencing` | ◐ epoch in the vault, bumped on each `kyomeid` start after it binds, carried by every badge, lower epochs refused by members; startup guard via `--public-url` (2026-12-02); mandatory minimum protocol (`f0c3e50`) and the renewal baton, one renewer by lease (A1, `1018a5d`, 0.8.0) · 2026-12-24: the arbiter Worker (A2) and a chosen successor that stands in and hands back (A3, [§10.7](../TEAM-MEMBER-PROPOSAL.md)), proved over loopback with the real Worker under `node` · owed: the Worker deployed, a run across two machines, S-A measured, S-D; A4 not planned |
| 3.3, 3.4 | `vault-backup-and-failover-drill` | ◐ 3.3.1–3.3.3 in 0.8.0 (`b0d8f67`): `backup setup` to any rclone remote, encrypted, read back, last N kept, `backup drill` restores into a scratch vault and dates it; a backup restores a coordinator with its epoch and members; earlier the manual `export`/`restore`/`reactivate` (0.4.0) · owed: a real off-machine remote measured (R2 or cloud), 3.4's restore on a clean machine with its date in `doctor` |
| 3.5, 3.6 | `badge-issuance-and-reissuance` | ◐ 3.5.1, 3.5.2, 3.6.1 locally (no coordinator, no epoch) · owed: 3.2 first, 3.6.2 through 0.8 |
| 3.7–3.9 | `team-invitation-and-revocation` | ◐ `join` with a pairing code (0.4.0); one-line invite with a spoken code and the Access token made by `team invite` (`fa7b7f8`, `48ae5c4`); members pin the coordinator; `team revoke` ends the member's badges by default (`c0231ee`, 0.8.0) · owed: the revocation drill on real accounts, 3.15 per-machine revocation |
| 3.10, 3.11 | `badge-distribution-and-session-visibility` | ◐ 3.10: badges sealed per member, `pull --watch` long-poll (0.4.0); member secrets in the desktop keyring (`54859bd`), many folders per member with one owner each (`7ac97f8`, `410494b`), `kyomei status` (0.8.0) · owed: 3.11 who uses what |
| 3.12 | `signed-release-fail-closed` | ◐ built 2026-12-24: `sign-release.sh` signs one manifest with a cosign key pair, `verify-release.sh` refuses anything missing, changed or unlisted ([RELEASING](../RELEASING.md)) · owed: the operator's key and a first signed release; three of the four targets (only linux-amd64 ships) |
| 3.13, 3.14 | `setup-token-hatch-and-team-cli` | ✅ 3.14 as `kyomeid serve`, `join`, `pull`, `team ...` (2026-12-02) · 3.13 as `add --setup-token` (2026-12-07): a long-lived account, never renewed, usage unread, warned in its last month |
| 4.1, 4.2 | `ban-detection-and-session-warning` | ◐ 0.11.0: 4.1.2, a 401 that a renewed token gets too pauses the account, a 403 never does; 4.2 in its simple form, a warning naming accounts that two or more machines take (seen in the last day); 2026-12-24: 4.1.1, `kyomei-hook stop-failure`, which makes the account's usage due and tells the desktop of a hold; the live sessions of every member are counted, and the warning counts people · owed: the hook on a member's team folders, the story's gate |
| 4.3–4.5 | `usage-reporting-and-limits` | ◐ 4.3 built 2026-12-24: `report-usage` on each machine that chooses to, `team usage` by person · 4.4 ✗ dropped (no per-token cost on a subscription) |
| 4.6 | `daemon-hardening` | — |
| 4.7 | `client-version-uniformity` | — · **raised**, with S3 (review 2026-12-02) |
| 5.1, 5.2 | `mcp-delegate-and-plugin` | ✗ dropped — Zeo is the interface |
| 5.3–5.5 | `tui-web-and-api-surfaces` | ✗ 5.3, 5.4 dropped · 5.5 — (`kyomeid`'s HTTP API) |
| 5.6–5.9 | `profile-binding-and-env-delivery` | — · 5.8, 5.9 only; 5.6, 5.7 ✗ (Zeo's `claude_home` binds the account) |
| 5.10 | `wails-desktop` | ✗ dropped — Zeo is the interface |
| 5.11 | `badge-delivery-into-config-dir` | ◐ `deliver`, `redeliver`, `forget` (2026-12-01) and the systemd timer; a `deliver` that renews rewrites the account's other directories, and `deliver --json` answers `needs-login` (2026-12-02) · owed: its story — consumed by Zeo `0218`/`0219` |
| 2.11 | *(no slug)* | ✅ 0.11.0: an account with paid extra usage on, or not known to be off, is never an automatic target; `policy --allow-extra-usage` lifts it per folder |
| 2.13 | *(no slug)* | ✅ 0.11.0: room ÷ hours to the weekly reset; 2026-12-24: divided by the live sessions on the account |
| 2.14 | *(no slug)* | ◐ built 2026-12-24: when a plan ends -- the operator's date (`plan-ends`) and Claude's own answer (`/api/oauth/profile`) · owed: the real endpoint's answer for a cancelled account |
| 2.15 | *(no slug)* | ✅ 2026-12-24: when every account of a plan is full, in `quota` |
| 3.15 | *(no slug)* | ✅ 2026-12-24: a member is a machine, `team person` says whose; `team revoke NAME` ends one, `--person` all of them |
| 1.8 | *(no slug)* | ✅ 0.12.0: a desktop notice from three days before a login ends, once a day; `loginExpiresAt` in `list --json` · open: whether the endpoint sends `refresh_token_expires_in` (the `renew` event's `loginExpiryGiven` says) |
| 2.10 | *(no slug)* | ✅ 0.12.0: `hold --config-dir DIR --for 4h`; ends by time alone, so no owner can leave it behind |
| 2.12 | *(added 2026-12-12 from the [competitor survey](../research/competitors-2026-12-12.md); no slugs yet)* | — |
| 6.x | *(triaged in Stage 6, no slugs pre-allocated)* | — · 6.1 deferred indefinitely; 6.3, 6.4 fold into 2.1 |

---

## Invariant coverage

Every invariant has a task that proves it. A row without one would be a good intention.

| Invariant | Proven by | Stage |
|---|---|---|
| I-1 · never replace the whole file | 0.1.1, 0.3 | 0 |
| I-2 · omit `refreshToken`, never a placeholder | 3.5.1 | 3 |
| I-3 · the three locks, in order | 0.4.1 (+ S1 on Windows) | 0 |
| I-4 · re-read the live credential before archiving | 0.5 | 0 |
| I-5 · the atomic switch sequence | 0.2.1, 0.8 | 0 |
| I-6 · never call `logout` | 1.6.2 | 1 |
| I-7 · never symlink or junction | 0.2.2 | 0 |
| I-8 · archive `oauthAccount` only | 0.6 | 0 |
| I-9 · no secret in plaintext | B.3.2, B.5.1, 0.7.2, 3.10 | B, 0, 3 |
| I-10 · only the designated machine renews; state carries the epoch | 3.2 | 3 |
| I-11 · compare-and-swap before renewing | 1.2 | 1 |
| I-12 · always persist the rotated token | 1.1.2, 1.3 | 1 |
| I-13 · health never 5xx on an empty pool | 4.6.3 | 4 |
| I-14 · no per-request rotation without affinity | 6.5 — **conditional** | 6 |
| I-15 · respect the polling budget | 2.1.2 | 2 |
| I-16 · signature verification fails closed | 3.12.3 | 3 |
| I-17 · audit propagates metadata, never content | 3.1.2, 3.11, 4.3 | 3, 4 |
| I-18 · badge life floor, kept fresh by kyōmei | 3.5.2, 3.6 | 3 |
| I-19 · encrypted vault backup with a rehearsed restore | 3.3.3, 3.4 | 3 |

---

## Team gap coverage

The six gaps the team scenario requires and **no existing project has**. Two of them changed state when
the fixed coordinator was adopted — they were exactly what the election existed to fill, and they
disappear when there is no election.

| Gap | Closed by | Stage |
|---|---|---|
| **F-1** · single-owner renewal | satisfied **by construction** — one machine, therefore one owner. Asserted by 3.2 | 3 |
| **F-2** · distributed lock | ❌ **cancelled** — nothing to lock between nodes when only one node writes | — |
| **F-3** · secure credential distribution | 3.5, 3.10 | 3 |
| **F-4** · revoke one person's access | 3.7, 3.8 — and the reason 3.13 is an escape hatch, not the path | 3 |
| **F-5** · who is using what, right now | 3.11 | 3 |
| **F-6** · client version uniformity | 4.7 — *distribute **and verify***, because the mechanism alone is not trustworthy | 4 |

---

## Open measurements

The six `⚠️` markers, and where each is resolved. Every one blocks a named task; none of them blocks
Stage B.

| # | Open question | Source | Blocks |
|---|---|---|---|
| S1 | The three locks on Windows — same files, same order, same semantics? | `03-technology.md §6` | 0.2.3, 0.4.1 |
| S2 | Does `SessionStart` fire before or after the credential read? | `06-interfaces.md §3` | 1.6.2 |
| S3 | Vault format migration policy | `01-product.md §7.1` | any vault schema change |
| S4 | Switch latency budget | `01-product.md §7.1` | the Stage 2 gate |
| S5 | Tailscale mesh — NAT traversal and latency | `02-architecture.md §5` | 3.1, therefore all of Stage 3 |
| S6 | Backup frequency and retention | `01-product.md §7.1` | 3.3.1 |

**A spike is closed when the `⚠️` is deleted from its source document**, not when a number is written
down here.
