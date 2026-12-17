# research/ — raw material from the 2026-08-04 session

Rescued from the ephemeral scratchpad (`c4edfc9e-…`, 1.7 GB) before it expired.
Only what is **not cheaply reproducible** was kept here; clones and builds were discarded
because a `git clone` brings them back.

The conclusions distilled from this material are in [`../`](../) — start there.
This directory is the source evidence, not the reading.

## Structure

| Directory | What it is | Version it? |
|---|---|---|
| `upstream/` | READMEs, docs and source excerpts of the projects analysed, plus issues/comments collected from GitHub | **No** — third-party work, assorted licences (AGPL-3.0 for CliGate, among others). Already in `.gitignore`. |
| `evidence/` | Output of the tests run on this machine + the visual matrix | Yes |
| `configs-redacted/` | Configs of the proxies tested, with secrets removed | Yes |

## About `configs-redacted/`

`teamclaude.json` and `tc-affinity.json` contained, in clear text, the OAuth
access token + refresh token pair of both accounts. The values were replaced with
`<prefixo>…REDACTED…(N chars)`, preserving prefix and length — which documents the
credential's **format** without exposing the secret.

The originals stayed in the scratchpad and disappear with it. **Do not copy them again.**

> The tokens redacted here came from extra OAuth grants minted on 2026-08-04 to
> test teamclaude. They remain valid until revoked or rotated — one more
> reason never to version the original.

## Why `upstream/` is not versioned

They are READMEs and code from ten third-party projects, with different licences and no
attribution in the copied file. They serve as a local reference during development;
redistributing them in a repository of our own would be something else. If the material is lost,
the source repositories are listed in
[`../01-initial-comparison.md`](../01-initial-comparison.md).

## Collection that is costly to redo

`upstream/all.txt`, `all_bodies.txt` and `all_comments.txt` are issues and comments
downloaded from the GitHub API (~630 KB). Redoing it costs rate-limit quota — that was the main
reason for rescuing them.
