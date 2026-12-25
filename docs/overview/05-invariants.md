# 5 · Invariants

> **How to use this.** Each rule has the **damage it prevents** and **how to test it**. These are not
> good practices — they are conditions under which the project does not destroy someone's credential.
> Almost all of them were born from real damage, our own or surveyed in the field.
>
> Whoever implements this: read this whole page before the first line of `internal/credential`.

---

## I-1 · Never replace `.credentials.json` wholesale

The file keeps `mcpOAuth` alongside the account. On this machine that is **7 MCP servers**. Replacing
the file wipes all of them.

**Do:** merge by key — swap `claudeAiOauth`, **preserve** `mcpOAuth` and everything else.

**Test:** compare the **list of keys** *and* **non-empty values**, before and after.

```bash
jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json
```

| Observation | Diagnosis |
|---|---|
| same keys, different values | **healthy** — MCP tokens renew on their own (1 h TTL on the Cloudflare servers) |
| key missing | **damage** — it is what the `logout` caused |
| key present, value empty | **partial damage** — the damage that the list of keys alone does not catch |

> ⚠️ **Do not compare the block's `sha256sum`.** It gives a false positive: it was observed live
> changing from `786d3c8f…` to `664fc713…` with no account swap at all, just from the hourly renewal of
> the MCP tokens.
> ([R6 anti-pattern 1](../briefing/06-handoff-and-project-brief.md), [R9 §3](../briefing/09-credential-without-refresh-token-experiment.md))

---

## I-2 · Omit `refreshToken`. Never write a dummy value

It is counter-intuitive, and that is why it is the mistake people make.

| What the agent writes | What Claude Code does |
|---|---|
| field **absent** | sends the request normally. **Never tries to renew** |
| invalid **placeholder** | tries to renew, fails, and **wipes the badge just delivered** |

Measured: in the placeholder case, `accessToken` went from 33 to 0 characters, `expiresAt` to 0, and the
file dropped from 317 to 174 bytes — **with all six keys still present**. Zero requests sent.

A placeholder looks more complete and safer. It is what destroys the credential.
([R9 §3](../briefing/09-credential-without-refresh-token-experiment.md))

**Corollary — measured in [R11](../briefing/11-long-session-and-renewal-margin.md):** there is no
lead-time margin to respect because **there is no timer**. 2 h 15 min of live session were measured
with the badge expiring in the middle: zero events, credential intact, `mtime` never changed. Claude
Code renews at exactly two moments — **when opening the session** and **when making a request** — and at
no other.

Two consequences follow that change the design, not just the documentation:

1. **The client never renews on its own.** Keeping the badge fresh is kyōmei's job, not its. See
   **I-18**.
2. **An expired badge, without the field, destroys nothing.** It is sent and refused with 401 (R11 §4).
   The worst case is one lost request — that is what makes a delay by the agent tolerable.

---

## I-3 · The three locks, in Claude Code's order

```
acquire:  .oauth_refresh.lock  →  .claude.lock  →  .claude.json.lock
release:  reverse order
```

It is the only real defence against a race with a live session. An order different from Claude Code's
produces deadlock; no lock produces a corrupted credential.

**Test:** 100 swaps in a loop with a Claude Code session open throughout the test.

---

## I-4 · Re-read the live credential before archiving

Between **reading** and **writing**, the live session may have rotated the refresh token. Since these
tokens are single-use, saving a stale snapshot **invalidates the new one**.

**Never use an in-memory snapshot to archive the outgoing profile.** Re-read from disk, under the lock.

---

## I-5 · The atomic swap sequence

Literal order. Step 7 is the one missing when you only think about "doing a merge".

```
1. acquire the locks, in the order of I-3
2. RE-READ the live credential from disk               ← I-4
3. archive the outgoing profile, from that read
4. merge by key: replace claudeAiOauth,
   PRESERVE mcpOAuth                                   ← I-1
5. write to a temporary file in the SAME directory
6. fsync
7. rename() over the original                          ← atomic
8. release the locks in reverse order
```

Without the `rename()`, a process killed midway leaves a **truncated credential** instead of simply
failing. The temporary file must be in the same directory, or the `rename` stops being atomic.

---

## I-6 · Never call `claude auth logout`

It revokes the **entire family** of tokens. A new login afterwards does **not** revoke — the asymmetry is
what makes the mistake irreversible. It was the incident that gave rise to half the precautions in this
document.

**Real-time detection:** `SessionEnd` hook with the `logout` matcher.

---

## I-7 · Never use a symlink for `.credentials.json`

Credential writes **replace the symlink** (Claude Code issue #76561). The link becomes a regular file
and the arrangement that depended on it breaks silently.

On Windows, the same applies with more force to **junctions**: treating them as a regular directory
**destroys the target**. It happened to Claude Code itself (2.1.218) and to claude-swap (PR #159).

---

## I-8 · Archive only the identity from `.claude.json`, not the file

The file holds project history, MRU, UI state and preferences. Measured: claude-swap stores
**232 KB per account**, of which only a fraction is identity.

Two kinds of damage: **swapping accounts swaps your work history along with it** — something nobody
asked for and that one only notices when missing a project from the list. And the larger the file, the
larger the window in which a concurrent write by the live session gets lost.

**Do:** read `.claude.json`, swap **only** `oauthAccount`, rewrite it with the same atomic `rename()`.

---

## I-9 · A secret never leaves in plain text

Found on this machine, in plain text, inside `teamclaude.json` and `tc-affinity.json`: the OAuth access +
refresh token pair **of both accounts**. Proxy tools write this naturally, in the working directory,
without warning.

| Rule | |
|---|---|
| Redaction **at the logger**, not at the call site | a forgotten `log.Info` must not be able to leak |
| No secret in `export`, `--json`, `--debug` or an error message | an `export` pasted into an issue leaks the account |
| A copy for documentation is redacted **preserving prefix and length** | `sk-ant-ort01…REDACTED…(108 chars)` teaches the format without exposing the value |
| A terminal capture (PTY) **never** goes back whole to the caller | write it to a `0600` file and extract with a reader. That is how the one-year token leaked into the transcript on 2026-08-07 ([R15 §7.1](../briefing/15-the-three-doors-measured.md)) |

**Test:** `gitleaks --no-git` over the whole repository, and over the artefact of any `export`.

---

## I-10 · Only the designated machine renews, and all state carries an epoch

The single irreversible operation in the system has **one** owner, and it is the designated machine —
not whoever won an election ([Architecture §4](02-architecture.md)).

```
state published with epoch < the highest ever seen   →  REJECTED by the client
coordinator that sees a higher epoch on the mesh     →  does NOT take over, exits with code 3
```

**Why the epoch survives even without an election.** It exists for **manual failover**: you promote
machine B, and A comes back from repair with the service enabled. At that instant there are two
coordinators — not because the design allows them, but because a human forgot a step.

**Know the reach of each half, because they do not cover the same thing:**

| | Protects | Does not protect |
|---|---|---|
| **Fencing** (client rejects) | the clients stop accepting the zombie | the zombie's call to Anthropic — it goes through no client at all |
| **Startup guard** (asks the mesh) | the common case: A comes back and sees B | the zombie **isolated** from the mesh, which has nobody to ask |

**So the invariant includes a human step:** the failover **disables** the old coordinator before
promoting the new one. Epoch and fencing are the safety net for whoever forgets — not the main
mechanism. Documenting the opposite would be prettier and less true.

**Test:** start two coordinators on purpose, with different epochs; the client accepts only the higher
one, and the lower one refuses to renew and exits with code 3.

---

## I-11 · Compare-and-swap before renewing

```
snapshot BEFORE locking  →  lock  →  if it changed, SKIP the upstream call
```

`singleflight` alone **does not solve it**: it only collapses what overlaps in time, and the stale 401s
arrive staggered. **N stale 401s → N rotations**, and each rotation burns the previous one's token.
Detail in [Technology §3](03-technology.md).

And persisting the result goes into a **serialised queue of its own** — coalescing the renewal is not
enough.

---

## I-12 · Persist the rotated token, always

Renewing rotates. If the vault is not rewritten at the end of the renewal, it ends up keeping a token
that is **already dead**, and the account drops on the next use.

The same goes for the renewal of idle accounts, which is precisely where it gets forgotten.

---

## I-13 · A healthcheck never returns 5xx for an empty pool

better-ccflare's mistake: 503 with 0 accounts causes a **restart loop** in the supervisor. The service is
healthy; it is the pool that is empty. They are different things.

**Do:** 200 with a degraded state in the body.

---

## I-14 · Without session affinity, do not rotate per request

Pure round-robin cost **+71 % latency** in the measurement, because it destroys the prompt cache. With
affinity, the same proxy cost +16 %.

It only applies if there is ever a request path. In the keyring, the rule becomes: **do not swap
accounts in the middle of a session without a reason**.

---

## I-15 · Respect the polling budget

`/api/oauth/usage` is throttled. Measured on 2026-08-07: **429 after ~12 reads within a few minutes**.

**Do:** ~28–30 requests per hour per token, with AIMD and jitter. Back off on receiving 429, and never
poll synchronously in the path of a user action.

---

## I-16 · Signature verification fails closed

A missing or invalid signature **refuses**. The reminder is caam's issue #59: the verification existed
and failed open, which is the same as not existing.

---

## I-17 · Auditing propagates metadata, never content

May travel: `pid`, session start, client version, **hash** of the `cwd`, quota percentage.

May not: real path, project name, prompt, response.

The anti-model is ccflare, with the complete prompt history in SQLite **without authentication**.
Preserving this rule is the no. 1 reason for having chosen the keyring over the relay.

---

## I-18 · A badge has a lifetime floor, and someone keeps it fresh

It follows from I-2: since the client **has no timer** and **does not renew on its own**, the badge
only stays good as long as kyōmei keeps it good.

| Rule | Value | Origin |
|---|---|---|
| Never **issue** a badge with less life than the floor | **30 min** | design decision — 6× the measured margin, with slack for an unsynchronised clock |
| Reissue proactively when less than the threshold remains | **60 min** | design decision |
| Margin at which the client itself would decide to renew | 5 min (between 5 and 6, measured) | [R11 §3](../briefing/11-long-session-and-renewal-margin.md) |

The access token is valid for 5–8 h, so the slack is enormous and the floor costs nothing. But a badge
delivered already nearly dead is actively dangerous: it falls inside the margin where the client tries
to renew, and that is where the damage of I-2 lives.

**Reissuing is a write like any other.** It happens with a live session, every 5–8 h, per machine — so
it goes through the whole sequence of **I-5**, with the locks of **I-3**. It is not a cheaper special
case.

**Cost of getting it wrong, and it is visible to the user:** if the badge expires before the reissue,
the request goes out and is refused with 401. Since `StopFailure` only acts on the **next** message
([Architecture §7](02-architecture.md)), the user loses **one turn**. There is no credential loss, but
there is friction — that is what the 60 min threshold exists to prevent.

**Test:** an open session crossing a badge's expiry; check that the reissue happened before, that
`mcpOAuth` survived (I-1) and that no request got a 401.

---

## I-19 · The vault has an encrypted backup, and the restore is rehearsed

It was born from a choice, not from damage: by adopting the **fixed coordinator**
([Architecture §4.1](02-architecture.md)), failover stopped being automatic. What replaces it is this
invariant — and a failover whose backup was never restored **is not a plan, it is a hope**.

The damage it prevents is the worst in the whole project: **losing the vault is losing the N
subscriptions**. Without the refresh tokens there is no renewal, no badge, and recovery means redoing
the browser login on every account — exactly the opposite of the product's no. 1 value item
([Product §4](01-product.md)).

| Rule | Reason |
|---|---|
| Backup **encrypted at rest**, with a key that does not live on the designated machine | a stolen disk is not a total compromise |
| **Off** the designated machine | a backup on the same disk is not a backup |
| **Does not travel over the mesh** — it goes out of band | preserves the line "the refresh token never travels" ([Architecture §5](02-architecture.md)); the copy of a chosen successor is the one exception, and it is no backup: it holds only the accounts named |
| Automatic and dated, with retention | a manual backup is a backup that did not happen |
| **Rehearsed restore**, with the date of the last rehearsal in view | it is the only step that proves the other four |

**Window it must meet:** 8 h — the life of the badge already delivered. Restoring more slowly than that
means the team stands idle ([Architecture §4.3](02-architecture.md)).

**Test:** restore the backup on a clean machine, start `kyomeid` there, and confirm that it issues a
valid badge. Rehearsal recorded, with a date — and the date appears in `kyomei doctor`.

⚠️ **Without a rehearsed restore, Phase 3 is not ready.** It is the step that the previous design, with
automatic failover, did without; by trading automation for procedure, it became mandatory.

---

## Phase 0 checklist

The definition of done, in one executable line:

> **100 swaps in a loop, with a Claude Code session open during the test, and at the end:
> the `mcpOAuth` keys identical, no empty value, no server gone missing, and no
> entry without `refreshToken`.**

Covers I-1, I-3, I-4, I-5 and I-8 at once. It is the first test to exist — **before** the code it
tests.

---

## Where each invariant is proved

An invariant with no phase that verifies it is a good intention. This table is the contract with the
[Roadmap](07-roadmap.md): **every row here has a corresponding deliverable there.**

| | Invariant | Phase | What proves it |
|---|---|---|---|
| I-1 | do not replace the file wholesale | [0](07-roadmap.md#phase-0) | 100 swaps: keys **and** non-empty values |
| I-2 | omit `refreshToken`, never a placeholder | [3](07-roadmap.md#phase-3) | badge issued without the field; no credential wiped |
| I-3 | the three locks, in order | [0](07-roadmap.md#phase-0) | 100 swaps with a live session, no deadlock |
| I-4 | re-read the live credential before archiving | [0](07-roadmap.md#phase-0) | ditto |
| I-5 | atomic swap sequence | [0](07-roadmap.md#phase-0) | the process dying midway leaves no truncated file |
| I-6 | never call `logout` | [1](07-roadmap.md#phase-1) | `kyomei-hook` raises an alarm on `SessionEnd`/`logout` |
| I-7 | never symlink/junction | [0](07-roadmap.md#phase-0) | the write **refuses** when the target is not a regular file |
| I-8 | archive only `oauthAccount` | [0](07-roadmap.md#phase-0) | project history intact after the swap |
| I-9 | a secret never in plain text | [0](07-roadmap.md#phase-0) and [3](07-roadmap.md#phase-3) | `gitleaks --no-git` on the repo and on the `export` artefact |
| I-10 | only the designated machine renews; state carries an epoch | [3](07-roadmap.md#phase-3) | two coordinators on purpose: the client accepts only the higher epoch |
| I-11 | compare-and-swap before renewing | [1](07-roadmap.md#phase-1) | 20 concurrent → 1 rotation |
| I-12 | persist the rotated token | [1](07-roadmap.md#phase-1) | an account idle for 7 days stays alive |
| I-13 | healthcheck never 5xx for an empty pool | [4](07-roadmap.md#phase-4) | daemon with 0 accounts answers 200 degraded |
| I-14 | without affinity, do not rotate per request | [6](07-roadmap.md#phase-6) | **conditional** — only exists if there is a request path |
| I-15 | respect the polling budget | [2](07-roadmap.md#phase-2) | 1 h of polling without 429 |
| I-16 | signature verification fails closed | [3](07-roadmap.md#phase-3) | a binary with a missing/tampered signature is **refused** |
| I-17 | auditing propagates metadata, never content | [3](07-roadmap.md#phase-3) | inspection of mesh traffic: no real `cwd` |
| I-18 | the badge's lifetime floor | [3](07-roadmap.md#phase-3) | a session crosses the expiry without 401 |
| I-19 | vault with encrypted backup and rehearsed restore | [3](07-roadmap.md#phase-3) | restore on a clean machine and issue a valid badge |
