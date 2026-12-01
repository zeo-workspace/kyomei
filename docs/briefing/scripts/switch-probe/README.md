# Switch probe (story 003, R9.1)

Does a live Claude Code session keep working while `kyomei switch` moves the host
between two accounts? The repository's harness proves the files stay whole under a
writer that follows Claude Code's lock protocol; only the real Claude Code can say it
accepts the badge it is handed mid-session.

```sh
docs/briefing/scripts/switch-probe/run_probe.sh REF_A REF_B [OUT_DIR]
```

- Needs `claude`, `kyomei`, `jq`, and a vault holding **two** accounts (it refuses otherwise).
- **It writes the real host login.** It switches A → B → A and leaves the host on A. The first
  switch adopts the host's own login into the vault if kyomei has not seen it yet.
- One `claude -p --input-format stream-json` session stays open for the whole run; one turn
  (`reply with exactly: ok`) is sent at the start and after each switch.
- Output: `results/summary.<UTC stamp>.ndjson`, one line per step — the versions, each
  switch's exit code and `--json` result with `activeAccountNumber`, and each turn's
  `answered`/`subtype`. No token is recorded: `kyomei list --json` carries none, and the
  session's answers are reduced to whether a result arrived.

A healthy run: every switch exits 0, `activeAccountNumber` follows the switch, and every
turn is `answered: true` with `subtype: "success"`.

## Recorded run — 2026-12-01 (`results/summary.2026-12-01T014057Z.ndjson`)

Claude Code `2.1.332`, kyomei built from the story-003 tree (`dev`, commit `cdcea16`), vault with two
accounts (`main` = 1, `2`), both expired before the run (each switch renewed first).

| Step | Outcome |
|---|---|
| turn at session start | answered, `success` |
| `switch main` | exit 0, account 1, `adopted: null` (the host's own login was account 1's, older than the vault copy, so newer-wins dropped it), `activeAccountNumber: 1` |
| turn | answered, `success` |
| `switch 2` | exit 0, account 2, `activeAccountNumber: 2` |
| turn | answered, `success` |
| `switch main` | exit 0, account 1, `activeAccountNumber: 1` |
| turn | answered, `success` |

Healthy by the definition above. Two limits the run does not hide:

- **The turns do not prove the badge was used.** The `claude -p` session started before the first
  switch, holding the host's own login in memory; a session re-reads the credential store only at a
  token boundary, so its answers may have come from that in-memory token rather than the badge.
- **A long-lived session undid the switch afterwards.** About five minutes after the run,
  `~/.claude/.credentials.json` held a full login again (`refreshToken` present, rewritten
  01:46:36Z): a Claude Code process started before the switch rotated its own in-memory token chain
  and wrote it back over the badge — the mechanism of briefing 13 §3.3 (clauth #52). Harmless here
  because the host's login and the vault's copy of account 1 were separate token families; if the
  first switch had ADOPTED that login while such a session held it, the vault and the session would
  share one single-use refresh token, and whichever renews second kills it for both. Recorded as an
  open follow-up of story 003.
