# Report 6 — Session summary and brief for our own project

> **Session of 2026-08-04.** Handover document: read this one first in a new session.
> **Decision taken at the end:** build our own tool, modular, bringing together the best of each
> project analysed, with an ebuild for Gentoo/Bentoo.
>
> **Revised in a second session on 2026-08-04**, which reread this brief looking for internal conflicts.
> The corrections are marked with **[rev.2]** throughout the text; section 4 was updated to the
> real state of the machine. A second round, marked **[rev.3]**, corrected two facts after Test 10.
>
> ⚠️ **This document is no longer the most recent.** The same session produced:
> - **[Report 7](07-feature-catalogue-and-schedule.md)** — 98 catalogued features and the schedule
>   in 6 phases. It contains a **new requirement**: the account pool is now used by several people, which
>   invalidates the "no proxy" decision of section 3.1 below.
> - **[Report 8](08-credential-anatomy-and-architectures.md)** — how the credential works on the
>   inside, and the two possible architectures for a team.
>
> Start with the [index](README.md).

---

## 1. What was done in this session

Starting from "I want to use several Claude Code accounts without stopping to log in, and choose the account inside
VSCode", the session went through:

1. **Survey** of 10 existing projects → [Report 1](01-initial-comparison.md)
2. **In-depth dossier** (issues, PRs, comments, ban risk, VSCode ecosystem) →
   [Report 2](02-in-depth-dossier.md)
3. **Feature matrix** of 10 projects × 22 dimensions → [Report 3](03-feature-matrix.md)
   and the [visual page](https://claude.ai/code/artifact/115530df-8b4e-4d99-867d-f1cd3ed1bb3d)
4. **Feasibility in VSCode**, with an incident and fixes → [Report 4](04-vscode-feasibility.md)
5. **Nine tools tested with real execution** → [Report 5](05-empirical-tests.md)

---

## 2. Conclusions that serve as a basis for the new project

### 2.1 Verified facts (not opinion)

| Fact | How it was verified |
|---|---|
| The account swap **takes in a live VSCode session**, without a reload | tested by the user in the panel |
| Credential and identity are **separate files** — `.credentials.json` proves, `.claude.json` (`oauthAccount`) says who | test with an isolated `CLAUDE_CONFIG_DIR`: the credential alone gives `email=null` |
| The VSCode extension **ignores `CLAUDE_CONFIG_DIR`** | issue #30538, with root cause analysis in `extension.js` |
| `claude auth logout` **revokes** the token family; a new login does **not** | incident + check after minting a new grant |
| Refresh tokens **rotate and are single-use** | 3 independent sources + our own incident |
| `.credentials.json` keeps `mcpOAuth` together with `claudeAiOauth` | structural inspection; 7 servers on the machine |
| ~~Proxy via `ANTHROPIC_BASE_URL` **disables MCP tool search and Remote Control**~~ · **[rev.3] partially wrong**, see 2.1.1 | official documentation |
| Anthropic **documents** running several accounts (`CLAUDE_CONFIG_DIR`) and local proxies with credential injection | official documentation |
| There is no clause forbidding multiple accounts of one's own | direct reading of the terms |
| Documented bans involve **sharing between people + VPS**, not individual use | claude-relay-service issues |

### 2.1.1 [rev.3] Correction: proxy and MCP

The struck-through fact above lumped together two things with different fates. Tested empirically
([R5, Test 10](05-empirical-tests.md)):

| Under a custom `ANTHROPIC_BASE_URL` | Real situation |
|---|---|
| **MCP tool search** | off **by default**, comes back with `ENABLE_TOOL_SEARCH=true` — as long as the proxy forwards the `tool_reference` blocks without modifying them |
| **Remote Control** | disabled since v2.1.196, **with no escape variable** |

Measurement: with 60 MCP tools and the variable on, **10 tools were sent instead of 81**, and the
body dropped from 116,970 to 73,048 bytes — behaviour identical to that of a direct connection.

**What changes for the decision:** the "proxy kills MCP" argument falls. What remains is the latency argument, which is
sufficient for individual use — and the real cost of a proxy becomes **Remote Control**.

### 2.2 Measured latencies

| Route | Average | Overhead |
|---|---|---|
| Direct | 5047 ms | — |
| better-ccflare | 5124 ms | +1.5% |
| clankermux | 5236 ms | +3.7% |
| teamclaude (Node) | 5581 ms | +5% |
| CC-Router | 6041 ms | +14% |
| tcr with `sessionAffinity` | 6150 ms | +16% |
| tcr default (round-robin) | 9063 ms | **+71%** |

**Lesson:** per-request rotation without session affinity destroys the prompt cache and is expensive.

---

## 3. Brief for our own project

### 3.1 Recommended architecture decision

**A credential-swap core, not a proxy.** Reasons, all measured in this session:
- A proxy costs from 1.5% to 71% in latency.
- A proxy with `ANTHROPIC_BASE_URL` **disables MCP tool search** — unworkable for someone with 7
  servers configured.
- A proxy introduces its own TLS fingerprint (teamclaude gave up Claude Code's exact fingerprint).
- A credential swap **works in a live session**, which was the proxy's only structural advantage.

**Modular, with the core separated from the surfaces:**

```
core        →  vault, swap, renewal, quota reading, locks
  ├ cli     →  commands + versioned JSON output
  ├ tui     →  interactive dashboard
  ├ mcp     →  stdio server: list/which/switch/delegate
  └ daemon  →  supervisor with a single-instance lock + status.json feed
```

### 3.2 The best of each one — what to copy

| From | Feature | Why |
|---|---|---|
| **claude-swap** | Lock protocol compatible with Claude Code's (`.oauth_refresh.lock`, `.claude.lock`, `.claude.json.lock`, in the same order) | the only real defence against a race with a live session |
| **claude-swap** | Renewal of **idle** accounts | without it, idle accounts have their refresh token revoked by Anthropic |
| **claude-swap** | Measured polling policy (~28–30 req/h per token, AIMD backoff, jitter) | the `/api/oauth/usage` endpoint is throttled |
| **claude-swap** | Quarantine of an account with a dead refresh token | explicit failure instead of silent |
| **claude-swap** | Weekly projection: `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset` | an informed decision, not just a percentage |
| **caam** | **Shallow profiles**: a `$HOME` where only the auth files are real, the rest symlinked | parallel accounts without duplicating `.gitconfig`, `.ssh`, history — ⚠️ **[rev.2] CLI only**, see 3.2.1 |
| **caam** | Detection of the active profile by **content hash** — **[rev.2]** of the sub-object `.claude.json → oauthAccount`, **not** of the whole file | eliminates a state file that falls out of sync |
| **caam** | `robot` interface + global `--json` (stdout=data, stderr=diagnostics) | a contract for agents |
| **claude-code-profiles** | **Committable** `.claude-profile` file in the repo | the account follows the folder; the team inherits it |
| **ccs** | **Ban detection** by parsing the upstream error, with auto-pause | the only one that treats risk as engineering |
| **teamclaude** | Quota per **model family** (Fable/Sonnet/Opus separate) | an account exhausted on one model still serves others |
| **teamclaude** | Storm control: concurrency starts at 1 and rises after a swap | avoids bringing the new account down with a herd |
| **better-ccflare** | Keepalive that **opens a new 5h window** as soon as the previous one resets | recovers quota that would be lost |
| **better-ccflare** | Named strategies, switchable live | `session`, `least-used`, `session-affinity`, `session-drain-soonest` |
| **clauth** | **MCP server with `delegate`** | use another account's quota **from inside the session**, without swapping anything — the most valuable feature of the survey |
| **clauth** | Rich `schema: 1` JSON (`auth_status`, `stale`, `windows`, `next_refresh_at`) | the best contract for an external UI |
| **clauth** | Daemon with a single-instance lock + atomic `status.json` | real supervision |
| **CC-Router** | Live model discovery | avoids a hardcoded list that rots |

### 3.2.1 [rev.2] Isolation by environment serves the CLI only

The two features above that depend on **isolating the process environment** — caam's shallow profiles
(swapping `$HOME`) and any variant with `CLAUDE_CONFIG_DIR` — **do not serve the use case that
gave rise to this project**, which is choosing the account inside VSCode.

Reason, chaining two facts already verified in section 2.1:

- the VSCode extension **ignores `CLAUDE_CONFIG_DIR`** (issue #30538);
- the `$HOME` the extension sees is that of the VSCode process, which does not vary per session.

Practical consequence for the design: **the core cannot rely on an isolated environment.** It has to
act on the files the process is going to read anyway — `~/.claude/.credentials.json` and `~/.claude.json` —
which is precisely what makes the swap visible in a live session. Per-environment profiles remain valid,
but as a feature **exclusive to the CLI surface**, and must be documented that way so as not to create
the expectation that they work in the editor.

### 3.2.2 [rev.2] The atomic swap sequence

Anti-patterns 1 and 3 (below) describe, together, a race window that the original text did not
close: between **reading** the credential and **writing** it, the live session may have rotated the refresh
token — and since those tokens are single-use, writing an old snapshot **invalidates the new one**.

The swap therefore needs this literal order:

```
1. acquire the locks, in Claude Code's order:
     .oauth_refresh.lock → .claude.lock → .claude.json.lock
2. REREAD the live credential from disk       ← never use an in-memory snapshot
3. archive the outgoing profile, from that reading
4. merge by key: replace claudeAiOauth, PRESERVE mcpOAuth
5. write to a temporary file in the SAME directory
6. fsync
7. rename() over the original                ← atomic; without it, a process killed
                                                midway leaves a truncated credential
8. release the locks in reverse order
```

Step 7 is what is missing when one only thinks of "doing a merge": without `rename()`, an interruption between
opening and finishing the write destroys the credential instead of simply failing.

The same rule applies to the **renewal of idle accounts** (a claude-swap feature, section 3.2): renewing
rotates the idle account's refresh token, so the archived profile has to be **rewritten** at the end of the
renewal, or the vault ends up keeping an already dead token.

### 3.3 Anti-patterns — what NOT to do

1. **Never replace `.credentials.json` wholesale.** It keeps `mcpOAuth` together with the account.
   Merge by key. Make it an **automated test** — but comparing **presence**, not bytes:
   ```bash
   jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json    # same keys before and after
   ```
   **[rev.3]** The previous version of this anti-pattern said to compare the `sha256sum` of the whole block.
   **That gives a false positive:** MCP tokens renew on their own — the four Cloudflare servers on this
   machine have a TTL of 1 hour — and the hash changes without anything having gone wrong. It was observed
   live: `786d3c8f…` → `664fc713…` with no account swap in the interval.

   | Observation | Diagnosis |
   |---|---|
   | same keys, different values | **healthy** (natural renewal) |
   | key missing | **damage** — this is what `logout` caused |
   | key present without `refreshToken` | **partial damage** |

   The `sha256sum` still serves as a quick check, with the two readings seconds apart. As an
   automated test, use the keys.
2. **Never call `claude auth logout`** — it revokes the token family.
3. **Never trust a single snapshot.** Refresh tokens rotate; reread the live credential before
   archiving the outgoing profile.
4. **Do not return 5xx in the healthcheck when the pool is empty** (better-ccflare's mistake: 503 with 0
   accounts creates a restart loop in a supervisor).
5. **Do not use round-robin without session affinity** — it costs 71% in latency.
6. **Do not require a browser when the existing credential can be imported**.
7. **If you use an OAuth session with a TTL, do not make it 10 minutes** — two attempts expired in this session.
8. **Do not use a symlink for `.credentials.json`** — Claude Code issue #76561 says credential writes
   replace symlinks.
9. **[rev.2] Do not archive the whole `.claude.json`** — archive only the identity sub-object.
   Measured on this machine: claude-swap stores **232 KB per account** in
   `~/.local/share/claude-swap/configs/`. Only a fraction of that is identity (`oauthAccount`); the rest is
   project history, MRU, UI state and preferences.

   The side effect is that **swapping accounts also swaps your work history** — something
   nobody asked for and nobody notices until they miss a project in the list. Worse: the larger the
   file, the larger the window in which a concurrent write from the live session can be lost.

   Rule for the core: read `.claude.json`, swap **only** the `oauthAccount` key, rewrite with the
   same atomic `rename()` of section 3.2.2. What is not identity is no business of the account
   manager.
10. **[rev.2] Do not leave a credential unredacted in a proxy config.** Found on this machine, in
    plaintext, inside `teamclaude.json` and `tc-affinity.json`: the OAuth access token + refresh token pair
    **of both accounts** (108 chars each, prefixes `sk-ant-oat01` / `sk-ant-ort01`). Proxy tools
    write this naturally, in the working directory, without warning.

    If our own project ever exports config, the secrets are left out by default — and an `export` that
    someone pastes into an issue leaks the account. Copies for documentation are redacted, preserving prefix and
    length (`sk-ant-ort01…REDACTED…(108 chars)`), which teaches the format without exposing the value.

### 3.4 Choice of language, thinking of the ebuild

| Option | Ebuild | Note |
|---|---|---|
| **Rust** | `cargo.eclass`, `CRATES=` generated with `pycargoebuild` | single binary, no runtime; it is what clauth and tcr use |
| **Go** | `go-module.eclass`, `EGO_SUM` or vendor | single binary; it is what caam and cux use |
| **Python** | `distutils-r1` + PEP517 | more runtime dependencies; it is what claude-swap uses |

**Recommendation: Rust or Go.** A static binary simplifies the ebuild, eliminates the runtime dependency and
matches the nature of the problem (short-lived process, lots of file manipulation under a lock).

### 3.5 Ebuild — points of attention

- Likely category: `app-misc/` or `dev-util/`.
- `RESTRICT="network-sandbox"` should **not** be necessary if the crates/modules are vendored.
- The binary needs access to `~/.claude/` at runtime — no installation with special permissions.
- If there is an MCP plugin, install the manifest in a predictable place and document how to register it.
- Consider USE flags for the optional surfaces: `tui`, `mcp`, `daemon`.
- Use the agents of the `bentoo-dev` plugin available in the session (`ebuild-creator`, `qa-checker`).

---

## 4. State of the machine at the end of the session

### 4.1 Persistent

| Item | State |
|---|---|
| **claude-swap 0.24.1** | installed via `uv tool` — binaries in `~/.local/bin` (**off the PATH**; run `uv tool update-shell`, or call it by absolute path) |
| claude-swap's vault | `~/.local/share/claude-swap/` — 2 accounts, both `ok` |
| Credential backup | `~/.claude/.credentials.json.bak-2026-08-04` — **the only complete copy from before the incident** |
| `scripts/watch-claude-account.sh` | credential watcher, shellcheck-clean, tested |
| Docs 01–06 | in this directory |
| **[rev.2]** `research/` | raw material rescued from the scratchpad — see `research/README.md` |
| **[rev.2]** `cswap-auto.timer` | automatic rotation active — see 4.5 |

### 4.2 Ephemeral — **[rev.2] rescued where it mattered**

The ~1.7 GB of the scratchpad were, in almost all their mass, **clones and builds** (`bcf` 880 MB, `ckm`
698 MB, `ccr` 33 MB, `rust-tools` 21 MB): recoverable with a `git clone`, and therefore discarded.

The irreplaceable 1.3 MB were saved in `research/`: the issues and comments collected from the
GitHub API (~630 KB, expensive to download again because of the rate limit), the READMEs and docs of the ten projects, the
logs of the tests done on this machine and the proxy configs — these **redacted**, see anti-pattern 10.

The compiled binaries (teamclaude, teamclaude-rs, clauth, CC-Router, better-ccflare, clankermux)
**will need to be recompiled** if there is a new round of measurement.

### 4.3 Accounts

| Slot | Account | 5h | 7d | Weekly reset |
|---|---|---|---|---|
| 1 (alias `proton`) | account-a@example.invalid | 3% | **87%** | 6/Aug 04:59 |
| 2 (alias `gmail`) | account-b@example.invalid | 3% | 2% | 9/Aug 10:59 |

✅ **[rev.2]** The aliases were swapped relative to the e-mails and **have been fixed**.
To avoid a name collision, the procedure was to release both before reassigning:
`cswap alias 1 --unset` → `cswap alias 2 --unset` → `cswap alias 1 proton` → `cswap alias 2 gmail`.

⚠️ Account 2 has **3 extra OAuth grants** minted today (better-ccflare, clankermux, and one
expired). They coexist without a problem, but remain active.

### 4.4 Integrity hashes (unchanged throughout the session)

```
mcpOAuth:      786d3c8f9cbb7161
settings.json: 5eca859774ca59cb…
```

**[rev.2]** Rechecked in the second session, before and after each account operation. The full hash
of `mcpOAuth` is:

```
786d3c8f9cbb71619d931b0197136f528b546da40529835a30289299948c7890
```

It remained identical, with the 7 MCP servers present.

**[rev.3] But do not use this number as a fixed target.** Later in the same session it became
`664fc713…` — without any account swap, only through the hourly renewal of the Cloudflare tokens
(the credential's `mtime` at 21:19:08). The project's invariant is the **list of keys**, not the hash;
see anti-pattern 1.

### 4.5 [rev.2] Automatic rotation — via systemd, not cron

**This machine has no cron at all** (no `crontab`, `cronie`, `dcron`, `fcron` or `anacron`). The
crontab line suggested in the previous version of this document fails with exit 127. Installing a cron
daemon just for this would be unnecessary: `systemd --user` is already active.

Configuration installed in `~/.config/systemd/user/`:

| Unit | Role |
|---|---|
| `cswap-auto.service` | `Type=oneshot`, runs `cswap auto --once --json` |
| `cswap-auto.timer` | `OnUnitActiveSec=5min`, with `RandomizedDelaySec=30` |

Three details that cron would not give for free:

- **`SuccessExitStatus=0 2 3`** — `cswap auto --once` uses the exit code as the result
  (0 swapped · 1 error · 2 nothing to do · 3 blocked). Without this line, systemd would mark as a failure the
  most common case, which is "nothing to do".
- **`RandomizedDelaySec=30`** — the `/api/oauth/usage` endpoint is throttled; the jitter keeps the
  queries from always landing on the same second.
- **stdout → file, stderr → journal** — one JSON event per line in `~/.cswap-auto.log` (data),
  diagnostics in the journal. It is the same stdout/stderr separation praised in caam, in section 3.2.

Calling it by **absolute path** (`/home/otaku/.local/bin/cswap`) is mandatory: the directory is not
on the PATH. Validated with `env -i HOME=… PATH=/usr/bin:/bin` before enabling.

⚠️ **`Linger=no`** for this user: the timer stops at logout and comes back at login. For the use case it is
adequate — without an open session there is no consumption to rotate, and it avoids idle polling. 24/7 operation would require
`loginctl enable-linger otaku`, which needs root.

Disable: `systemctl --user disable --now cswap-auto.timer`.

---

## 5. Suggested next steps

1. ✅ **[rev.2] Done** — automatic rotation on, but **via a systemd user timer**, not cron. See 4.5.
2. ✅ **[rev.2] Done** — aliases fixed. See 4.3.
3. **Start the project**: choose a language, build the core with the `mcpOAuth` invariance test
   as the first test case, and only then the surfaces. **[rev.2]** The language remains **open**
   between Rust and Go — it is what blocks this step.
4. **Create the ebuild** with the `bentoo-dev` agents.
5. Remember the global rule: **`.epic` in `.gitignore` before any commit** (already created in this
   project). **[rev.2]** `.gitignore` also came to cover `research/upstream/` (third-party work)
   and credential file patterns.
6. **[rev.2] Security item pending:** the 3 extra OAuth grants minted on 2026-08-04 to test
   better-ccflare, clankermux and teamclaude **are still valid**. The files that held them died
   with the scratchpad, but the grants remain active on Anthropic's side. Revoking them is a separate task,
   not yet done.
