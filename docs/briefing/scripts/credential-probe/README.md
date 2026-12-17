# credential-probe — does Claude Code accept a badge without a document?

Answers the question that [section 6 of report 8](../../08-credential-anatomy-and-architectures.md)
left open: can a `.credentials.json` contain **only an access token**, with no **refresh token**, and
still work?

The question decides the team architecture. The **keyring** design only exists if the answer is yes: the
server keeps all the refresh tokens and hands out only short-lived access tokens, so that no machine can
burn a single-use refresh token that another machine also holds.

**Answer, measured on 2026-08-06, Claude Code 2.1.223: yes — and the field must be absent, not false.**

## Results

| # | `refreshToken` | access token | API replied | requests | credential afterwards | outcome |
|---|---|---|---|---|---|---|
| 01 | absent | valid, +30 d | 400 | 2 | intact | ✅ proceeds |
| 02a–d | absent | +60/+15/+5/+1 min | 400 | 2 | intact | ✅ proceeds, no margin effect |
| 03 | absent | expired | 400 | 2 | intact | ✅ proceeds anyway |
| 04 | absent | valid | **401** | 2 | intact | ✅ reports an auth failure, no damage |
| 05 | **sentinel (invalid)** | expired | 400 | **0** | **erased** | ❌ see below |
| 06 | present | valid, +30 d | 400 | 2 | intact | control |
| 07 | present | valid, +30 d | 400 | 2 | intact | control, proxy offline |

Every request of every surviving case carried **the seeded access token** — verified by equality, not by
a presence flag. Nothing was renewed behind our backs.

### The three hypotheses report 8 raised

* **Fail silently and carry on with the valid badge** — ✅ that is what happens. No login request, no
  corruption, no proactive renewal attempt at all.
* **Ask for login** — did not occur. `-p` mode does not render a prompt, but neither the exit path nor
  the message looked like one.
* **Corrupt the file** — only in case 05, and only with a **fake** refresh token. See below.

### Case 05 — a broken document is worse than an absent one

With an invalid `refreshToken` present and an expired access token, Claude Code refuses to send the
request and rewrites the credential, zeroing three fields:

```
accessToken        33 characters  ->  0
expiresAt        <timestamp>      ->  0
refreshToken       34 characters  ->  0
scopes, subscriptionType, refreshTokenExpiresAt   unchanged
```

Output: `Failed to authenticate: OAuth session expired and could not be refreshed`.

**Design rule that follows from this: the keyring's local agent must omit `refreshToken` entirely.
Never write a placeholder value.** A placeholder value makes Claude Code erase precisely the badge that
has just been delivered.

### Incidental findings

* The renewal attempt dials **`platform.claude.com:443`**, observed as a `CONNECT` target. That
  confirms by observation what [report 1](../../01-initial-comparison.md) only had from the
  documentation.
* Every run — including the two controls — opens exactly one connection to `api.anthropic.com:443`,
  regardless of the credential's state. Case 07 repeats the control with the proxy refusing every
  CONNECT and reaches an identical outcome, which is what allows that connection to be subtracted as
  inert background traffic instead of being read as a renewal attempt.
* Errors go to **stdout**, not stderr. `stderr` stayed empty across the ten runs.

## Why it is safe

* The credential is **fake**, in a disposable `CLAUDE_CONFIG_DIR`. The real one is never read.
* `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `CLAUDE_CODE_OAUTH_TOKEN` are explicitly removed on
  every run. Any one of them set would make Claude Code skip OAuth altogether and turn the run into a
  silent false positive.
* `probe_api.py` compares the authorization header with the seeded fake and records only the boolean.
  Header values are never stored or printed.
* `probe_connect.py` records only the `CONNECT` target host. It never terminates TLS, and drains the
  request headers without reading them.
* The credential is compared by **list of keys and length of the values**, never by a hash of the
  content — a renewed token is health, a missing key is damage.
* Only case 05 reaches the network, by design: it needs a real `invalid_grant`. One request, with a
  token that was never valid.

## How to run

```bash
./run_probe.sh [output_directory]          # the ten cases, ~3 min
PROBE_ONLY=05-sentinel ./run_probe.sh      # a single case, to iterate
```

Each case writes `<name>.api.ndjson`, `<name>.connect.ndjson`, `<name>.stdout`, `<name>.stderr`, and a
line in `summary.ndjson`.

## Long session — `long_session_probe.sh`

`run_probe.sh` drives `claude -p`, which lives for seconds. `long_session_probe.sh` keeps interactive
sessions alive for hours under a pty and watches what the client does on its own. Full result in
[R11](../../11-long-session-and-renewal-margin.md); in one line:

**There is no background renewal timer.** The trigger is event-driven — startup and request — and the
margin is **5 minutes** of the badge's remaining life.

```bash
DURATION=7200 EXPIRES_IN=3600 ./long_session_probe.sh          # 2 h idle session
DURATION=1200 EXPIRES_IN=900 PROMPT_AT=1020 ./long_session_probe.sh  # type after expiry
PROBE_ONLY=margin ./run_probe.sh                               # margin sweep
```

## What this does not cover

* **The interactive login prompt.** Headless mode does not render one; its absence here is evidence, not
  proof.
* **Sessions lasting days.** 2 h 15 min were measured. Nothing points to a timer with a longer period,
  but nothing rules it out.
* **Server-side acceptance.** The probe never validates a real token against Anthropic. It shows that
  the client is willing to send an expired badge — the server still refuses it, so the keyring's agent
  must keep the badge fresh for a functional reason, not because the client imposes it.

## Relationship with the sibling apparatus

[`../tool-search-test/`](../tool-search-test/) is frozen: its `capture_proxy.py` always replies 400,
because it is the artefact behind Test 10 and the result must remain reproducible. This directory has
its own capture server precisely so as not to disturb that constraint — 400 is not a renewal trigger,
401 is, and case 04 could not exist otherwise.
