# Mid-turn swap probe

Which account serves each request of a turn when kyomei rewrites the badge under a **running**
Claude Code session? The [in-place swap probe](../inplace-swap-probe/README.md) answered it
between two turns, and needed an exhausted account to do so. This one answers it inside a turn
and needs none.

```sh
CLAUDE_BIN=<the claude binary Zeo's adapter runs> \
  docs/briefing/scripts/midturn-swap-probe/run_midturn_probe.sh REF_A REF_B [OUT_DIR]
```

The session reaches the API through `token-hash-proxy.mjs` (`ANTHROPIC_BASE_URL`), a plain-HTTP
reverse proxy that records the first 12 hex digits of the SHA-256 of each request's bearer
token, never the token. Every `kyomei deliver` records the same prefix of the badge it wrote, so
the summary reads request by request. `REF_A` must have no session running on it: T4 renews it.
Scratch config dirs only; they are forgotten and removed. `ONLY="T1 T3"` runs a subset.

In the recorded results the prefixes are replaced by `account-1`, `account-2` and
`account-1-renewed`.

## Recorded run — 2026-12-06 (`results/summary.2026-12-06T161834Z.ndjson`)

Claude Code `2.1.332` (the binary `claude-agent-acp-plus` 0.42.0 ships), kyomei `0.5.1`,
`--model haiku`. `REF_A` = account 1 (no session running), `REF_B` = account 2. All three
accounts of the vault are on the same plan, so the other-plan case could not be run.

| Test | What happened | Outcome |
|---|---|---|
| T1 — a turn waits 40 s on a tool; account 2 delivered during the wait | request 1 of the turn on account 1, request 2 **of the same turn** on account 2, both 200 | turn answered "done" |
| T2 — account 2 delivered while a long answer streams | the open request finished on account 1 (10.6 s, 200); the next turn went out on account 2 | both turns answered |
| T3 — thinking and a tool on account 1, then a follow-up on account 2 | the follow-up sent the thinking block back under the other account, 200 | answered "391" |
| T4 — two sessions take turns while `kyomei renew` revokes the token they hold | 16 of 16 turns answered; requests moved from the old token to the renewed one, no 401 | zero failed turns |

**A badge rewritten in place is used by the very next request, inside a turn too**: a request
already open finishes on the old account and nothing is restarted. This is the baseline for
making Zeo's own account menus deliver in place instead of restarting the adapter.

What it does not show: T4 did not land a request in the gap between the revocation and the
rewrite (the two requests of round 3 completed on the old token), so it proves no failure in
this run, not that the gap cannot bite. A swap across plans, a jailed project and Zeo's menus
were not exercised here.
