# Report 4 — What works inside the VSCode extension

> **Date:** 2026-08-04 · Based on the extension's official documentation, on the root cause analysis of
> issue #30538 in the Claude Code repository, and on inspecting this machine's local environment.

---

## 1. Short answer

The VSCode extension splits the ten projects into three groups. The criterion is simple: **how the extension
finds out which account to use.**

| Group | Projects | Does it work? |
|---|---|---|
| Swap `~/.claude/.credentials.json` | claude-swap, caam | ✅ **Yes** |
| Use `ANTHROPIC_BASE_URL` (proxy) | teamclaude, better-ccflare, CC-Router, CRS, CliGate | ✅ **Yes** |
| Swap `CLAUDE_CONFIG_DIR` | claude-code-profiles, ccs (main path), caam's isolated profiles | ❌ **Not reliable** |

---

## 2. Why each group works or not

### ✅ Credential swap — works

The extension **bundles its own copy of the CLI** (the documentation says: *"The extension bundles its own copy
of the CLI for the chat panel"*), and that copy reads `~/.claude/.credentials.json` like any normal
installation. Rewriting that file is, for all intents and purposes, the same as having done `/login` with another account.

The claude-swap maintainer closed issue #17 with exactly that argument: *"it already supports the VS
Code extension because the extension reads Claude Code's configs under the hood."*

### ✅ Proxy via `ANTHROPIC_BASE_URL` — works

The official documentation is explicit about Claude Code's `settings.json`:

> **Claude Code settings** in `~/.claude/settings.json`: **shared between the extension and CLI**.
> Use for allowed commands, **environment variables**, hooks, and MCP servers.

So it is enough to add the `env` block:

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "http://localhost:8080"
  }
}
```

There is also the `claudeCode.environmentVariables` setting in the extension itself
(*"Set environment variables for the Claude process"*), but the documentation recommends `settings.json`
precisely because it is shared with the CLI.

Two useful auxiliary settings in this scenario:
- **`claudeCode.disableLoginPrompt`** — *"Skip authentication prompts (for third-party provider setups)"*.
  It is what avoids the login screen when it is the proxy that injects the credential.
- **`claudeCode.claudeProcessWrapper`** — *"Executable used to launch the Claude process. The bundled
  binary path is passed as an argument when present."* It is the only documented seam for wrapping the
  process the extension launches.

⚠️ **Cost of any proxy route:** the documentation warns that pointing `ANTHROPIC_BASE_URL` away
from `api.anthropic.com` **disables MCP tool search and Remote Control**.

### ❌ Swapping `CLAUDE_CONFIG_DIR` — does not work reliably

Issue **#30538** has been open since 2026-03-02. A user traced the cause in the minified `extension.js`
of version 2.1.70 and the diagnosis is decisive — the internal function that resolves the directory **reads**
`process.env.CLAUDE_CONFIG_DIR` correctly, but the **extension host process never receives the variable**:

> - `terminal.integrated.env.*` only applies to terminal processes, not to the extension host
> - `claudeCode.claudeProcessWrapper` only applies when launching the CLI process, not when the extension
>   itself lists sessions
> - `claudeCode.environmentVariables` does not propagate to the extension host either

Another user confirms it is a regression: *"I used this workaround as a bash variable until last
month"*. A third pushed back on the duplicate label: *"this issue is broader: the VS Code extension
ignores `CLAUDE_CONFIG_DIR` entirely — auth, config, credentials — not just for IDE detection."*

That brings down, **inside the extension**: all of `claude-code-profiles`, the main path of `ccs`, and
`caam`'s isolated/shallow profiles. In the terminal all three keep working normally.

A curiosity that confirms the scope of the bug: the documentation says the IDE MCP server's *lock file*
**respects** the variable (*"If `CLAUDE_CONFIG_DIR` is set, the lock file is written to
`$CLAUDE_CONFIG_DIR/ide/` instead"*). In other words, the CLI side honours it; the extension side does not receive it.

---

## 3. Environment measured on this machine (2026-08-04)

| Item | State |
|---|---|
| Claude Code CLI | **2.1.221** |
| Extension in VS Code | `anthropic.claude-code-2.1.221-linux-x64` (VS Code 1.131.0) |
| Extension in VSCodium | `anthropic.claude-code-2.1.220-linux-x64` (VSCodium 1.126) |
| `~/.claude/.credentials.json` | exists, permission **600** ✅ |
| `~/.claude.json` | exists, permission 600 |
| `~/.claude/settings.json` | exists, permission 644, **no `env` block** — adding one does not conflict |
| Active IDE sessions | **4 locks** in `~/.claude/ide/` |
| claude-swap | not installed |

**Two points of attention that came from the measurement:**

1. **You run VS Code and VSCodium at the same time, with different versions of the extension (2.1.221 and 2.1.220),
   sharing the same `~/.claude`.** There were 4 active IDE session locks at the time of inspection. That is
   exactly the race scenario over `.credentials.json` that produced claude-swap's most serious bugs
   (#117 slot poisoning, #135 MCP token overwrite). It is one more reason to choose the
   tool that implements Claude Code's lock protocol, and not one that writes the file directly.

2. **Different versions of the extension in the two editors** is, coincidentally, the same signal that users of
   `claude-relay-service` pointed to as the likely cause of an inconsistent fingerprint. There the context was
   sharing between people via a VPS, so it does not apply to your case — but it is worth keeping both
   editors on the same version for hygiene.

---

## 4. ✅ RESOLVED — the swap takes in an already open session

> **Verified by the user on 2026-08-04, on the machine itself:** with the Claude Code panel open in
> VSCode, a `cswap switch` from outside **is picked up by the same session**, testing one account after the other.
> **There is no need to reload the window.**

That confirms the version in claude-swap issue #47 and invalidates the "close and reopen" instruction of #17,
which was outdated. It also matches the other two independent sources:

| Source | Claim | Status |
|---|---|---|
| claude-swap #47 (maintainer) | on Linux Claude Code detects an mtime change and does not need restarting | ✅ **confirmed** |
| clauth's MCP | *"Claude Code reloads them on its next token refresh, so this session would start acting as the switched profile mid-task"* | ✅ compatible — the swap applies from the next renewal |
| claude-swap #17 / Marketplace READMEs | "close and reopen the extension" | ❌ outdated |

**Practical consequence:** the simplest design wins. No proxy is needed, nor an extension that forces a
reload, nor a complex selector — `cswap switch` already solves it inside the editor.

<details>
<summary>Historical record: how the question was framed</summary>

**Does the account swap take in an already open session, or is it necessary to reload the window?**

The evidence contradicts itself:

| Source | Claims |
|---|---|
| claude-swap #47 (maintainer) | *"On Windows and Linux you don't even need to restart the extension. They use file storage, and Claude Code has a function that **detects mtime changes** — if the credentials file changes, it updates the cache."* |
| claude-swap #17 (same maintainer) | *"Just close and reopen the extension after switching."* |
| Marketplace extensions | The READMEs instruct reloading the window |
| Official documentation | Mentions **Developer: Reload Window** when the login screen does not reappear on its own |

One of these claims is outdated. **It is the only item that changes the design of any automation
on top of this**, and that is why it is the first test to run — see [`scripts/watch-claude-account.sh`](scripts/watch-claude-account.sh)
and section 5.

Even in the worst case, the difference is small: reloading the window is a palette command, much better than
logging in again.

</details>

---

## 5. Test script

**Goal:** determine whether swapping the account from outside reaches a conversation already open in VSCode.

**Prerequisite:** two Anthropic accounts already logged in to claude-swap. The installation (`uv tool install
claude-swap`) and the logins require your action — they were not done.

**Procedure:**

1. In a terminal, leave the watcher running:
   ```bash
   ./scripts/watch-claude-account.sh
   ```
   It prints the active account, the token expiry and the open IDE sessions, and warns on every change to the
   credentials file. **It never prints any token.**

2. In VSCode, open the Claude Code panel and send any message. Confirm in the watcher which
   account is active.

3. In another terminal, swap the account: `cswap switch 2`

4. Observe: the script should record the mtime change in `~/.claude/.credentials.json` and the new account.

5. **The test itself:** go back to VSCode, **in the same conversation**, and send another message. Then run
   `/usage` in the panel and see which account it reports.

**How to read the result:**

| Result | Conclusion |
|---|---|
| `/usage` shows the new account, without reloading | mtime detection works. A swap extension becomes trivial. |
| `/usage` shows the old account, and only changes after **Developer: Reload Window** | Reloading is necessary. The automation has to fire `workbench.action.reloadWindow` along with the swap. |
| Authentication error or a `/login` prompt | Credential race. Probably because of the two editors running at the same time — repeat with only one open. |

**Repeat with VSCodium closed** if the result is inconsistent: with four IDE locks active, there is
more than one process reading and writing the same state.

---

## 6. Recommendation for use in VSCode

**claude-swap.** It is in the group that works, it is the only credential swapper that renews the token of an idle
account, and it is the only one in the whole set that reimplements Claude Code's own lock protocol —
which matters a lot in your case, because you run several editors in parallel.

**If the test shows that the reload is mandatory and that bothers you**, the alternative is a proxy, and
**better-ccflare** is the most complete: failover happens per request, it is invisible to the live session,
it renews idle accounts and even opens a new 5h window on its own. The cost is having a process in the
traffic path and losing MCP tool search and Remote Control.

**Do not use, for use inside the editor:** claude-code-profiles and ccs — not because of quality, but because their
mechanism is precisely what the extension ignores.

---

## 7. Logging in to the two accounts — verified script

> Command surface confirmed by execution on 2026-08-04 with **claude-swap 0.24.1** and
> **Claude Code CLI 2.1.221** on this machine.

### What was verified

- **There is no `cswap login`.** claude-swap does not do its own OAuth — it reuses Claude Code's
  login. The command is `cswap add`, which registers *the account currently logged in*.
- Claude Code 2.1.221 exposes `claude auth login`, `claude auth logout` and `claude auth status`.
- `cswap status` is read-only and reports correctly: `account-a@example.invalid (not managed)`.
- ⚠️ **`cswap list` is not read-only on first use.** It asks *"No managed accounts found. Add
  current account to managed list? [Y/n]"* and, without an interactive terminal, **breaks with `EOFError` and a
  traceback**. Nothing is added, but it is a detail worth knowing.
- ✅ **`cswap list --json` and `cswap status --json` do not trigger that prompt** — they return valid JSON with
  exit 0 even with no accounts and no TTY. The interface an extension would consume is solid.
- `~/.local/bin` **is not on the PATH** of this machine. Run `uv tool update-shell` or add
  `export PATH="$HOME/.local/bin:$PATH"` to your shell.

### Sequence

**First of all — close VS Code and VSCodium.** There were 4 active IDE sessions at inspection. The whole
class of claude-swap's most serious bugs (#117 slot poisoning, #135 MCP token overwrite)
happens when a live session rewrites the credential in the middle of the operation.

> 🛑 **CORRECTION — 2026-08-04.** The first version of this script said to run `claude auth logout`
> between the accounts. **It was wrong and broke account 1** (`usageStatus: relogin_required`, with
> claude-swap's own message: *"refresh token dead"*). claude-swap's official README **never
> mentions logout** — it says only *"Log in with another account, then: `cswap add`"*.
> **Never run `claude auth logout` with managed accounts** — see section 8.

```bash
# 0. PATH and backup
export PATH="$HOME/.local/bin:$PATH"
cp ~/.claude/.credentials.json ~/.claude/.credentials.json.bak-$(date +%F)

# 1. registers the account that is already logged in  →  becomes slot 1
cswap add

# 2. log in with the second account — WITHOUT logout. The login replaces the live credential.
claude auth login --email conta2@exemplo.com

# 3. registers the second account  →  becomes slot 2
cswap add

# 4. check
cswap list --token-status
```

From then on:

```bash
cswap switch 1        # back to account 1
cswap switch 2        # go to account 2
cswap switch          # rotate to the next one
cswap switch --strategy best   # jump to the one with the most quota left
cswap alias 1 pessoal          # short alias, optional
```

### What cannot be automated

Step 2 requires **a browser and your credentials** — it is interactive OAuth. No tool in the
survey gets around that; all of them depend on you logging in once per account. Their promise is
that this is *the last time*, because from then on the token is renewed on its own.

### Alternative: long-lived token

Claude Code 2.1.221 has `claude setup-token`, which generates a long-lived OAuth token, and claude-swap
accepts registering it directly:

```bash
cswap add-token sk-ant-oat01-... --email conta2@exemplo.com
```

Even so, you have to be logged in as account 2 to *generate* its token — the interactive step does not
disappear, it only moves. It is worth it if you want to register an account from another machine.

### Undo

```bash
cswap remove 2              # takes an account out of management
cswap purge                 # removes all of claude-swap's data
uv tool uninstall claude-swap
cp ~/.claude/.credentials.json.bak-AAAA-MM-DD ~/.claude/.credentials.json   # restores the login
```

---

## 8. Incident: account 1 requiring a new login

**What happened (2026-08-04):** after following the first version of the script in section 7, account 1 became
unusable. claude-swap's own diagnosis:

```
1: account-a@example.invalid
   re-login needed — refresh token dead; log in with Claude Code, then run: cswap add
   • stored backup: fresh, refresh token yes, expires 19:53 in 3h 57m

2: account-b@example.invalid (active)   ├ 5h: 0%   ├ 7d: 2%   └ Fable: 0%
   • active profile: fresh, refresh token yes, expires 23:53 in 7h 57m
```

**The detail that closes the diagnosis:** the stored backup is **fresh**, with a refresh token present and an
access token valid for 4 more hours. In other words, **the token did not expire — it was invalidated on the
server side**. In claude-swap's code (`switcher.py:3582`), the sentinel `USAGE_RELOGIN_REQUIRED` is
raised when renewal returns **`invalid_grant`**.

**Two possible causes, both compatible with the evidence:**

1. **`claude auth logout` revoked account 1's token family on the server.** It was the step that the
   first version of the script said to run, and that the official README does not have. It is the most
   likely hypothesis.
2. **Refresh token consumed by a live session.** There were **7 Claude Code sessions in 4 projects**
   running during the operation. If one of them rotated the refresh token after `cswap add` captured
   the credential, the vault was left with an already spent token — which also returns `invalid_grant`. It is the problem
   described in claude-swap issue #196 (*"Never consume a stale refresh token"*).

In both cases the repair is the same.

### Repair, without breaking account 2

The order matters: step 1 forces claude-swap to store a **fresh** copy of account 2 before leaving
it. Without that, account 2 runs the risk of repeating the same problem.

```bash
export PATH="$HOME/.local/bin:$PATH"

# 1. stores account 2 fresh in slot 2 and activates slot 1 (dead credential, momentarily)
cswap switch 1

# 2. re-authenticates account 1 — WITHOUT logout
claude auth login --email account-a@example.invalid

# 3. rewrites account 1 with the new token
cswap add --slot 1

# 4. check: both should appear without a warning
cswap list --token-status

# 5. optional: back to account 2
cswap switch 2
```

**Before starting, close the other VS Code windows.** There were 7 active sessions in 4 projects; leave at
most one open during the operation.

### Collateral damage: MCP refresh tokens lost

Discovered when comparing the 15:52 backup with the already repaired file.

**Size history of `~/.claude/.credentials.json`:**

| Moment | Size | Event |
|---|---|---|
| 15:18 | **14,238 bytes** | original state |
| 15:52 | 14,238 bytes | manual backup created ✅ |
| 15:53 | **509 bytes** | after `logout` + login of account 2 |
| 16:11 | 3,828 bytes | after the repair |

509 bytes is the size of a login done from scratch — only the `claudeAiOauth` block.

**Field-by-field comparison (backup × current):** 89 fields against 69. The 7 MCP servers are still
present, but **all of them lost `refreshToken`, `expiresAt` and `scope`**, and all the access tokens
changed. Affected: `cloudflare-api`, `cloudflare-bindings`, `cloudflare-builds`,
`cloudflare-observability`, `figma`, `resend` (plugin) and `resend` (standalone).

**Consequence:** the MCPs work while the current access tokens are valid, but **without a refresh token they do not
renew on their own**. When they expire, they require manual re-authentication via `/mcp`.

**Cause — two hypotheses, without settling it:**
1. `claude auth logout` cleared the whole file (MCP included), and the next login recreated only the
   account part. The jump to 509 bytes favours this reading.
2. claude-swap issue #135 — *"Account switch clobbers live MCP OAuth tokens with the target slot's
   stale snapshot"*. It is listed as fixed in 0.24.1, but the symptom matches.

**Why NOT to restore `mcpOAuth` from the backup:** if those refresh tokens have already been rotated,
reintroducing them may revoke the whole grant on the provider side — the failure mode documented in
caam issue #19, where reintroducing a consumed refresh token permanently revoked an account. The
risk of making it worse outweighs the gain. **Re-authenticate via `/mcp` when necessary.**

**Keep `~/.claude/.credentials.json.bak-2026-08-04`** — it is the only complete copy of the previous state, and
the metadata (`serverUrl`, `clientId`, `redirectUri`) serve to reconfigure if something becomes unrecoverable.

### Rules that came out of this incident

- **Never `claude auth logout` with managed accounts.** To swap accounts use `claude auth login`
  (which replaces the live credential) or `cswap switch`.
- **Close the editors before `cswap add`.** Capturing the credential cannot compete with a live session
  that may rotate the token at the same instant.
- **Check with `cswap list --token-status` after each addition**, not with `cswap list` — the
  `--token-status` shows the state of the stored backup, which is where the problem appears.
- **The manual backup is not optional.** Without the 15:52 `.bak` there would be no way to even *know* that the
  MCP refresh tokens had vanished. Do the `cp` before any operation.
- **Check the file size after operating.** A sharp drop (14 KB → 0.5 KB) is the fastest
  sign that something beyond the account was erased:
  ```bash
  stat -c '%s bytes' ~/.claude/.credentials.json
  jq -r '.mcpOAuth | keys[]' ~/.claude/.credentials.json | wc -l   # how many MCPs authenticated
  ```
