# Report 3 — Feature matrix: what they all do, what each one has that is unique

> **Date:** 2026-08-04 · Survey by reading each project's README, internal docs and CLI/API
> surface, via `gh` and WebFetch.
> Complements [Report 1](01-initial-comparison.md) and [Report 2](02-in-depth-dossier.md).

**Projects covered (10):** claude-swap · caam · claude-code-profiles · ccs · teamclaude ·
better-ccflare · ccflare · CC-Router · claude-relay-service (CRS) · CliGate

---

## 1. The finding that changes the decision

**`caam` cannot renew Claude tokens.** Renewal is disabled in code
(`ClaudeRefreshDisabled = true`, with the endpoint marked as speculative) and the README says literally:
*"CAAM cannot refresh Claude tokens — use `/login`"*. It renews tokens for Codex, Gemini and others, but
not for Claude.

> **[rev.6] · 2026-08-07 — "cannot" is a wrong reading: it never really tried.** Commit
> `1ca325c` disabled code whose two constants are marked **`// SPECULATIVE - do not use`**
> in the file itself (`internal/refresh/claude.go:26-31`), and **both are wrong**:
> `https://api.anthropic.com/oauth/token` (wrong host) and `claude-code-cli` (wrong client ID), with the
> grant **form-encoded**.
>
> The correct values, used by **clauth in production**: `https://platform.claude.com/v1/oauth/token`,
> client ID `9d1c250a-e61b-44d9-88ed-5944d1962f5e`, a **JSON** body, and the scopes reordered into a fixed
> canonical order to match the client byte for byte. **Renewing is perfectly feasible.** See
> [R13 §3.1 and §3.2](13-community-findings.md).
>
> caam's demotion is still correct **for the original requirement** — it really does not renew today —
> but the reason is not a platform limitation.

Since your requirement is exactly **"I don't want to stop to log in"**, this demotes caam from second
option to special case. It is still excellent in other dimensions (parallel sessions, per-directory
binding, an interface for agents), but it does not solve the central problem.

Who **renews the token of an idle account** — which is what keeps idle accounts from rotting:

| Project | Renews idle accounts? |
|---|---|
| **claude-swap** | **Yes** — renews during `cswap list`/`auto` and persists the rotated token in the backup |
| **better-ccflare** | **Yes** — 30 min buffer + a scheduler that fires a synthetic keepalive to **open a new 5h window** as soon as the previous one resets |
| **CliGate** | **Yes** — background refresh every 55 min + on start + 5 min before expiry |
| **teamclaude** | Partial — renews on use (5 min before expiry), with coalescing; optional probe switched off |
| **CRS** | Not proactively — renews when the account is selected (60s ahead) |
| **CC-Router** | Yes, apparently (the TUI shows a countdown per account), not explicitly documented |
| **ccs** | Delegated to CLIProxy; not documented for idle accounts |
| **claude-code-profiles** | **N/A** — Claude Code itself renews inside each profile |
| **caam** | **No, for Claude** (disabled in code) |
| **ccflare** | Yes (30s buffer), but the project is abandoned |

---

## 2. The common denominator — what all 10 offer

1. **Managing several Claude accounts without the manual `logout` → `login` cycle.** It is why they all exist.
2. **Credentials stay local**, on your machine (none requires a third-party hosted service).
3. **They support Claude Code** as a client.
4. **They run on Linux.**
5. **Open source** — MIT in eight of them; CliGate is AGPL-3.0; caam is MIT with an addendum that revokes rights
   for Anthropic/OpenAI.
6. **Some way to choose/prefer an account**, even if only by priority or by pausing the others.

**What almost all of them have (exception noted):**

- **Automatic rotation or failover** — all, **except `claude-code-profiles`** (which is deliberately
  manual) and `ccflare` (which only has 5h stickiness, no strategies).
- **Reading Anthropic quota/usage** — all, **except `claude-code-profiles`**.
- **Automatic OAuth token renewal** — all, **except `claude-code-profiles`** (delegates to Claude
  Code) and **`caam` in the specific case of Claude**.

---

## 3. The three families of mechanism

The choice of mechanism determines almost everything else — above all, what happens to a session that
is already running.

### Family A — Credential file swap
**claude-swap · caam**

They rewrite `~/.claude/.credentials.json` (and `oauthAccount` in `~/.claude.json`). Nothing sits in the
request path, so there is no network fingerprint and no anti-abuse surface.

- **claude-swap** does it with careful locking, reimplementing Claude Code's own lock
  protocol. On Linux, the swap **affects an already-open session** (Claude Code detects the mtime change).
- **caam** identifies the active profile by a **SHA-256 hash of the content** of the auth files — there is no
  state file to fall out of sync. But it warns that swapping mid-session *"may cause auth
  errors"*.

### Family B — Configuration directory swap (environment variable)
**claude-code-profiles · ccs (main path)**

Each account is a complete, separate `CLAUDE_CONFIG_DIR`. It is the mechanism that **Anthropic itself
documents**. A running session is not affected — the variable is read at launch.

⚠️ Important caveat: Claude Code issue #30538 reports that **the VSCode extension ignores
`CLAUDE_CONFIG_DIR`** (open, 35 👍). It works in the CLI, but may not work inside the editor.

### Family C — Proxy in the request path
**teamclaude · better-ccflare · ccflare · CC-Router · CRS · CliGate**

You point `ANTHROPIC_BASE_URL` (or a MITM proxy) at `localhost`, and each request is routed
independently. **Structural advantage:** failover is per request and invisible to a live session
— no reloading the window. **Cost:** there is a network fingerprint, there is a management API surface, and
the prompt cache does not cross accounts.

---

## 4. Main matrix

Legend: ✅ has · ⚠️ partial/with a caveat · ❌ does not have

| Feature | claude-swap | caam | cc-profiles | ccs | teamclaude | better-ccflare | ccflare | CC-Router | CRS | CliGate |
|---|---|---|---|---|---|---|---|---|---|---|
| **Mechanism** | cred. swap | cred. swap | config-dir | env + proxy | proxy | proxy | proxy | proxy | relay | proxy |
| **Language** | Python | Go | Shell | TS/Bun | Node | TS/Bun | TS/Bun | Node/TS | Node | Node/Electron |
| Affects an already-running session | ✅ (Linux) | ⚠️ breaks | ❌ | ❌ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Renews an idle token | ✅ | ❌ (Claude) | n/a | ⚠️ | ⚠️ | ✅ | ⚠️ | ⚠️ | ❌ | ✅ |
| Automatic rotation | ✅ | ✅ | ❌ | ✅ | ✅ | ✅ | ⚠️ | ✅ | ✅ | ✅ |
| Choose the account manually | ✅ | ✅ | ✅ | ✅ | ⚠️ | ⚠️ priority | ❌ | ⚠️ | ⚠️ binding | ✅ |
| Accounts in parallel | ✅ | ✅✅ | ✅ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ⚠️ |
| Real Anthropic usage/quota | ✅ | ✅ | ❌ | ✅ | ✅ | ✅✅ | ⚠️ | ⚠️ | ✅ | ✅ |
| TUI | ✅ | ✅ | ❌ | ❌ | ✅ | ❌ | ✅ | ✅ | ❌ | ❌ |
| Web dashboard | ❌ | ❌ | ❌ | ✅ | ❌ | ✅ | ✅ | ❌ | ✅ | ✅ |
| Per-directory binding | ⚠️ `map` | ✅ cascade | ✅✅ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ |
| JSON output / external API | ✅ JSON | ✅✅ JSON+REST | ❌ | ⚠️ | ⚠️ HTTP | ✅ REST+SSE | ✅ REST | ✅ REST | ✅✅ REST | ✅ REST |
| Auth on the management API | n/a | ✅ token | n/a | ⚠️ | ⚠️ loopback | ✅ optional | ❌ | ⚠️ optional | ✅ JWT | ❌ |
| Encrypted credential | ❌ | ⚠️ export only | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ✅ AES | ❌ |
| Service/daemon | ⚠️ crontab | ✅ | ❌ | ✅ Docker | ✅ systemd | ✅ systemd+Docker | ❌ | ✅ systemd | ✅ Docker | ⚠️ |
| Multi-user/team | ❌ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ❌ | ⚠️ | ✅✅ | ❌ |
| CLIs other than Claude | ❌ | ✅ 5 | ❌ | ✅✅ 14+ | ⚠️ in a PR | ✅ 2 clients | ⚠️ | ✅ 3 | ✅ 5 | ✅ 4 |
| ToS warning in the README | ⚠️ in an issue | ✅ FAQ | ❌ n/a | ❌ | ✅ section | ⚠️ | ⚠️ | ✅✅ strong | ✅✅ strong | ❌ |
| Maintenance | ✅ active | ✅ active | ✅ active | ✅ active | ✅ active | ✅ active | ❌ dead | ⚠️ stalled | ✅ active | ⚠️ weak |

---

## 5. Rotation strategies — the names vary, the concepts repeat

There are basically **five concepts**, with different names in each project:

| Concept | Who implements it (name used) |
|---|---|
| **Stick to one account for a period** (preserves the prompt cache) | ccflare and better-ccflare (`session`, 5h window) · CRS (`sticky sessions`, 1h TTL) · ccs (`session affinity`, 1h TTL) · teamclaude (`distributeSessions`, pinned by `session-id`) |
| **Take turns in order** | CC-Router (round-robin) · ccs (`round-robin`) · caam (`round_robin`) · CliGate (`sequential`) |
| **Pick whoever has the most headroom** | claude-swap (`best`) · better-ccflare (`least-used`) · CC-Router (least loaded) |
| **Spend first what resets first** (use-it-or-lose-it) | claude-swap (`consume-first`) · teamclaude (default) · better-ccflare (`session-drain-soonest`) |
| **A fixed priority you define** | CRS (priority + LRU on a tie) · teamclaude (`priority`) · better-ccflare (`--set-priority`, 0-100) · ccs (`fill-first`) |

Two have strategies nobody else has:
- **caam** — `smart`: combines cooldown, account health, recency, plan tier and jitter, with a health
  score 🟢🟡🔴⚪ and exponential penalty decay (20% every 5 min).
- **better-ccflare** — **Combos**: named fallback chains crossing providers and models, one
  per family (Opus/Sonnet/Haiku), with ordered `(account, model)` slots and an automatic cascade skipping
  unavailable slots.

**Rotation triggers** also vary, and the difference matters:
- **Quota threshold** (before it runs out): claude-swap 90%, teamclaude 98%
- **429 error received**: CC-Router, CRS, CliGate, better-ccflare, caam (`caam run` re-runs)
- **529 overload**: only better-ccflare and CRS handle it separately
- **Circuit breaker** per account/provider: only better-ccflare
- ⚠️ **teamclaude deliberately does NOT rotate on a transient 429** (issue #137 open) — it is the largest
  behavioural divergence in the set

---

## 6. What each project has that is unique

### claude-swap
- **A lock protocol compatible with Claude Code's** — reimplements the lock semantics
  (`.oauth_refresh.lock`, `.claude.lock`, `.claude.json.lock`) and acquires them in the same order, avoiding a race
  with a live session. No other does this.
- **An empirically measured polling policy** (~28–30 req/hour per token) with AIMD backoff and jitter,
  so as not to be blocked by the usage endpoint.
- **Quarantine of an account** whose refresh token returned `invalid_grant`.
- **Weekly pace indicator**: `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`.
- A versioned and **explicitly additive** JSON contract (`SCHEMA_VERSION = 1`), with tests.

### caam
- **Shallow profiles** — a `$HOME` where only the auth files are real and everything else is a symlink to
  the real `~/`. You run N simultaneous sessions, each on its own quota, **sharing**
  `~/.bashrc`, `~/.gitconfig`, `~/.ssh` and the conversation history. Nobody else does this.
- **Detection of the active profile by content hash** — no state file to fall out of sync.
- **`caam robot` interface** — a command subtree made for agents/orchestrators, with
  `robot watch` emitting JSON per line, plus a local REST (`caam serve --port 7891`) with a token.
- **Forecasting**: `caam limits --forecast` and `caam precheck` (session planner) say when it is worth
  starting and the best moment to swap.
- **WezTerm integration** — `caam wezterm login-all` does a batch `/login` across panes.
- **Encrypted bundles** for transfer (AES-256-GCM + Argon2id).

### claude-code-profiles

> **[rev.6]** Two corrections: it **does not have "~100 lines of shell"** — it is **3,013 lines** across three
> runtimes (`.sh` 1031 · `.ps1` 862 · `.cmd` 824), with release CI, checksums and a full updater. And
> **issue #8 was retracted by the author himself**: the macOS Keychain **is** derived from the config dir
> (`Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`), and
> `CLAUDE_SECURESTORAGE_CONFIG_DIR` exists. See [R13 §10](13-community-findings.md), C-1 and C-2.

- **A `.claude-profile` file that can be committed to the repository** — the account follows the folder, and the whole team inherits
  the configuration. Automatic swap on `cd` (hooks for zsh, bash, POSIX, PowerShell).
- **Total transparency** — you keep typing `claude`, `claude --resume`, `claude -p`.
- **Auto-update that verifies the SHA-256** of the script and of the VERSION file before replacing, and refuses
  a downgrade without `--force`.
- **Zero risk surface** — never touches the traffic, makes no API call at all.

### ccs
- **The widest range of providers** — 14+ OAuth providers and several API/local ones, plus 5 runtimes
  (Claude Code, Codex, Droid, Cursor, OpenCode).
- **Tool injection** — provisions WebSearch and image analysis for third-party CLIs that do not
  have them natively.
- **A per-profile context model** — `isolated` vs `shared` with `context_group`, and `continuity_mode:
  deeper` syncing `session-env`, `file-history`, `shell-snapshots` and `todos`.
- **The only one that treats ban risk as engineering**: after a real enforcement case, it implemented
  account deduplication across providers, **ban detection by parsing the upstream error with auto-pause**
  and a concurrent-session warning.
- `ccs env --ide vscode|cursor|windsurf` — exports the environment for IDE extensions.
- Remote deploy over SSH: `ccs docker up --host meu-servidor`.

### teamclaude
- **Zero runtime dependencies** and X.509 implemented in pure JavaScript (no openssl).
- **A MITM CA never installed in the system trust store** — trusted only by the child `claude` process.
- **Quota tracked per model family** — an account exhausted on Fable still serves Opus/Sonnet.
- **Storm control** — after a swap, concurrency starts at 1 and rises gradually, so a herd of
  agents does not knock down the new account.
- **Rewriting of `account_uuid`** in `metadata.user_id` to match the injected token — the swap becomes
  invisible to the client.
- **Residential proxy mode** (sx.org) — rotates the **egress IP** instead of the account.
- `holdSeconds` — holds the client's connection open waiting for quota instead of returning 429.

### better-ccflare
- **Combos** — fallback chains across providers and models (described in section 5).
- **Range of backends**: 14+, including Bedrock (SigV4), Vertex AI, local Ollama, NanoGPT, z.ai,
  Minimax, OpenRouter, Qwen, xAI.
- **Remote/headless mode** — OAuth credentials stay on a trusted server; the disposable VPS only has
  a `btr-` key.
- **`stream_terminal_state`** (`complete`/`recovered`/`truncated`/`client_cancelled`) — makes visible a
  200 that died midway.
- **PostgreSQL** for multi-pod Kubernetes; built-in SSL/TLS; `--doctor`, `--repair-db`.
- **A scheduler that opens a new 5h window** with a synthetic keepalive as soon as the previous one resets.
- The only one with documented **ARM64** (Raspberry Pi, Graviton, Ampere).

### ccflare — ruled out
Nothing unique that the others do not do better. Kept in the matrix only as a historical reference: abandoned
since April 2026, 21 unpatched dependency CVEs, a management API without authentication, and the
`.env.example` still advertises strategies that were removed from the code.

### CC-Router
- **Interception of Claude Desktop / Cowork** via process-scoped mitmproxy — unique in the set.
  Cost on Linux: requires mitmproxy ≥ 11.1 and kernel ≥ 6.8 (eBPF).
- **Install-free client mode** — `cc-router client connect <url>` points the machine at a remote router.
- **Live model discovery** via `GET /v1/models`, with a per-provider prefix.
- Cross routing Anthropic-Messages → OpenAI-Responses.
- ⚠️ A documentation contradiction: `docs/security.md` states *"no telemetry, no analytics"*, but the README
  documents Aptabase telemetry with an hourly heartbeat (opt-out via `DO_NOT_TRACK=1`).

### CRS (claude-relay-service)
- **The only truly multi-user one**: per-person API keys, individual quotas, daily/total cost
  limits, **LDAP**, and per-user usage attribution.
- **Quota redemption cards** (`POST /users/redeem-card`) — a credit system.
- **Credentials encrypted at rest** (AES-256-CBC in Redis) — the only one that encrypts.
- **Per-account HTTP/SOCKS5 proxy** — IP isolation per account.
- **Cooldown TTL per error class** (503, 5xx, overload, auth, timeout), overridable per account.
- **A cron health test** configurable per account.
- `weeklyOpusCostLimit` — a budget specific to Opus.
- ⚠️ Versions ≤ v1.1.248 have a **critical admin authentication bypass**; the project itself advises migrating
  to the successor (sub2api).

### CliGate
- **Scope far beyond a proxy**: a resident agent with memory, policies, approvals, scheduled tasks,
  MCP, shell/file tools and desktop automation.
- **Chat channels** — Telegram, Feishu and DingTalk with pairing approval.
- **An editable price registry** (`PUT /api/pricing`) and image generation with per-image billing.
- A desktop mascot with an SSE stream, voice transcription (Whisper).
- ⚠️ Management API **with no authentication at all** (only CORS restricted to localhost), Node ≥ 24, in-depth
  documentation only in Chinese, recent commits titled `delete`, `delete`, `pet`.

---

## 7. Features **nobody** offers

It is worth knowing where the holes are — that is where the value of building something would lie:

1. **A native account selector inside VSCode integrated with a rotator.** The ~6 existing extensions
   swap the credential on their own; none talks to claude-swap, caam or teamclaude.
2. **Suggesting a swap instead of swapping automatically.** All are "manual" or "fully automatic". Nobody
   offers *"account A is at 88%, do you want to swap?"* — which is precisely the lowest-risk design according to
   Report 2.
3. **Preserving the prompt cache across accounts.** Impossible (the cache is scoped to the organisation); all
   of them only mitigate by avoiding swaps.
4. **Local encryption of credentials at rest** — only CRS does it, and it has the highest risk profile
   for other reasons. All the others leave the OAuth token in plain text on disk.
5. **Per-directory binding in a project that also rotates.** Those with per-folder binding
   (claude-code-profiles, caam) are weak at rotation; those that rotate well have no per-folder binding.

---

## 8. Quick reading by need

| If what you want is… | Use |
|---|---|
| Never stopping to log in again, with manual swap and optional rotation | **claude-swap** |
| Several accounts running **at the same time** sharing shell/git/ssh | **caam** (but it does not renew the Claude token) |
| The simplest possible thing, the account following the project folder | **claude-code-profiles** |
| Failover invisible to a live session, many providers, a dashboard | **better-ccflare** |
| A lean proxy, no dependencies, rotation by quota and by model | **teamclaude** |
| Sharing subscriptions with a team, with a quota per person | **CRS** (highest ToS risk) |
| Switching between many different providers/CLIs | **ccs** |

---

## 9. Sources

All data came from directly reading the README, `docs/` and the CLI/API surface via `gh api` and
WebFetch, on 2026-08-04:

[claude-swap](https://github.com/realiti4/claude-swap) ·
[caam](https://github.com/Dicklesworthstone/coding_agent_account_manager) ·
[claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) ·
[ccs](https://github.com/kaitranntt/ccs) ·
[teamclaude](https://github.com/KarpelesLab/teamclaude) ·
[better-ccflare](https://github.com/tombii/better-ccflare) ·
[ccflare](https://github.com/snipeship/ccflare) ·
[CC-Router](https://github.com/VictorMinemu/CC-Router) ·
[claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) ·
[CliGate](https://github.com/codeking-ai/cligate)
