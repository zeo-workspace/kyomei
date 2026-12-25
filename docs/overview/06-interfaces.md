# 6 · Interfaces

> The CLI is the reference surface. TUI, web and GUI are clients of the same JSON contract.
> **If a feature exists only in the TUI, it is in the wrong place.**

## 1. CLI contract

### 1.1 The three rules

1. **`stdout` is data. `stderr` is diagnostics.** Always, in every command. That is what allows
   `kyomei list --json | jq` without filtering out noise.
2. **`--json` is global**, and the output carries `schemaVersion`. A consumer that does not check the
   version will break; a consumer that checks it degrades gracefully.
3. **The exit code is a result, not just an error.**

| Code | Meaning |
|---|---|
| `0` | acted successfully |
| `1` | error |
| `2` | **nothing to do** — not a failure |
| `3` | blocked (lock, quarantine, lost epoch) |

> The `2` exists for a concrete operational reason: in a systemd unit, without
> `SuccessExitStatus=0 2`, the **most common** case — "nothing to do" — would be marked as a failure,
> and the operator would learn to ignore the red.
>
> **And the `3` is left out on purpose.** "Blocked" is not routine: a stuck lock, an account in
> quarantine or a lost epoch are exactly the situations in which someone needs to look. Absolving it in
> `SuccessExitStatus` would make a permanent quarantine stay green forever — the same mistake the `2`
> avoids, in the opposite direction.

### 1.2 Commands

The right-hand column is the [phase](07-roadmap.md) in which the command comes into existence. **A
command with no phase is an orphan command** — either it enters a roadmap, or it leaves this list.

```
                                                                      phase
kyomei list                     accounts, quota, health                0  (quota in 2)
kyomei which                    which account is active now            0
kyomei switch <n|alias|email>   manual swap                            0
kyomei alias <n> <name>         nickname                               0
kyomei import                   imports the existing credential,       0
                                no browser
kyomei renew [<n>|--idle]       renews; --idle covers idle ones        1
kyomei suggest                  suggests the swap, does NOT run it     2
kyomei disable|enable <n>       holds the account out of rotation      2
kyomei plan-ends <n> <date>     when the account's plan stops working, 2  (done 2026-12-24)
                                so that it is used up before
                                (none: clears it; alone: lists them)
kyomei watch                    NDJSON event stream                    2
kyomei doctor                   diagnosis and repair                   2  (complete in 6, R-73)
kyomei export [<n>...] --out F   passphrase-encrypted file (argon2id);  3  (manual, brought
                                full = move (the source stops              forward on 2026-12-02;
                                renewing); --access-only = copies badges   the automatic one is 3.3)
kyomei restore <file>           merges an export into the vault;       3
                                exit 2 = nothing newer
kyomei reactivate <n>           exported account renews here again     3
kyomei restore --host <n>       the host gets <n>'s full login back;   3  (added 2026-12-17 for
                                the vault stops renewing it               Zeo §6.79, hub
                                                                          SPIKE-6.79-6.82.md)
kyomei move-dir <old> <new>     re-keys a moved folder's records;      3  (added 2026-12-17 for
                                dry run unless --apply                    Zeo §6.82)
kyomei hold --for <time>        keeps a folder on its account a while  2  (done 2026-12-20)
kyomei prune                    drops the records of folders that are  2  (done 2026-12-20)
                                gone; dry run unless --apply
kyomeid serve                   daemon: coordinator + local web        3  (web in 5; done
                                                                          2026-12-02 without web)
kyomei join <url> --name <n>    requests entry; shows the code         3  (done 2026-12-02)
kyomei pull [--watch]           fetches and writes the member's badge  3  (done 2026-12-02)
kyomei team pending|list|approve|assign|revoke                         3  (done 2026-12-02)
kyomei team successor <name>    --accounts: may stand in for the       3  (done 2026-12-24)
                                coordinator; --remove takes it back
kyomei standby                  a successor's service                  3  (done 2026-12-24)
kyomei run <n> -- <cmd>         runs a command as another account,     5  (uses delivery via
                                only in that terminal                     ANTHROPIC_AUTH_TOKEN)
```

`suggest` deserves a note: **suggesting instead of executing** was identified as one of the two gaps
of the whole survey, and it is what keeps the human in the swap decision — the defence that
[Product §5](01-product.md) lists as real.

### 1.3 Output shape

```jsonc
{
  "schemaVersion": 1,
  "activeAccountNumber": 1,           // single source — there is no per-account "active"
  "accounts": [{
    "number": 1, "alias": "proton", "email": "…",
    "authStatus": "valid",            // valid | expiring | expired | invalid_grant
    "poolStatus": "eligible",         // eligible | disabled | quarantined | exported | behind
    "planEnded": false,               // Claude says the plan is over: out of the rotation
    "planStatus": "active",           // its own word, absent until it was asked
    "planCheckedAt": "…",             // when it was asked
    "planEndsAt": "…",                // the operator's date (plan-ends), absent without one
    "accessOnly": false,              // restored from an export --access-only: does not renew
    "usageStatus": "ok",              // ok | throttled
    "usage": {
      "fiveHour":  { "pct": 23.0, "resetsAt": "…" },
      "sevenDay":  { "pct": 7.0,  "resetsAt": "…",
                     "expectedPct": 17.6, "aheadOfPace": false,
                     "projectedExhaustionAt": "…", "willLastToReset": true },
      "scoped":    [{ "name": "Fable", "pct": 0.0 }]
    },
    "usageFetchedAt": "…", "usageAgeSeconds": 288.1,   // explicit freshness
    "nextRefreshAt": "…"
  }],
  "pool": [{                          // `quota` only: one entry per plan
    "plan": { "subscription": "max", "tier": "…" },    // absent when the login does not say
    "accounts": [1, 2],
    "excluded": [{ "number": 3, "reason": "disabled" }],
    "demand": [{ "name": "five_hour", "perHour": 12.5 }],   // measured windows only
    "state": "out",                   // out | not-within-7-days | unknown
    "reason": "no-demand",            // with unknown only
    "outAt": "…", "roomAgainAt": "…"  // with out only; roomAgainAt absent when not known
  }]
}
```

Three choices worth explaining:

- **Three axes, not one.** They used to be mixed: `quarantined` lived in `usageStatus`, but quarantine
  is a consequence of `invalid_grant` — an **authentication** condition, not a usage one. Separated,
  each field answers one question and never contradicts the other:

  | Field | Question | Who decides |
  |---|---|---|
  | `authStatus` | is the credential alive? | Anthropic's server |
  | `poolStatus` | does this account enter the rotation? | us — `disabled` is a human choice, `quarantined` is a reaction to `invalid_grant`, `behind` means another machine renewed it since this copy |
  | `usageStatus` | is there quota available? | the reading of `/api/oauth/usage` |

- **`activeAccountNumber` is the single source.** The per-account `active: true` was the same fact
  written twice, and two sources of truth diverge at the first bug. Whoever renders a table compares
  `number == activeAccountNumber`.

- **`usageAgeSeconds` is mandatory.** Quota is read on a budget (I-15), so it is always a little old.
  Hiding that makes the UI lie with confidence.
- **The weekly projection** (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) is what turns a
  percentage into a decision. "75 %" says nothing; "75 %, ahead of pace, runs out before the reset"
  does.
- **`pool` never adds up two plans.** A percent is a share of its own plan, so 10 points of a Max 20x
  account are not 10 points of a Pro one. `excluded[].reason` is `disabled`, `paused`, `quarantined`,
  `exported`, `behind`, `plan-ended`, `extra-usage` or `no-fresh-reading`; the `reason` of `unknown` is `no-demand`,
  `no-fresh-reading`, `no-account` or `plan-unknown`. Without a measured speed the state is `unknown`:
  silence about the demand is not room.

### 1.4 Events — NDJSON, one per line

```jsonc
{"event":"switch","ts":"…","trigger":"proactive","from":{…},"to":{…},"dryRun":false}
{"event":"renew","ts":"…","account":1,"outcome":"rotated"}
{"event":"renew-skipped-cas","ts":"…","account":1}     // the CAS of I-11 worked
{"event":"renew-skipped-cooldown","ts":"…","account":1}
{"event":"coordinator-start","ts":"…","epoch":8}       // started and incremented
{"event":"stale-epoch-rejected","ts":"…","seen":7,"current":8}   // a client refused a zombie
{"event":"startup-guard-blocked","ts":"…","mine":7,"seen":8}     // the zombie refused to take over
{"event":"vault-restore-drill","ts":"…","durationS":412,"ok":true}
{"event":"poll-throttled","ts":"…","retryAfterS":60}
```

**Never a secret in this stream.** Not even redacted — it simply does not go there.

## 2. MCP server

The most valuable feature of the whole survey, and the only project that has it is clauth.

| Tool | What it does |
|---|---|
| `list` | accounts and quota, for the model to reason about them |
| `which` | active account |
| `switch` | swap from inside the session |
| **`delegate`** | **sends a prompt to another account without swapping anything** |
| `delegate_result` | fetches the result of a background delegation |

`delegate` is what allows spending the quota of an idle account without interrupting the session in
progress.

## 3. Claude Code hooks

What we **consume** from the platform ([Architecture §7](02-architecture.md)).

```jsonc
{
  "hooks": {
    "StopFailure": [{
      "matcher": "rate_limit|overloaded|authentication_failed|oauth_org_not_allowed|billing_error",
      "hooks": [{ "type": "command", "command": "kyomei-hook stop-failure" }]
    }],
    "SessionStart":  [{ "hooks": [{ "type": "command", "command": "kyomei-hook session-start" }] }],
    "SessionEnd":    [{ "matcher": "logout",
                        "hooks": [{ "type": "command", "command": "kyomei-hook logout-alarm" }] }],
    "ConfigChange":  [{ "hooks": [{ "type": "command", "command": "kyomei-hook config-change" }] }]
  }
}
```

**Built so far (2026-12-24): `stop-failure` alone.** `kyomei claude-settings --report-failures=on` adds it, with the
matcher `rate_limit|authentication_failed|oauth_org_not_allowed|account_on_hold|billing_error`: `overloaded` is no longer one
of the documented errors, and `account_on_hold` is new. The hook leaves the failure's name and time in
`kyomei-failure.json` inside the configuration directory, because a jailed session cannot write kyomei's state;
`tick` takes it as untrusted input.

Three documented limits, which shape the design of `kyomei-hook`:

| Limit | Consequence |
|---|---|
| *"Output and exit code are ignored"* in `StopFailure` and `SessionEnd` | the hook **decides nothing** — it only causes a side effect |
| The request **has already failed** when `StopFailure` runs | the swap applies to the **next** message. Acceptable: the swap takes effect in a live session |
| `SessionEnd` has **1.5 s shared** among all its hooks | the binary must be tiny and return fast. Heavy work goes to the daemon, over a socket |

⚠️ **Does `SessionStart` fire before or after Claude Code reads the credential? Not documented, not
measured.** It decides whether the seeding takes effect in the very first session or only in the next
one. A ~15 min test, still pending.

**The `hooks` key belongs to the user.** Merge with the same discipline as `mcpOAuth` (I-1) — never
overwrite the whole block.

## 4. Claude Code plugin

A plugin packages **hooks + MCP server + slash commands + skills** into a single artefact, installable
from a marketplace. For 3–10 machines, that replaces *"edit your `settings.json`"* with *"install the
plugin"*.

It is the preferred delivery format for the surfaces of §2 and §3 — and what makes the configuration
uniform across machines without editing a file on each one.

## 5. Order of the surfaces

Decided, and in this exact order:

```
CLI  →  TUI  →  Local web (served by the daemon)  →  Wails
```

| Surface | Note |
|---|---|
| **CLI** | the reference. Everything that exists, exists here first |
| **TUI** | `bubbletea`. Interactive dashboard for those who live in the terminal |
| **Local web** | served by the daemon on `localhost`. **It has no desktop toolchain and works the same on all three systems** |
| **Wails** | last. Chosen over Tauri because Tauri would imply a Rust backend |

## 6. Binding to the directory

- `.claude-profile` **committable** in the repository: the account follows the folder, and the team
  inherits the choice.
- Directory → account binding in the local configuration, for what does not belong to the team.
- Automatic swap on `cd`, via a shell hook — **optional, and only in the CLI**.

> ⚠️ Isolation by environment (`CLAUDE_CONFIG_DIR`, a shallow `$HOME`) **serves only the CLI**. The
> VSCode extension ignores `CLAUDE_CONFIG_DIR` (issue #30538) and sees the `$HOME` of the editor's
> process, which does not vary per session. Document it that way, so as not to create the expectation
> that it works in the editor.
