# 8 · Glossary

> Fixed vocabulary. These terms appear across the 15 reports and the direction documents with **this**
> meaning — using another one produces costly confusion, above all between *invite* and *badge*.

## Of the project

**kyōmei** · 共鳴, "resonance". The project. Technical identifier `kyomei`, without the macron, because
a Go *module path* is ASCII.

**Keyring** · The chosen architecture: the coordinator keeps the refresh tokens and hands out only
badges. Traffic goes straight to Anthropic. The opposite of *relay*.

**Relay** *(porteiro)* · The discarded alternative: nobody holds a credential, all traffic goes through
the server. It remains plan B. It costs latency and **kills Remote Control**.

**Coordinator** · The **designated machine** that holds the refresh tokens, renews and issues badges. It
runs the same binary as everyone, in `serve` mode. It is not elected: replacing it is a manual
procedure ([Architecture §4.3](02-architecture.md)).

**Successor** · A member the operator chose to stand in while the coordinator is away. It holds copies of
the accounts named, and gives them back ([the member proposal, §10.7](../TEAM-MEMBER-PROPOSAL.md)).

**Baton** · The right to renew, held by one machine at a time and for a few minutes at a time. With
successors it is kept by the **arbiter**, a Cloudflare Worker that holds no credential.

**Client** · Any node that consumes badges. The coordinator is one too.

**Badge** · A short-lived *access token* (5–8 h) handed out by the coordinator, **always without
`refreshToken`**. It is what goes into `~/.claude/.credentials.json` or into the environment variable.

**Invite** · The kyōmei credential that proves membership of the team. Long-lived, revocable
**individually**. **It is never the badge** — if it were, removing one person would take everyone down.

**Epoch** · A monotonic integer that identifies the coordinator's term. It increments on every startup,
and all published state carries it.

**Fencing** · The rule that makes the client **reject** state or a badge with an epoch lower than the
highest it has already seen. It exists for the **manual failover**: it covers the day the old
coordinator comes back from repair with the service enabled. It does not stop the zombie from talking to
Anthropic — what covers that is the *startup guard*, and before it the human step of disabling
([Architecture §4.2](02-architecture.md)).

**Startup guard** · The check the coordinator makes **before renewing anything**: if the mesh shows an
epoch higher than its own, it does not take over — it records `startup-guard-blocked` and exits with
code 3. It is *best-effort*: a zombie cut off from the mesh has no one to ask.

**Failover** · Here it is **manual**, and it is a procedure, not a feature: disable the old one → restore
the backup → bring it up → re-point the clients. It fits within the 8 h window of a badge's life
([Architecture §4.3](02-architecture.md)).

**~~Lease~~** · *Discarded.* It was the time-limited rental that would have sustained the election. It
fell together with it: without a linearisable store, two nodes take over with the same epoch N+1 and
fencing accepts both ([Architecture §4.1](02-architecture.md)). Recorded here because the term appears in
the briefing reports and in the history of sessions 4 and 5.

**Slot** · A numbered position in the local vault, with an optional nickname. `slot 1 = proton`.

**Quarantine** · The state of an account whose refresh token died (`invalid_grant`). It stays out of
rotation and **fails explicitly**, instead of silently. In the JSON it is `poolStatus`, not
`authStatus`: the cause is authentication, but the quarantine is **our reaction** to it
([Interfaces §1.3](06-interfaces.md)).

**Rotation** · ⚠️ **Overloaded word — always qualify it.** It means three distinct things, and confusing
them has already produced a badly written non-goal:

| Use | Means | Automatic? |
|---|---|---|
| **refresh token rotation** | Anthropic's server consumes the current token and issues another on every renewal | on the server's side, and it is the project's root cause |
| **account swap** *(prefer "swap")* | starting to use another subscription | **no** — it needs a human in the decision ([Product §5](01-product.md)) |
| **"being in the rotation"** | belonging to the set of eligible accounts | that is `poolStatus` |

**Renewing** is automatic and 24/7; **swapping** is not. When the text says only "rotation", read the
first sense.

## Of the platform

**`.credentials.json`** · Where the credential lives, in `~/.claude/` on Linux and
`%USERPROFILE%\.claude\` on Windows. **It keeps `claudeAiOauth` and `mcpOAuth` in the same file** — that
is the reason for invariant I-1. On macOS it is the Keychain, which is why macOS is out of scope.

**`.claude.json`** · The **identity** file, and note the asymmetry: it sits in the *home*, not inside
`.claude/`. It contains `oauthAccount` (who you are) and `machineID`.

**`mcpOAuth`** · The `.credentials.json` block with the MCP servers' tokens. On this machine, 7
servers. **Losing this is damage no. 1**, the one this project must not cause.

**`machineID`** · A 256-bit identifier in `.claude.json` — the "Device ID", sent with `account_uuid` and
`organization_uuid`. It lives inside `CLAUDE_CONFIG_DIR`, so a new config dir generates a new device.

**Refresh token** · The one that rotates. **Single-use**: renewing consumes the current one and issues
another. It is the root cause of this project's whole problem. Prefix `sk-ant-ort01-`, 108 characters.

**Access token** · The one that does **not** rotate. It lasts 5–8 h. Prefix `sk-ant-oat01-`, 108
characters.

**Renewal margin** · The remaining life below which Claude Code decides to renew on its own: **less
than 5 minutes** triggers it, 6 or more does not ([R11 §3](../briefing/11-long-session-and-renewal-margin.md)).
It matters for two opposite reasons: with `refreshToken` **present and invalid**, falling into that
margin is what erases the credential (I-2); with the field **absent**, nothing triggers — neither in
the margin nor after expiry. There is no background timer: the client only acts when **opening the
session** and when **making a request**. That is why keeping the badge fresh is kyōmei's job (I-18).

**`setup-token`** · A command that mints a **one-year** OAuth token, scope `user:inference` only. It is
not saved anywhere, does not disturb the existing credential, and **has no revocation UI** — which is
why it serves as an escape hatch and not as a foundation.

**`apiKeyHelper`** · A setting that runs a script to obtain the key. **It does not work for a
subscription badge**: it sends the output in `X-Api-Key` *and* `Bearer`, and the `X-Api-Key` makes the
server judge the token as an invalid API key. Measured in [R15 §2](../briefing/15-the-three-doors-measured.md).

**`CLAUDE_CONFIG_DIR`** · A variable that moves the configuration directory. It works in the CLI; **the
VSCode extension ignores it** (issue #30538).

**Managed settings** · Configuration with a scope stronger than everything else, in `/etc/claude-code/`
or `C:\Program Files\ClaudeCode\`. It is what provides `requiredMinimumVersion` /
`requiredMaximumVersion` — version uniformity without writing code.

**`StopFailure`** · A hook that fires when the turn ends on an API error. Matchers: `rate_limit`,
`overloaded`, `authentication_failed`, `oauth_org_not_allowed`, `billing_error`, and others.
**Output and exit code are ignored** — it does not decide, it only causes a side effect.

**Remote Control** · A feature disabled when `ANTHROPIC_BASE_URL` points at a non-Anthropic host (since
v2.1.198), **with no escape variable**. It is the real cost of any proxy, and one of the reasons the
keyring won.

## Of the catalogue

**`R-nn`** · One of the 98 features catalogued in [R7 §2](../briefing/07-feature-catalogue-and-schedule.md),
surveyed from 13 existing projects.

**`F-n`** · One of the 6 gaps that the team scenario requires and **no existing project has**
([R7 §3](../briefing/07-feature-catalogue-and-schedule.md)):

| | | State |
|---|---|---|
| **F-1** | renewal with a single owner | satisfied **by construction** — there is one machine, so there is one owner |
| **F-2** | distributed lock | ❌ **cancelled** — there is nothing to lock between nodes when only one node writes |
| **F-3** | secure credential distribution | phase 3 |
| **F-4** | **revoking one person's access** — what kills `setup-token` as the main path | phase 3 |
| **F-5** | a view of who is using what right now | phase 3 |
| **F-6** | client version uniformity | phase 4 |

F-1 and F-2 changed state when the fixed coordinator was adopted. They were the two gaps the election
existed to fill — and they disappear when there is no election.

**`I-n`** · An invariant of this project. See [Invariants](05-invariants.md).
