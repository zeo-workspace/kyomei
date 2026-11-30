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

Not yet run: the result is committed beside this file once the operator runs it.
