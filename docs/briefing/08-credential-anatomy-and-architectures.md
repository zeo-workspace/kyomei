# Report 8 — Anatomy of the credential and the two team architectures

> **Date:** 2026-08-04 (second session) · Complements
> [Report 7](07-feature-catalogue-and-schedule.md), which established **that** the team requirement
> forces a central architecture. This document explains **how** the credential works and **which** are
> the two possible architectures.
>
> Written to be read before any line of code. If you only have time for one section, read
> **6** — it is the experiment that can bring down the chosen architecture.

---

## 1. Anatomy: there are three roles, not two

None of the tools in the survey keeps your password. **The password never leaves Anthropic.** The login
in the browser converts it, once and only once, into machine credentials.

| Role | Analogy | Validity | Used how many times |
|---|---|---|---|
| **Authorization code** | pickup code | ~10 min | **1** — gone right after |
| **Refresh token** | ID document | ~30 days | ~1× per day |
| **Access token** | visitor badge | 5–8 h | **every request** |

### 1.1 The login flow, step by step

```
1. The tool makes up a random secret (code_verifier), keeps it,
   and computes its hash (code_challenge).

2. It opens the browser sending ONLY the hash:
   /oauth/authorize?client_id=…&code_challenge=<hash>&state=…

3. You authenticate ON ANTHROPIC'S SITE and authorise.
   ← the password goes only there; the tool never sees it

4. Anthropic returns an AUTHORIZATION CODE.
   ← this is what you copy and paste

5. Behind the scenes, without a browser, the tool calls Anthropic:
   "here is the code, and here is the original secret"

6. Anthropic checks that the secret matches the hash from step 1
   and only then hands over access token + refresh token.
```

This mechanism is called **PKCE**. It exists because the code from step 4 travels through insecure places —
the address bar, history, sometimes logs. It is like **tearing a banknote in half**: whoever intercepts the
code does not have the half that stayed with the tool.

**This explains a behaviour observed in [R5](05-empirical-tests.md):** *"the OAuth session lives 10
minutes, and the code burns along with it, because it is tied to that session's PKCE challenge."* When the session
dies, the `code_verifier` dies with it — and the code, on its own, is worth nothing. That is why two
registration attempts failed.

### 1.2 The asymmetry that decides the whole architecture

**The refresh token is single-use: using it consumes it and issues another. The access token does not rotate.**

```
morning:  use the document  → get a new badge + a new document
                               (the old document dies here)
all day:  use the badge     → in, in, in…
                               (the badge neither changes nor wears out)
```

Two copies of the **document** destroy each other. Two copies of the **badge** coexist without a problem.

The whole difference between the two architectures of section 4 comes from here.

### 1.3 What is in the file, measured

Real fields of `~/.claude/.credentials.json → claudeAiOauth`, read on 2026-08-04:

| Field | Note |
|---|---|
| `accessToken` | prefix `sk-ant-oat01-`, 108 characters |
| `refreshToken` | prefix `sk-ant-ort01-`, 108 characters |
| `expiresAt` | epoch in **milliseconds** |
| `refreshTokenExpiresAt` | epoch in ms — see section 2 |
| `scopes` | 5 (below) |
| `subscriptionType` | `max` |
| `rateLimitTier` | 22 characters |

Scopes granted: `user:inference` · `user:profile` · `user:sessions:claude_code` ·
`user:file_upload` · `user:mcp_servers`.

Sibling keys in the same file: `mcpOAuth` (7 servers) and `organizationUuid`. **The account's identity
is not here** — it lives in `oauthAccount`, inside `~/.claude.json`.

---

## 2. Finding: `refreshTokenExpiresAt` explains the rotting of idle accounts

The **most reported** problem in the whole survey is "idle accounts lose their refresh token" —
claude-swap issues #189 and #124. The maintainer's diagnosis was a guess:

> *"it may simply be Claude **revoking** the refresh token when it sees no activity from that account"*

**There is a simpler explanation, and it is written in the file itself.** Measurement:

| Token | Expires at | Lifetime |
|---|---|---|
| access | 2026-08-05 00:02 | ~8 h |
| refresh | 2026-09-03 03:15 | **~30 days** |

The refresh token **has its own expiry date**, of about 30 days, and each renewal issues another with
a new deadline. An account left idle for 30 days is not being punished — **its document simply
expired**.

> **Confidence:** high in the data (field read directly), medium in the conclusion. It was not tested by leaving an
> account idle for 30 days. But the hypothesis is consistent with every report and does not require assuming any
> undocumented server behaviour.

**Why this matters for the project:** it turns an opaque behaviour into **a number that can be
read and displayed**. None of the 13 tools in the survey does this. It costs almost nothing and converts

```
"your account died mysteriously"
```

into

```
account 2 (gmail) · document expires in 3 days · use it or it drops
```

~~It is a **phase 1** feature of the schedule, and probably the best return per line of code in the whole
project.~~

> **[rev.6] · 2026-08-07 — it is already native.** Since Claude Code **v2.1.203**, the client warns at startup
> when the login is **3 days** from expiring (`Your login expires in 3 days · run /login to renew`), and
> since **v2.1.210** `/status` shows a `Login` line reading `Expired — log in again`. Before
> v2.1.217 the warning appeared five days in advance. See
> [R14 §2.4](14-claude-code-native-surfaces.md).
>
> **What still holds:** the native warning only reaches the account someone has opened. **Aggregating the N accounts
> in one panel — including the idle ones, which are precisely those that rot — is still ours.** The
> measurement of the ~30-day lifetime and the diagnosis of the rotting remain correct.

---

## 3. Why the team forces a central architecture

Summary; the full development is in [R7 §1](07-feature-catalogue-and-schedule.md).

```
Ana and Bruno share an account:
  t0  both with document D1
  t1  Ana renews   → Ana: D2 (alive) · Bruno: D1 (dead)
  t2  Bruno renews → invalid_grant, his account drops
```

It is not a rare race: it is the normal behaviour of the protocol, firing every 5–8 h per machine. The
**file lock**, which is the defence of the local design, coordinates processes on the same disk — **it does not
cross machines**.

There are only two ways out, and both concentrate the document in a single place.

---

## 4. The two architectures

### 4.1 Relay

Nobody on the team has a key. Every time someone wants to get in, they ask the relay.

```
Ana ──┐
Bruno ─┼──> [ RELAY ] ──> api.anthropic.com
Carla ─┘    holds all
```

The relay is in the path of **every request**. It is what `claude-relay-service` is.

### 4.2 Keyring (credential coordinator)

Each person has their own badge and gets in on their own. The keyring only comes into play when the document needs to be
used.

```
        ┌──────────────────────────────┐
        │  KEYRING                     │
        │  • keeps the document        │
        │  • renews ahead of time      │
        │  • hands out badges only     │
        └──────────────────────────────┘
             │badge    │badge    │badge
             ▼         ▼         ▼
           [Ana]    [Bruno]   [Carla]
             │         │         │
             └─────────┴─────────┘
                       ▼
              api.anthropic.com
         (direct — no detour, no loss)
```

**The key to the design:** the keyring distributes **only access tokens**. The machines become unable to
destroy each other because they never receive what rotates.

### 4.3 The traffic arithmetic

A `claude -p` spends **3 requests** (measured in R5). At 100 prompts per day, per person:

| | Times the server gets in the path |
|---|---|
| Relay | ~300 per day, per person |
| Keyring | ~3 to 5 per day, per machine |

**About a hundred times fewer** — and each pass is where latency is born.

### 4.4 Comparison

| | Relay | Keyring |
|---|---|---|
| Latency | +1.5% to +71% | **zero** |
| MCP tool search | preservable with `ENABLE_TOOL_SEARCH=true` ¹ | preserved |
| **Remote Control** | **lost, for good** (v2.1.196+) | preserved |
| **Sees the content of the conversations** | **yes — everything, from everyone** | **no, never** |
| If the service goes down | nobody works | everyone carries on for hours |
| Account swap | per request | per session |
| Prompt cache | fragile (see ²) | intact |
| Already exists off the shelf | yes (CRS) | **no, nowhere** |

¹ Requires the relay to forward the `tool_reference` blocks **byte for byte**. The gateway protocol
reference is explicit: a gateway that inspects or rewrites bodies breaks this the same way as
removing them. Measured in [R5, Test 10](05-empirical-tests.md).

² `tcr` with round-robin swapped accounts **within the same prompt** — the 3 requests went to 3
accounts, each with a cold cache. Hence the +71%. Stickiness is not an optimisation in a relay, it is a requirement.

### 4.5 The argument that usually decides in a team

**The relay reads everything.** Prompts, code, answers — from everyone. It is not a hypothesis: `ccflare` kept a
full prompt history in SQLite, without any authentication (R2 §4).

**The keyring carries only tokens.** It never sees a line of anyone's code.

For a group of people, that usually weighs more than the difference in latency.

---

## 5. The keyring, step by step

### 5.1 Setup — once per account

```
1. Someone logs in normally in the browser, once and only once.
2. Hands the document over to the server.
3. Deletes their own copy.
```

From here on **there is a single copy of the document**, and it is on the server.

### 5.2 The cycle, which repeats on its own

**Step 1 — the server renews, ahead of time**

```
"account-1's badge expires in 1h" → uses the document
                                  → receives a new badge + a new document
                                  → keeps both, discards the old ones
```

Since the badge is valid for 5–8 h, there are **hours of slack** before it is really needed.

**Step 2 — the server distributes only the badge**

```
server → Ana:   account-1's badge, valid until 22h
server → Bruno: account-2's badge, valid until 22h
```

The document does not leave. Ever.

**Step 3 — the local agent writes to the file**

```
receives the badge  →  writes to ~/.claude/.credentials.json
                       merge by key, preserving mcpOAuth
                       temp → fsync → rename (atomic)
                       under Claude Code's 3 locks
```

It is exactly the core of phases 0–2 of the schedule.

**Step 4 — Claude Code works**

```
reads the file → talks DIRECTLY to api.anthropic.com
```

The server **is not in that path**. That is why the latency is zero and MCP tool search stays
intact: `ANTHROPIC_BASE_URL` is not even touched.

### 5.3 What the account swap looks like

Swapping accounts is **the server sending another badge**:

```
server → Ana: "your badge is now for account-3"
the local agent rewrites the file
the VSCode session picks it up at the next token renewal
```

Behaviour already confirmed empirically: the swap takes in a live session, without reloading the window
([R4 §4](04-vscode-feasibility.md)).

---

## 6. ~~⚠️ The experiment that can bring everything down~~ · ✅ [rev.4] RESOLVED

> **[rev.4] · 2026-08-06 — the experiment was run and the design passed.** Claude Code accepts a credential
> with an access token and **without** a refresh token: it sends the request normally, does not ask for a login, does not corrupt
> the file, and does not try to renew. There is no advance margin to respect.
>
> **But there is a new, counter-intuitive rule:** with a **fake** refresh token instead of none, it
> tries to renew, fails, and **erases the freshly delivered badge**. The local agent must **omit the field**,
> never write a placeholder value.
>
> Method, data and caveats: [R9](09-credential-without-refresh-token-experiment.md) ·
> apparatus in [`scripts/credential-probe/`](scripts/credential-probe/).
>
> The original text of the section is preserved below, as it was when the question was still open.

**Do this before writing the project.**

Claude Code expects to find a **document** in the file, not just a badge. When the badge
approaches expiry, it will try to renew on its own. Without a document, that attempt fails — and we do not
know how it reacts.

| If it… | Then |
|---|---|
| fails silently and carries on with the valid badge | ✅ the design works as it is |
| asks for a login | ⚠️ the local agent needs to swap the badge **before**, with a margin |
| corrupts the file | ❌ the design needs to change |

**How to test, in ~2 hours:** the apparatus in
[`scripts/tool-search-test/`](scripts/tool-search-test/) already does almost everything. It is enough to seed the fake
credential **without** the `refreshToken` field and observe the behaviour near expiry.

### 6.1 An even cheaper prototype

The whole concept can be validated **in one afternoon**, without writing the project:

1. On one machine, claude-swap stays as it is — it already renews and already keeps everything.
2. A script takes the freshly renewed **access token** and sends it to another machine.
3. On the other machine, ~50 lines write that token into `.credentials.json`, with a merge and `rename()`.

It is not the product. It is the experiment that answers the question above **in week zero** instead of week nine.

---

## 7. Relationship with claude-swap

The keyring's local agent does what claude-swap already does. The difference is **where the document lives**.

| | claude-swap | keyring |
|---|---|---|
| Vault with refresh tokens | on your machine, `~/.local/share/claude-swap/` | **only on the server** |
| Who renews | your computer | **only the server** |
| Scope | 1 person, 1 machine, N accounts | N people, N machines, N accounts |

claude-swap's vault keeps the document **and** the badge — verified in R5, where it was discovered that the
`.enc` files are base64 of a JSON with `accessToken` and `refreshToken`. Multiply by three machines
and you have three documents. That is where they kill each other.

**What is surprising:** the piece that runs on each person's machine is **simpler** than claude-swap, not
more complex.

```
local claude-swap          keyring agent
─────────────────          ─────────────
keeps refresh tokens   →   ✗ does not keep
renews tokens          →   ✗ does not renew
decides which account  →   ✗ does not decide
handles invalid_grant  →   ✗ does not handle
writes the credential  →   ✓ writes
respects the locks     →   ✓ respects
```

The complexity did not vanish — **it migrated to the server**, where it exists once instead of N times. For
comparison: claude-swap has ~20 thousand lines and ~1,930 tests.

---

## 8. Recommendation

**The keyring**, for three reasons in order of weight:

1. **Privacy** — the server never sees anyone's code (§4.5).
2. **Fault tolerance** — if it goes down, everyone carries on for hours (§4.4).
3. **Zero latency** and Remote Control preserved.

The price: **nobody has built this yet.** There is nobody to copy from, and the experiment in section 6 remains
open.

If the experiment fails, the relay is plan B — and then `better-ccflare` is the reference base, for
being the lightest measured (+1.5%) and having the remote mode in which the credential stays on the server and the client only
carries a short key.
