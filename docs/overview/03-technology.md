# 3 · Technology

## 1. Go, and why

A decision derived from the 98 catalogued features, not from taste
([R10](../briefing/10-language-decision.md)). Seven of the eleven feature groups tie between Go and
Rust; the decision lives in four, and **Go's advantages fall in phases 1 to 4 — the critical path**,
while Rust's big advantage (exhaustive state machine) falls in phase 6, "no deadline".

The three arguments that survived review:

| Argument | Weight |
|---|---|
| **Distributing a binary** to N heterogeneous machines: `GOOS=windows GOARCH=arm64 go build` from any host, with no cross toolchain | decisive |
| **Pure-Go SQLite** (`modernc.org/sqlite`) — it is what makes the cross-compile above possible without cgo | decisive |
| **Ebuild**: `go-module.eclass` asks for a dependency tarball; `cargo.eclass` asks for `CRATES=` with the whole transitive tree, regenerated on every bump | recurring, and the overlay is maintained on this machine |

**Debt accepted:** the zoo of rotation strategies in Go is *stringly-typed*. Cheap mitigation — a single
table of strategies with an **exhaustiveness test**, so that adding a strategy without handling it at
every point fails in CI, and not in production.

## 2. Language rules

The global Go rules apply, plus three specific to this project:

- Handle **every** error; wrap it with `%w` and the identifier that reproduces the case. `go vet` and
  `staticcheck` before closing any task.
- `context.Context` with a timeout on **all** network I/O. A hung renewal holds the account's
  lock.
- Shared state under a mutex; tests with `-race`, always.
- Structured logs with `log/slog`. **A library returns errors, it does not log** — only `main` and handlers log.
- `cgo` **off** (`CGO_ENABLED=0`). It is what keeps the cross-compile trivial and the binary static.

## 3. The renewal pattern — the detail that decides everything

The mechanism that stops two renewals from burning the same refresh token. Getting this wrong **kills the
account**, so it is written out in full.

### 3.1 Why `singleflight` is not enough

`golang.org/x/sync/singleflight` collapses calls that **overlap in time**. That is what teamclaude
implements — and it still fails: the 401s of in-flight requests arrive **staggered**, after the leader
has already cleared the promise, and each straggler forces its own renewal.
**N stale 401s → N rotations.** `singleflight` has `Forget()`, it **does not have compare-and-swap**.
([R13 §4](../briefing/13-community-findings.md))

### 3.2 The correct pattern

```
per account:
  1. snapshot := current_token            ← BEFORE locking
  2. acquire the account mutex
  3. if current_token != snapshot:        ← COMPARE-AND-SWAP
        release the lock and RETURN the new token   (does not call Anthropic)
  4. if in cooldown: release and return a soft error
  5. renew upstream
  6. enqueue the persistence on the SERIALISED QUEUE (do not write here)
  7. arm a short self-expiring cooldown
  8. release the mutex
```

Step 3 is what `singleflight` does not do: the follower **sees the leader's result and skips the whole
call**. Step 6 is the second finding: coalescing the renewal is not enough — the *write* of the result
needs its own serialisation (teamclaude PR #96).

### 3.3 Never forget

Renewing **rotates** the account's refresh token. So the profile stored in the vault must be
**rewritten** at the end of the renewal, or the vault ends up holding an already-dead token. The same
applies to the renewal of idle accounts.

## 4. Dependencies

General rule: justify why the standard library is not enough before adding anything.

| Need | Choice | Note |
|---|---|---|
| SQLite | `modernc.org/sqlite` | **Pure Go.** Do not swap it for `mattn/go-sqlite3`: it brings cgo and kills the cross-compile |
| TUI | `bubbletea` + `lipgloss` | phase 5 |
| CLI | `cobra` or the stdlib's `flag` | prefer the stdlib while it fits |
| HTTP | `net/http` | there is no reason for an external client |
| File lock | `github.com/gofrs/flock` | must work on Windows; see [Invariants §3](05-invariants.md) |
| Log | `log/slog` | with redaction **at the logger**, never at the call site |
| Traces | `go.opentelemetry.io/otel` | propagate through `context.Context` |
| Desktop | **Wails** | phase 5, last. Avoids Rust, which Tauri would require |

**Supply-chain hygiene:** avoid a version published less than 7 days ago · lockfile committed ·
`go mod verify` · no GitHub Action by mutable tag, always by SHA.

## 5. Build and distribution

```
CGO_ENABLED=0 GOOS={linux,windows} GOARCH={amd64,arm64} go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION"
```

Four targets. ARM64 stops being a refinement when someone on the team uses another architecture.

**Integrity — fail closed.** The reference is what Anthropic does: a manifest with the SHA-256 of every
binary, **signed with GPG**, plus Authenticode on the `.exe`. We do the same, with `cosign` or
`minisign`.

> Verification **refuses** when the signature is missing or does not match. The reminder is caam's
> issue #59: the verification existed and **failed open**, which is the same as not existing.

**Gentoo packaging:** category `app-misc/` or `dev-util/`, `go-module.eclass`, vendored dependencies
(no need for `RESTRICT="network-sandbox"`). USE flags for the optional surfaces:
`tui`, `mcp`, `daemon`, `gui`. Use the `bentoo-dev` agents (`ebuild-creator`, `qa-checker`).

## 6. Windows — what is different

**Native** Windows 11, not WSL2 ([R14 §6](../briefing/14-claude-code-native-surfaces.md)).
The credential is the same JSON file in the same format; no DPAPI or Credential Manager is involved.

| Point | Care |
|---|---|
| Path | `%USERPROFILE%\.claude\.credentials.json` — and `.claude.json` sits **in the home**, outside `.claude\` |
| Permission | inherits the profile's ACL; **it is not equivalent to `0600`**. Restrict it explicitly |
| Junctions and directory symlinks | treating them as an ordinary directory **destroys the target**. It happened to Claude Code itself (2.1.218) and to claude-swap (PR #159) |
| Paths with `\u` | `C:\Users\unicorn` has already turned into CJK through an escaping bug (2.1.224). Never build a path by string concatenation |
| Process liveness | `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `CloseHandle`, not a PowerShell spawn |
| Spurious `HOME` in the environment | has already caused an authentication bug (2.1.221). Resolve the home through the API, not the variable |
| Policy for N machines | registry: `HKLM\SOFTWARE\Policies\ClaudeCode`, value `Settings` with JSON |

> ⚠️ **not measured — the three locks of [I-3](05-invariants.md) on Windows.** The invariant says to
> follow the order Claude Code uses, and that order was observed on Linux. That the client uses **the
> same three files, in the same order, with the same semantics** on Windows is an assumption, not a
> measurement — and lock semantics differ between the systems (on Windows the lock is mandatory, not
> advisory). Cost of getting it wrong: deadlock or a corrupted credential with a live session. Measure
> before the first Windows delivery.

## 7. Observability

Without this, distributed coordination is undebuggable.

- **One JSON event per line.** A log a human can grep but a machine cannot parse is half a log.
- **Log at the boundaries:** process entry and exit, every external call, every error. Inside a
  function, propagate.
- **Never log a secret**, not even at debug. Redaction at the logger. A copy for documentation is
  redacted preserving prefix and length: `sk-ant-ort01…REDACTED…(108 chars)` — it teaches the format
  without exposing it.
- **Levels with meaning:** ERROR = a human must act · WARN = degraded and recovered ·
  INFO = business event · DEBUG = off in production.
- **The daemon exposes** health and readiness, and allows raising the log level without a redeploy.
- Events that **must** exist: `switch`, `renew`, `renew-skipped-cas`,
  **`renew-skipped-cooldown`**, `quarantine`, `coordinator-start`, `epoch-bump`,
  `stale-epoch-rejected`, **`startup-guard-blocked`**, `badge-issued`, `badge-denied`,
  **`vault-backup`**, **`vault-restore-drill`**, `poll`, `poll-throttled`.

> **Removed:** `lease-acquired` and `lease-lost`: there is no lease any more
> ([Architecture §4.1](02-architecture.md)). **Added:** the three that the fixed coordinator made
> observable — `startup-guard-blocked` is a zombie that refused to take over, and the two `vault-*` ones
> are what makes the backup of [I-19](05-invariants.md) auditable instead of promised.

> **Why `renew-skipped-cooldown` is separate from `-cas`.** They are steps 3 and 4 of §3.2, and the
> done criterion of [Phase 1](07-roadmap.md) counts one of them: *"20 concurrent renewals → 1
> rotation, 19 with `renew-skipped-cas`"*. If the stragglers leave through the **cooldown** and the two
> branches share the same event, the test cannot tell "the CAS worked" from "the CAS was never
> exercised". One event per branch, always.

## 8. Tests — local, and with evidence

The global rule applies: **local is the default, and the local result IS the proof that the work is
done.** Nothing is reported as done without pasted execution output.

| Level | What it covers |
|---|---|
| Unit | credential merge, lock order, renewal CAS, state machine |
| Integration | 100 swaps in a loop **with a Claude Code session open** — the phase 0 criterion |
| Distributed | 3 nodes in containers, killing the coordinator midway; check epoch and fencing |
| End to end | 3 real machines, one week, counting `invalid_grant` |

The existing apparatus is reusable and is already in the repository:
[`credential-probe/`](../briefing/scripts/credential-probe/) (a local captor that answers 400 or 401,
without talking to Anthropic) and [`auth-doors-probe/`](../briefing/scripts/auth-doors-probe/).

**Before any push:** `go vet` · `staticcheck` · `go test -race` · `gitleaks` · `opengrep` ·
`trivy` on the image, if there is one. If there is a CI workflow, reproduce it with `act` first —
mirroring the runner's **environment** (clean checkout, no `node_modules`, no local `.env`), not just the
command.
