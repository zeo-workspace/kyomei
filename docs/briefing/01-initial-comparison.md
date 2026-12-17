# Report 1 — Initial comparison of multi-account solutions for Claude Code

> **Date:** 2026-08-04
> **Context:** own Anthropic accounts (not shared). Goal: stop interrupting work to log in again, and be
> able to choose the account (or leave it on automatic) inside VSCode.
> **Machine:** Linux (Gentoo), bun 1.3.14 · node 24.19.0 · python 3.14.6 + uv 0.12.1

> ⚠️ **Two claims in this report were corrected by [Report 2](02-in-depth-dossier.md):**
> 1. **"No existing project has a UI inside VSCode"** — **wrong**. There are ~6 account-swap extensions
>    on the Marketplace, the largest with 2,599 installs.
> 2. **The ban warning quoted from ccflare** is the author's unsupported opinion, written two days
>    after the repository was created, with no reported case. The confirmed bans involve
>    account sharing between people + a VPS, not personal use.
>
> Report 2 also adds that Anthropic **officially documents** running several accounts side by
> side (`CLAUDE_CONFIG_DIR`) and local proxies with credential injection.

---

## 1. Short answer

The idea **already exists** in several mature implementations. It is not worth writing a proxy from
scratch — what does not exist is the **UI layer inside VSCode**, and that is where the value of a project of
our own lies.

Two discoveries change the design of the solution:

1. The Claude Code extension in VSCode **honours `ANTHROPIC_BASE_URL`** when it is set through the `env` key
   of Claude Code's `settings.json` — global (`~/.claude/settings.json`) or per project
   (`.claude/settings.json`). So any local proxy works inside VSCode.
2. On Linux, Claude Code **re-reads `~/.claude/.credentials.json` when the file changes**. Swapping the account
   from outside applies to a session **already open** in VSCode, from the very next message, without restarting anything.
   It is literally the "I don't want to stop to log in" requirement.

All three candidates **auto-refresh the OAuth token** — you log in once per account and never repeat it.

---

## 2. Two families of solution

**Local proxy** — a server on `localhost` receives Claude Code's calls (via `ANTHROPIC_BASE_URL`
or via a MITM proxy) and distributes them across accounts. Allows **simultaneous** accounts and a swap mid-flow.

**Credential swapper** — rewrites Claude Code's active login file. Simpler, with no
network component, no MITM. On Linux it applies to an already-open session (see item 1).

---

## 3. Comparison of the three candidates

| | **claude-swap** | **teamclaude** | **ccflare** |
|---|---|---|---|
| Approach | Credential swap (no proxy) | Local proxy (Node, zero deps) | Local proxy (Bun) |
| Stack / requirement | Python ≥3.12 (`uv tool install claude-swap`) | Node ≥20 (`npm i -g @karpeleslab/teamclaude`) | **Bun ≥1.2.8** (Node not viable) |
| Automatic rotation | Yes — monitors official usage, swaps at **90%**, anti-flap (10% hysteresis); strategies `best` (most headroom) and `consume-first` (spend what resets first) | Yes — reads Anthropic's quota headers, swaps at **98%**, tracks quota **per model** (Fable/Sonnet/Opus separately) | Partial — sticks to one account for 5h, only swaps on a rate limit; **single strategy** |
| Choose the account manually | `cswap switch N --json` — affects even an open session | `TC_ACCT` per launched process; TUI for a global pin; **no HTTP endpoint** for swapping | **Does not exist** — only by pausing the others (a global hack, kills the failover) |
| Hook for a VSCode extension | **Ready:** CLI `--json` + `cache/usage.json` (read with no API cost) | Partial: `GET /teamclaude/status`, `POST /teamclaude/reload` | Full REST with no authentication, but no account selection |
| Accounts in parallel | `cswap run N` — one account per terminal via an isolated `CLAUDE_CONFIG_DIR` | Native — distributes sessions across accounts simultaneously | Not per request |
| OAuth auto-refresh | Yes, including **inactive** accounts (they do not rot) | Yes, with coalescing and retry/backoff | Yes, with de-duplication of concurrent refresh |
| Token storage | base64 files in `~/.local/share/claude-swap` (0600) | plaintext JSON in `~/.config/teamclaude.json` (0600) | **Unencrypted SQLite** + management API **without authentication** |
| Maintenance | **Excellent** — commit on 2026-08-04, ~1900 tests, CI has Linux as its main job | Good — commit on 2026-07-28, 47 test files, CI Node 20/22/24 | **Weak** — history squashed into 1 commit (2026-04-15), outdated docs |
| Licence | MIT | MIT | MIT |

---

## 4. Relevant technical details

### claude-swap
- Writes `~/.claude/.credentials.json` (atomic, 0600) and splices `oauthAccount` into `~/.claude.json`.
- **Careful locking:** reimplements Claude Code's own lock semantics
  (`~/.claude/.oauth_refresh.lock`, `~/.claude.lock`, `~/.claude.json.lock`), acquiring them in the same order
  so as not to deadlock. All network I/O happens **before** the locks.
- Usage polling via `GET https://api.anthropic.com/api/oauth/usage`, with an empirically measured rate policy
  (~28–30 req/hour per token) and AIMD backoff.
- Detects live sessions by reading `~/.claude/sessions/{pid}.json` and `~/.claude/ide/{port}.lock`
  (the value `claude-vscode` appears there) — used for warnings and a waiting heuristic.
- Accounts whose refresh token returns `invalid_grant` are **put in quarantine** and reported.
- Linux is the simplest platform in the code (macOS carries all the Keychain complexity);
  XDG respected; the main CI runs on `ubuntu-latest`.

### teamclaude
- Two modes: **base-URL** (`ANTHROPIC_BASE_URL`, no setup) and **MITM** (default since 1.1.0, uses a local CA
  generated on the spot, **never** installed in the system trust store — only the child `claude` trusts it).
- Quota rotation by reading `anthropic-ratelimit-unified-{5h,7d,7d_oi}-*`. Selection prefers the account whose
  weekly window **resets soonest** (spend what was going to expire).
- On a **transient** 429 it **does not rotate on purpose** (issue #84): rotating would move the burst and throw
  away the prompt cache. It pauses and retries on the same account.
- Rewrites `account_uuid` in `metadata.user_id` to match the injected token — the swap becomes
  invisible to the client.
- Zero runtime dependencies; Nix flake + NixOS module available.

### ccflare
- Only the `session` strategy is left — the documentation states the others were removed because
  they "may trigger Claude's anti-abuse systems and result in account bans". **This point
  needs investigation** (see Report 2).
- A `weight` column exists but is inert (display only). `findAvailableForProvider` has no `ORDER BY`.
- If **no** account is selectable, it forwards the request **without a credential** instead of an error.
- On a streaming response, the rate-limit detection branch is skipped — a failover failure.

---

## 5. A fragility common to all three

All of them depend on reverse engineering of Claude Code and on undocumented Anthropic surfaces:

- The same **Claude Code OAuth `client_id`** (`9d1c250a-e61b-44d9-88ed-5944d1962f5e`) — revocable.
- The `claude.ai/oauth/authorize` and `platform.claude.com/v1/oauth/token` endpoints.
- The `anthropic-ratelimit-unified-*` headers, undocumented.
- The beta endpoint `/api/oauth/usage` (header `anthropic-beta: oauth-2025-04-20`).
- The format of `~/.claude/.credentials.json` and the names/semantics of the lock files.

A change on Anthropic's side breaks any of them until a fix comes out.

---

## 6. Recommendation

**claude-swap** is the best fit: it eliminates the re-login (auto-refresh + a swap that holds in a live session on
Linux), mature auto-rotation, it is the best maintained, and it already exposes the two surfaces a VSCode
extension would need — `cswap switch/list/status --json` to act and `cache/usage.json` to show live usage
in the status bar **without spending API quota**.

**teamclaude** is the alternative if what is wanted is *simultaneous* distribution (several sessions on different
accounts at the same time, via a proxy) instead of "one active account at a time".

**ccflare** is ruled out: it lacks precisely account selection, its maintenance is the weakest, and its
security model (tokens in clear + an API with no auth) is the worst of the three.

### What would remain to build
A small VSCode extension: a status bar item with the active account and % of usage (reading `usage.json`),
a swap command (calling `cswap switch --json`) and a toggle for automatic mode (managing the
`cswap auto` daemon). No existing project has this.

---

## 7. Sources

- [ccflare](https://github.com/snipeship/ccflare) · [site](https://ccflare.com/)
- [teamclaude](https://github.com/KarpelesLab/teamclaude)
- [claude-swap](https://github.com/realiti4/claude-swap)
- [claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service)
- [CC-Router](https://github.com/VictorMinemu/CC-Router)
- [coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager)
- [claude-code-profiles](https://github.com/quinnjr/claude-code-profiles)
- [gist: multi-account in Claude Code](https://gist.github.com/yurukusa/d880ecc984af5d664f003daf85f956e3)
- [ProxyPool Hub](https://dev.to/codekingai/proxypool-hub-use-claude-code-codex-cli-gemini-cli-for-free-with-multi-account-pooling-43eo)
- Official documentation: [env-vars](https://code.claude.com/docs/en/env-vars.md) ·
  [settings](https://code.claude.com/docs/en/settings.md) ·
  [authentication](https://code.claude.com/docs/en/authentication.md)
