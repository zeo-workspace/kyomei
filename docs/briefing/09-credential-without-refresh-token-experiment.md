# Report 9 — The experiment that could have brought everything down, and did not

> **Date:** 2026-08-06 · Claude Code 2.1.223 · Closes the open question in
> [section 6 of R8](08-credential-anatomy-and-architectures.md).
> **Apparatus:** [`scripts/credential-probe/`](scripts/credential-probe/) · raw evidence in
> `summary.2026-08-06.ndjson`.

---

## 1. The question and the answer

The keyring only exists if Claude Code accepts a credential with **an access token and no refresh token**.
That is what lets the server keep every refresh token and hand out only short-lived badges —
and it is what stops the machines from killing each other, since they never receive what rotates
([R7 §1.1](07-feature-catalogue-and-schedule.md)).

**Answer: yes.** In seven scenarios without `refreshToken`, Claude Code sent the request normally,
with the seeded badge, and **did not touch the credential file**.

| R8 §6 hypothesis | Measured outcome |
|---|---|
| Fails silently and carries on with the valid badge | ✅ **this is what happens** |
| Asks for login | did not occur |
| Corrupts the file | only with a **fake** refresh token — see §3 |

## 2. There is no margin to respect

The expiry ladder — 60 min, 15 min, 5 min, 1 min and already expired — gave an **identical result on every
rung**: two requests, both with the seeded badge, file intact.

With no document in the file, **there is no proactive check that blocks the request**. The local agent does
not race against any internal clock of the client.

> ⚠️ This is about the **client**, not the server. An expired badge is still refused by
> Anthropic (case 04: `Failed to authenticate. API Error: 401`). The agent must keep the badge fresh
> for a functional reason — it just does not need to pre-empt a renewal the client never attempts.

## 3. The finding that inverts intuition

Case 05 — an invalid sentinel `refreshToken`, expired badge — was the only one to cause damage:

```
requests sent:         0        did not even try to talk to the API
accessToken            33 →  0  characters
expiresAt       <timestamp> →  0
refreshToken           34 →  0
```
> `Failed to authenticate: OAuth session expired and could not be refreshed`

It tries to renew, fails, and **erases the badge the agent has just delivered**. All six keys remain
present; the file drops from 317 to 174 bytes. Comparing by key list would not have caught this — it was
the length of the values that revealed it.

**Design rule, and it is counter-intuitive:**

> The local agent **omits the `refreshToken` field**. It never writes a façade value.

A placeholder looks more complete and safer. It is what destroys the credential.

### Corollary for the acceptance test

The R6 invariant (anti-pattern 1) — compare the **key list** of `mcpOAuth`, not the hash — remains
correct for what was written. But case 05 shows damage the key list does not detect: values
zeroed with keys intact. **Phase 0 must check the keys *and* that the values are not empty.**

## 4. Incidental findings

| Finding | Consequence |
|---|---|
| Renewal dials **`platform.claude.com:443`** | confirms by observation what [R1](01-initial-comparison.md) brought from the documentation |
| Every run opens 1 connection to `api.anthropic.com:443`, even in the healthy control | inert background traffic; without case 07 (control with a proxy refusing everything, identical outcome) there would be no licence to subtract it |
| Errors go to **stdout**, not stderr | `stderr` empty in all ten runs — relevant for whoever automates on top of it |

## 5. Rigour: three defects fixed during the setup

Recorded because each one would have produced a wrong answer that looked right.

| Defect | Why it would invalidate |
|---|---|
| Reusing the Test 10 captor, which always answers **400** | 400 is not a renewal trigger; **401 is**. Only the proactive path would be tested, and the reactive one — the one the keyring fires every day — would go uncovered. Hence case 04 and a captor of its own |
| Measuring the authorisation header as a **presence boolean** | "renewed successfully" and "used what was there" would be indistinguishable. Replaced by an equality comparison against the seeded fake, without recording the value |
| Scenarios 5 and 6 were **the same test** | both with a fake token and an expired badge. A control that also fails is not a control. Number 6 became the healthy baseline |

And a fourth, found by the smoke test: the background traffic to `api.anthropic.com` exists in every
run. Without measuring it, any CONNECT would be read as a renewal attempt.

## 6. What remains uncovered

- ~~**Long sessions.** `claude -p` lives for seconds; the hourly renewal timer never fired.
  Covering it requires leaving an interactive session open.~~
  ✅ **[rev.5] covered by [R11](11-long-session-and-renewal-margin.md)** — and the premise was
  wrong: **there is no hourly timer**. The trigger is event-driven (startup and request), the margin
  is **5 minutes**, and an idle session crosses the expiry without anything happening.
- **The login prompt.** Headless does not render one. Absence here is evidence, not proof.
- **Server-side acceptance.** The probe never validated a real token against Anthropic.

## 7. Effect on the project's decisions

| Before | Now |
|---|---|
| R8 §6: "the experiment remains open" | ✅ closed, in favour of the keyring |
| R7 §1.2.1: "⚠️ not verified — Claude Code expects a refresh token" | ✅ verified: **it does not expect one**, as long as the field is absent |
| R7, phase 3: "first test of phase 3, ~2 h" | ✅ brought forward to week zero, ~1 h |

The **relay** still exists as plan B, but has lost the reason that made it likely.

---

## 8. Safety of the experiment itself

No real credential was read or written. Each run used a disposable `CLAUDE_CONFIG_DIR` with a
fake token; `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `CLAUDE_CODE_OAUTH_TOKEN` were removed from the
environment for every case — any of them set would make Claude Code skip OAuth and turn everything
into a silent false positive. Only case 05 reached the network, with a token that was never valid.

Checks run: `shellcheck` clean · `python3 -m py_compile` clean · `gitleaks --no-git` with no
leaks.
