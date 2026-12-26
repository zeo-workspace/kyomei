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

## Checking a download

A signed release carries `kyomei-X.Y.Z-SHA256SUMS`, which lists its files, and that list's signature,
`kyomei-X.Y.Z-SHA256SUMS.sig`. Download both next to the files you want, in a directory of their own, and run
this from a checkout of the repository. It needs `bash`, `openssl` and `sha256sum`:

```sh
./scripts/verify-release.sh ~/Downloads/kyomei X.Y.Z
```

It prints the files that passed, and names the listed ones you did not download. A changed byte, a missing
manifest or signature, another key, or a file of that version the list does not name is a refusal and a
non-zero exit: do not install after one. Releases are signed from 0.13.0 on. 0.12.0 and earlier are not,
and are refused.

**The key has to come from somewhere other than the download.** It is `packaging/release-key.pub`, and a
copy fetched from this repository at the same moment as the release proves only that the two agree: whoever
took the repository over would have changed both. Compare the fingerprint the script prints with one you got
by another road, or keep the checkout you trusted first and use its key for every later release. A key that
changed with no notice in an earlier signed release is a reason to stop and ask.

The same check by hand, with a copy of the key you kept:

```sh
openssl pkey -pubin -in release-key.pub -outform DER | sha256sum      # the fingerprint
openssl dgst -sha256 -verify release-key.pub -signature kyomei-X.Y.Z-SHA256SUMS.sig kyomei-X.Y.Z-SHA256SUMS
sha256sum --check --strict --ignore-missing kyomei-X.Y.Z-SHA256SUMS
```

## Supply chain

Four modules beside Go's standard library: `golang.org/x/crypto`, `x/sys`, `x/term` and
`github.com/godbus/dbus`, pinned by `go.sum`. `make check` runs `go vet`,
`staticcheck`, `go test -race`, `gitleaks` and `opengrep`; the pre-push hook runs it. There
is no CI yet, so those results are the maintainer's local runs.
