# Report 11 — Long session: there is no timer, and the margin is 5 minutes

> **Date:** 2026-08-07 · Claude Code 2.1.223 · Closes the gap declared in
> [R9 §6](09-credential-without-refresh-token-experiment.md): "long sessions not covered".
> **Apparatus:** [`scripts/credential-probe/long_session_probe.sh`](scripts/credential-probe/) ·
> raw evidence in `idle-session-2h`, `margin-sweep` and `request-after-expiry` (`.2026-08-07.ndjson`).

---

## 1. The three questions and the three answers

| Question | Answer |
|---|---|
| Is there a background timer that renews on its own in an open session? | **No.** 2 h 15 min of live session, badge expired midway, zero events |
| With how much life left does Claude Code decide to renew? | **Less than 5 min** triggers it; 6 min or more, it does not |
| In an already open session whose badge has died, does the next message trigger a renewal? | **Yes** — the trigger is event-driven, not clock-driven |

Together they say that Claude Code renews at two moments — **when opening the session** and **when making a
request** — and at no other.

## 2. Test 1 — the 2 h 15 min idle session

Two interactive sessions under a pty, each with its own capturer and proxy, with the badge expiring at
t=60 min and 75 minutes of observation after that.

| | `refreshToken` | live session | requests | credential | `platform.claude.com` |
|---|---|---|---|---|---|
| A | absent | 271/271 | 2 | **intact**, `mtime` never changed | never |
| B | sentinel | 271/271 | 2 | **intact** | never |

**Variant B is what makes this conclusive.** It *has* a refresh token; if there were a background timer,
it would have fired, failed and erased the credential — the damage of [R9 §3](09-credential-without-refresh-token-experiment.md).
Nothing happened. The expiry went unnoticed by both.

## 3. Test 2 — the margin, by sweep

Nine startup runs with a sentinel refresh token, varying the badge's remaining life. Since a
failed renewal erases the credential, **the point where the erasure appears is the margin**.

```
30 min  15 min  10 min   9 min   8 min   7 min   6 min │  5 min   2 min
  ✓       ✓       ✓       ✓       ✓       ✓       ✓    │    ✗       ✗
       uses the badge as it is · 2 requests             │ renews → erases · 0 requests
```

**The margin is between 5 and 6 minutes**, almost certainly exactly 5. The field corroborates it:
[R3 §1](03-feature-matrix.md) records teamclaude and CliGate renewing "5 min before expiring" —
both copied the client's constant.

None of the 13 tools in the survey publishes that number.

## 4. Test 3 — typing after expiry

A badge with 15 min of life at startup (outside the margin, so nothing fires on opening), expiring at
t=15 min, with the first message typed at t=17 min — **two minutes after it died**.

| | when crossing the expiry, idle | at the first message afterwards |
|---|---|---|
| A · without `refreshToken` | nothing | **sends with the expired badge**, credential intact |
| B · sentinel | nothing | **tries to renew → erases → the request never goes out** |

Variant A is the behaviour the keyring wants: the worst case is a request refused by the server,
not a destroyed credential.

## 5. What this changes for the keyring

1. **There is no race against any clock.** The local agent does not need to get ahead of a timer, because
   there is no timer. It only needs the badge to be good at the moments when the client acts.
2. **Deliver a badge with more than 5 minutes of life.** Since the access token is valid for 5–8 h, the slack is huge —
   but a badge delivered with less than that is actively dangerous.
3. **With the field absent, an expired badge causes no damage.** It is sent and refused with a 401. That
   makes the design fault-tolerant: if the agent is late, the cost is one lost request.
4. **R9's rule comes out reinforced.** All the damage observed in the three tests, without exception, came from a
   `refreshToken` that was present and invalid. None came from the field's absence.

## 6. Incidental finding

`downloads.claude.ai:443` received connections in **every** run, despite
`DISABLE_AUTOUPDATER=1` **and** `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. It does not affect these tests, but it
contradicts what the two variables promise — and it is relevant to **F-6** of
[R7 §3](07-feature-catalogue-and-schedule.md), which deals with making the client version uniform across the
team's machines.

## 7. Rigour: three defects fixed

| Defect | How it showed up | Fix |
|---|---|---|
| The log's clock was zeroed **after** the prompt, not at session launch | with `PROMPT_AT=1020`, the first 17 min vanished from the log | `elapsed_s` now counts from launch; the prompt is sent from inside the loop |
| My transition key in the analysis **excluded** `api_requests` | it made it look as if no request had occurred in 2 h | key fixed; the data was always in the log |
| `credential_rewritten` by `mtime` gave a **false negative** | case 08e: erased, but written within the same second | the length of the values caught what `mtime` did not — that is why it exists |

The third is the most instructive: it confirms, now by accident, the decision of
[R9 §3](09-credential-without-refresh-token-experiment.md) to check the **shape of the values**, not just the
list of keys nor the timestamp.

## 8. What remains uncovered

- **Acceptance on the server.** No test validated a real token against Anthropic; the capturer is local.
- **Sessions lasting days.** 2 h 15 min were measured. Nothing indicates a timer with a longer period, but nothing rules it out.
- **Renewal of the `mcpOAuth` tokens**, which is a mechanism separate from `claudeAiOauth` and was not touched here.
