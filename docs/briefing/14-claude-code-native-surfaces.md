# Report 14 — Claude Code's native surfaces: what the platform already offers

> **Date:** 2026-08-07 · Surveyed from the official documentation (`code.claude.com/docs`), the CHANGELOG of the
> `anthropics/claude-code` repository, and by direct inspection of `~/.claude` on this machine.
>
> **Why it exists:** three gaps that [R7 §3](07-feature-catalogue-and-schedule.md) declared to have no
> solution — error detection without a proxy, client version uniformity, and a view of who is using
> what — **are already native features**. And there are two authentication doors that **none of the 13 projects in the
> survey uses**.
>
> Complements [R13](13-community-findings.md), which is what the community found out the hard way.

---

## Index

| § | Topic |
|---|---|
| 1 | [Hooks: 31 events, and one of them is the error sensor](#1) |
| 2 | [Authentication: precedence, and two unexplored doors](#2) |
| 3 | [Where the credential lives, per platform](#3) |
| 4 | [Managed settings and version pinning — F-6 without code](#4) |
| 5 | [Observable local surfaces](#5) |
| 6 | [Native Windows, officially](#6) |
| 7 | [Binary integrity and signing](#7) |
| 8 | [Relevant CHANGELOG extract](#8) |
| 9 | [What this replaces in our catalogue](#9) |

---

<a id="1"></a>
## 1. Hooks: 31 events, and one of them is the error sensor

Source: [code.claude.com/docs/en/hooks](https://code.claude.com/docs/en/hooks). Configured under the
`hooks` key of `settings.json`.

### 1.1 The complete list

| # | Event | When it fires |
|---|---|---|
| 1 | `SessionStart` | a session starts or is resumed |
| 2 | `Setup` | Claude Code starts with `--init-only`, or `--init`/`--maintenance` in `-p` mode |
| 3 | `UserPromptSubmit` | you send a prompt, before Claude processes it |
| 4 | `UserPromptExpansion` | a typed command expands into a prompt |
| 5 | `PreToolUse` | before a tool call executes |
| 6 | `PermissionRequest` | a tool call needs a permission decision |
| 7 | `PermissionDenied` | a call is denied by the auto-mode classifier |
| 8 | `PostToolUse` | after a tool call succeeds |
| 9 | `PostToolUseFailure` | after a tool call fails |
| 10 | `PostToolBatch` | after a whole batch of parallel calls resolves |
| 11 | `Notification` | Claude Code sends a notification |
| 12 | `MessageDisplay` | while assistant message text is displayed |
| 13 | `SubagentStart` | a subagent is created |
| 14 | `SubagentStop` | a subagent finishes |
| 15 | `TaskCreated` | a task is being created |
| 16 | `TaskCompleted` | a task is being marked as completed |
| 17 | `Stop` | Claude finishes responding |
| 18 | **`StopFailure`** | **the turn ends because of an API error** |
| 19 | `TeammateIdle` | an agent-team teammate is about to go idle |
| 20 | `InstructionsLoaded` | a `CLAUDE.md` or `.claude/rules/*.md` is loaded |
| 21 | `ConfigChange` | a configuration file changes during the session |
| 22 | `CwdChanged` | the working directory changes |
| 23 | `DirectoryAdded` | a working directory is added mid-session |
| 24 | `FileChanged` | a watched file changes on disk |
| 25 | `WorktreeCreate` | a worktree is being created |
| 26 | `WorktreeRemove` | a worktree is being removed |
| 27 | `PreCompact` | before context compaction |
| 28 | `PostCompact` | after compaction completes |
| 29 | `Elicitation` | an MCP server asks for user input during a tool call |
| 30 | `ElicitationResult` | after the user answers an MCP elicitation |
| 31 | `SessionEnd` | a session ends |

### 1.2 `StopFailure` — the sensor that solves error detection without a proxy

```jsonc
{
  "hooks": {
    "StopFailure": [
      {
        "matcher": "rate_limit|authentication_failed|overloaded|billing_error|oauth_org_not_allowed",
        "hooks": [ { "type": "command", "command": "/path/to/kyomei-hook" } ]
      }
    ]
  }
}
```

**Error types available in the matcher:**

```
rate_limit · overloaded · authentication_failed · oauth_org_not_allowed · billing_error
invalid_request · model_not_found · server_error · max_output_tokens · unknown
```

**Documented limitation:** *"Output and exit code are ignored"* — the hook **cannot block the action or
return a decision**. It only serves for side effects: logging, notifying, acting from outside.

> **Practical consequence:** the request has already failed when the hook runs. The account swap it triggers
> applies to the **next** message — which is acceptable, because the swap is picked up by a live session
> ([R4 §4](04-vscode-feasibility.md)).

### 1.3 `SessionEnd` — and the matcher that detects anti-pattern no. 1

The matcher filters by termination reason:

```
clear · resume · logout · prompt_input_exit · bypass_permissions_disabled · other
```

> **`logout` is gold:** anti-pattern no. 1 of [R6](06-handoff-and-project-brief.md) — *never
> `claude auth logout` with managed accounts, because it revokes the token family* — becomes
> **detectable in real time**, instead of discovered through the damage.

**Limitations:** output and exit code are also ignored. And there is a **shared time budget of
1.5 s** for all `SessionEnd` hooks together (raisable up to 60 s via an individual `timeout`).

### 1.4 What the documentation does not say

- **Does `SessionStart` fire before or after Claude Code reads the credential?** Undocumented. `Setup`
  fires before the session's work (but only in `--init-only`/`--init`/`--maintenance`). **It is a
  ~15-minute test** and decides whether seeding is picked up in the very first session or only in the next one
- `SessionStart` receives an **optional, not guaranteed** `model` field, and reports
  `source: "resume"` / `"fork"` as the case may be

### 1.5 Other events with direct use for us

| Event | Use |
|---|---|
| `SessionStart` | fetch a fresh badge, write it, **register the session with the coordinator** (F-5) |
| `SessionEnd` | deregister the session; `logout` matcher as an alarm |
| `ConfigChange` | detect **another credential manager** meddling — claude-swap #207/#153 |
| `PostToolUseFailure`, `PostToolBatch`, `SubagentStart`/`SubagentStop` | finer-grained usage telemetry, if we want it |

### 1.6 State on this machine

`~/.claude/hooks/` exists and is **empty**. Neither `settings.json` nor `settings.local.json` has the
`hooks` key. **Nothing to preserve in a merge — but the key belongs to the user, and the merge will have to be per key, with the
same discipline as `mcpOAuth`.**

---

<a id="2"></a>
## 2. Authentication: precedence, and two unexplored doors

Source: [code.claude.com/docs/en/authentication](https://code.claude.com/docs/en/authentication).

### 2.1 The order of precedence, documented

```
1. Cloud provider credentials         (CLAUDE_CODE_USE_BEDROCK / _VERTEX / _FOUNDRY)
2. ANTHROPIC_AUTH_TOKEN               → header Authorization: Bearer
3. ANTHROPIC_API_KEY                  → header X-Api-Key
4. apiKeyHelper                       → output of a script
5. CLAUDE_CODE_OAUTH_TOKEN            → long-lived token from claude setup-token
6. Subscription OAuth credentials     → what /login writes   ← what we studied for 12 reports
```

A **Claude apps gateway** session sits **outside** that list: it is provider selection, and overrides even
Bedrock/Vertex/Foundry.

**Details that matter:**
- With `ANTHROPIC_API_KEY` set and an active subscription, **the key prevails once approved**. In
  interactive mode you are asked once and the choice is remembered; **in `-p` the key is always used when
  present**. This confirms the care taken in [R9 §8](09-credential-without-refresh-token-experiment.md) to
  clear the three variables in every test
- `apiKeyHelper`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` **apply to the CLI and to the surfaces
  that wrap it** — VS Code extension, Agent SDK, GitHub Actions. **Claude Desktop and cloud
  sessions do not call `apiKeyHelper` nor read those variables** (they use OAuth)
- **Claude Code on the Web always uses the subscription credentials** — variables in the sandbox do not
  override them

### 2.2 Door A · `claude setup-token` — a one-year OAuth token

```bash
claude setup-token
```

From the documentation:

> *"For CI pipelines, scripts, or other environments where interactive browser login isn't available,
> generate a **one-year OAuth token**. […] The command opens the same browser authorization flow as
> `/login`, and the token prints to the terminal after you approve access. **It does not save the token
> anywhere** — copy it and set it as `CLAUDE_CODE_OAUTH_TOKEN`."*
>
> *"This token **authenticates with your Claude subscription** and requires a Pro, Max, Team, or
> Enterprise plan."*

**The price, explicit:**

> *"It can only make model requests, so it **can't establish Remote Control sessions or fetch claude.ai
> connectors**. MCP servers you configure locally still work."*

**And one more restriction:** *"Bare mode (`--bare`) does not read `CLAUDE_CODE_OAUTH_TOKEN`."*

**What [R13 §3.3](13-community-findings.md) adds, and the documentation does not say:** clauth
uses this **in production** since issue #52, precisely to solve the problem of two writers over
a single-use chain. And **the scopes are reduced** — `user:inference` + `user:sessions:claude_code`
— which makes **`/api/oauth/usage` answer 403** for that token (verified live by them).

> **If this holds for our case, F-1 (renewal with a single owner) and F-2 (distributed lock) stop
> being mandatory**, because a token that does not rotate has nothing to be burned.

### 2.3 Door B · `apiKeyHelper` — the client fetches the badge on its own

From the authentication documentation:

> *"Configure the [`apiKeyHelper`] setting to run a shell script that returns an API key."*
>
> *"**Refresh intervals:** by default, `apiKeyHelper` is called **after 5 minutes or on HTTP 401
> response**. Set `CLAUDE_CODE_API_KEY_HELPER_TTL_MS` for custom refresh intervals."*
>
> *"**Slow helper notice:** if `apiKeyHelper` takes longer than 10 seconds to return a key, Claude Code
> displays a warning notice in the prompt bar showing the elapsed time."*
>
> *"**Helper failures:** when the script exits with an error, times out, or prints nothing, requests fail
> with `Your apiKeyHelper script is failing` **within three attempts**. Before v2.1.208, helper failures
> surfaced as a generic 401 after about ten silent retries."*

From the settings documentation: it runs through the system shell (`/bin/sh` on Unix, **`cmd` on Windows**), and the
output is sent **as `X-Api-Key` and as `Authorization: Bearer`**. It lives only in the user scope
(`~/.claude/settings.json`), not in project or local.

**If a subscription access token is accepted through this path, these stop being necessary:**

| Feature | Why |
|---|---|
| **R-10** lock protocol | there is no contested file |
| **R-11** atomic write | there is no write |
| **R-12** merge preserving `mcpOAuth` | the file is not touched |
| the 5-min margin of [R11](11-long-session-and-renewal-margin.md) | the helper's TTL replaces it |

**The three caveats, and the third is the most serious:**

1. The output goes into **both** headers. An `sk-ant-oat01-` token is probably accepted in `Bearer`. **Not
   measured.**
2. **Anthropic classifies this path as an "environment credential", not as a subscription.** The
   documentation says `forceLoginOrgUUID` **blocks** `apiKeyHelper` sessions *"since organization
   membership can't be verified for an environment credential"*. A different category.
3. **Zero of the 13 projects in the survey use either of the two doors.** Either nobody noticed, or
   someone tried and it does not work.

### 2.4 Expiry warning — native since v2.1.203

> *"When the login you created with `/login` is within **three days** of expiring, Claude Code shows a
> warning at startup: `Your login expires in 3 days · run /login to renew`."*
> Requires v2.1.203+. **Before v2.1.217 the warning appeared five days in advance.**

And `/status` shows a `Login` line reading `Expired — log in again`, with the saved organisation and e-mail,
since **v2.1.210**. The warning **never blocks a request**.

It **does not appear** when the active credential comes from a cloud provider, `ANTHROPIC_API_KEY`,
`ANTHROPIC_AUTH_TOKEN` or `apiKeyHelper`.

> **Corrects [R8 §2](08-credential-anatomy-and-architectures.md)**, which bet on this as the best
> return per line of code in the project. It is still worth **aggregating** the N accounts in one panel — including
> the ones nobody has opened, which is precisely where the individual warning does not reach.

Corresponding error documentation: once expired and unable to renew, every request fails with
`Login expired · Please run /login`. **Before v2.1.206 this appeared as a model error.**

### 2.5 `forceLoginMethod` and `forceLoginOrgUUID`

Managed settings that restrict login to a specific Anthropic organisation. **Not our case**
(personal accounts), but the documented behaviour has two informative details:

- In v2.1.212+, **every login path** enforces `forceLoginMethod` — terminal, VS Code extension,
  Agent SDK, `claude setup-token`, `/install-github-app`, gateway. Before, only the terminal did
- `claude setup-token` and `/install-github-app` **enforce only `forceLoginMethod`**, not
  `forceLoginOrgUUID` — *"so they can mint a token in a different organization"*
- Both keys **block sessions authenticated by `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` or
  `apiKeyHelper`** — see §2.3, caveat 2

---

<a id="3"></a>
## 3. Where the credential lives, per platform

From the authentication documentation, section *Credential management*, **verbatim**:

> - *"On **macOS**, credentials are stored in the encrypted macOS Keychain."*
> - *"On **Linux**, credentials are stored in `~/.claude/.credentials.json` with file mode `0600`."*
> - *"On **Windows**, credentials are stored in `%USERPROFILE%\.claude\.credentials.json` and inherit the
>   access controls of your user profile directory, which restricts the file to your user account by
>   default."*
> - *"If you've set the `CLAUDE_CONFIG_DIR` environment variable **on Linux or Windows**, the
>   `.credentials.json` file lives under that directory instead."*
> - *"Claude Code manages `.credentials.json` through `/login` and `/logout`."*

| | Linux | **Windows** | macOS |
|---|---|---|---|
| Format | JSON file | **JSON file** | encrypted Keychain |
| Path | `~/.claude/.credentials.json` | `%USERPROFILE%\.claude\.credentials.json` | derived service name — see below |
| Permission | `0600` | **inherits the profile directory's ACL** | — |
| `CLAUDE_CONFIG_DIR` honoured | ✅ | ✅ **documented** | ✅ (see C-2 in [R13 §10](13-community-findings.md)) |

**On macOS**, the service name is derived from the config dir —
`Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}` — and there is
`CLAUDE_SECURESTORAGE_CONFIG_DIR` to override it. Not officially documented; measured by instrumentation
in claude-code-profiles issue #8 ([R13 §10, C-2](13-community-findings.md)).

> **Native Windows works like Linux.** No DPAPI, no Credential Manager. The only different one is macOS,
> which is out of scope.
>
> **The only loss:** the inherited ACL is not equivalent to `0600` — see [R13 §6.2](13-community-findings.md).

**Authentication types supported in the same file:** claude.ai credentials, Claude API credentials,
Microsoft Foundry Auth, Bedrock Auth, Vertex Auth, and Claude apps gateway session tokens.

---

<a id="4"></a>
## 4. Managed settings and version pinning — F-6 without code

Source: [code.claude.com/docs/en/settings](https://code.claude.com/docs/en/settings).

### 4.1 Where the configuration files live

| Scope | macOS | Linux/WSL | **Windows** |
|---|---|---|---|
| User | `~/.claude/settings.json` | `~/.claude/settings.json` | `%USERPROFILE%\.claude\settings.json` |
| Project | `.claude/settings.json` | same | same |
| Local | `.claude/settings.local.json` | same | same |
| **Managed** | `/Library/Application Support/ClaudeCode/managed-settings.json` | `/etc/claude-code/managed-settings.json` | `C:\Program Files\ClaudeCode\managed-settings.json` |
| Managed (drop-in) | `…/managed-settings.d/*.json` | `/etc/claude-code/managed-settings.d/*.json` | `C:\Program Files\ClaudeCode\managed-settings.d\*.json` |
| **Registry (Windows)** | — | — | `HKLM\SOFTWARE\Policies\ClaudeCode` (admin) and `HKCU\SOFTWARE\Policies\ClaudeCode` (user), value `Settings` as JSON |

**Precedence, from strongest to weakest:**

```
1. Managed (cannot be overridden, save for documented exceptions)
2. Command-line arguments
3. Local  (.claude/settings.local.json)
4. Project (.claude/settings.json)
5. User
```

**Permission rules merge across scopes** instead of overwriting; a restrictive value from the managed
scope prevails.

> **On Windows, the registry is the Group Policy route** — it is how configuration is distributed to N
> machines without touching each one.

### 4.2 The version keys

| Key | Where it can appear | What it does |
|---|---|---|
| `autoUpdatesChannel` | user, project, local, managed | `"latest"` (default) or `"stable"` — the latter stays ~1 week behind and **skips releases with serious regressions** |
| `minimumVersion` | normal settings | **floor**: auto-update and `claude update` refuse to install a version below it. Switching from `latest` to `stable` via `/config` asks whether you want to stay on the current version — and staying **writes `minimumVersion`** |
| `requiredMinimumVersion` | **managed only** | the organisation's mandatory minimum |
| `requiredMaximumVersion` | **managed only** | mandatory maximum; auto-update also respects that ceiling |

**The central claim**, from the setup documentation:

> *"The `minimumVersion` pin only constrains updates. **To make Claude Code refuse to start outside a
> version range, use the managed settings `requiredMinimumVersion` and `requiredMaximumVersion`
> instead.**"*

**The caveat**, from the settings documentation:

> *"`requiredMinimumVersion` and `requiredMaximumVersion` **fail open by design**: an **invalid value** is
> stripped rather than enforced, so a bad policy push cannot prevent Claude Code from starting."*

> **A coherent reading of the two:** a **malformed** value is discarded (protection against a broken
> policy); a **version outside the range** prevents startup. **Worth confirming empirically before
> depending on it.**

### 4.3 How this solves F-6

[R7 §3](07-feature-catalogue-and-schedule.md) defines **F-6 · client version uniformity**
as a need without a solution, and §5 lists it among "what genuinely reduces risk".
[R13 §2.2](13-community-findings.md) shows that **the version travels in the request body**
(`x-anthropic-billing-header: cc_version=…`), which makes uniformity a requirement and not a
refinement.

```jsonc
// C:\Program Files\ClaudeCode\managed-settings.json
// or HKLM\SOFTWARE\Policies\ClaudeCode → Settings
{
  "autoUpdatesChannel": "stable",
  "requiredMinimumVersion": "2.1.220",
  "requiredMaximumVersion": "2.1.224"
}
```

> **F-6 stops being code (R-74, our own auto-update with SHA-256) and becomes a distributed configuration
> file.** What is left for us is to **distribute and verify** that file — and, if we want,
> **measure** each machine's version, which is free (§5.1).

### 4.4 Turning auto-update off

```jsonc
{ "env": { "DISABLE_AUTOUPDATER": "1" } }
```

`DISABLE_AUTOUPDATER` **only stops the background check**; `claude update` and `claude install`
keep working. To block **every** path, including manual updates, use
`DISABLE_UPDATES`. Homebrew, WinGet, apt, dnf and apk **do not auto-update by default**;
`CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE=1` makes Claude Code run the upgrade for you on the first
two.

> ⚠️ **On WinGet the upgrade can fail while Claude Code is running, because Windows locks the
> executable.**

### 4.5 Other credential-related keys

| Key | What it does |
|---|---|
| `apiKeyHelper` | §2.3 |
| `awsAuthRefresh` | script that modifies the `.aws` directory (e.g. `aws sso login --profile x`) |
| `awsCredentialExport` | script that prints AWS credentials as JSON |
| `sandbox.credentials` | masking/denial of credentials in the sandbox — **managed only** |

**`CLAUDE_SECURESTORAGE_CONFIG_DIR` does not appear in the documentation.** It exists; see §3.

---

<a id="5"></a>
## 5. Observable local surfaces

Inspected on this machine on 2026-08-07. **All of this is file reading — no network, no quota, no
traffic observation.**

### 5.1 `~/.claude/sessions/{pid}.json` — solves F-5 and measures F-6

Keys present:

```
cwd · entrypoint · kind · messagingSocketPath · name · nameSource
peerProtocol · pid · procStart · sessionId · startedAt · version
```

| Field | Use |
|---|---|
| `pid`, `procStart`, `startedAt` | who is running, since when — **F-5** |
| `cwd` | in which project (hash it before propagating — see [R13 §7](13-community-findings.md) and the metadata/content distinction) |
| `sessionId` | correlate with the `metadata.user_id` that goes to the API |
| **`version`** | **that session's client version — F-6, for free** |
| `entrypoint`, `kind` | CLI, extension, background, etc. |

`claude-swap` already reads this directory for live-session detection, together with PID liveness
(`process_detection.py:73-86`; on Windows,
`OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION=0x1000)` + `CloseHandle`).

### 5.2 `~/.claude/ide/{pid}.lock`

```
authToken · ideName · pid · runningInWindows · transport · workspaceFolders
```

It says **which editor** is open and on **which folders**. And the `runningInWindows` field shows that the client
distinguishes native Windows from WSL.

### 5.3 `~/.claude/projects/**/*.jsonl` — transcripts

**2,761 files** on this machine. Structural fields present (counted without reading conversation content):

```
"type":"message" (103.446) · "type":"assistant" (51.469) · "stop_reason":"tool_use" (48.748)
"type":"user" (26.226) · "type":"tool_use" (24.014) · "type":"tool_result" (24.006)
"is_error":false (13.257) · "type":"thinking" (15.285) · "stop_reason":"end_turn" (2.702)
```

> **`is_error` exists** — tool errors are recorded. **Whether an API error lands there is an unverified
> hypothesis**, and worth ~1 h to answer. If it does, it is a second sensor with no network cost, redundant
> with `StopFailure`.

### 5.4 `~/.claude/daemon/`

```
control.key  (32 bytes)  ·  dispatch  (0 bytes)  ·  roster.json
roster.json → { proto: number, supervisorPid: number, updatedAt: number, workers: object }
```

Claude Code has **its own daemon with a supervisor and workers**, used for background tasks.
On this machine the files have an mtime of 2026-07-10 — inactive. **It is not a public surface; noted so it is not
confused with ours.**

### 5.5 Every directory in `~/.claude`

```
agent-memory · agents · backups · cache · chrome · .claude · commands · daemon · debug
file-history · hooks · ide · jobs · node_modules · paste-cache · plugins · projects
rules · session-env · sessions · shell-snapshots · skills · tasks · teams
```

Relevant for us: `sessions`, `ide`, `projects`, `hooks`, `plugins` (hardcoded, see
[R13 §6.14](13-community-findings.md)), `debug`.

### 5.6 Real structure of the credential on this machine

```jsonc
{
  "claudeAiOauth": {
    "accessToken":            108 chars,   // prefix sk-ant-oat01-
    "refreshToken":           108 chars,   // prefix sk-ant-ort01-
    "expiresAt":               13 digits,  // epoch in MILLISECONDS
    "refreshTokenExpiresAt":   13 digits,
    "scopes":                  99 chars,
    "subscriptionType":         3 chars,   // "max"
    "rateLimitTier":           22 chars
  },
  "mcpOAuth": { /* 7 servers */ },
  "organizationUuid": "…"
}
```

And in `~/.claude.json`: **`machineID` (64 hex characters = 256 bits)**, `userID` (64 chars), and the
`oauthAccount` block with 19 fields, among them `accountUuid`, `emailAddress`, `organizationUuid`,
`organizationRole`, `seatTier`, `userRateLimitTier`.

> `machineID` is the "Device ID" that [R2 §1.4](02-in-depth-dossier.md) describes as sent together with
> `account_uuid` and `organization_uuid`. **It lives inside `CLAUDE_CONFIG_DIR`**, so a new config dir
> generates a new device.
>
> ⚠️ **`.credentials.json` has 5 shared keys + 2 slot keys** — see
> [R13 §5.6](13-community-findings.md). The block above is this machine's, which does not use
> `trustedDeviceToken` nor the three extra `mcp*` keys.

---

<a id="6"></a>
## 6. Native Windows, officially

Source: [code.claude.com/docs/en/setup](https://code.claude.com/docs/en/setup).

### 6.1 Requirements and installation

| | |
|---|---|
| OS | **Windows 10 1809+** or Windows Server 2019+ |
| Hardware | 4 GB+ RAM, x64 or **ARM64** |
| Shell | Bash, Zsh, **PowerShell or CMD** |
| PowerShell | `irm https://claude.ai/install.ps1 \| iex` |
| CMD | `curl -fsSL https://claude.ai/install.cmd -o install.cmd && install.cmd && del install.cmd` |
| WinGet | `winget install Anthropic.ClaudeCode` (**does not auto-update**) |
| npm | `win32-x64` and `win32-arm64` platforms available; requires Node 22+ since v2.1.198 (but the installed binary **does not use Node at runtime**) |

**No Administrator needed** to install.

### 6.2 The official choice table

| Option | Requires | **Sandboxing** | When to use |
|---|---|---|---|
| **Native Windows** | nothing; Git for Windows is optional | ❌ **not supported** | native Windows projects and tools |
| **WSL 2** | WSL 2 enabled | ✅ supported | Linux toolchains or sandboxed execution |
| WSL 1 | WSL 1 enabled | ❌ | if WSL 2 is unavailable |

> **The only documented functional loss of native Windows is sandboxing.**

### 6.3 Bash vs PowerShell as the tool

- **Without Git for Windows:** Claude Code runs commands through the **PowerShell tool**
- **With Git for Windows:** it uses **Git Bash** for the Bash tool. If it cannot find it:

```jsonc
{ "env": { "CLAUDE_CODE_GIT_BASH_PATH": "C:\\Program Files\\Git\\bin\\bash.exe" } }
```

- With Git for Windows installed, the PowerShell tool is in progressive rollout as an additional
  option: `CLAUDE_CODE_USE_POWERSHELL_TOOL=1` to opt in, `0` to opt out

### 6.4 Uninstalling — confirms the paths

```powershell
Remove-Item -Path "$env:USERPROFILE\.local\bin\claude.exe" -Force
Remove-Item -Path "$env:USERPROFILE\.local\share\claude" -Recurse -Force
Remove-Item -Path "$env:USERPROFILE\.claude" -Recurse -Force
Remove-Item -Path "$env:USERPROFILE\.claude.json" -Force
```

> **Confirms that `%USERPROFILE%\.claude` and `%USERPROFILE%\.claude.json` are the real paths** — and note
> the same asymmetry as on Linux: **`.claude.json` lives in the home directory, not inside `.claude\`**.

The VS Code extension, the JetBrains plugin and the Desktop app **also write to `~/.claude/`** — the
directory is recreated if any of them runs after the removal.

---

<a id="7"></a>
## 7. Binary integrity and signing

Relevant to F-6 and to distributing our own binary with the same discipline.

### 7.1 What Anthropic publishes

- Each release publishes a **`manifest.json` with SHA-256 checksums of every binary**, and the manifest is
  **GPG-signed** — verifying the manifest's signature transitively verifies each binary
- Key at `https://downloads.claude.ai/keys/claude-code.asc`; **fingerprint
  `31DD DE24 DDFA B679 F42D 7BD2 BAA9 29FF 1A7E CACE`**
- Manifest signatures available **from release 2.1.89 onwards**; earlier ones have checksums without a
  detached signature

```bash
REPO=https://downloads.claude.ai/claude-code-releases
VERSION=2.1.89
curl -fsSLO "$REPO/$VERSION/manifest.json"
curl -fsSLO "$REPO/$VERSION/manifest.json.sig"
gpg --verify manifest.json.sig manifest.json
```

### 7.2 Platform signatures

| | |
|---|---|
| **macOS** | signed by "Anthropic PBC" and **notarised by Apple**. `codesign --verify --verbose ./claude` |
| **Windows** | signed by "Anthropic, PBC". `Get-AuthenticodeSignature .\claude.exe` |
| **Linux** | binaries are **not** individually signed; integrity comes from the GPG manifest, or from the package manager (apt/dnf/apk have signed repositories) |

### 7.3 The contrast with what the survey does

| | |
|---|---|
| Anthropic | **GPG-signed** manifest + Authenticode + Apple notarisation |
| better-ccflare | **`.exe` signed with Authenticode via SignPath** — only the PE; ELF/Mach-O go unsigned |
| caam | install signed with **cosign** — but verification **failed open** (issue #59) |
| claude-code-profiles | **unsigned `SHA256SUMS`**, coming through the same channel as the artefact |

> **For kyōmei:** signed manifest (cosign or minisign) + Authenticode on the `.exe`. And verification
> **fails closed** — caam's issue #59 is the reminder of why.

---

<a id="8"></a>
## 8. Relevant CHANGELOG extract

Filtered from the `CHANGELOG.md` of `anthropics/claude-code`, most recent first.

### Credentials and authentication

| Version | Entry |
|---|---|
| 2.1.224 | *"Added sandbox credential-masking options: `extract` and `onExtractNoMatch` for structured env values, `decode: "jwt"` with `maskClaims` for JWT-aware masking, and `awsPairs`/`sigv4`"* |
| 2.1.221 | *"Fixed Bedrock authentication with AWS SSO named profiles failing in desktop-managed sessions **on Windows machines that set a stray `HOME` environment variable**"* |
| 2.1.217 | *"Fixed corporate mTLS, TLS-verify, OAuth scope, and proxy settings being ignored in Claude Desktop sessions"* |
| 2.1.207 | *"Fixed an indefinite hang **on Windows** when AWS credential resolution stalls"* |
| 2.1.200 | *"Fixed background sessions silently stopping mid-turn after sleep/wake or when reopening a stalled session"* |

> **A "stray" `HOME` in the Windows environment has already caused an authentication bug.** Note it.

### Windows

| Version | Entry |
|---|---|
| 2.1.224 | *"Fixed **Windows paths with `\u`-prefixed segments** (like `C:\Users\unicorn`) being corrupted into CJK characters"* |
| 2.1.221 | *"Fixed `CLAUDE_CODE_GIT_BASH_PATH` on Windows exiting or being used as bash when the path isn't a bash/sh binary"* · *"Improved Windows startup: process creation times are now read via a **native kernel32 call** instead of spawning PowerShell"* |
| 2.1.218 | *"Fixed **Windows worktree removal deleting files outside the worktree** when an NTFS junction or directory symlink"* |
| 2.1.217 | *"Fixed PowerShell permission checks mishandling paths containing quote characters on Windows"* |
| 2.1.207 | *"Fixed `/background` and `claude --bg` failing with EUNKNOWN on Windows **when Group Policy blocks PowerShell 5.1**"* |
| 2.1.205 | *"Fixed a Windows crash when the directory Claude was launched from is deleted, locked, or unmounted"* |

> The 2.1.218 entry is the same class as claude-swap's PR #159 ([R13 §6.5](13-community-findings.md)):
> **a junction treated as an ordinary directory destroys the target.** It happened to Claude Code itself.

### Hooks

| Version | Entry |
|---|---|
| 2.1.219 | *"Added `DirectoryAdded` hook that fires after `/add-dir` or the SDK `register_repo_root` control request registers a new working directory mid-session"* |
| 2.1.212 | *"Changed `SessionStart` hooks to report source `"fork"` when a session begins as a fork instead of `"resume"`"* |
| 2.1.207 | *"Plugin hooks/monitors/MCP headersHelper: `${user_config.*}` in shell-form commands is now rejected"* |

### MCP

| Version | Entry |
|---|---|
| 2.1.224 | *"Fixed MCP tools that connect mid-turn being deferred for tool search without their names announced to the model"* |
| 2.1.219 | *"Added HTTP status and error text to `claude mcp list` and `/mcp` when a server fails to connect"* |
| 2.1.218 | *"Fixed MCP servers from `--mcp-config` not being connected before the first turn in print mode"* |
| 2.1.211 | *"Fixed plugin MCP servers not reconnecting after an idle web session woke"* |
| 2.1.198 | *"Added startup notice when MCP servers need authentication, pointing at `/mcp`"* |
| 2.1.191 | *"Improved MCP OAuth: discovery and token requests now retry once after transient network errors"* |

### Proxy, base URL and Remote Control

| Version | Entry |
|---|---|
| 2.1.224 / 2.1.222 | *"Fixed stream idle timeout firing on custom `ANTHROPIC_BASE_URL` gateways despite server keep-alive pings"* |
| 2.1.221 | *"Improved tool search on Google Vertex AI: re-enabled for Claude 4.5-generation and newer models"* · *"Changed Remote Control auto-start so **repo-local settings can no longer turn it on**"* |
| 2.1.217 / 2.1.207 | *"Fixed startup connectivity check hanging behind an HTTPS proxy; it now uses the same proxy-aware transport as API requests"* |
| **2.1.198** | ***"Remote Control is now disabled when `ANTHROPIC_BASE_URL` points at a non-Anthropic host"*** — confirms [R5 §3k](05-empirical-tests.md) |

### Daemon and background sessions

| Version | Entry |
|---|---|
| 2.1.224 | *"Fixed plugin install records being silently corrupted when the same plugin is installed in multiple projects"* |
| 2.1.212 | *"Added `/subtask` for launching subagents within a session"* |
| 2.1.207 | *"Fixed `claude rm` leaving the removed job in the daemon roster"* |
| 2.1.205 | *"Fixed background daemon auto-upgrade failure **silently killing all running background sessions**"* |
| 2.1.200 | *"Fixed background-agent daemon on Linux **killing itself and every running agent every ~50 seconds** after unclean shutdown"* |

---

<a id="9"></a>
## 9. What this replaces in our catalogue

| Catalogue item | State before | State now |
|---|---|---|
| **R-33** trigger by 429 · **R-34** by 529 | impossible in the keyring (server blind to traffic) | ✅ **`StopFailure` hook** with the `rate_limit` and `overloaded` matchers |
| Part of **R-85** ban detection | depended on parsing the upstream error in a proxy | ✅ `oauth_org_not_allowed` and `billing_error` matchers — **with the caveat from [R13 §3.7](13-community-findings.md): 403 is indeterminate, only 401 is conclusive** |
| **F-5** who is using what | needed traffic observation | ✅ **read `~/.claude/sessions/*.json`** |
| **F-6** version uniformity | no solution; it was the only F-* without a phase | ✅ **managed settings + Windows registry**, no code |
| **R-74** auto-update with SHA-256 | would have been the implementation of F-6 | ⬇️ **demoted** — the platform already does it. What is left is distributing and verifying the policy file |
| **R-40** passive quota from the headers | "the privilege of whoever has the traffic" | ✅ **minimal request of ~10 tokens** ([R13 §9.9](13-community-findings.md)) — it is not passive, but it is cheap and avoids the throttled endpoint |
| Refresh token expiry warning | would have been a new feature of ours | ⬇️ **native since v2.1.203.** What is left is **aggregating** the N accounts in one panel |
| **F-1** single owner · **F-2** distributed lock | mandatory | ⚠️ **possibly unnecessary** if `claude setup-token` serves — see §2.2 and [R13 §3.3](13-community-findings.md) |
| **R-10/R-11/R-12** lock, atomic write, merge | core of phase 0 | ⚠️ **possibly unnecessary** if `apiKeyHelper` serves — see §2.3 |

### The tests that decide

| # | Test | Cost | What it decides |
|---|---|---|---|
| **A** | Does `apiKeyHelper` accept a subscription access token? Does it come out of the subscription or of "extra usage"? | ~30 min | **eliminates R-10, R-11, R-12 and the 5-min margin** |
| **B** | `claude setup-token` — does the 1-year token work? Scopes? Billing? | ~30 min | **eliminates F-1 and F-2**. Already validated in production by clauth, still to be confirmed here |
| **C** | Does the same token serve **two simultaneous origins**? (Distinct Device IDs → then distinct IPs) | ~40 min | **whether the keyring is viable.** It is still the fundamental one |
| **D** | Does `SessionStart` fire before or after the credential is read? | ~15 min | whether seeding is picked up in the very first session |
| **E** | Does `StopFailure` actually fire on a real 429? | ~20 min | whether the reactive swap exists |
| **F** | Does the minimal request of ~10 tokens return the rate-limit headers? | ~15 min | the phase 2 mechanism |
| **G** | Do `requiredMinimumVersion`/`requiredMaximumVersion` actually prevent startup? | ~15 min | whether F-6 really is free |
| **H** | Does an API error appear in the `.jsonl` files under `projects/`? | ~1 h | a second sensor, redundant with E |

**A, B and C add up to ~1 h 40 min and can cut weeks of scope.**
