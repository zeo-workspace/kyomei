# Security policy

kyomei keeps Claude Code refresh tokens and hands out access tokens. A flaw in it can leak a
credential or destroy a login, so reports are welcome and handled privately.

## Reporting a vulnerability

Use GitHub's **private vulnerability reporting** on the repository (Security tab →
*Report a vulnerability*). Please do not open a public issue for a security report. Include
the version (`kyomei version`), a reproduction and the impact. Expect an acknowledgement
within a few days.

## Supported versions

Pre-alpha: only the latest commit on `main` is supported.

## What kyomei guards, and what it does not

It guards the **refresh token**: it stays in the vault (AES-256-GCM, its key in a 0600 file
under `$XDG_CONFIG_HOME`, apart from the vault under `$XDG_DATA_HOME`) and never leaves it. A
configuration directory receives a *badge* -- the access token with no `refreshToken` key --
so whatever reads that directory, a sandboxed agent included, can use the account until the
token expires and cannot renew it, keep it longer, or burn the single-use refresh token. No
token, e-mail or response body reaches a log line, an error message or `--json` output; the
logger redacts token-shaped values as a second line of defence. Writes are atomic, refuse
symlinked targets, and take Claude Code's own three locks.

It does **not** guard against a process running as the same user: such a process can read
the key file and decrypt the vault. Keeping the key in the Secret Service is a planned step.
Nor does it make an access token less powerful: a leaked badge is a usable credential for the
rest of its life (about eight hours).

## Supply chain

Go standard library only: `go.mod` has no requirements. `make check` runs `go vet`,
`staticcheck`, `go test -race`, `gitleaks` and `opengrep`; the pre-push hook runs it. There
is no CI yet, so those results are the maintainer's local runs.
