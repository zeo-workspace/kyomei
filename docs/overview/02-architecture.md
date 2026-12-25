# 2 · Architecture

## 1. Keyring, not relay

Two ways to solve the problem in [Product §1](01-product.md). The choice is closed.

| | **Keyring** (chosen) | Relay |
|---|---|---|
| Where the credential lives | coordinator keeps the refresh; client receives the access | only on the server |
| Where traffic goes | **straight to Anthropic** | through the server |
| Latency | **zero** | +1.5 % to +71 %, measured |
| MCP tool search | preserved | preservable, if it forwards `tool_reference` byte for byte |
| **Remote Control** | preserved | **lost, no way back** (v2.1.198+) |
| If the service goes down | everyone carries on until the badge expires | nobody works |
| Already exists off the shelf | no | yes (CRS) |

The relay remains plan B. What took it off the table was [R9](../briefing/09-credential-without-refresh-token-experiment.md):
the client accepts a badge without a refresh token, so there is no reason to put a server in the path of
the request.

> **What would reverse the decision:** if throughput and a permanent in-memory vault became the
> bottleneck. Then Rust would come back to the table with it ([R10 §6](../briefing/10-language-decision.md)).

## 2. The two roles

```
┌─ COORDINATOR · one designated machine ───────┐
│  holds   refresh tokens of N subscriptions   │
│  does    renewal (single owner, by design)   │
│          quota reading  (user:profile)       │
│          account choice                      │
│          record of who is using what         │
│  hands   a 5–8 h badge, refreshToken         │
│          OMITTED, to whoever proves to be on │
│          the team                            │
│  keeps   encrypted backup of the vault,      │
│          off the machine                     │
└──────────────────────────────────────────────┘
                    │ Tailscale mesh
    ┌───────────────┼───────────────┐
┌───┴────┐     ┌────┴───┐      ┌────┴───┐
│ client │     │ client │      │ client │
│  Ana   │     │ Bruno  │      │ Carla  │
└────────┘     └────────┘      └────────┘
```

**The coordinator is a designated machine, not a movable role.** One always-on machine on the team runs
`kyomeid` with the vault; the others run the same binary in client mode. Changing coordinator is a
**manual procedure** (§4.3), not an election.

**The vault does not leave the designated machine.** Only the encrypted backup leaves — and it exists for
the day the machine does not come back. This literally preserves the line "refresh token never travels"
of §5.

> **This reverses the decision of session 5**, which planned an election by lease. The reason is spelled
> out in §4.1, and in one sentence: without a shared point of serialisation, two nodes that see the lease
> expired at the same time **both** take over with epoch N+1 — fencing only rejects a *lower* epoch — and
> both renew the same single-use refresh token.

## 3. The two tokens that are never confused

An easy and expensive mistake: using the same object for both things.

| | **Invite** | **Badge** |
|---|---|---|
| What it proves | that you are on the team | that you may talk to Anthropic |
| Who issues it | the coordinator, once per person | the coordinator, on demand |
| Lifetime | long, until revoked | 5–8 h |
| Revocable | ✅ **individually** | expires on its own |
| Where it lives | client config | `~/.claude/.credentials.json` or environment variable |

If the invite **is** the badge, removing someone from the team brings everyone down. That is exactly what
happens when `setup-token` is handed out (§6).

## 4. The designated coordinator — epoch, fencing and manual failover

### 4.1 Why designated, and not elected

The danger of two simultaneous coordinators (*split-brain*) is not slowness: it is that **both renew the
same single-use refresh token and kill the account permanently**. Badly resolved consensus here is
irreversible damage — and that is what rules out the election.

**Election by lease was designed and discarded.** It breaks on a simple question: *where does the lease
live?* If A and B see the lease expired at the same time, both take over with **the same** epoch N+1.
Fencing rejects a *lower* epoch, not an *equal* one — so it accepts both. For "taking over" to be a
decidable operation a **linearisable compare-and-set** (`SET epoch=N+1 IF epoch==N`) is needed, and that
requires a shared store the design did not have.

⚠️ **The intuitive mitigation does not work**, and it is worth recording so that it is not proposed again:
*"shield it with the CAS of [I-11](05-invariants.md)"* fails because that CAS is **per process, against
the local vault**. Two coordinators have two vaults; each sees its own snapshot unchanged and renews.

The three architectures compared:

| | **Fixed** *(chosen)* | Embedded Raft | Designated store + election |
|---|---|---|---|
| Epoch tie | there is no election | impossible by construction | the CAS arbitrates |
| Where the vault lives | **only on the designated machine** | replicated on every node | in the store |
| Does the refresh token travel? | **never** | yes, to everyone | yes, to the current coordinator |
| Renewal availability | the designated machine up | **quorum** — 2 of 3 nodes | the store up |
| Failover | manual, from backup | automatic | automatic |
| Cost in Phase 3 | ~2 wk | higher, and it is where Go loses to Rust | ~same as Raft, with the fragility of the fixed one |

What decided it: Raft buys automatic failover by paying with **quorum** — two laptops closed and nobody
renews — and forces the refresh token to exist on every machine, against §5. The designated store has
the same fragility as the fixed one and still keeps election, epoch and fencing to test. **The fixed one
removes the most expensive failure mode of the project instead of managing it.**

What is lost is automatic failover. The cost is bounded and known: whoever already has a badge keeps
working for up to 8 h (§8), and the manual procedure of §4.3 fits within that time.

> **What would reverse the decision:** the team coming to depend on 24/7 renewal with nobody available
> to carry out the failover — that is, growing to the point where the manual procedure no longer fits in
> the 8 h window. Then Raft comes back to the table, with the cost of quorum accepted.

**Effect on the catalogue:** **F-1** (renewal with a single owner) becomes satisfied *by construction* —
there is one machine, so there is one owner. **F-2** (distributed lock) **is no longer needed**: there is
nothing to lock between nodes when only one node writes.

### 4.2 The mechanism — epoch and fencing survive

Without election, one two-coordinator scenario still remains: **the manual failover**. You promote
machine B, and machine A comes back from repair with the service still enabled.

```
1. On startup, the coordinator READS the epoch from the vault and INCREMENTS it.
2. Every state it publishes carries the current epoch.
3. FENCING: a client REJECTS state or a badge with an epoch lower than the highest it has seen.
4. STARTUP GUARD: before renewing anything, the coordinator asks the mesh.
   Seeing an epoch higher than its own, it does NOT take over — it logs and exits with code 3.
```

**Steps 3 and 4 have different reaches, and the difference matters.** The fencing of step 3 protects the
*clients*: they stop accepting a zombie. It does **not** stop the zombie from calling Anthropic and
burning a refresh token, because that call goes through no client at all. What covers that is step 4 —
and step 4 is *best-effort*: a zombie cut off from the mesh asks nobody.

> **So step 0 is procedural, and it is what actually carries the guarantee:** the failover of §4.3
> **disables** the old coordinator before promoting the new one. Epoch and fencing are the safety net
> for when that step is forgotten — not substitutes for it. It is written this way because pretending
> otherwise is how an account gets lost.

### 4.3 The manual failover

A procedure, not a feature. It must be written down and **have been rehearsed** before it is needed.

```
1. DISABLE the old coordinator   (systemctl --user disable --now kyomeid)
   Unreachable? Remove it from the Tailscale ACL — that is what stops the zombie from coming back on its own
2. Restore the encrypted backup of the vault on the new machine
3. Start kyomeid there             → the epoch increments on its own (§4.2, step 1)
4. Point the clients at the new address
5. Check: `kyomei list` on each client shows the new epoch
```

**Acceptable window: 8 h**, which is the lifetime of the badge already handed out. Within it nobody stops
working.

**Vault backup**, which is what makes step 2 possible: encrypted, off the designated machine, and with
**tested restoration** — a backup never verified is a backup that does not exist. That is
[I-19](05-invariants.md).

### 4.4 Coordinator operating rules

| Rule | Reason |
|---|---|
| Only the designated machine renews a refresh token | it is the only irreversible operation |
| Before renewing: re-read the token from the vault, compare it with the snapshot, and **skip if it has already changed** | compare-and-swap: a straggler does not force a second rotation ([R13 §4](../briefing/13-community-findings.md)) |
| Persisting the result in a **serialised queue of its own** | coalescing the renewal is not enough; the write needs its own ordering (teamclaude PR #96) |
| The epoch goes into the state **from the first commit** | the manual failover needs it from day 1, and adding it later is a refactoring |

> ⚠️ **`singleflight` does not solve this.** It only collapses calls that overlap in time. The stale 401s
> arrive staggered, after the leader has cleared the promise — and each straggler forces its own
> renewal. **N stale 401s → N rotations.** The correct pattern requires the CAS under the lock.
> Detail in [Technology §3](03-technology.md).
>
> With the fixed coordinator that CAS becomes **sufficient**, and not just necessary: there is only one
> vault, so the snapshot it compares is the real state of the account. That was exactly what was missing
> in the design with election.

## 5. The mesh

> **Superseded on 2026-12-02** by the [tunnel coordinator proposal](../TEAM-COORDINATOR-PROPOSAL.md),
> accepted and implemented: members who are other people, an agnostic transport published first through
> Cloudflare Tunnel + Access, requests signed per member and the badge encrypted to each member's key
> (HPKE), so that the transport never carries a usable token. The text below is the record of the
> previous decision; the table of what travels still holds.

**Tailscale, not Headscale.** Headscale requires a server with a public IP — it does not eliminate the
cloud, it only changes who runs it. Tailscale gives per-node identity, NAT traversal and ACLs without a
server of our own.

> ⚠️ **not measured.** No probe in the briefing touched the mesh: neither NAT traversal between the team's
> real machines, nor latency. It is a design decision, not a result. The first experiment of
> [Phase 3](07-roadmap.md) should be this one.

With the fixed coordinator, the mesh became simpler than it would have been: it carries badges and
metadata **from a known address**, without needing to discover who is in charge.

**What travels on the mesh:**

| Travels | Never travels |
|---|---|
| badges (access token, short-lived) | **refresh tokens** — not encrypted, not during failover |
| session metadata: `pid`, start, client version, **hash** of the `cwd` | real path, project name |
| quota percentage per account | prompt or response content |
| the coordinator's current epoch | — |

> **Changed on 2026-12-24, by choice of the operator.** A refresh token now leaves the designated machine in
> one case: `kyomei team successor` names a member that may stand in, and that member gets a copy of the
> accounts named, sealed to its own key. It is off until somebody asks for it. What keeps two machines
> from renewing with the same token is the linearisable step §4.1 found missing: a small Worker that
> holds no credential and numbers every renewal before it is made
> ([the member proposal, §10.7](../TEAM-MEMBER-PROPOSAL.md)). Without a successor, all of this section holds.

The first line on the right became **literal** when the fixed coordinator was chosen: the vault is not
replicated, and the encrypted backup leaves by another path, out of band ([I-19](05-invariants.md)) —
not over the mesh.

The rule "auditing propagates metadata, never content" preserves reason no. 1 for having chosen the
keyring. The anti-model is ccflare, with full prompt history in SQLite without authentication.

## 6. Three badge delivery modes

Measured in [R15 §2](../briefing/15-the-three-doors-measured.md). The client chooses by what the surface
allows.

| Mode | How | Serves | Cost |
|---|---|---|---|
| **File** *(main)* | writes `~/.claude/.credentials.json`, `refreshToken` omitted | **editor** — it is the only one that allows an account swap in a live session | requires lock, merge and atomic write: all of [Phase 0](07-roadmap.md) |
| **Environment** | `ANTHROPIC_AUTH_TOKEN=<badge>` | CLI, headless, CI | writes no file at all. But the extension host's environment is fixed at editor startup — it does not work for a live swap |
| **`setup-token`** *(escape hatch)* | 1-year token in `CLAUDE_CODE_OAUTH_TOKEN` | machine off the mesh, CI, contingency | **F-4 dies**: there is no revocation UI. See below |

**Delivering is not a one-off.** The badge lasts 5–8 h and the client **has no timer**: it renews nothing
on its own, nor does it notice expiry ([R11](../briefing/11-long-session-and-renewal-margin.md)).
Keeping the badge alive is recurring work for kyōmei — every 5–8 h, per machine, and in *file* mode that
means the whole atomic sequence of [I-5](05-invariants.md) with a live session. Floor and threshold rules
in **I-18**.

### 6.1 Why `apiKeyHelper` is not on the list

It sends its output in **`X-Api-Key` and `Authorization: Bearer`**. The presence of `X-Api-Key` makes the
server judge the value as an API key, and an `sk-ant-oat01-…` is not a valid API key — response
`Invalid API key`. The doors that send only `Bearer` accept **the same token, unchanged**.
Measured in [R15 §2.2](../briefing/15-the-three-doors-measured.md).

### 6.2 Why `setup-token` is an escape hatch and not a foundation

It dissolves the problem that F-1 and F-2 addressed — a token that does not rotate has nothing to be
burned, so it needs neither a single owner nor a lock. But:

> It lasts **one year** and **there is no per-grant revocation UI**. The only action is *"Log out of all
> devices"*, which brings everyone down. **Whoever leaves the team takes the access with them.**

And the scope is `user:inference` only: the bearer **cannot read quota** (`/api/oauth/usage` → 403,
`user:profile` is missing). That is good as privilege separation, and bad as the only path.

## 7. Sensors — what is already native

Do not build what the platform provides ([R14](../briefing/14-claude-code-native-surfaces.md)).

| We need to know | Native sensor |
|---|---|
| The request hit a rate limit / overload / auth error | hook **`StopFailure`**, matchers `rate_limit`, `overloaded`, `authentication_failed`, `oauth_org_not_allowed`, `billing_error` |
| Someone ran `logout` (anti-pattern no. 1) | hook `SessionEnd`, matcher `logout` |
| Another manager touched the config | hook `ConfigChange` |
| Who is using what, right now | read `~/.claude/sessions/{pid}.json` |
| Which client version each machine runs | the `version` field of the same file |
| Make the version uniform across machines | `managed-settings.json` with `requiredMinimumVersion` / `requiredMaximumVersion` — **no code** |

⚠️ **Limit of `StopFailure`:** *"output and exit code are ignored"*. It neither blocks nor decides — it
only causes a side effect. The request **has already failed** when the hook runs, so the swap it triggers
applies to the **next** message. Acceptable, because the swap takes effect in a live session.

## 8. Failure modes

| Failure | What happens | What the design guarantees |
|---|---|---|
| Coordinator goes down and comes back quickly | clients carry on with the badge in hand | nothing to do: the useful window is **8 h** and most outages fit in it |
| Coordinator goes down and **does not come back** | manual failover (§4.3) within the 8 h | encrypted backup and rehearsed restoration ([I-19](05-invariants.md)). ⚠️ **It is human work** — the price accepted when choosing the fixed coordinator |
| Old coordinator comes back as a zombie, after the failover | tries to publish state with an old epoch | **rejected by fencing** on the clients, and stopped by the startup guard before renewing (§4.2) |
| Zombie cut off from the mesh, with the service enabled | sees nobody, thinks it is the coordinator | ⚠️ **no technical defence** — covered by step 1 of the failover: disable it, or remove it from the ACL |
| Two simultaneous coordinators | — | **does not happen by design**: only one machine runs in coordinator mode |
| Mesh goes down for a client | it is left without a new badge | `setup-token` escape hatch, if authorised |
| Badge expires before reissue | the request goes out and gets a **401**; the user loses a turn | credential **intact** — the absent field guarantees nothing is erased (I-2). Reissue threshold in I-18 |
| Two concurrent renewals | — | CAS under the lock: the second sees the new token and skips. With a single vault the CAS is **sufficient**, not just necessary (§4.4) |
| Empty pool | healthcheck answers **200 with a degraded state** | ⚠️ **never 5xx** — a 503 with 0 accounts causes a restart loop in the supervisor |
| Account with `invalid_grant` | explicit quarantine, out of rotation | visible failure, not silent |
| Ban detected | auto-pause of the account | `StopFailure` matchers, with the caveat that **403 is indeterminate, only 401 is conclusive** |
