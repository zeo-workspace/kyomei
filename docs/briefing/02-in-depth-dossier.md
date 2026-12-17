# Report 2 — In-depth dossier: issues, PRs, real risk and the VSCode ecosystem

> **Date:** 2026-08-04 · Data extracted via the `gh` CLI (repos, issues, PRs, comments, releases,
> contributors, commit cadence), direct reading of Anthropic's terms and of the official Claude Code
> documentation, plus searches on Reddit/HN/Marketplace.
> **Complements and corrects** [Report 1](01-initial-comparison.md).

---

## Executive summary — what changed since Report 1

Five discoveries change the decision:

1. **Anthropic officially documents running several accounts side by side.** The variable
   `CLAUDE_CONFIG_DIR` appears in the official documentation with the text *"Useful for running multiple
   accounts side by side"* and an alias example. An Anthropic employee recommended exactly
   that in issue #261 of the Claude Code repository. That moves the conversation from "tolerated hack"
   to "documented mechanism".
2. **Anthropic also documents a local proxy with credential injection.** The page
   *Securely deploying AI agents* teaches pointing `ANTHROPIC_BASE_URL` at `localhost` and says the
   proxy can inspect and modify requests, *"including injecting credentials"*.
3. **ccflare's ban warning is unfounded opinion.** It was written two days after the
   repository was created, with no reported case. The code commit that removed the strategies
   justifies it with *"simplicity and clarity"*; the ban justification appears only in the
   documentation commit, three minutes later. Zero ccflare users reported a ban.
4. **Real, documented bans exist — but in another profile.** They are concentrated in
   `claude-relay-service`, and involve **account sharing between several people** (拼车,
   "carpooling") hosted on a **remote VPS**. A solo user in the same project reported two months with
   no problem at all.
5. **There are already ~6 VSCode account-swap extensions** — Report 1 was wrong to say none
   existed. The largest has 2,599 installs. None has dominated the space, but the ground is not virgin.

**Revised recommendation:** it is still **claude-swap**, but for a different reason and with an
important caveat — see section 6.

---

## 1. Real risk: terms of use and bans

This is the most important section of the dossier, because it is the one that changed the most.

### 1.1 What the terms actually say

| Clause | Text | Does it apply to you? |
|---|---|---|
| Consumer Terms §2 | "You may not share your Account login information, Anthropic API key, or Account credentials with anyone else." | **No** — you are the only user |
| Consumer Terms §3.2 | ban on reselling the service | **No** |
| Consumer Terms §3.7 | forbidden to access "through automated or non-human means, whether through a bot, script, or otherwise", except via API key or explicit permission | **Ambiguous** — this is the sensitive point |
| Multiple accounts | **There is no clause.** Verified by direct reading. | — |

The **Usage Policy** (in force since 2025-09-15) only mentions multiple accounts in three contexts, all
inapplicable: coordinating **malicious** activity across accounts, **evading a ban** with another account,
and automation in account **creation**.

Claude Code's *Legal & Compliance* page has been **softened** since February 2026. The harsh sentence
— *"Using OAuth tokens obtained through Claude Free, Pro, or Max accounts in any other product, tool,
or service … is not permitted"* — **is no longer there**. The current text forbids third-party
developers from offering Claude.ai login or routing requests through Pro/Max credentials
**"on behalf of their users"** — that is, serving *other people*. Thariq Shihipar, of Anthropic,
publicly apologised for the February version being "confusing" and clarified that personal local use
of one's own subscription is fine.

### 1.2 What Anthropic documents that you can do

Two quotes from the official documentation, both favourable:

**On multiple accounts** (`env-vars`, on `CLAUDE_CONFIG_DIR`):
> "Override the configuration directory (default: `~/.claude`)… **Useful for running multiple accounts
> side by side: for example, `alias claude-work='CLAUDE_CONFIG_DIR=~/.claude-work claude'`**"

**On a local proxy** (`agent-sdk/secure-deployment`):
> "Claude Code supports two methods for routing sampling requests through a proxy…
> `export ANTHROPIC_BASE_URL="http://localhost:8080"` … Your proxy receives plaintext HTTP requests,
> can inspect and modify them (**including injecting credentials**), then forwards to the real API."

There is also a `CLAUDE_SECURESTORAGE_CONFIG_DIR` (undocumented) that isolates only the credentials.

**Public position of an Anthropic employee:** Thariq Shihipar — *"We haven't changed anything here.
It's not against terms of service to have multiple MAX accounts."* Several users report that
support confirms up to **three accounts** per phone/payment method.

### 1.3 Who actually gets punished

| Category | Enforcement | Evidence |
|---|---|---|
| Sharing / reselling accounts | **Confirmed** | Anthropic's public announcement on 2025-07-28: *"A small number of users are violating our usage policies by sharing and reselling accounts… we're taking appropriate action"* |
| Third-party tools using subscription OAuth | **Confirmed, but it became billing** | Since April 2026 (Boris Cherny's announcement) third-party use consumes "extra usage" instead of producing a ban |
| Individual with several legitimate subscriptions | **Mixed, causality never established** | See below |

The individual cases, examined one by one:

- **Ban reversed:** user with 2 Max accounts on the same laptop, same network, no third-party
  tool. Account **reinstated after appeal** — false positive.
- **The worst public case (13 Max 20x accounts banned):** the owner ran 10–15 terminals, a
  **"load optimizer" with automatic token rotation**, 12–16h a day, with 5 purchases in a row.
  Then tried to regain access with a **VPN and different cards** — that is ban evasion, which is
  an explicit violation in itself. It is not clean data.
- **"Confirmed: they ban whoever has multiple accounts"** — the title does not hold up in its own thread; the
  top replies cite support confirming that multiple Max accounts are allowed.
- **Account suspended in 3 minutes** — suspended before any rotation happened; it is anti-fraud
  screening of sign-up/payment, not rotation detection.

**Relevant negative evidence:** searches for `banned proxy` and `account banned switching` in the official
Claude Code repository return **zero results**. There are 20+ public account-swap tools
on GitHub, several with 100–1,500 stars and recent commits, and **no issue in any of them reports
a ban attributed to the tool**.

**The only confirmed bans** appear in `claude-relay-service`:
- issue #587 (2025-10-17, 40 comments): *"I had two Claude MAX 20x accounts banned in a row"*
- issue #1048 (2026-03-03, 21 comments): *"all five of my accounts were banned last night"*
  — they lasted from one to three days.

But **all** of those reports involve **carpooling (拼车) between several people + a remote VPS**. The
counter-example in the same thread is decisive: a user with their own account, a server in Singapore and
Cloudflare, reports *"two months on this setup, no ban"*, and confirms *"I use it alone"*.

The most cited technical diagnosis in #1048 is not "swapped too fast", but **fingerprint**: Claude Code
clients at different versions behind the same relay look, from the server side, like the same
device repeatedly upgrading/downgrading.

### 1.4 Detection signals that actually exist

Confirmed by the documentation and by traffic capture:
- Telemetry to `api.anthropic.com/api/event_logging/batch` (batches every ~5s), `statsig.anthropic.com`
  and a Datadog endpoint.
- A persistent **Device ID** (256 bits) in `~/.claude.json`, permanent until deleted, sent together
  with `account_uuid`, `organization_uuid`, `session_id`, `subscription_type`, `platform`, `arch`, `is_ci`.
- Headers `x-app: cli`, `User-Agent: claude-cli/2.x.x (external, cli)` and a billing header with
  a version fingerprint.
- The git repository URL sent as a SHA256 hash (first 16 characters).

**Counter-intuitive, but important: keep telemetry ON.** Shihipar observed that third-party
tools generate unusual traffic *"without any of the usual telemetry the Claude Code harness provides"*.
Using the real `claude` binary preserves precisely the signals that make you look normal. Turning
telemetry off makes you **more** anomalous, not less.

**Unfounded rumour:** the story that "logging in from the fourth device produces a permanent ban with no
appeal" comes from a site that looks like a content farm, and the project it cites does not exist on
GitHub. Anthropic does not document a device limit.

### 1.5 Risk verdict

| Behaviour | Risk | Why |
|---|---|---|
| Having N subscriptions of your own in your name | **Very low** | No clause forbids it; an employee confirmed it publicly |
| Isolating with `CLAUDE_CONFIG_DIR` + alias, swapping manually | **Very low** | Documented by Anthropic itself as the intended mechanism |
| Local proxy on `ANTHROPIC_BASE_URL` in front of the official `claude` binary | **Low** | Documented by Anthropic, including credential injection |
| Credential swapper you trigger with one click | **Low** | Effect identical to `/login`; 20+ public tools, zero bans reported |
| **Daemon that rotates on its own when it hits the limit, 24/7** | **Elevated** | It is the only pattern present in the worst public case; plausibly reached by §3.7 ("automated means"); contradicts "ordinary, individual usage" |
| Autonomous 24/7 agents, commercial load on a subscription | **High** | Commercial load belongs on an API key, according to Anthropic itself |
| VPN / new card / new account after any action | **Maximum** | Ban evasion is an explicit violation |

**The line that matters is not "one account vs. several", nor "proxy vs. no proxy". It is human-triggered
vs. autonomous.** A swapper you click stays within "ordinary, individual usage". A rotator
that decides on its own when to jump accounts so the work never stops is the pattern present in every
bad outcome I managed to document.

**Confidence:** high on the reading of the terms (primary sources, read directly). Medium on enforcement
behaviour — Anthropic never states the reason for a ban, so every user report proves
temporal association, not cause. Low on the fingerprinting details (they come from analysis of leaked code and
packet capture, plausible and mutually corroborated, but not official).

**Two concrete hedges:** keep telemetry on, and never resort to a VPN/new card/new account
if something goes wrong.

---

## 2. claude-swap — dossier

**Vitals:** 1,522★ / 160 forks · created 2026-01-11 (7 months) · last push **today** · MIT · Python ≥3.12 ·
~20k lines, ~1,930 tests · 22 issues and 25 PRs open · version **0.25.0b1** (`Development Status :: 4 - Beta`)

**Cadence:** 55+ releases since January, ~1 a week. Commits/month: Jan 13 · Feb 4 · Mar 28 · Apr 64 ·
May 25 · Jun 65 · **Jul 100** · Aug (4 days) 26. A strongly rising trajectory.

**Bus factor 1, but softening:** `realiti4` (Onur Cetinkol) has 299 contributions against 42 for the
runner-up — ~70% of the tree. However, in the **last 100 commits**: realiti4 40, `codeslake` (Junyong Lee) 36.
A de facto co-maintainer has emerged in the last three weeks. Merge authority remains with realiti4 alone.

**CI runs on ubuntu-latest, windows-latest and macos-latest.** Linux is a first-class target.

### Responsiveness

Time to close an issue (58 closed): median **2.15 days**; 34% in under 24h; 76% within 7 days.
That is exceptionally responsive.

### Recurring problems that would affect you

**1. Refresh token death on idle accounts — the most reported.** Issues #189 and #124. The
maintainer's diagnosis: *"access tokens live for 5 to 8 hours and are renewed by the refresh token. In your case the
**refresh token itself is expiring**… it may simply be **Claude revoking the refresh token
when it sees no activity on that account**."* In other words: **it is Anthropic's behaviour, not a bug**. Idle
accounts rot. Mitigation: run `cswap list` (or `cswap auto`) regularly, which renews the
inactive accounts. A user on Fedora 43 reported that version 0.24.0 fixed it for them; the issue remains
open.

**2. The usage endpoint is being tightened by Anthropic.** Issue #146: reading the 5h window
broke on 2026-07-16 because of a server change. Maintainer: *"in earlier probes of this endpoint I
only ever saw `Retry-After: 0`, so **the rate-limit rule itself seems to have changed**"* — Anthropic started
applying ~1-hour blocks on `/api/oauth/usage`. It is the most adversarial signal in the
repository: it is not punishment, it is throttling of whoever polls.

**3. Never run two credential managers at the same time.** Two issues (#207, #153) that looked like
corruption caused by cswap were, in fact, **another tool** writing to
`~/.claude/.credentials.json` behind its back — a third-party menu-bar app and Orca's built-in
switcher. It cost one of the reporters "a day of debugging". If you build a VSCode extension, it must
**call cswap**, never write credentials on its own.

### Historical bugs (all fixed)

| # | Date | Severity | Time to fix |
|---|---|---|---|
| #117 | 2026-07-09 | **Slot poisoning** — the swap backed up the wrong account's credential after a live Claude Code session rewrote its token; both slots became the same account | 1.2 days |
| #135 | 2026-07-13 | The swap **overwrote active MCP OAuth tokens** with the stale snapshot | 8.7 days |
| #79 | 2026-07-02 | `--switch-to` on the current slot **destroyed good imported credentials** | 1.2 days |
| #164 | 2026-07-22 | Accounts shared between machines died simultaneously | 5.4 days |
| #179 | 2026-07-24 | `OverflowError` after ~1024 failures in a row; usage stopped updating forever | 3.1 days |

Practically every serious bug was a **concurrency race** over `~/.claude/.credentials.json`.
v0.24.0 attacked the root by adopting **Claude Code's own lock protocol** (PR #167).

### Bans — the maintainer's position

Two issues on the subject (#31 "Will this lead to an account ban?" and #58 "Не банят?"), **both closed the
same day**, and **zero ban reports in the whole repository**. Identical answer in both:

> "`claude-swap` does not create extra access or get around Claude's limits. It just saves and restores the
> same local Claude Code login/config state you would change by hand by running
> `claude logout` / `claude login` every time. So, if both Max accounts are legitimate accounts you
> are entitled to use under Anthropic's terms, switching between them with `cswap` should be
> equivalent to logging out of one and logging in to the other."

And about his own use: *"Yes, I also have two accounts and switch between them to manage session
limits."*

**An honest caveat his answer underplays:** cswap **makes its own calls** to the undocumented
endpoint `/api/oauth/usage`, continuously, for every managed account. Issue #146 shows
Anthropic tightening exactly that endpoint.

Two proposed features stand on more fragile ground, and the maintainer himself said so:
- **#107** (its own `cswap login`): the contributor wrote that it *"reuses Claude Code's own client id and OAuth
  endpoints, so it is a **reverse-engineered flow, not a supported API**, and it will
  break the day Anthropic changes it."* It was not merged.
- **#198 / PR #210** (`pin`, requires a MITM proxy): maintainer — ***"to be honest, I am a bit
  hesitant to ship a MITM proxy in the tool."*** He asked for it to live in a separate package.

### VSCode — the maintainer has already answered, and it is the most important quote in the dossier

**Issue #47** (request to expose a credential-swap notification via the IDE WebSocket) — **closed
as not actionable**:

> "On **Windows and Linux** you do not even need to restart the extension. They use **file storage
> for credentials**, and Claude Code itself has a function that **detects mtime changes** — if the
> credentials file changes, it refreshes the cache. So it should already just work. On Mac,
> since the credentials live in the Keychain, the cache has to expire first. But that TTL is 30 seconds."
>
> "Your suggestion would require the **Claude Code VS Code extension, which is closed-source, to expose those
> methods first**, so there is nothing actionable on the claude-swap side. … Based on that, I am
> closing this request."

**Issue #17** (compatibility with the VSCode extension) — closed in 0.11 days: *"it already supports the VS
Code extension because the extension reads Claude Code's configs under the hood. Just close and reopen the extension
after swapping."*

⚠️ **Mind the contradiction:** #17 says "close and reopen"; #47 says "on Linux you do not even need to restart".
Third-party extensions on the Marketplace also instruct reloading the window. **This needs to be tested
empirically on your machine before any architecture decision** — it is item no. 1 of section 7.

**Issue #19** (a different account per VSCode window) — closed: *"per-tab sessions in VS Code
are probably **not possible**"*. The answer was `cswap run <n>`, which runs alternative accounts in
terminals while VSCode stays on the default account.

### Automation surface

A versioned and explicitly additive JSON contract (`SCHEMA_VERSION = 1`, camelCase, with tests):
- `cswap list --json` — every account + usage/quota, with `usageFetchedAt`, `lastGoodUsage`, `disabled`,
  and a weekly projection (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`)
- `cswap status --json` — active account · `cswap switch [n] --json` — swap and result
- `cswap auto --json` — **NDJSON stream** with events `poll`, `switch`, `no-switch`,
  `account-quarantined`, `all-exhausted`, `error`
- `cswap auto --once` — exit codes: `0` swapped, `1` error, `2` nothing to do, `3` blocked

There is no HTTP daemon or socket — you call the binary and read JSON. For a VSCode extension that is
enough and is probably the most stable interface.

### Roadmap: accepted and rejected

Recently delivered: `consume-first` strategy, themes, weekly pace indicator, `cswap move`/`swap`,
per-account nicknames, `disable`/`enable`, `cswap run` session profiles, MCP mirroring, XDG on Linux.

Open and wanted: **`cswap service install`** (systemd/launchd — issue #90, with an implementation ready in a
fork, no answer from the maintainer). *Today, on Linux, the documented answer is a crontab line:*
`*/5 * * * * cswap auto --once --json >> ~/.cswap-auto.log`.

Rejected or resisted: integration via the IDE WebSocket (#47, closed), per-window account (#19,
"probably impossible"), Codex support (*"that is why I am hesitant to take on the maintenance
burden"*), MITM proxy (#198, must be a separate package), desktop app support (#14, open since
April **with no answer**, 5+ community requests).

### What would bite you, in order

1. **Refresh token death on idle accounts** (#189, #124) — mitigate by running `cswap list`/`auto`
   regularly.
2. **Never run a second credential manager** (#207, #153).
3. **`auto`'s decisions depend on an endpoint Anthropic is changing** (#146, #208).
4. **Bus factor 1 for merges**, with 25 open PRs, some gigantic (#216 is +32,517 lines).
5. **Version churn** — ~1 release/week, 0.2x line. Pin the version; v0.24.0 swapped the whole lock
   protocol.
6. **`cswap auto` on Linux has no supervised service** (#90 open). And note: a long-running `auto` daemon
   **keeps running the code it started with** — restart it after every upgrade.

---

## 3. teamclaude — dossier

**Vitals:** 211★ / **67 forks** · created 2026-03-24 (4.4 months) · last push today · MIT · JavaScript ESM,
**zero runtime dependencies**, Node ≥20 · 47 test files · 5 issues and 3 PRs open

**Bus factor 1, severe:** MagicalTux (Mark Karpelès) has **152 of 176 commits (86%)**. Runner-up:
7 commits. Every architectural decision is his — and he says so explicitly in #154: *"this decision is
mine, not something to settle by merge order."*

**Releases:** 13 tags, all within one month (v1.0.9 on 2026-06-27 → v1.1.11 on 2026-07-27). **No release since
2026-07-27**, although 7 PRs were merged on 2026-08-04 — master is ahead of npm. Since
auto-update installs from npm, a git checkout and an `npm install` are today different products.

**Activity gap:** May 2026 had **zero commits** (~6 weeks of silence).

### The defect that would affect you most

**Issue #137 (open):** *"a rate-limit 429 never fails over to a healthy idle account."* On a
per-minute throttle, teamclaude **deliberately does not rotate**. With 3 accounts — one throttled and one
idle Max account at 9% of the week — the request hangs 60s+ and returns 429, and Claude Code aborts.

This is **by design**, decided in issue #84 ("storming"): ~30 agents at full tilt, one account ran out, the
whole herd fell onto the next one at the same time, throttled, cascade. Two conclusions that still govern the
behaviour: (1) storm control — after a swap, concurrency starts at 1 and climbs; (2) **never
rotate on a transient 429**, only on quota rejection, because rotating only moves the burst and throws away the
KV cache of the first account.

**For a small set of personal subscriptions, that is exactly the scenario for which you
would adopt the tool.** The maintainer reopened the question on 2026-07-27: *"I want to be direct: I no longer treat
this as settled — it was last confirmed in June and upstream may well have changed."*
He proposed a decisive test (`curl` on a request pinned to account B via `/tc-acct/<B>/` while A
is throttled; 200 = the limit is per account, 429 = it is per IP) and offered to merge the fix with
`failoverOnRateLimit` off by default. **Nobody ran that test.**

### Other pitfalls

- **Defaults conservative to the point of surprise.** `distributeSessions`, `holdSeconds`, keep-warm and the
  quota probe are **all off**. Out of the box, rotation is purely by quota at 98% — with
  two healthy accounts you will see one account serve everything and conclude it is broken. It is literally
  issue #104, whose answer was "this is normal".
- **Poisoned state** (#46): a stale `teamclaude.state.json` caused a **permanent synthetic 429**
  ("All N accounts exhausted") with no upstream call at all — a `unified7d: 0.98` cache from before a
  Pro→Max upgrade. Fixed, but remember: `rm ~/.config/teamclaude.state.json` is safe.
- **Fork with malware** (#9, 2026-05-06): *"your teamclaude project is being soft-forked and used to
  distribute malware"*. The signal was a README commit swapping download links for a raw ZIP. That is
  why the README says teamclaude is **never** distributed as a binary. With 67 forks, check what
  you install — and note that **auto-update is on by default** (`TEAMCLAUDE_DISABLE_AUTOUPDATE=1`).
- **TLS fingerprint abandoned** (PR #65, the maintainer's words): *"upstream now sees our Node's TLS/h2
  fingerprint instead of Claude's byte-exact one — that is the cost of the terminating design, chosen in
  favour of correctness."* Old versions passed bytes through to preserve the exact fingerprint. **It is the most
  concrete detectability risk in the whole dossier**, and it was a conscious trade-off.
- **Monthly breakage from Claude Code changes:** Remote Control with 403 (#57), Remote Control again
  (#110), image attachments vanishing (#83), `/advisor fable` not routing (#98), Fable hanging the pipeline
  (#116), stream crash on Node 18 (#128). That cadence is your maintenance tax.

### MITM — better than I expected

**Practically no certificate problems reported.** The CA is generated by a pure-JavaScript X.509
implementation (no openssl, no dependencies), kept in the config directory, and trusted **only
by the `claude` process launched with `NODE_EXTRA_CA_CERTS` — never installed in the system trust store**.
The CA private key is never written to disk; TLS to Anthropic remains fully verified.
There is a built-in self-test.

### Linux

Well served, with no open Linux-specific issues. PR #153 (merged on 2026-08-04, **not yet released**)
adds `teamclaude service install` with a **systemd `--user` unit**. PR #117 brings a Nix flake + NixOS/Home
Manager modules. The only OS-specific issue is about macOS. Known friction: running headless as a
service means **no TUI**, and `teamclaude status` is poor — exactly the complaint of two users
in PR #19.

### Control surface for an extension

| Surface | Auth | What it gives |
|---|---|---|
| `GET /teamclaude/status` | **exempt on loopback** | Full JSON: current account, threshold, routes, sessions, and per account: name, type, org, priority, disabled, status, sessions, quota, usage, `rateLimitedUntil`, `pausedUntil` |
| `POST /teamclaude/reload` | same | Re-syncs accounts from the config file without restarting |
| `GET /tc-acct/<nome-ou-índice>/v1/messages` | same | **Per-request pin.** Marked as deprecated (does not work inside a CONNECT tunnel), but implemented and tested |
| `TC_ACCT` (env) | — | Per-session pin, works in both modes |

**The swap mechanism you would use:** `syncAccountsFromDisk` reads `priority` and `disabled` changes
on reload. So: **write `priority` in the config JSON → `POST /teamclaude/reload` → the preferred account
changes live.** Since a higher priority pre-empts the healthy current account, this genuinely swaps. It is your
"switch endpoint" today, in two calls, with no restart and no TUI.

**Is the maintainer receptive?** Nobody has ever asked for a swap endpoint, so there is no rejection. The adjacent
signals are positive: he accepted exposing per-account `inFlight` *"for external monitoring"*; in the
most recent comment in the repository he stressed that he would take *"the observability commit (serving account
and resolved model per session, exposed in `/teamclaude/status`)"* either way; and when asked
about using the proxy with agent multiplexers (#108), he answered with a full guide and **shipped
`teamclaude env` (PR #120) to turn that into a one-liner**. Counter-signal: in PR #19 (web dashboard)
he asked *"I am not sure a web dashboard adds much over the TUI, do you have a
justification?"* and ended up closing it for staleness — not on merit.

### Roadmap

In progress: PR #95 (multi-provider, by the maintainer himself) vs. PR #154 (a competing architecture from a
contributor) — design decision pending. PR #146 restructures the 48KB README into `docs/`.
**Issue #72: he is considering renaming the project**, citing *"Anthropic's general attitude towards
protecting what is a fairly common first name"*. **Count on the npm package name changing.**

**"Passive-only" doctrine** — the principle that governs the rejections: *"teamclaude is passive-only —
it never originates calls to Anthropic's API, it only observes the traffic Claude Code sends through the
proxy."* That is why these were rejected: failover on 429 (#13/#21 — argument that the throttle is keyed on the
**egress IP**, not the account, so swapping accounts would not help), background quota probe (#14,
#16 — later added as opt-in and off), Sonnet weekly quota bar (#1).

---

## 4. ccflare — discarded, and the reason matters

**Vitals:** 1,032★ / 137 forks · last push **2026-04-19** · MIT · **zero releases, zero tags**

**The project is effectively abandoned:**

| Month | Commits |
|---|---|
| 2025-07 | 66 |
| 2025-08 | 33 |
| 2025-09 to 2026-03 | **0** |
| 2026-04 | **1** (the "ccflare v2" squash) |
| 2026-05 to 2026-08 | **0** |

- **The owner's last comment anywhere in the repository: 2025-08-19.** Almost **12 months** of
  silence towards users.
- **Last merged PR: #35, on 2025-08-24.** Every PR opened since then (12 open + ~8 closed
  without merge) never landed — including Sonnet 4.5 support.
- On 2026-04-19 he bulk-closed 6 old issues **without a single comment** and vanished again.
- **PR #61 "remediate 21 dependency vulnerabilities (bun audit)"** (2026-07-23) — no review. The published
  tree has **21 unpatched dependency CVEs**.
- Open issues with **zero comments**: #51 (Jan/2026, asking for API authentication), #57 (Jul/2026,
  a well-diagnosed bug **with an attached PR**), #59.
- The community has already migrated: the issues themselves (#25, #27, #28, #42, #43) redirect to the fork
  **`tombii/better-ccflare`** (248★, push on 2026-08-01, with CODEOWNERS and release automation).

**The 1k stars are an artefact of Q3 2025.**

### The ban warning — anatomy of an unsourced claim

It was decided unilaterally, in code, **two days after the repository was created**. There was no issue,
discussion or user report before. The discussions tab is disabled, and searching `ban` across all
issues returns **zero results**.

- **Commit `3526bd2d` (2025-07-27)** removes 105 lines of strategies. The commit's own justification:
  *"for simplicity and clarity"* and *"improves maintainability"*. **Bans are not mentioned.**
- **Commit `00c01a0a`, three minutes later** — a *documentation* commit — introduces the justification:
  *"due to account safety concerns and Claude anti-abuse heuristics… prevent user confusion and
  potential account bans."*

The text left in the documentation states that round-robin "creates suspicious patterns" and "unnatural usage
patterns". **It is the author's a priori judgement on the project's second day, not a post-mortem of observed
bans.** The documentation, incidentally, contradicts itself on session length (5h in one file, 1h in
another), and `.env.example` **still advertises the removed strategies to this day**, handing invalid
configuration to whoever copies it.

### Security — the project documents its own holes and never closed them

`docs/security.md`, headed *"Last Security Review: July 30, 2025"* (never revised), lists as
**immediate actions required**: no authentication on any endpoint, binding to `0.0.0.0`, OAuth tokens in
plain text in SQLite, no HTTPS, no CORS. **I checked the code: all four are still true at
HEAD.** `grep` for encryption returns zero; `grep` for an authentication guard returns zero.

Practical impact: anyone on your LAN — or any site your browser visits, via CSRF without CORS
against `localhost:8080` — can enumerate, add or delete accounts and read the whole history of prompts and
responses.

### And it does not serve what you want

Searches for `vscode`, `extension`, `IDE`, `cursor` across all issues: **zero results**. The
`SessionStrategy` picks **one global account** and completely ignores `RequestMeta` — there is no header,
query param or config to say "this request goes on account X". The only way to touch a specific
account is to **pause all the others** through the unauthenticated API.

---

## 5. Alternatives — survey

| Repo | ★ | Last push | Licence | Mechanism | What it is |
|---|---|---|---|---|---|
| `Wei-Shaw/claude-relay-service` | **12,471** | 2026-07-31 | MIT | Proxy | Relay for the Chinese market, built for **拼车 (carpooling/sharing)** |
| `kaitranntt/ccs` | **2,780** | 2026-08-03 | MIT | Proxy + profiles | Switcher between Claude/Gemini/Copilot/OpenRouter with a dashboard |
| `tombii/better-ccflare` | 248 | 2026-08-01 | MIT | Proxy | **ccflare's living successor** |
| `Dicklesworthstone/coding_agent_account_manager` (caam) | 154 | **today** | MIT + addendum | Credential swap | Go CLI, sub-100ms swap |
| `codeking-ai/cligate` (formerly proxypool-hub) | 118 | 2026-06-28 | AGPL-3.0 | Proxy | Multi-CLI gateway |
| `quinnjr/claude-code-profiles` | 58 | 2026-07-30 | MIT | Config-dir swap | Shell wrapper over `CLAUDE_CONFIG_DIR` |
| `VictorMinemu/CC-Router` | 23 | 2026-06-05 | MIT | Proxy | Round-robin; **stale, unanswered issues** |

**Two deserve real attention for your case:**

**`caam` — the best structural fit.** It is a credential swap, not a proxy: nothing sits in the path of the
request, so **there is no fingerprint to normalise, no anti-abuse surface and no unauthenticated management
API**. The `shallow-profile` / `shallow-spawn` feature is exactly **per-session account
pinning** — the thing ccflare structurally does not do — while keeping `~/.gitconfig`, `~/.ssh` and
`~/.claude/projects` shared. A Go binary, Linux-native, with a signed install (cosign). Its
FAQ argues: *"**Is it against the terms of use?** No. You are using your own legitimately
purchased subscriptions. `caam` only manages local auth files — it does not share accounts, does not
get around rate limits, does not modify API traffic."*
Risks: bus factor 1 and the author **refuses external PRs** as policy; the licence has an addendum revoking
all rights for Anthropic/OpenAI (irrelevant for private use, a problem if it becomes a product); and
issue #19 shows that juggling token files can permanently revoke a Codex account
(there was no equivalent on the Claude side). A relevant warning for IDE integration: shallow sessions
**disable Agent View by default** because the `--bg` supervisor daemon is not bound to the shallow
`HOME` and would leak requests to the wrong account.

**`quinnjr/claude-code-profiles` — the simplest thing that would work.** ~~~100 lines of shell~~ around
`CLAUDE_CONFIG_DIR`, MIT, active (v1.2.0 on 2026-07-30), **zero ToS surface** because it never touches
the traffic. ~~Issue #8 confirms that **Linux is exactly where its mechanism is solid** (on macOS the
Keychain is not keyed by the config dir and every profile shares one credential).~~

> **[rev.6] · 2026-08-07 — the two struck-through claims are wrong.**
>
> **(a) Size:** it is **3,013 lines** across three runtimes — `.sh` 1031, `.ps1` 862, `.cmd` 824, plus the
> installers — with release CI, `SHA256SUMS` and an updater that refuses downgrades.
>
> **(b) macOS:** **issue #8 was retracted by the author himself and closed as completed, with no code
> change.** By instrumenting `/usr/bin/security` with a shim, he showed that Claude Code **derives the
> Keychain service name from the config dir**: `Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`.
> Empirical proof in the comment: `~/.claude` → `…-affa1db3`; `~/.claude-personal` → `…-540b45ef`. And there is
> **`CLAUDE_SECURESTORAGE_CONFIG_DIR`** to override it. What he was seeing was stale state from an earlier
> migration. **`CLAUDE_CONFIG_DIR` alone is enough on macOS**, and there is no Keychain wrapper in his code.
>
> See [R13 §10](13-community-findings.md), corrections C-1 and C-2. The new dotfile
`.claude-profile` with automatic swapping on `cd` gives per-project account selection for free — which is,
possibly, a better story for VSCode than a picker, since the account follows the
workspace folder.

**Discarded:** `claude-relay-service` is built for sharing and carries the **only confirmed bans**
of this survey; `CC-Router` is stale, with unanswered issues and a README that admits the
ToS risk; `cligate` has commits literally titled `delete`, `delete`, `pet`.

**Honourable mention:** `ccs` (2,780★) is **the only project in the survey that treats ban risk
as an engineering problem** rather than as a warning in documentation: after a real enforcement event
(#509, a Google account disabled for running Gemini and Antigravity at the same time), the maintainer
implemented cross-provider account deduplication, **ban/deactivation detection by parsing the
upstream error messages with auto-pause**, and concurrent-session conflict warnings.

---

## 6. VSCode ecosystem

### 6.1 Prior art already exists — Report 1 was wrong

Extensions that genuinely swap OAuth accounts (Marketplace data via API):

| Extension | Installs | Updated |
|---|---|---|
| `sairambkrishnan.claude-code-profile-switcher` | **2,599** | 2026-04-02 |
| `leog.claude-code-config-dir-patcher` | 319 | 2026-06-29 |
| `faisalsannan.account-switcher-for-claude-code` | 286 | 2026-08-01 |
| `tundak.claude-code-profile-manager` | 279 | 2026-05-09 |
| `KrzysztofZander.claude-code-account-switcher` — swaps `.credentials.json`, live usage %, status bar | 269 | 2026-07-23 |
| `DercasDrol.claude-parallel-accounts` — account per window | 45 | 2026-07-13 |

Plus ~8 below 200 installs. **A different category, a much larger base, easy to confuse:**
*provider/endpoint* switchers (they touch `ANTHROPIC_BASE_URL` + API key, not OAuth login) —
`Skyrain.vs-cc-switch` has **7,504** installs.

**Nobody has won.** None exceeds 2.6k installs, most are below 300 and less than six
months old. There is room, but it is not virgin territory.

### 6.2 How the official extension resolves credentials

**It launches the CLI as a child process — documented, not inferred:** *"The extension bundles its own copy
of the CLI for the chat panel."* And the seam that proves it is the `claudeCode.claudeProcessWrapper` setting:
*"Executable used to launch the Claude process. The bundled binary path is passed as an argument when
present."*

Two environment injection points: VSCode's `claudeCode.environmentVariables` setting and the
`env` block in Claude Code's `settings.json` (*"applied to every session and to the subprocesses Claude Code
launches"*). The documentation confirms that `apiKeyHelper`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN`
*"apply to the CLI and to the surfaces that wrap it, including the VS Code extension."*

**Known extension bugs that constrain any project:**
- **#30538 — the VSCode extension ignores `CLAUDE_CONFIG_DIR`** (open, 35 👍). ⚠️ This is serious: it breaks the
  "one config dir per account" design *inside VSCode*, although it works in the CLI.
- #72261 — `claudeCode.environmentVariables` being ignored (regression)
- #78020 — split-brain between Keychain and `.credentials.json` on macOS revokes the token family
- #76561 — credential writes **replace symlinks**; concurrent instances trample each other

### 6.3 Extension mechanics — all three capabilities exist

- **Status bar:** trivial (`window.createStatusBarItem`). It starts hidden (call `.show()`); higher
  priority = further left.
- **Running a CLI:** unrestricted (`child_process`, `vscode.tasks` or `createTerminal`).
- **Watching a file outside the workspace: supported since VSCode 1.64 (Jan/2022).** Recipe:
  `new RelativePattern(Uri.file(path.join(os.homedir(), '.claude')), '.credentials.json')` — not
  recursive, immune to `files.watcherExclude`. Caveats: a string glob does **not** add folders to the
  watcher; recursive watchers suffer from exclusions; symlinks are not followed automatically (and bug
  #76561 can leave the watcher deaf).
- **Activation:** a status bar item **is not a `contributes` point**, so the extension needs to
  declare `onStartupFinished` explicitly or it only activates when a command runs.

### 6.4 Anthropic is silent on native multi-account

Every relevant issue is **open, unassigned, and without a single comment from anyone at
Anthropic** (verified programmatically — the only non-user who comments is the staleness bot):

| Issue | State | 👍 | Official response |
|---|---|---|---|
| #20131 Multi-Account Profile Support | open since 2026-01-22 | **108** | none (41 comments, all from the community) |
| #24963 Support for multiple accounts / profiles | open since 2026-02-11 | **62** | none |
| #30031 `gh auth switch`-style | open since 2026-03-02 | **57** | none |
| **#55621 Multi-account support in the VSCode extension** | open since 2026-05-02 | **51** | none |
| #22872 "abysmal" personal/work switching | open | 21 | none |

**~280 👍 across the top four, over seven months, with zero official engagement**; duplicates are
closed for staleness instead of being triaged. The only counterpoint is issue #261 (from 2025), where an
employee **replied recommending `CLAUDE_CONFIG_DIR`** as the solution. Anthropic later shipped
adjacent plumbing (`CLAUDE_SECURESTORAGE_CONFIG_DIR`) but left it undocumented — which reads as
"tolerated, but not supported".

---

## 7. Revised recommendation

### 7.1 The decision

**It is still claude-swap**, and now for a stronger reason than "it is the best maintained": it is
**human-triggered**, which is precisely the safe side of the line drawn in section 1.5. teamclaude, being
an autonomous rotator, sits on the elevated side of that line — and still has defect #137, which breaks
exactly the use case of a small set of personal accounts.

Order of preference:

1. **claude-swap** — manual swap + optional `auto`, the most maintained, JSON surface ready.
2. **caam** — if you prefer Go/a single binary and real per-session pinning (`shallow-profile`); cleaner on
   ToS, but bus factor 1 and no external PRs.
3. **claude-code-profiles** — if you want the absolute minimum: shell over `CLAUDE_CONFIG_DIR`, with automatic
   swapping per directory. Zero risk surface.
4. **teamclaude** — only if you really need **simultaneous accounts** via a proxy, accept
   defect #137 and turn on `distributeSessions`.
5. ~~ccflare~~ — discarded (abandoned, 21 CVEs, no authentication, no account selection).

### 7.2 How to reduce the risk, concretely

- Always use the official `claude` binary; never a third-party frontend speaking `/v1/messages` with an OAuth
  credential.
- **Keep telemetry on** (counter-intuitive, but turning it off makes you more anomalous).
- Prefer **triggering the swap** to leaving a daemon deciding 24/7. If you want automation, make it **suggest** and
  you confirm with one click.
- Run everything on localhost; no VPS, no VPN.
- Run `cswap list` regularly so idle accounts do not lose their refresh token.
- **Never** run two credential managers simultaneously.

### 7.3 What to test before deciding the architecture

**Test no. 1, which resolves the documentary contradiction:** with VSCode open and an active conversation, run
`cswap switch` from outside and check whether the next message goes out on the new account **without reloading the window**.
claude-swap issue #47 says yes on Linux (mtime detection); issue #17 in the same repository and
the READMEs of the Marketplace extensions say a reload is needed. **One of those claims is
out of date, and which one it is defines the whole extension design.**

**Test no. 2, if teamclaude comes into play:** the curl the maintainer proposed in #137 — with account A
throttled, send a request pinned to account B via `/tc-acct/<B>/`. A 200 response means the
limit is per account and failover is worth it; 429 means it is per IP and swapping accounts does not help. It is the
most valuable contribution anyone could make to that project right now.

**Test no. 3:** confirm whether bug #30538 (VSCode extension ignoring `CLAUDE_CONFIG_DIR`) still happens
on your version — because it breaks the config-dir isolation approach inside the editor.

### 7.4 If you still want to build something

The niche left, considering the existing extensions, is the combination none of them has:
**live per-account usage in the status bar + swap by click + automatic suggestion (not automatic rotation)**,
reading claude-swap's `cache/usage.json` (which costs no API quota) and calling `cswap switch --json`
to act. Treat the extension as a **controller** of claude-swap and of the official `claude` — never as a
client that talks to the API with an OAuth credential.

---

## 8. Main sources

**Repositories analysed via `gh`:** [realiti4/claude-swap](https://github.com/realiti4/claude-swap) ·
[KarpelesLab/teamclaude](https://github.com/KarpelesLab/teamclaude) ·
[snipeship/ccflare](https://github.com/snipeship/ccflare) ·
[tombii/better-ccflare](https://github.com/tombii/better-ccflare) ·
[Wei-Shaw/claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) ·
[kaitranntt/ccs](https://github.com/kaitranntt/ccs) ·
[Dicklesworthstone/coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager) ·
[quinnjr/claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) ·
[VictorMinemu/CC-Router](https://github.com/VictorMinemu/CC-Router) ·
[codeking-ai/cligate](https://github.com/codeking-ai/cligate)

**Terms and policies:** [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) ·
[Usage Policy](https://www.anthropic.com/legal/aup) ·
[Claude Code Legal & Compliance](https://code.claude.com/docs/en/legal-and-compliance)

**Claude Code documentation:** [env-vars](https://code.claude.com/docs/en/env-vars) ·
[settings](https://code.claude.com/docs/en/settings) ·
[authentication](https://code.claude.com/docs/en/authentication) ·
[secure-deployment](https://code.claude.com/docs/en/agent-sdk/secure-deployment) ·
[llm-gateway](https://code.claude.com/docs/en/llm-gateway) ·
[vs-code](https://code.claude.com/docs/en/vs-code)

**Enforcement:** [@AnthropicAI 2025-07-28](https://x.com/AnthropicAI/status/1949898513019466140) ·
[TechCrunch](https://techcrunch.com/2025/07/28/anthropic-unveils-new-rate-limits-to-curb-claude-code-power-users/) ·
[The Register 2026-02-20](https://www.theregister.com/software/2026/02/20/anthropic-clarifies-ban-on-third-party-tool-access-to-claude/5014546)

**Official multi-account issues:** [#20131](https://github.com/anthropics/claude-code/issues/20131) ·
[#24963](https://github.com/anthropics/claude-code/issues/24963) ·
[#30031](https://github.com/anthropics/claude-code/issues/30031) ·
[#55621](https://github.com/anthropics/claude-code/issues/55621) ·
[#30538](https://github.com/anthropics/claude-code/issues/30538) ·
[#261](https://github.com/anthropics/claude-code/issues/261)
