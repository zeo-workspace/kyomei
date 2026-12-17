# Report 12 — Technical sheets of the 13 projects and feature catalogue

> **Date:** 2026-08-07 · **A reference document, not an investigation.** Nothing was researched here:
> it is the consolidation of [R1](01-initial-comparison.md), [R2](02-in-depth-dossier.md),
> [R3](03-feature-matrix.md), [R5](05-empirical-tests.md) and [R7 §2](07-feature-catalogue-and-schedule.md)
> into a single surface, to decide scope.
>
> **It serves one purpose:** answering "what exists, who does it, and what of it **kyōmei** will use".
>
> ⚠️ **[rev.6] · 2026-08-07 — this document was written BEFORE the field survey.**
> [R13](13-community-findings.md) brings issues, PRs and code reading of the same 13 projects, and
> **corrects five claims made here** (C-1, C-2, C-3, C-5, C-6 and C-8 in
> [its §10](13-community-findings.md)). The corrections are marked **[rev.6]** at the affected
> points. And [R14](14-claude-code-native-surfaces.md) shows that **three gaps listed in §4
> are already native Claude Code features**.

---

## 1. Master table — the 13 at a glance

| # | Project | ★ | Language | Mechanism | Maintenance | Tested here | Role in kyōmei |
|---|---|---|---|---|---|---|---|
| 1 | **claude-swap** (`cswap`) | 1,522 | Python ≥3.12 | credential swap | ✅ excellent | ✅ complete | **main reference** — it is what the local agent does, minus the vault |
| 2 | **caam** | 154 | Go | credential swap | ✅ active | ⚠️ partial | reference for the agent-facing interface and for hash detection |
| 3 | **claude-code-profiles** | 58 | Shell | `CLAUDE_CONFIG_DIR` | ✅ active | ✅ mechanism | reference for the committable `.claude-profile` |
| 4 | **ccs** | 2,780 | TS/Bun | env + proxy | ✅ active | ❌ | **the only reference for risk treated as engineering** |
| 5 | **teamclaude** | 211 | Node, zero deps | proxy / MITM | ✅ active | ✅ complete | reference for per-model quota and storm control |
| 6 | **better-ccflare** | 248 | TS/Bun | proxy | ✅ active | ✅ complete | **basis of plan B** — the lightest proxy measured (+1.5%) |
| 7 | **ccflare** | 1,032 | TS/Bun | proxy | ❌ dead | ✅ (hash) | none — historical |
| 8 | **CC-Router** | 23 | Node/TS | proxy + MITM | ⚠️ stalled | ✅ complete | none |
| 9 | **CRS** (`claude-relay-service`) | 12,471 | Node | relay | ✅ active | ❌ | **multi-user reference** — and the only confirmed bans |
| 10 | **CliGate** | 118 | Node/Electron | proxy | ⚠️ weak | ❌ | none |
| 11 | **clauth** | — | Rust | config-dir + daemon | ✅ active | ✅ complete | **reference for the MCP server with `delegate`** |
| 12 | **tcr** (teamclaude-rs) | — | Rust | proxy | ⚠️ 0.1.0 | ✅ complete | counter-example — the port came out with less scope |
| 13 | **clankermux** (`d4rken/`) | 6 | TS/Bun | proxy | ✅ active | ✅ complete | **[rev.6]** its refresh coalescing **is better than its parent's**; the auth model is **worse** — public `/api/*` |

★ = GitHub stars on 2026-08-04. Dash = not surveyed (the last three only appeared in the R5 tests).

**Three mechanism families**, and the choice determines what happens to an already-open session:

| Family | Who | Live session |
|---|---|---|
| **A · credential file swap** | claude-swap, caam | ✅ picks it up (Linux, by `mtime`) |
| **B · config directory swap** | claude-code-profiles, ccs, clauth | ❌ only at launch |
| **C · proxy in the request path** | the other 8 | ✅ picks it up, per request |

**kyōmei is family A** on the client, with a server none of the three families has.

---

## 2. Technical sheets

### 2.1 · claude-swap (`cswap`)

What it is: a local credential swapper, one active account at a time, with optional automatic rotation.

| Vitals | |
|---|---|
| Repo · licence | [realiti4/claude-swap](https://github.com/realiti4/claude-swap) · MIT |
| Size | ~20 thousand lines · ~1,930 tests |
| Cadence | ~1 release/week · 55+ releases since Jan/2026 |
| Bus factor | **1 for merges** — 70% of the tree from one author, de facto co-maintainer since Jul |
| Responsiveness | median of **2.15 days** to close an issue; 34% in <24 h |
| Tested here | v0.24.1, and **it is what runs in production on this machine** |

**Mechanism.** Rewrites `~/.claude/.credentials.json` and splices `oauthAccount` into `~/.claude.json`.
Vault in `~/.local/share/claude-swap/credentials/*.enc` — which are **base64 of readable JSON**, not
encryption (discovered in R5 §1; it is what made it possible to test everything without a browser login).

**What nobody else has:**

- **A lock protocol compatible with Claude Code's** — `.oauth_refresh.lock`, `.claude.lock`,
  `.claude.json.lock`, acquired in the same order. All network I/O happens **before** the locks.
- **A measured polling policy** (~28–30 req/h per token) with AIMD backoff and jitter.
- **Weekly projection** — `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`.
- A versioned and explicitly additive JSON contract (`SCHEMA_VERSION = 1`), with tests.

**Measured on this machine:** passes the `mcpOAuth` acceptance test (7 servers intact across three
swaps). The swap **is picked up by a live VSCode session without reloading the window** ([R4 §4](04-vscode-feasibility.md)).

**What bites:**

| | |
|---|---|
| #189, #124 | idle accounts lose their refresh token — the most reported problem in the survey |
| #146 | Anthropic started applying ~1 h blocks on `/api/oauth/usage` — throttling of whoever polls |
| #207, #153 | two simultaneous credential managers corrupt everything. It cost a reporter "a day of debugging" |
| #90 | no supervised service on Linux; the documented answer is a crontab line |
| history | practically every serious bug was a **concurrency race** over the credential |

**For kyōmei:** it is the most direct reference. The local agent does **a subset** of what it does —
writes the credential and respects the locks — and **none** of the rest (it does not keep the refresh token, does not renew,
does not decide, does not handle `invalid_grant`). See [R8 §7](08-credential-anatomy-and-architectures.md).

---

### 2.2 · caam (`coding_agent_account_manager`)

What it is: a multi-CLI manager in Go, with genuinely parallel sessions.

| Vitals | |
|---|---|
| Repo · licence | [Dicklesworthstone/coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager) · MIT **with an addendum revoking rights for Anthropic/OpenAI** |
| Language | Go — single binary, install signed with cosign |
| Bus factor | 1, and the author **refuses external PRs as policy** |

**⚠️ The finding that demoted it:** **it does not renew Claude tokens.** `ClaudeRefreshDisabled = true` in
code, and the README literally says *"CAAM cannot refresh Claude tokens — use `/login`"*. It renews Codex,
Gemini and others. Since the original requirement was "do not stop to log in", that takes it out of the running.

> **[rev.6] — but not because it is infeasible.** The two constants in the removed code are marked
> **`// SPECULATIVE - do not use`** and **both are wrong** (host and client ID, plus the body as
> form-encoded instead of JSON). clauth renews in production with the correct values. See
> [R13 §3.2](13-community-findings.md), correction C-5.

**What nobody else has:**

- **Shallow profile** — a `$HOME` where only the auth files are real and everything else is a symlink to
  the real `~/`. N simultaneous sessions, each on its own quota, sharing `~/.bashrc`, `~/.ssh`,
  `~/.gitconfig` and the conversation history.
- **Active-profile detection by content hash** — no state file to fall out of sync.
- **The `caam robot` interface** — a command subtree designed for agents, with `robot watch` emitting
  JSON per line, plus local REST with a token.
- **The `smart` strategy** — cooldown + health + recency + tier + jitter, with 🟢🟡🔴⚪ scoring and exponential
  penalty decay (20% every 5 min).
- **Encrypted bundles** for transport (AES-256-GCM + Argon2id) — the only credential distribution path
  that exists in the survey.
- `caam limits --forecast` and `caam precheck` — a session planner.
- `caam wezterm login-all` — batch login across panes.

**What bites:** it warns that swapping mid-session *"may cause auth errors"*. Issue #19 shows that
juggling token files **permanently revoked a Codex account** (no equivalent on the Claude
side). Shallow sessions disable Agent View by default.

**For kyōmei:** three things to copy — the content hash (R-15), the `robot` interface (R-65) and the
encrypted bundles (R-14, already in phase 3).

---

### 2.3 · claude-code-profiles

What it is: ~~~100 lines of shell~~ **[rev.6] 3,013 lines across three runtimes** around
`CLAUDE_CONFIG_DIR`.

| Vitals | |
|---|---|
| Repo · licence | [quinnjr/claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) · MIT |
| **[rev.6] Real size** | **3,013 lines** — `.sh` 1031 · `.ps1` 862 · `.cmd` 824 · `install.sh` 161 · `install.ps1` 134. VERSION 1.2.1. With release CI, `SHA256SUMS` and a complete updater |
| Risk surface | **zero** — never touches the traffic, makes no API calls at all |
| **[rev.6] macOS** | issue #8 was **retracted by the author**: the Keychain **is** derived from the config dir. See [R13 §10, C-2](13-community-findings.md) |
| **[rev.6] Windows** | hooks work on pwsh 6+ (`LocationChangedAction`) and on PS 5.1 (wrapping `function global:prompt`); **cmd.exe has no `cd` hook**. Paths in `%LOCALAPPDATA%\claude-profiles\`. Details in [R13 §6.10](13-community-findings.md) |

**What nobody else has:**

- **A `.claude-profile` committable to the repository** — the account follows the folder, and the whole team inherits it.
  Automatic swapping on `cd` (hooks for zsh, bash, POSIX, PowerShell).
- **Auto-update that verifies the SHA-256** of the script and of VERSION before replacing them, and **refuses downgrades**
  without `--force`.
- Full transparency: you keep typing `claude`, `claude --resume`, `claude -p`.

**What bites:** it renews nothing (delegates to Claude Code), does not read quota, does not rotate. And Claude Code's
issue #30538 says **the VSCode extension ignores `CLAUDE_CONFIG_DIR`** — it works in the CLI, it may not
work in the editor.

**For kyōmei:** `.claude-profile` (R-51) is the best answer to "which account does this project use" that
exists, and it is cheap. The SHA-256 auto-update (R-74) is the embryo of **F-6**.

---

### 2.4 · ccs

What it is: a maximum-breadth switcher — 14+ providers, 5 runtimes.

| Vitals | |
|---|---|
| Repo · licence | [kaitranntt/ccs](https://github.com/kaitranntt/ccs) · MIT |

**What nobody else has — and it is what matters here:**

> **It is the only project in the survey that treats ban risk as an engineering problem, rather than
> as a warning in documentation.** After a real enforcement event (issue #509, a Google account
> disabled for running Gemini and Antigravity at the same time), the maintainer implemented:
>
> - **ban detection by parsing the upstream error message, with auto-pause** (R-85)
> - cross-provider account deduplication (R-86)
> - concurrent-session warning (R-87)

Beyond that: tool injection (WebSearch, image analysis) for CLIs that lack it; an `isolated` vs `shared`
context model with `context_group`; `ccs env --ide vscode|cursor|windsurf`; remote
deployment over SSH.

**For kyōmei:** R-85 is already in phase 4 and is the most concrete risk-reduction feature in the whole
survey. R-87 too — with 3 people on the same account, "someone is already using this" is daily information.

---

### 2.5 · teamclaude

What it is: a local Node proxy with zero runtime dependencies, and optional MITM.

| Vitals | |
|---|---|
| Repo · licence | [KarpelesLab/teamclaude](https://github.com/KarpelesLab/teamclaude) · MIT |
| Size | 47 test files · X.509 implemented in pure JavaScript, without openssl |
| Bus factor | **1, severe** — 152 of 176 commits (86%) |
| Tested here | v1.1.11 · overhead **+272 ms (+5%)** |

**What nobody else has:**

- **A MITM CA never installed in the system trust store** — trusted only by the child `claude` process,
  via `NODE_EXTRA_CA_CERTS`. The CA private key never touches the disk.
- **Quota tracked per model family** — an account exhausted on Fable still serves Opus/Sonnet.
- **Storm control** — after a swap, concurrency starts at 1 and climbs gradually.
- **`holdSeconds`** — holds the client waiting for quota instead of returning 429.
- Rewriting `account_uuid` in `metadata.user_id` to match the injected token.
- Account pinning by URL (`/tc-acct/<email>/`) and by env (`TC_ACCT`).

**Measured on this machine:** browserless import worked on both accounts; server up in 1 s; **pinning
by URL works** (`[conta1] req=3 · [conta2] req=3` after pinning). Quota read passively from the
headers, with no extra call.

**What bites:**

| | |
|---|---|
| #137 (open) | **429 never fails over to a healthy idle account** — by design (#84). With 3 accounts, the request hangs 60 s+ and Claude Code aborts |
| defaults | `distributeSessions`, `holdSeconds`, keep-warm and the quota probe all come **off**. ⚠️ **[rev.6] storm control does NOT** — `ramp.enabled: true` is the default ([R13 §8.6](13-community-findings.md)) |
| PR #65 | TLS fingerprint **abandoned** — *"upstream now sees our Node's TLS/h2 fingerprint"*. It is the most concrete detectability risk in the dossier |
| #9 | a malware fork distributing a raw ZIP; 67 forks, auto-update on by default |
| #72 | the maintainer is considering **renaming the project** |

**"Passive-only" doctrine:** *"teamclaude never originates calls to Anthropic's API, it only observes
the traffic Claude Code sends through the proxy."* It is the principle that governs its rejections — and it is
exactly what the **keyring cannot do**, because no traffic passes through the keyring at all. See §4.2.

---

### 2.6 · better-ccflare

What it is: ccflare's living successor, and the lightest proxy measured.

| Vitals | |
|---|---|
| Repo · licence | [tombii/better-ccflare](https://github.com/tombii/better-ccflare) · MIT |
| Tested here | overhead of **~77 ms (+1.5%)** — within the noise |

**What nobody else has:**

- **Combos** — named fallback chains crossing providers and models, one per family
  (Opus/Sonnet/Haiku), with ordered `(account, model)` slots and automatic cascading.
- **Remote/headless mode** — OAuth credentials stay on a trusted server and the disposable machine only
  carries a `btr-` key. **It is the closest relative of the keyring that exists** (R-84).
- **Synthetic keepalive that opens a new 5 h window** as soon as the previous one resets (R-21).
- **`stream_terminal_state`** (`complete`/`recovered`/`truncated`/`client_cancelled`) — exposes the 200 that
  died midway.
- **Per-account circuit breaker** · PostgreSQL for multi-pod · `--doctor` / `--repair-db` · **the only one with
  documented ARM64**.

**Measured on this machine:** four working strategies, all swappable live — which confirms in
practice that their removal in the original ccflare was opinion, not a technical constraint. `/health` returns
**503 with an empty pool**, which causes a restart loop under a supervisor before the first registration.

**For kyōmei:** it is the **basis of plan B**. If the architecture becomes a relay, it starts from here — the overhead
is within the noise and the remote mode is already half the design.

---

### 2.7 · ccflare — discarded

| | |
|---|---|
| State | last push **2026-04-19**; zero releases; zero tags |
| Silence | the owner's last comment anywhere in the repo: **2025-08-19** |
| Security | **21 unpatched dependency CVEs** (PR #61 unreviewed) · management API **with no authentication** · binds to `0.0.0.0` · tokens in plain text in SQLite |
| Impact | anyone on the LAN — or any site via CSRF against `localhost:8080` — reads **the whole history of prompts and responses** |

**Why it still matters:** its ban warning is the source of the fear circulating in the ecosystem, and
it is **unsourced opinion**. The commit that removed the strategies justifies it with *"for simplicity and clarity"*;
it is the **documentation commit, three minutes later**, that introduces *"potential account bans"*. Zero
users reported a ban. Written on the project's second day of life.

**For kyōmei:** nothing — except as a reminder that a prompt history in SQLite without auth is the
portrait of what the relay does and the keyring does not.

---

### 2.8 · CC-Router

| Vitals | |
|---|---|
| Repo · licence | [VictorMinemu/CC-Router](https://github.com/VictorMinemu/CC-Router) · MIT |
| Tested here | v0.6.2 · overhead **+732 ms (+14%)** |

**The only one in the set that intercepts Claude Desktop / Cowork** via process-scoped mitmproxy — at the
cost of mitmproxy ≥ 11.1 and kernel ≥ 6.8 (eBPF). Also: live model discovery
(`GET /v1/models`), client mode with no install, Anthropic-Messages → OpenAI-Responses translation.

**What bites:** `cc-router setup` **rewrites `~/.claude/settings.json` automatically** — this was
avoided in the test. `accounts.json` is a **bare array**, not an object (discovered the hard way). And
`docs/security.md` claims *"no telemetry"* while the README documents Aptabase telemetry with an
hourly heartbeat.

**Behaviour opposite to teamclaude's:** it alternates accounts **on every request**, even within the same
`claude -p`. Cold prompt cache every time.

---

### 2.9 · CRS (`claude-relay-service`)

What it is: the relay for the Chinese market, built explicitly for 拼车 ("carpooling" — sharing between
people). **12,471★, the largest in the survey.**

| Vitals | |
|---|---|
| Repo · licence | [Wei-Shaw/claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) · MIT |
| Infra | Redis required · Docker |

**The only truly multi-user one:**

- **An API key per person** over a pool of accounts (R-76) · individual quota (R-77) · daily/total cost limit
  per person (R-78) · per-person usage attribution (R-79) · **LDAP** (R-80)
- **Quota redemption cards** — a credit system (R-81)
- **Credentials encrypted at rest** — AES-256-CBC in Redis. **The only one that encrypts** (R-13)
- Per-account HTTP/SOCKS5 proxy, isolating the IP (R-89) · cooldown TTL per error class (R-36) ·
  health test by cron (R-88) · `weeklyOpusCostLimit` (R-82)

**⚠️ And it is where the only confirmed bans of the whole survey are:**

| Issue | Report |
|---|---|
| #587 (2025-10-17, 40 comments) | *"I had two Claude MAX 20x accounts banned in a row"* |
| #1048 (2026-03-03, 21 comments) | *"all five of my accounts were banned last night"* — they lasted 1 to 3 days |

All the reports involve **carpooling between several people + a remote VPS**. The counter-example in the same thread is
decisive: a user with their own account, a server in Singapore, reports *"two months without a ban"* and
confirms *"I use it alone"*. The most cited technical diagnosis in #1048 is **not** "swapped too fast" —
it is **fingerprint**: clients at different versions behind the same relay look, from the server side, like the
same device continuously upgrading/downgrading.

**Also:** versions ≤ v1.1.248 have a **critical admin authentication bypass**; the project itself advises
migrating to the successor (sub2api).

**For kyōmei:** it is the multi-user reference — and the warning. This project's team scenario **is**
the profile that appears in those two reports. See [R7 §1.3](07-feature-catalogue-and-schedule.md).

---

### 2.10 · CliGate

| Vitals | |
|---|---|
| Repo · licence | [codeking-ai/cligate](https://github.com/codeking-ai/cligate) · **AGPL-3.0** |

Scope far beyond a proxy: a resident agent with memory, policies, approvals, scheduled tasks, MCP,
shell/file tools, desktop automation, chat channels (Telegram, Feishu, DingTalk), a desktop
mascot with SSE, voice transcription.

**What bites:** a management API **with no authentication at all** (only CORS restricted to localhost), Node ≥ 24 +
Electron, in-depth documentation only in Chinese, and recent commits titled `delete`, `delete`, `pet`.

**For kyōmei:** nothing. It appears in the catalogue for completeness and for being one of the three that renew idle
accounts (background refresh every 55 min + at start + 5 min before expiry).

---

### 2.11 · clauth

What it is: a profile manager in Rust with a daemon and an **MCP server**.

| Vitals | |
|---|---|
| Language | Rust · tested here on **v0.14.0** |
| Storage | `~/.clauth/profiles.toml` + `profiles/<nome>/credentials.json` |

**The most original feature in the whole survey.** `clauth mcp` answers JSON-RPC and exposes five
tools to the live Claude Code session:

| Tool | What it does |
|---|---|
| `list_profiles` | cached usage, **zero quota** |
| `which` | which profile owns this session's credential |
| `switch` | re-binds the global active profile |
| **`delegate`** | **sends a headless prompt to another account** — spends its window, depth-1 lock |
| `delegate_result` | fetches the result of a background `delegate` |

> `delegate` makes the account swap unnecessary: you use the other account's quota **from inside the current session**.
> It is a better answer to the original problem than a picker.

**Also:** the best JSON interface in the survey (`status --json` with `schema: 1` and ~18 fields per
profile). And it **knows about and protects `mcpOAuth` explicitly** — there are comments in the source treating
*"deleting the live file (and its unrelated `mcpOAuth`) outright"* as a risk to avoid.

**Measured on this machine:** the acceptance test was worked around by seeding the storage directly, because
registering an account requires a TUI or a browser. **Unresolved point of attention:** the code uses a symlink, and
Claude Code issue #76561 reports that credential writes **replace symlinks**.

**A third independent source on live sessions**, and the most precise because it says *when*:

> *"repoints the global `~/.claude` credentials THIS session reads; **Claude Code reloads them on its
> next token refresh**, so this session would start acting as the switched profile mid-task."*

**For kyōmei:** R-62/63/64 (MCP server with `delegate`) are in phase 5 and are, in my reading, the
feature with the highest value per line of code in the whole catalogue.

---

### 2.12 · tcr (teamclaude-rs)

A port of teamclaude to Rust, v0.1.0. A drop-in compatible with the original's config.

**It serves as a counter-example, and it is the only signal from the field about Rust:** the port **came out with less scope** —
it does not expose the control endpoint the original has. Probes of `/teamclaude/status` were
**forwarded to the real Anthropic API** (404).

**And it delivered the clearest demonstration of why stickiness matters:**

| Configuration | Latency | Accounts that served |
|---|---|---|
| default (`sessionAffinity` off) | **9063 ms** | alternating 0,1,0,1… |
| `"sessionAffinity": true` | **6150 ms** | all on the same account |

**A single flag cuts 32% of the time** — and the project's default is the wrong side of it. Strict round-robin
alternates accounts **within the same `claude -p`**, and since the prompt cache is scoped to the account, every call
gets a cold cache.

---

### 2.13 · clankermux

A third-generation fork (ccflare → better-ccflare → clankermux). Measured overhead **+189 ms (+3.7%)**.

**It has fewer strategies than its parent** (2 against 4), despite being the most recent fork. Nothing unique.

---

## 3. Catalogue of the 98 features, with allocation

**Complexity:** **S** = days · **M** = weeks · **L** = months.
**Where:** phase of the schedule in [R7 §4](07-feature-catalogue-and-schedule.md) · ❌ = explicitly
cut · **—** = **not allocated to any phase** (this is what is open for debate).

### A · Swap mechanism

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-01 | Rewrite `.credentials.json` + `oauthAccount` from `.claude.json` | claude-swap, caam | S | **—** |
| R-02 | `CLAUDE_CONFIG_DIR` per account (full isolated directory) | cc-profiles, ccs, clauth | S | **—** |
| R-03 | Proxy on `ANTHROPIC_BASE_URL` with credential injection | 8 projects | M | **—** (plan B) |
| R-04 | MITM with its own CA (catches Claude Desktop) | teamclaude, CC-Router | L | ❌ |
| R-05 | CA trusted only by the child process | teamclaude | M | **—** (depends on R-04) |
| R-06 | Shallow profile — `$HOME` with real auth and the rest as symlinks | caam | M | **—** |
| R-07 | Account pinning by URL | teamclaude | S | **—** (depends on a proxy) |
| R-08 | Account pinning by environment variable | teamclaude | S | **—** |

### B · Vault and credential

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-09 | Local per-slot credential vault | claude-swap, caam, clauth | S | **0** |
| R-10 | **Lock protocol compatible with Claude Code's** | **claude-swap only** | M | **0** |
| R-11 | Atomic write (temp + `rename`) | claude-swap, clauth | S | **0** |
| R-12 | **Preserve `mcpOAuth` on merge** | claude-swap, clauth | S | **0** |
| R-13 | **Encryption at rest** | **CRS only** | M | **—** ⚠️ |
| R-14 | Encrypted bundles for transport (AES-256-GCM + Argon2id) | **caam only** | M | **3** |
| R-15 | Active-account detection by content hash | **caam only** | S | **1** |
| R-16 | Browserless import, from the existing credential | 4 projects | S | **0** |
| R-17 | Own OAuth login with PKCE | 5 projects | M | **—** ⚠️ |

### C · Token renewal

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-18 | Renew on use (N min before expiry) | nearly all | S | **1** |
| R-19 | **Renew idle accounts** | claude-swap, better-ccflare, CliGate | M | **1** |
| R-20 | **Coalescing of concurrent renewals** | teamclaude | M | **—** ⚠️⚠️ |
| R-21 | Synthetic keepalive that opens a new 5 h window | **better-ccflare only** | M | **6** |
| R-22 | Quarantine of an account with `invalid_grant` | claude-swap, teamclaude | S | **1** |
| R-23 | Persist the rotated token in the vault | claude-swap | S | **1** |

### D · Rotation and strategies

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-24 | **Stickiness / session affinity** | 6 projects | M | **6** |
| R-25 | Round-robin | 5 projects | S | **—** |
| R-26 | Pick whoever has the most headroom | claude-swap, better-ccflare, CC-Router | S | **2** |
| R-27 | Spend first what resets first | claude-swap, teamclaude, better-ccflare | M | **2** |
| R-28 | Fixed priority set by you | 4 projects | S | **—** |
| R-29 | `smart` strategy | **caam only** | L | **—** |
| R-30 | **Combos** — fallback chains | **better-ccflare only** | L | **—** |
| R-31 | Swap strategy live | better-ccflare | S | **—** |
| R-32 | Trigger by quota threshold (90% / 98%) | claude-swap, teamclaude | S | **—** ⚠️ |
| R-33 | Trigger by a received 429 | 5 projects | S | **—** ⚠️ |
| R-34 | Separate handling of 529 | better-ccflare, CRS | S | **—** |
| R-35 | Per-account circuit breaker | **better-ccflare only** | M | **6** |
| R-36 | Cooldown TTL per error class | **CRS only** | M | **—** |
| R-37 | **Storm control** | **teamclaude only** | M | **6** |
| R-38 | `holdSeconds` | **teamclaude only** | M | **—** (depends on a proxy) |

### E · Quota and observability

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-39 | Read quota from the `/api/oauth/usage` endpoint (polling) | claude-swap, caam | S | **2** |
| R-40 | **Read quota passively from the headers** (zero cost) | teamclaude, better-ccflare | M | **6** ⚠️ |
| R-41 | **Measured polling policy** (~28–30 req/h, AIMD, jitter) | **claude-swap only** | M | **2** |
| R-42 | **Quota per model family** | **teamclaude only** | M | **2** |
| R-43 | **Weekly projection** | **claude-swap only** | M | **2** |
| R-44 | Forecast and session planner | **caam only** | L | **—** |
| R-45 | `stream_terminal_state` | **better-ccflare only** | M | **6** ⚠️ |
| R-46 | Request history and analytics | 4 projects | M | **—** ⚠️ |
| R-47 | Per-account health score | **caam only** | M | **6** |

### F · Selection and binding

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-48 | Swap account manually by number/e-mail | 4 projects | S | **0** |
| R-49 | Per-account nicknames | claude-swap | S | **0** |
| R-50 | Directory → account binding | claude-swap, caam | S | **5** |
| R-51 | **Committable `.claude-profile`** | **cc-profiles only** | S | **5** |
| R-52 | Automatic swap on `cd` | cc-profiles | S | **5** |
| R-53 | Run as another account only in that terminal | claude-swap, caam | M | **—** |
| R-54 | `disable`/`enable` | claude-swap, teamclaude, CRS | S | **2** |

### G · Interfaces

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-55 | CLI with versioned JSON output | claude-swap, caam, clauth | S | **0** |
| R-56 | **Streamed NDJSON events** | claude-swap, caam | S | **2** |
| R-57 | Exit codes as the result | claude-swap | S | **0** |
| R-58 | TUI / terminal dashboard | 6 projects | M | **5** |
| R-59 | Web dashboard | 5 projects | L | **—** |
| R-60 | Management REST | 6 projects | M | **5** |
| R-61 | SSE / live events | better-ccflare, CliGate | M | **5** |
| R-62 | **MCP server exposing the accounts to the live session** | **clauth only** | M | **5** |
| R-63 | **`delegate`** | **clauth only** | L | **5** |
| R-64 | `delegate_result` | **clauth only** | M | **5** |
| R-65 | `robot` interface designed for agents | **caam only** | M | **—** |
| R-66 | `env --ide vscode\|cursor\|windsurf` | **ccs only** | S | **5** |
| R-67 | Menu bar / desktop mascot | claude-swap (macOS), CliGate | M | **—** |

### H · Service and operation

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-68 | systemd unit (`--user`) | teamclaude, CC-Router, better-ccflare | S | **4** |
| R-69 | **Daemon with a single-instance lock + atomic `status.json`** | **clauth only** | M | **4** |
| R-70 | Docker deployment | ccs, CRS, better-ccflare | M | **—** ⚠️ |
| R-71 | Remote deployment over SSH | **ccs only** | M | **—** |
| R-72 | PostgreSQL for multi-pod / Kubernetes | **better-ccflare only** | L | ❌ |
| R-73 | `--doctor` / `--repair-db` | **better-ccflare only** | S | **6** |
| R-74 | Auto-update with SHA-256 and downgrade refusal | **cc-profiles only** | S | **—** ⚠️ |
| R-75 | Documented ARM64 | **better-ccflare only** | S | **—** ⚠️ |

### I · Multi-user and team

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-76 | **An API key per person, over a pool of accounts** | **CRS only** | L | **3** |
| R-77 | **Individual quota per person** | **CRS only** | M | **4** |
| R-78 | **Daily/total cost limit per person** | **CRS only** | M | **4** |
| R-79 | **Per-person usage attribution** | **CRS only** | M | **4** |
| R-80 | LDAP integration | **CRS only** | L | ❌ |
| R-81 | Quota redemption cards | **CRS only** | M | ❌ |
| R-82 | `weeklyOpusCostLimit` | **CRS only** | S | **4** |
| R-83 | Authentication on the management API | CRS, caam, better-ccflare | M | **3** |
| R-84 | Credential on the server; client holds only a short key | **better-ccflare only** | M | **3** |

### J · Risk and security

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-85 | **Ban detection with auto-pause** | **ccs only** | M | **4** |
| R-86 | Cross-provider account deduplication | **ccs only** | S | **—** |
| R-87 | Concurrent-session warning | **ccs only** | S | **4** |
| R-88 | Scheduled per-account health test | **CRS only** | S | **4** |
| R-89 | Per-account HTTP/SOCKS5 proxy (isolates the IP) | **CRS only** | M | **—** |
| R-90 | Egress IP rotation (residential proxy) | **teamclaude only** | M | ❌ |

### K · Breadth

| # | Feature | Who does it | Cx | Where |
|---|---|---|---|---|
| R-91 | Several model providers (14+) | ccs, better-ccflare | L | **—** |
| R-92 | Several CLIs beyond Claude Code | ccs, caam, CRS, CliGate | L | **—** |
| R-93 | Live model discovery | **CC-Router only** | S | **6** |
| R-94 | Anthropic-Messages ↔ OpenAI-Responses translation | CC-Router, CliGate | L | **—** |
| R-95 | Tool injection into CLIs that lack them | **ccs only** | L | **—** |
| R-96 | Per-profile context: `isolated` vs `shared` | **ccs only** | L | **—** |
| R-97 | Chat channels (Telegram, Feishu, DingTalk) | **CliGate only** | L | **—** |
| R-98 | Batch login across WezTerm panes | **caam only** | S | **—** |

### The 6 gaps nobody fills

They are not existing features — they are what the team scenario requires and **none of the 13 has**:

| # | Gap | Why it is needed | Where |
|---|---|---|---|
| **F-1** | Renewal with a single owner | only one process in the world may renew each account, or the copies kill each other | **3** |
| **F-2** | Distributed lock | R-10 coordinates processes on one machine; across machines it is worth nothing | **3** |
| **F-3** | Secure credential distribution | taking a token to another machine without exposing it in plain text | **3** |
| **F-4** | Revoking one person's access | someone leaves the team without bringing down the others | **3** |
| **F-5** | A view of who is using what right now | two people on the same account blow through the 5 h window without noticing | **3** |
| **F-6** | Client version uniformity | it is the fingerprint diagnosis from the ban threads | **—** ⚠️ |

---

## 4. What the count reveals

### 4.1 · 40 of the 98 are in no phase at all

| | How many |
|---|---|
| Allocated to a phase (0–6) | **53** |
| Explicitly cut ([R7 §5](07-feature-catalogue-and-schedule.md) and §7) | **5** — R-04, R-72, R-80, R-81, R-90 |
| **Not allocated** | **40** |

Most of the 40 are irrelevant to the keyring by construction: the whole of group K (breadth, 8), nearly
all of group A (alternative swap mechanisms, 7) and half of D (proxy rotation strategies, 10).
That is healthy — it means the scope was cut, not forgotten.

**But eight of them are not irrelevant.** They are marked ⚠️ above:

| # | Feature | Why the absence is troubling |
|---|---|---|
| **R-20** | Coalescing of renewals | ⚠️⚠️ It is the mechanism that stops two simultaneous renewals from burning the same single-use refresh token — **the central problem of [R7 §1.1](07-feature-catalogue-and-schedule.md)**. And it was one of the four factors that decided on Go ([R10 §3](10-language-decision.md)) |
| **R-13** | Encryption at rest | the keyring server is the **only point in the system with all the refresh tokens together**. That is exactly where encryption at rest stops being decoration |
| **R-17** | OAuth login with PKCE | R-16 (import) covers "already logged in on this machine". Without R-17, **every new account requires someone to log in on a browser and export by hand** |
| **R-70** | Docker deployment | the server has to run somewhere, and nobody has decided where |
| **R-74 / F-6** | Auto-update with SHA-256 · version uniformity | [R7 §5](07-feature-catalogue-and-schedule.md) lists F-6 among "what genuinely reduces risk, **and is in the schedule**" — but it is in no phase at all |
| **R-75** | ARM64 | [R10 §3](10-language-decision.md) says it stopped being a refinement once the machines became heterogeneous |
| **R-46** | Request history | R-79 (per-person usage attribution, phase 4) needs somewhere to read from |
| **R-32 / R-33** | Triggers by quota and by 429 | see §4.2 — in the keyring, who observes them? |

### 4.2 · The structural consequence of the keyring: it is blind to traffic

> ⚠️ **[rev.6] · 2026-08-07 — this section is partly wrong.** Claude Code exposes the
> **`StopFailure`** hook, with a matcher per error type (`rate_limit`, `authentication_failed`, `overloaded`,
> `billing_error`, `oauth_org_not_allowed`) — **the client notifies the local agent, with no proxy and no
> polling**. And the quota can be read by a **minimal request of ~10 tokens** that returns the
> `anthropic-ratelimit-unified-*` headers, even on a 429.
>
> **The server remains blind; the local agent does not.** See
> [R14 §1.2 and §9](14-claude-code-native-surfaces.md) and
> [R13 §9.9](13-community-findings.md). The original text stays below, as it was.

This is the implication the catalogue makes visible and that no previous report stated.

In the **relay**, every request goes through the server. It reads the
`anthropic-ratelimit-unified-*` headers for free (R-40), sees every 429 (R-33) and every 529 (R-34), knows when a
stream died midway (R-45) and has a complete history (R-46).

**In the keyring none of that passes through anywhere.** Traffic goes straight from each person's machine to
`api.anthropic.com` — which is precisely the advantage of the design ([R8 §4.5](08-credential-anatomy-and-architectures.md):
the server never sees anyone's code). The price is that **the server observes nothing**.

There are only three ways out, and none is free:

| Way out | How it works | Cost |
|---|---|---|
| **Polling** (R-39 + R-41) | the server queries `/api/oauth/usage` per account | it is the endpoint Anthropic **is tightening** (claude-swap #146, ~1 h blocks). It costs requests and draws attention |
| **The local agent reports** | each machine observes its own traffic and sends a summary to the server | reintroduces an observer on the user's machine — more code in the client, which [R8 §7](08-credential-anatomy-and-architectures.md) wanted to keep minimal |
| **Do not observe** | distribute badges and let the 429 be the problem of whoever receives it | loses R-32, R-33, R-85 (ban detection) and F-5 (who is using what) |

**The whole of phase 2 of the schedule assumes observation.** It is worth deciding which of the three ways out before
writing it — and polling, which is what claude-swap does today on this machine, is the only one already validated in
production.

### 4.3 · The concentration of originality

Counting features that **a single project** implements:

| Project | Exclusive features |
|---|---|
| **CRS** | 8 — R-13, R-36, R-76, R-77, R-78, R-79, R-80, R-81, R-89 |
| **caam** | 7 — R-06, R-14, R-15, R-29, R-44, R-47, R-65, R-98 |
| **better-ccflare** | 6 — R-21, R-30, R-35, R-45, R-72, R-73, R-75, R-84 |
| **teamclaude** | 5 — R-05, R-37, R-38, R-42, R-90 |
| **clauth** | 4 — R-62, R-63, R-64, R-69 |
| **ccs** | 4 — R-85, R-86, R-87, R-95, R-96 |
| **claude-swap** | 3 — R-10, R-41, R-43 |
| **cc-profiles** | 2 — R-51, R-74 |
| **CC-Router** | 1 — R-93 |
| **CliGate** | 1 — R-97 |

Reading: **CRS is the only one that solved teams, and caam the only one that solved ergonomics.** The three
exclusive features of claude-swap are few but are all about **correctness** — lock, polling policy
and projection — which is precisely what kyōmei needs to inherit first.

---

## 5. State of kyōmei when this document was written

| | |
|---|---|
| Architecture | **keyring** (credential coordinator) — [R8 §4.2](08-credential-anatomy-and-architectures.md), confirmed by [R9](09-credential-without-refresh-token-experiment.md) |
| Language | **Go** — [R10 §6](10-language-decision.md). Technical identifier `kyomei` (module paths are ASCII); proper name **kyōmei** |
| Team | 3 today, fewer than 10 |
| Schedule | ~12 weeks in 6 phases — [R7 §4](07-feature-catalogue-and-schedule.md) |
| Code written | **zero lines** |
| Last open structural assumption | **does the same access token serve two origins at the same time?** — test designed, not run |

**Design rules already fixed by measurement:**

1. The local agent **omits `refreshToken`**. It never writes a façade value — a fake value makes Claude
   Code erase the badge it has just been handed ([R9 §3](09-credential-without-refresh-token-experiment.md)).
2. **Deliver a badge with more than 5 minutes of life.** Below that the client tries to renew on its own
   ([R11 §3](11-long-session-and-renewal-margin.md)).
3. **There is no background renewal timer.** The trigger is event-driven — startup and request
   ([R11 §1](11-long-session-and-renewal-margin.md)).
4. The acceptance invariant is **identical keys *and* no empty value** — neither hash nor `mtime`
   ([R9 §3](09-credential-without-refresh-token-experiment.md), [R11 §7](11-long-session-and-renewal-margin.md)).
5. **Never two credential managers at the same time** ([R6](06-handoff-and-project-brief.md), anti-pattern).
