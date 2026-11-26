# kyōmei

**共鳴 — "resonance".** A credential keyring for Claude Code: one machine holds the refresh tokens and
hands out short-lived access tokens, so several people can share a subscription without destroying it.

The technical identifier is `kyomei`, without the macron, everywhere a machine reads it — a Go module
path is ASCII.

## Why it has to exist

Anthropic's refresh token is **single-use**: renewing consumes the current one and issues another. Two
copies of the same credential therefore kill each other, not through a rare race but through the
protocol working as designed —

```
t0   Ana and Bruno both hold refresh token R1
t1   Ana renews    → Ana holds R2 (live), Bruno still holds R1 (dead)
t2   Bruno renews  → R1 was already consumed → invalid_grant, the account drops
```

A file lock defends two processes on one filesystem and exactly nothing between machines. The way out
is the asymmetry: only the *refresh* token rotates. The *access* token does not, and lives 5–8 h. So
the coordinator keeps what rotates and never ships it, and clients receive only what cannot destroy
anything. That split is the **keyring**, as opposed to the **doorman** (a relay, where all traffic
passes through the server).

The full reasoning is in [`docs/overview/`](docs/overview/), backed by fifteen measurement reports in
[`docs/briefing/`](docs/briefing/). Both are in Portuguese, deliberately;
[`ROADMAP.md`](docs/overview/ROADMAP.md) is the one English document there, because it is read next to
the code.

## Status

**Pre-alpha. Nothing is user-facing yet, and the three binaries do nothing but print their version.**

| Stage | What it delivered | State |
|---|---|---|
| B · Bootstrap | Go module, package skeleton, architectural boundary test, local quality gate, pre-push hook, synthetic fixtures, redaction-in-the-logger observability | ✅ Done |
| 0.1 | The credential invariance comparator and the hundred-switch harness — the instrument every later Stage 0 delivery is judged by | ✅ Done |
| 0.2 onward | Atomic write, key-wise merge, lock ordering, the vault, the real switch, the CLI | — |

[`docs/overview/ROADMAP.md`](docs/overview/ROADMAP.md) carries the full sequence, its dependencies,
and the gate that closes each stage.

## Build

Go 1.26, standard library only — there are currently zero external dependencies.

```sh
CGO_ENABLED=0 go build ./cmd/...      # kyomei, kyomeid, kyomei-hook
```

`CGO_ENABLED=0` is what keeps cross-compilation to four targets trivial, and it is what ships.

## Verify

```sh
make check      # go build · go vet · staticcheck · go test -race · gitleaks · opengrep
make hooks      # once per clone: activate the pre-push gate
```

`make check` is the definition of done for this project: local execution is the evidence, and every
stage reports its own failure by name. `make hooks` exists because git versions only half of a hook —
the file is committed, the `core.hooksPath` setting that makes git run it is not, so a fresh clone
receives the hook and silently does not run it.

`go test -race` needs cgo, which is why the gate sets `CGO_ENABLED` per stage rather than globally.

**`staticcheck`, `gitleaks` and `opengrep` must be on `PATH`.** A missing one fails the gate by name
with its installation command, rather than skipping quietly.

## Layout

```
cmd/          the three binaries: kyomei (CLI), kyomeid (daemon), kyomei-hook
internal/     ten packages, one responsibility each — see docs/overview/04-estrutura.md
testdata/     synthetic credential templates; never a real token, not even an expired one
scripts/      check.sh, the gate itself
.githooks/    pre-push, which runs it
```

The boundaries between those packages are enforced by `architecture_test.go`, not by this paragraph:
`internal/credential` may not reach anything network-shaped, the token endpoint may appear only in
`internal/refresh`, `runtime` only in `internal/platform`, and nothing under `internal/` writes to
stdout. Boundaries stated in a document erode; boundaries with a red test do not.

## Contributing

Everything written in this repository is in English — code, comments, identifiers, error messages,
commit messages. `docs/overview/` and `docs/briefing/` are the deliberate, pre-existing exception.

Run `make check` before pushing. It runs anyway via the pre-push hook, once `make hooks` has been run.

## License

Apache-2.0 — see [`LICENSE`](LICENSE).
