# In-place swap probe (quota swap proposal, P0)

Does a **running** Claude Code session use a credential rewritten under it on its very next
request? kyomei's automatic swap (hub `docs/KYOMEI-QUOTA-SWAP-PROPOSAL.md`) depends on it: it
rewrites the badge in the project's Claude folder and never restarts the session.

```sh
CLAUDE_BIN=<the claude binary Zeo's adapter runs> KYOMEI_BIN=<kyomei> \
  docs/briefing/scripts/inplace-swap-probe/run_probe.sh EXHAUSTED_REF FRESH_REF [OUT_DIR]
```

The answer cannot come from a token the session holds in memory: `EXHAUSTED_REF` is an account
whose weekly or 5 h window is at 100 %, so a turn on it is refused. One stream-json session runs
in a scratch config dir on `EXHAUSTED_REF`; one turn (expected: refused); `kyomei deliver
FRESH_REF` into the same dir; one more turn. **Answered = the session re-read the credential.**
Nothing is renewed or revoked; the scratch dir is forgotten and removed. No token is recorded.

The switch probe of 2026-12-01 could not answer this: its accounts all worked, so every turn
could have come from the token in memory.

## Recorded run — 2026-12-03 (`results/summary.2026-12-03T160708Z.ndjson`)

Claude Code `2.1.332` (the binary `claude-agent-acp-plus` 0.41.2 ships), kyomei `dev` (branch
`feat/quota-swap`), `--model haiku`. Account 2 at 100 % of its weekly window, account 3 at 48 %.

| Step | Outcome |
|---|---|
| deliver 2 | exit 0 |
| turn | refused: "You've hit your weekly limit · resets Dec 6, 11am …" (`is_error: true`) |
| deliver 3, in place, session still running | exit 0 |
| turn | **answered "ok"** |

**The in-place swap works**: the same session, never restarted, moved from an exhausted account to
a fresh one between two turns. This is what makes the swap transparent; claude-swap reports the
same on Linux.
