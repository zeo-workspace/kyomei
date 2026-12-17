# 7 · Roadmap

> Ordered by **value ÷ complexity**, with each phase delivering something usable.
> The `R-nn` and `F-n` codes refer to the catalogue of 98 features in
> [R7 §2](../briefing/07-feature-catalogue-and-schedule.md).
> **Total ~11 weeks.** Phases 0–2 hold for any design; the fork in the road starts at 3.

| Phase | Duration | Delivers |
|---|---|---|
| [0 · Foundation](#phase-0) | 1 wk | correct and tested local swap |
| [1 · Do not lose accounts](#phase-1) | 1 wk | renewal, idle accounts included |
| [2 · Decide](#phase-2) | 2 wk | quota, projection, suggestion — **already beats claude-swap** |
| [3 · Coordination](#phase-3) | 2 wk | **makes the team possible** |
| [4 · Operate](#phase-4) | 2 wk | quota per person, ban detection |
| [5 · Surfaces](#phase-5) | 3 wk | MCP `delegate`, TUI, web, Wails, plugin |
| [6 · Refinements](#phase-6) | no deadline | what blocks nothing |

Phase 3 dropped from 3 to 2 weeks, and the reason is not optimism: by adopting the **fixed
coordinator** ([Architecture §4.1](02-architecture.md)), election, lease and state transfer left the
scope. **F-2** (distributed lock) ceased to exist and **F-1** came to be satisfied by construction.

What came in its place is smaller, but not free: **vault backup with a rehearsed restore** (I-19) and
the **manual failover procedure**. That was the trade — automation for procedure. Two deliveries that
were already missing also came in: **proactive badge reissue** (I-18, because the client does not renew
on its own) and a **signed release** (I-16, mandatory as soon as the binary leaves this machine for two
others).

---

<a id="phase-0"></a>
## Phase 0 — Verifiable foundation · ~1 week

Prove that the local swap is correct **before** anything distributed.

| Delivery | Features | Invariant |
|---|---|---|
| `mcpOAuth` invariance test — **written first, before the code** | R-12 | I-1 |
| Merge by key + atomic write (`temp` → `fsync` → `rename`) | R-11, R-12 | I-1, I-5 |
| The three locks, in Claude Code's order | R-10 | I-3 |
| Re-read the live credential before archiving | — | I-4 |
| **Refuse to write if the target is a symlink or junction** | — | **I-7** |
| Local vault per slot, encrypted at rest | R-09 | **I-9** |
| Archive only `oauthAccount` from `.claude.json` | — | I-8 |
| Import the existing credential, without a browser | R-16 | — |
| Swap account by number, e-mail or nickname | R-48, R-49 | — |
| CLI with versioned JSON and exit codes | R-55, R-57 | — |

**Definition of done:**

> 100 swaps in a loop, with a Claude Code session **open during the test**, and at the end: identical
> `mcpOAuth` keys, **no empty value**, no server gone missing, no entry without `refreshToken`.

Compare **keys and values, not bytes** — MCP tokens renew on their own and a `sha256sum` test would
fail healthy runs (I-1).

> Phase 0 was **not** eliminated by R15's authentication doors: they are environment variables, and
> the extension host's environment is fixed at the editor's startup. Swapping accounts in a live
> session still requires writing to the file. [R15 §2.3](../briefing/15-the-three-doors-measured.md)

---

<a id="phase-1"></a>
## Phase 1 — Do not lose accounts · ~1 week

The most reported problem of the whole survey: idle accounts go stale.

| Delivery | Features | Invariant |
|---|---|---|
| Renew on use + persist the rotated token | R-18, R-23 | I-12 |
| **Renew idle accounts** | R-19 | I-12 |
| Compare-and-swap under the lock + persistence queue | R-20 | **I-11** |
| Quarantine of an account with `invalid_grant` | R-22 | — |
| Detection of the active account by content hash, with no state file | R-15 | — |
| **Minimal `kyomei-hook` + `logout` alarm** (`SessionEnd`, matcher `logout`) | — | **I-6** |

The `logout` alarm comes in here, and not together with the other hooks of phase 5, because `logout`
revokes the **whole family** of tokens (I-6): it is the cheapest damage to detect and the most
expensive to suffer. The binary is tiny — [1.5 s shared](06-interfaces.md) among all the
`SessionEnd` hooks.

**Definition of done:** an account left idle for 7 days stays alive. And 20 concurrent renewals fired
on purpose produce **one** rotation, with the other 19 exiting through one of the two branches and
**saying which**: `renew-skipped-cas` or `renew-skipped-cooldown`. At least one has to be `-cas`,
otherwise the compare-and-swap was never exercised and the test is green by accident
([Technology §7](03-technology.md)).

---

<a id="phase-2"></a>
## Phase 2 — Decide with information · ~2 weeks

| Delivery | Features | Invariant |
|---|---|---|
| Read quota with a measured polling policy (AIMD, jitter) | R-39, R-41 | **I-15** |
| Weekly projection (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) | R-43 | — |
| Quota per model family | R-42 | — |
| Choose an account by headroom and by nearest reset | R-26, R-27 | — |
| `disable` / `enable` | R-54 | — |
| NDJSON event stream | R-56 | — |
| **`suggest` — suggest the swap instead of executing it** | new | — |
| systemd `--user` unit | R-68 | — |

> **From here on the product already beats claude-swap for individual use.
> If the team does not go ahead, stop here** — and the project will have been worth it.

⚠️ When installing the systemd unit, three details that have already killed rotation for 36 h without
anyone noticing: `SuccessExitStatus=0 2` — **without the `3`**, which is "blocked" and must stay red
([Interfaces §1.1](06-interfaces.md)) · `OnCalendar=` (not `OnBootSec=`, which in a `--user` manager
anchors to the system boot and never fires) · `loginctl enable-linger` if the operation is 24/7.
([R6 §4.5](../briefing/06-handoff-and-project-brief.md))

---

<a id="phase-3"></a>
## Phase 3 — The coordination service · ~2 weeks · ⚠️ turning point

Where the team requirement comes in. Without this phase, the pool destroys itself.

| Delivery | Features | Invariant |
|---|---|---|
| Tailscale mesh between nodes — ⚠️ **measure first**, nothing has been probed | — | — |
| **Designated coordinator**: epoch, fencing on the client, startup guard | F-1 | **I-10** |
| **Encrypted vault backup + rehearsed restore** | — | **I-19** |
| **Manual failover procedure**, written and rehearsed once | — | I-19 |
| Badge issuance: `refreshToken` **omitted** | F-3 | **I-2** |
| **Proactive reissue before expiry** — the client has no timer | — | **I-18** |
| Per-person invite, distinct from the badge | R-76, R-84 | — |
| **Revoke one person without bringing down the others** | **F-4** | — |
| Authentication on the management API (a static token per person is enough) | R-83 | — |
| Encrypted credential distribution | R-14 | I-9 |
| Who is using what, right now — reading `~/.claude/sessions/` | **F-5** | I-17 |
| **Signed release** — SHA-256 manifest + `cosign`/`minisign`, verification **fails closed** | — | **I-16** |
| `setup-token` escape hatch, with an explicit warning about F-4 | — | — |

**Out of scope, by decision:** election, lease and state transfer between nodes. **F-2** (distributed
lock) was cancelled — there is nothing to lock between machines when only one writes.

The **signed release** appears in this phase, and not earlier, for a simple reason: this is where the
binary stops running only on the machine that compiled it and starts being installed on two others.
Before that there is nothing to verify; from here on, distributing an unsigned binary is distributing
attack surface.

**Definition of done:** three machines, one week, **zero `invalid_grant`**. And four more one-off
proofs:

1. **Manual failover rehearsed end to end**, timed: restore the backup on a clean machine, bring up
   `kyomeid` there and issue a valid badge — **within 8 h**, with room to spare (I-19). Rehearsal
   recorded with a date.
2. **The zombie is stopped.** Bring up the old coordinator after the failover: the clients refuse the
   old epoch, and it itself refuses to renew and exits with code 3 (I-10).
3. An open session crosses the badge's expiry **without a single 401** — the reissue arrived first
   (I-18).
4. A binary with a tampered or missing signature is **refused** at installation (I-16).

> Proof 1 is the one that replaces the automatic failover the architecture gave up having. **"It is
> documented" does not count** — what counts is having executed it, with the date visible in
> `kyomei doctor`.

---

<a id="phase-4"></a>
## Phase 4 — Operate as a team · ~2 weeks

| Delivery | Features | Invariant |
|---|---|---|
| **Ban detection with auto-pause** — `StopFailure` matchers | R-85 | — |
| Concurrent session warning | R-87 | — |
| Quota and usage attribution per person — a **report**, not billing | R-77, R-79 | I-17 |
| Cost limit per person and per model | R-78, R-82 | — |
| Scheduled health test per account | R-88 | — |
| Daemon with a single-instance lock + atomic `status.json`, **health 200 with an empty pool** | R-69 | **I-13** |
| Version uniformity: distribute and **verify** the managed settings | F-6 | — |

⚠️ On ban detection: **403 is indeterminate, only 401 is conclusive**
([R13 §3.7](../briefing/13-community-findings.md)). Pausing on a 403 alone produces a false
positive.

⚠️ **On F-6, an incidental finding that changes the design:**
[R11 §6](../briefing/11-long-session-and-renewal-margin.md) recorded connections to
`downloads.claude.ai:443` in **every** run, even though `DISABLE_AUTOUPDATER=1` **and**
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` were set. The two variables do not deliver what they
promise. So making the version uniform through an environment variable **does not work** — which is
why the delivery says *distribute and **verify***: the managed settings' `requiredMinimumVersion`/
`requiredMaximumVersion` is the mechanism, and the verification exists because the mechanism is not
reliable on its own.

---

<a id="phase-5"></a>
## Phase 5 — Surfaces · ~3 weeks, parallelisable

None blocks the others; each one is a USE flag of the ebuild.

| Delivery | Features |
|---|---|
| **MCP server with `delegate`** — the most valuable feature of the survey | R-62, R-63, R-64 |
| **Claude Code plugin** packaging hooks + MCP + commands + skills — includes the `kyomei-hook` already made in [phase 1](#phase-1) | new |
| TUI | R-58 |
| Local web served by the daemon | R-59 |
| REST + SSE | R-60, R-61 |
| Committable `.claude-profile`; directory → account binding | R-50, R-51, R-52 |
| `env --ide vscode\|cursor` | R-66 |
| **Wails** — the desktop installable | R-67 |
| Delivery via `ANTHROPIC_AUTH_TOKEN` for CLI/CI | new, from R15 |

**Mandatory order:** CLI (already done) → TUI → Web → Wails.

---

<a id="phase-6"></a>
## Phase 6 — Refinements · no deadline

R-21 (keepalive that opens a new 5 h window at the reset) · R-24 (stickiness — **it is where
[I-14](05-invariants.md) lives**: it only comes into existence, and then becomes mandatory, if there is
ever a request path) · R-35 (circuit breaker) · R-37 (storm control) · R-40 (passive quota, with the
minimal ~10-token request) · R-45 (`stream_terminal_state`) · R-47 (health score) · R-73 (complete
`--doctor`) · R-93 (live model discovery).

---

## Cut, and why

| Feature | Reason |
|---|---|
| R-80 · LDAP | identity for 10 known people does not justify a directory |
| R-81 · redemption cards | resale mechanics, and resale is out ([Product §5](01-product.md)) |
| R-72 · multi-pod PostgreSQL | SQLite is enough; it comes back if there is more than one coordination node |
| R-74 · own auto-update with SHA-256 | the platform already does it. What is left is distributing and verifying the policy |
| R-04 · MITM over Claude Desktop | large surface, small benefit |
| R-90 · outbound IP rotation | see [Product §5](01-product.md) |

## The 40 unallocated

[R12](../briefing/12-technical-sheets-and-catalogue.md) lists **40 of the 98 features with no phase**.
They are not an oversight: most belong to group K (breadth — other providers, other CLIs, protocol
translation) and do not serve this project's problem. **Triaging them is a task for phase 6**, not
before.
