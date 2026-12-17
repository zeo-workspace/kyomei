# Report 15 — Tests A, B and C, run

> **Date:** 2026-08-07 (session 5) · Claude Code 2.1.224 · Account: `account-a@example.invalid` (slot 1)
> **Apparatus:** [`scripts/auth-doors-probe/`](scripts/auth-doors-probe/) · raw evidence in
> `summary-ab.2026-08-07.ndjson` and `summary-c.2026-08-07.ndjson`.
>
> Runs the three tests that [R14 §9](14-claude-code-native-surfaces.md) marked as
> blockers, and that the [index](README.md) declared to be "the first step of the next session".
> **Actual cost: ~1 h**, against an estimate of 1 h 40.

---

## 1. Executive summary

| Test | Question | Answer | Effect on scope |
|---|---|---|---|
| **A** | Does `apiKeyHelper` accept a subscription badge? | ❌ **no** — but two neighbouring doors do | **R-10, R-11 and R-12 remain mandatory** |
| **B** | Does `claude setup-token` work? | ✅ **yes**, one year, scope `user:inference` | **F-1 and F-2 could go — but F-4 advises against it** |
| **C** | Does one credential serve two origins live? | ✅ **yes**, 22/22 shots | **the keyring is viable** — the central decision survives |

**The architecture does not change.** Keyring, designated coordinator, Go. What the tests did was swap
assumptions for measurements in three places where the plan rested on expectation — and reveal a
new problem, F-4, that no previous document had seen.

---

## 2. Test A — the right door was not the one we were looking for

### 2.1 What was measured

Six cases, each with a disposable `CLAUDE_CONFIG_DIR`. That matters for a reason that is also a
finding: **`apiKeyHelper` is read from the user scope, and the user scope is the `CLAUDE_CONFIG_DIR`** —
so the test never needed to touch `~/.claude/settings.json`.

| Case | Door | Target | Outcome |
|---|---|---|---|
| A0 | `.credentials.json`, `refreshToken` **omitted** | real API | ✅ `ok` |
| A1 | `apiKeyHelper` | real API | ❌ `Invalid API key · Fix external API key` |
| A2 | `apiKeyHelper` | local captor | token **sent**, in `X-Api-Key` **and** `Bearer` |
| A3 | `ANTHROPIC_AUTH_TOKEN` | real API | ✅ `ok` |
| A4 | `ANTHROPIC_AUTH_TOKEN` | local captor | token sent, **only `Bearer`** |
| A5 | `CLAUDE_CODE_OAUTH_TOKEN` | real API | ✅ `ok` |

### 2.2 The mechanism, not just the result

A2 is what makes A1 interpretable. Without it, "failed" could mean the helper was not called, or
the token was altered on the way. The captor shows that **Claude Code called the script and sent the
value intact** — the refusal is Anthropic's.

And A4 isolates the cause. The only difference between the door that fails and the ones that pass is the header:

```
apiKeyHelper           →  X-Api-Key: <token>  +  Authorization: Bearer <token>   ❌
ANTHROPIC_AUTH_TOKEN   →                         Authorization: Bearer <token>   ✅
```

**The subscription token is accepted. What poisons it is the presence of `X-Api-Key`** — with it, the server
judges the value as an API key, and `sk-ant-oat01-…` is not a valid API key.

This confirms by measurement caveat 2 of [R14 §2.3](14-claude-code-native-surfaces.md), which
suspected the classification as an "environment credential", and answers the question that document
left open: *"zero of the 13 projects use this door — either nobody noticed, or someone tried and it does not
work."* **It does not work.**

### 2.3 Why phase 0 survives even with two doors open

The doors that pass are **environment variables**, and that is where they stop serving the use case that
gave rise to the project:

| Surface | Does the environment door serve? |
|---|---|
| CLI, headless, CI | ✅ **yes, and it removes file writing entirely** — no lock, no merge, no `rename()` |
| VSCode extension | ⚠️ only with a long-lived token. The extension host's environment is fixed when the editor starts; a 5–8 h badge cannot be re-delivered without restarting VSCode, and swapping accounts in a live session becomes impossible |

Swapping in a live session is the structural advantage that [R6 §3.1](06-handoff-and-project-brief.md) used
to discard the proxy. It requires writing to the file the process will already re-read. **So R-10 (lock),
R-11 (atomic write) and R-12 (merge preserving `mcpOAuth`) remain phase 0.**

The real gain of test A is something else: **a second, simpler delivery mode for the surfaces that
are not the editor.** It counts as a feature, not as a scope cut.

### 2.4 A0 closes the R9 gap

[R9 §6](09-credential-without-refresh-token-experiment.md) recorded, among what was left
uncovered: *"Server-side acceptance. The probe never validated a real token against Anthropic."*

A0 validated it. Real badge, `refreshToken` absent, the real `api.anthropic.com`: **accepted**. The R9 design
rule — omit the field, never write a façade — is now verified at both ends.

---

## 3. Test B — it works, and brings a problem nobody had seen

### 3.1 What was measured

| Measurement | Result |
|---|---|
| Model request with the 1-year token | ✅ exit 0 |
| `GET /api/oauth/usage` | ❌ **403** — *"does not meet scope requirement `user:profile`"* |
| `GET /api/oauth/profile` | ❌ 403 — *"any_of(user:profile, user:office)"* |
| Scope requested in the authorisation URL | **`user:inference`, only** |
| Writes the credential to disk? | **no** |
| Disturbs the existing subscription credential? | **no** — invariant identical before and after |

### 3.2 Two corrections to what was recorded

**The scope is narrower than R13 measured.** [R13 §3.3](13-community-findings.md) reports
`user:inference` + `user:sessions:claude_code`. In 2.1.224 the authorisation URL requests **only
`user:inference`**. The 403 on the usage endpoint still holds, but for a named reason: it lacks
`user:profile`.

**Minting does not revoke.** R6 measured that `/login` does not revoke the family and `logout` does; the behaviour
of `setup-token`, which uses *"the same flow as `/login`"*, was inference. Now it is measured: live
credential intact, same 108-character `refreshToken`, same expiry.

### 3.3 The narrow scope is an advantage, not a defect

A token that can only do inference is **structurally unable** to read quota, see the profile or administer the
account. That gives for free a privilege separation that would otherwise have to be built:

```
coordinator  →  subscription credential  →  reads quota, decides, renews
client       →  user:inference token     →  can only ask the model
```

### 3.4 ⚠️ The new problem: F-4 dies

[R14 §2.2](14-claude-code-native-surfaces.md) projected that `setup-token` **would eliminate F-1
(renewal with a single owner) and F-2 (distributed lock)**, because a token that does not rotate has nothing to
be burned. That is correct.

What no previous document noticed is the other side:

> **F-4 — revoking one person's access without bringing down the others — is incompatible with distributing
> `setup-token`s.** There is no per-grant revocation UI (verified on 2026-08-06). A token handed to
> someone who leaves the team **is valid for a year** and the only way to kill it is *"Log out of all devices"*, which
> brings everyone down.

[R7 §3](07-feature-catalogue-and-schedule.md) classifies F-4 as mandatory: *"it is what lets
someone leave the team without bringing down the others"*. So test B does not simplify the design — it
**makes explicit a trade-off** that was hidden:

| | Distribute `setup-token` | Distribute subscription badge |
|---|---|---|
| F-1 · single renewal owner | ✅ unnecessary | ⚠️ necessary |
| F-2 · distributed lock | ✅ unnecessary | ⚠️ necessary (only for leader failover) |
| **F-4 · revoke one person** | ❌ **impossible** | ✅ stop delivering; their badge dies in ≤8 h |
| Read quota on the client | ❌ 403 | ✅ |

**Recommendation: subscription badge as the main path, `setup-token` as an escape hatch** — for CI,
for a machine that cannot reach the mesh, and as a contingency plan if the coordinator is
unavailable for longer than a badge's life.

The cost of that choice (F-1 and F-2) is exactly what election by **lease + epoch with fencing**
solves, because the destructive operation — renewing a single-use refresh token — gets a single owner
by construction, and a write with a stale epoch is rejected.

---

## 4. Test C — the fundamental one, and it passed clean

### 4.1 Design

Two `CLAUDE_CONFIG_DIR`s with distinct `machineID`s (the 256-bit identifier that
[R2 §1.4](02-in-depth-dossier.md) describes travelling with `account_uuid` and `organization_uuid`), on the
same host. Four stages, each only interpretable if the previous one passed, and the whole set repeated for
the **two credential forms**.

### 4.2 Result — 22 shots, zero failures

| Stage | `oat` (1-year token) | `sub` (badge in the file, no `refreshToken`) |
|---|---|---|
| C0 · single origin | ✅ | ✅ |
| C1 · sequential | ✅ ✅ | ✅ ✅ |
| **C2 · simultaneous** | ✅ ✅ | ✅ ✅ |
| C3 · alternating ×3 | ✅ ×6 | ✅ ×6 |

The simultaneity of C2 is **measured, not assumed**: the start and end timestamps overlap by
**3.22 s** (oat) and **5.21 s** (sub). They are not two requests in a fast queue.

### 4.3 What this does not cover

Recorded so the conclusion is not read as broader than it is:

- **Same host, same IP.** Two device IDs from one network origin. The network history — which is the axis
  of the bans in [R13 §1](13-community-findings.md) — remains unmeasured, and **cannot be measured
  here without incurring the very risk we want to assess**.
- **Eleven shots per form**, over minutes. It is not a long-duration proof.
- **Account with headroom** (7% weekly). No 429 appeared, but none was expected.

---

## 5. Incidental findings

| Finding | Consequence |
|---|---|
| **`/api/oauth/usage` returned 429** after ~12 reads in a few minutes | **R-41** (measured polling policy, ~28–30 req/h, AIMD, jitter) confirmed as mandatory, not a refinement. The apparatus had to back off the endpoint mid-session |
| `extra_usage.is_enabled=false`, `spend.enabled=false`, `can_purchase_credits=false` | **there is no other billing track on this account** — an accepted request can only have come out of the subscription. Answers the billing question of tests A and B by elimination, without needing a fine-grained counter |
| `claude setup-token` writes the prompt to `/dev/tty`, not to stdout | automating it requires a PTY (`script -qfec`); redirecting stdout returns an empty file with the process alive, listening for the callback |
| The 403 response **names the missing scope** | gives a cheap sensor to distinguish "token without scope" from "invalid token" — useful for the R-85 diagnosis |

---

## 6. Effect on the catalogue and the schedule

| Item | Before ([R14 §9](14-claude-code-native-surfaces.md)) | After |
|---|---|---|
| **R-10/R-11/R-12** | "possibly unnecessary if `apiKeyHelper` serves" | ❌ **necessary** — the door does not serve, and the environment one does not cover the editor |
| **F-1 · single owner** | "possibly unnecessary" | ⚠️ **necessary** on the main path, because of F-4 |
| **F-2 · distributed lock** | "possibly unnecessary" | ⚠️ **necessary**, but reduced: it only protects leader failover |
| **F-4 · revoke one person** | mandatory, no known obstacle | ⚠️ **it is what decides the architecture** — see §3.4 |
| **Keyring** | viable in theory (R9), no two-origin test | ✅ **viable, measured** |
| **R-41 · measured polling** | phase 2 | ✅ confirmed mandatory, with a 429 observed |
| Delivery by environment variable | not catalogued | ➕ **new feature** — simple mode for CLI/CI, with no file writing |

**No phase leaves the schedule.** Phase 0 survives whole; phase 3 gains a more
precise justification (F-4, not F-1) and a defined mechanism (lease + epoch with fencing).

---

## 7. Safety of the experiment itself

| | |
|---|---|
| Real credential | **never written**. Every case in a disposable `CLAUDE_CONFIG_DIR`, destroyed with `shred` |
| Real access token | **read** — it is the object of study. Access tokens do not rotate, so reading does not consume |
| `mcpOAuth` invariant | checked 3 times: before, after test B and at the end. **Identical in all three** |
| Backup | `~/.claude/.credentials.json.bak-abc-20260807T133602Z` |
| Rotation timer | **stopped during the tests** (to avoid a swap and an idle-account renewal in the middle of the measurements), **re-enabled and confirmed scheduled** at the end |
| Checks | `shellcheck` clean on both scripts |

### 7.1 ⚠️ Incident: the one-year token leaked into the transcript

`setup-token` was run under `script -qfec` to get a PTY. The PTY capture was written to a
`0600` file **and also returned to the agent as the task output** — which put the token, in plain
text, into the session transcript in `~/.claude/projects/**/*.jsonl`.

| | |
|---|---|
| Exposure | local, on the same machine that already keeps the credential in plain text |
| Aggravating factor | **valid for a year** and **has no revocation UI** |
| Real vector | the transcript is the thing that gets pasted into an issue |

**Treat the grant as burned.** The available mitigation is *"Log out of all devices"* in
`claude.ai/settings/account`, which revokes everything and requires `/login` on both accounts — recoverable, but at a
cost. See the open decision in the [index](README.md).

**Lesson for the apparatus:** capture the PTY to a file **and** read the file with an extractor, never let the
process output reach the caller whole. Anti-pattern 10 of
[R6](06-handoff-and-project-brief.md) was about proxy config; it applies equally to terminal capture.

### 7.2 An extraction defect, and why it appears here

The first token extraction joined the whole screen before matching the pattern, and the expression ran on for
22 characters of neighbouring text: 130 instead of 108. The API answered `token_invalid`, which **would have been
read as "test B failed"** had the format not been checked against the known length.

Recorded in the same vein as the three defects of [R9 §5](09-credential-without-refresh-token-experiment.md):
an apparatus error that produces a wrong answer that looks right. The fix was to delimit the
region before matching, and **validate the length before use**.
