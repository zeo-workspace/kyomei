# 1 · Product

## 1. The problem, in three facts

**Fact 1 — the refresh token is single-use.** Anthropic rotates the *refresh token* on every use:
renewing consumes the current one and issues another. Verified by three independent sources and by an
incident of our own ([R7 §1.1](../briefing/07-feature-catalogue-and-schedule.md)).

**Fact 2 — so two copies of the same credential kill each other.**

```
Ana and Bruno, same account, different machines.
t0   both hold refresh token R1
t1   Ana renews   → Ana now holds R2 (alive), Bruno holds R1 (dead)
t2   Bruno renews → R1 was already consumed → invalid_grant, the account drops
```

This is not a rare race: it is the protocol working as designed. It happens as often as renewal does,
every 5–8 h per machine. **The pool destroys itself within days**, without anyone making a mistake.

**Fact 3 — a file lock does not cross machines.** It is the defence that works for two processes on the
same file system, and does exactly nothing between different computers.

> **Therefore:** sharing subscriptions between people requires a coordination service. This is not an
> architectural preference — it is the only way out of fact 1.

## 2. The solution, and the asymmetry that makes it possible

Only the *refresh token* is single-use. The *access token* **does not rotate** and lasts 5–8 h.

That allows the secret to be split into two pieces with different destinations:

```
coordinator  keeps the refresh token          ← the one that rotates, never leaves here
client       receives only the access token   ← the one that does not rotate, short-lived
```

**The machines become structurally unable to destroy one another**, because they never receive the
destructible object. This is what we call the **keyring** — as opposed to the **relay**, where nobody
holds a credential and all traffic goes through the server.

Three measurements support the keyring:

| Question | Answer | Where |
|---|---|---|
| Does Claude Code accept a credential **without** `refreshToken`? | ✅ yes, and it does not try to renew | [R9](../briefing/09-credential-without-refresh-token-experiment.md) |
| Does Anthropic **really** accept that badge? | ✅ yes, against `api.anthropic.com` | [R15 §2.4](../briefing/15-the-three-doors-measured.md) |
| Can one credential serve **two origins at once**? | ✅ yes, 22/22 shots, overlap measured | [R15 §4](../briefing/15-the-three-doors-measured.md) |

## 3. Who it is for

**3 people today, fewer than 10 later.** That number does not change *what* needs to exist — it changes
the size. Identity for ten known people fits in a versioned file; it does not justify LDAP or a user
database ([R7 §7](../briefing/07-feature-catalogue-and-schedule.md)).

Each person on their own machine. **Linux and native Windows 11** — not WSL2. macOS is out of scope,
because there the credential lives in the Keychain and the file format does not apply
([R14 §3](../briefing/14-claude-code-native-surfaces.md)).

## 4. What the product does

In order of value, not of implementation:

1. **Does not lose accounts.** Renews idle ones before the refresh token goes stale; quarantines the one
   that returned `invalid_grant` instead of failing silently.
2. **Decides with information.** Reads the quota of the N accounts, projects weekly usage, and
   **suggests** the swap — without carrying it out on its own.
3. **Swaps without interrupting.** The swap takes effect in a live VSCode session, with no reload
   ([R4](../briefing/04-vscode-feasibility.md)).
4. **Coordinates the team.** One designated machine holds the refresh tokens; clients receive badges —
   and receive them **again before they expire**, because Claude Code has no timer and does not renew on
   its own ([R11](../briefing/11-long-session-and-renewal-margin.md), [I-18](05-invariants.md)).
5. **Revokes one person** without taking down the others.
6. **Exposes itself to the session.** An MCP server with `delegate`: use another account's quota from
   inside the session, without swapping anything — the most valuable feature in the whole survey
   ([R7 §2 G](../briefing/07-feature-catalogue-and-schedule.md), R-63).

## 5. What the product does **not** do

Decided here so it does not become a debate at every phase
([R7 §5](../briefing/07-feature-catalogue-and-schedule.md)).

| Not doing | Why |
|---|---|
| Outbound IP rotation, residential proxy | The purpose is to look like someone else. It does not reduce risk — it changes the violation from *sharing* to *hiding* |
| Spoofing the Device ID, TLS fingerprint or client version | Same reason. And the opposite is correct: **keeping telemetry on** makes the traffic less anomalous |
| MITM on Claude Desktop | Large surface, small benefit |
| Autonomous **account swap**, with no human in the decision | It is the only pattern present in **every** documented bad outcome. Note the distinction: **renewing** is automatic and 24/7 (it is item 1 of §4) — what requires a human is **deciding to swap accounts**. See [Glossary: rotation](08-glossary.md) |
| Resale, billing, or a pool outside the team | Consumer Terms §3.2, explicitly |
| Prompt content history | The anti-model is ccflare: full transcripts in SQLite with no authentication. Auditing carries **metadata**, never content |

## 6. Risk posture

Recorded once, honestly, and not repeated further on.

- **Consumer Terms §2:** *"You may not share your Account login information, Anthropic API key, or
  Account credentials with anyone else."* Sharing a subscription between people is outside the terms.
- **19 ban cases** gathered in the field. The axis separating those who were banned from those who
  survived **is not infrastructure or fingerprint — it is how many people per account.** One case had
  all four defences on, its own account, a residential connection, under US$ 10 of usage, and was banned
  the day the second person joined. Documented recovery: one appeal, denied.
  [R13 §1](../briefing/13-community-findings.md)
- **The lowest-risk setup for three people is three subscriptions, one per person.** In that world
  kyōmei is still worth it: it becomes the tool each person uses to rotate between their **own**
  accounts — no coordinator, none of the team gaps (F-1 to F-5), low risk.

**The decision belongs to the owner of the subscriptions, and it was made with this data in view.** What
this project does is build what was asked for and be explicit about what it does not build (§5).

**What actually reduces risk, and is on the roadmap:** making the client version uniform across machines
(managed settings), detecting a ban early and pausing, warning about a concurrent session, and keeping
the swap decision with a human.

## 7. Success criteria

The product is ready for internal use when:

1. **Phase 0** — 100 swaps in a loop, with a Claude Code session open, and the `mcpOAuth` invariant
   intact: the same keys **and** no empty value.
2. **Phase 2** — it outperforms `claude-swap` for individual use. If the team does not go ahead, this is
   where it stops, and the project was still worth it.
3. **Phase 3** — three machines, one week, **zero `invalid_grant`**. That is the proof that fact 2 has
   been neutralised.
4. A person loses access in under 8 h **without the others being affected** — the limit is the lifetime
   of a badge already issued; issuing new ones stops immediately.

### 7.1 What is not a criterion yet

Honesty about what this document does **not** pin down. None of these blocks phase 0, but all of them
need a number before "ready for the team":

| Open | Why it matters |
|---|---|
| Latency budget for the swap | "takes effect in a live session" is qualitative. Without a ceiling, the swap can become slow without failing anything |
| Vault format migration | the format will change between phases; without a policy, an upgrade turns into a lost credential |
| Vault backup frequency and retention | the *deadline* is already fixed at 8 h ([I-19](05-invariants.md)); what is missing is how often a copy is taken and how long it is kept |
