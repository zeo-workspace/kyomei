# Long-lived token as a badge — probe of 2026-12-06

ROADMAP 3.13 keeps `claude setup-token` as an "escape hatch": a one-year OAuth token the
documentation says to use through `CLAUDE_CODE_OAUTH_TOKEN`. Through the environment a running
session cannot change account, so every switch would be a restart — the opposite of what the
in-place swap gives ([mid-turn probe](../midturn-swap-probe/README.md)). The question this
probe answers: **does Claude Code accept that token written as a badge in
`.credentials.json`**, the way kyomei delivers an account?

Run by hand, not by a script: the token was minted by the operator for the probe and deleted
with the scratch directory afterwards. Claude Code `2.1.332` (the binary
`claude-agent-acp-plus` 0.42.0 ships), kyomei `0.6.0`, `--model haiku`, scratch
`CLAUDE_CONFIG_DIR`s on tmpfs. Requests were read through
`../midturn-swap-probe/token-hash-proxy.mjs`, which records the SHA-256 prefix of each bearer
token, never the token.

The badge written, with the three token variables blank in the session's environment:

```json
{"claudeAiOauth": {"accessToken": "<the token>", "expiresAt": <now + 360 days, ms>,
                   "scopes": ["user:inference"], "subscriptionType": "max"}}
```

| Step | Result |
|---|---|
| E1 — the documented way, `CLAUDE_CODE_OAUTH_TOKEN` | turn answered |
| E2 — the token as a badge, no token in the environment | turn answered; the model request carried the token's hash; Claude Code did not rewrite the file |
| E3 — one running session: kyomei badge (account 2), then the long-lived badge renamed into place, then `kyomei deliver 2` again | three turns answered; the three model requests carried account 2's token, the long-lived token, account 2's token, in that order; nothing restarted |
| E4 — `GET /api/oauth/profile` with the token | 403 `permission_error`: "OAuth token does not meet scope requirement any_of(user:profile, user:office)" |
| E4 — `GET /api/oauth/usage` with the token | 429 `rate_limit_error`, twice, 20 s apart: **not answered**. The 2026-08 measurement (`docs/briefing/15-the-three-doors-measured.md` §3) had 403 here |

**A long-lived token can be delivered as a badge and swapped in place, both ways.** It needs
no refresh token and no renewal, so it has no revocation-on-renewal window. What it does not
give:

- **its identity**: the profile endpoint refuses it, so kyomei cannot ask whose token it is.
  It has to be bound to an account by the operator when it is added;
- **its own usage reading**: not established here. If the usage endpoint refuses it as it did
  in August, such an account's quota is only known when the vault also holds that account's
  normal login, or from a refused turn;
- **its real expiry**: nothing in the token or in a response says it; `expiresAt` in the badge
  is kyomei's own bookkeeping from the day it was added.

`claude setup-token` itself says the token can be revoked at
`https://claude.ai/settings/claude-code`, which corrects the note that a grant could only be
ended by logging every device out.
