# Report 10 — Go or Rust, derived from the 98 features

> **Date:** 2026-08-06 · Closes decision 1 of [section 6 of R7](07-feature-catalogue-and-schedule.md),
> which blocks phase 0. It derives from the catalogue in [R7 §2](07-feature-catalogue-and-schedule.md) and from the
> languages surveyed in [R3 §4](03-feature-matrix.md).
> **Requirement in this session:** a team of **3 people today, fewer than 10** later.

---

## 1. Method: why the field does not decide

Language of the 13 catalogued projects:

| Language | Projects |
|---|---|
| **Node / TS / Bun** | 8 — ccs, teamclaude, better-ccflare, ccflare, CC-Router, CRS, CliGate, clankermux |
| Python | 1 — claude-swap |
| Go | 1 — caam |
| Shell | 1 — claude-code-profiles |
| **Rust** | 1 — `tcr` (port of teamclaude) |

**Nobody chose Go or Rust from the start.** The field chose JavaScript, already discarded in
[R6 §3.4](06-handoff-and-project-brief.md). So the comparison cannot be by popularity nor by
"who to copy from" — it has to be **derived from the technical demand of the 98 features**.

The only signal from the field about Rust: `tcr` reimplements a Node project and came out **with less scope** —
[R5](05-empirical-tests.md) records that it does not expose a control endpoint, which the original has. A weak
signal, but it is what exists.

## 2. Most features are indifferent

Grouping the 98 by what they actually demand of a language:

| Group | Features | Demand | Go | Rust |
|---|---|---|---|---|
| A · Swap | R-01…R-08 | rewrite a file, environment variables | = | = |
| B · Vault | R-09…R-17 | `flock`, atomic write, AES-GCM, Argon2id, PKCE | = | **+** `zeroize` |
| C · Renewal | R-18…R-23 | HTTP with timeout, **coalescing of renewals** | **++** | − |
| D · Rotation | R-24…R-38 | state machine with many cases | − | **++** |
| E · Quota/obs. | R-39…R-47 | AIMD polling, structured logs | **+** | = |
| F · Selection | R-48…R-54 | nothing special | = | = |
| G · Interfaces | R-55…R-67 | TUI, REST/SSE, **MCP**, embedded dashboard | **+** | = |
| H · Service | R-68…R-75 | daemon, SQLite/Postgres, ARM64, **distributing the binary** | **++** | − |
| I · Team | R-76…R-84 | JWT, quota per person, vault on the server | = | **+** |
| J · Risk | R-85…R-90 | parsing the upstream error, SOCKS5 | = | = |
| K · Breadth | R-91…R-98 | protocol translation | = | = |

**Seven of the eleven groups tie.** The decision lives in four.

## 3. The four that decide

### C · Coalescing of renewals (R-20) — ~~Go, comfortably~~ · **[rev.6] the comfort does not exist**

~~`golang.org/x/sync/singleflight` is literally the primitive that R-20 describes: N concurrent calls
for the same key collapse into one execution. In Rust there is no established equivalent — it is written by hand
on top of `tokio` plus a concurrent map.~~

R-20 is not decoration: it is the mechanism that prevents two simultaneous renewals from burning the same
single-use refresh token, which is the central problem of [R7 §1.1](07-feature-catalogue-and-schedule.md).

> **[rev.6] · 2026-08-07 — the argument was incomplete.** `singleflight` only collapses calls that
> **overlap in time**. That is exactly what teamclaude implements — and it **still fails**: the
> body of PR #139 states that the 401s of in-flight requests arrive **staggered**, after the leader has
> cleared the promise, and each straggler forces its own renewal. **N stale 401s → N rotations.**
>
> The correct pattern, which **tcr (Rust)** implements and four projects converged on, requires a
> **compare-and-swap under the lock**: take a snapshot of the access token before locking and **re-compare
> after acquiring**, so that a follower sees the new token and **skips the whole upstream call**.
> `singleflight` has `Forget()`, **it has no CAS**.
>
> The recipe in Go becomes a `sync.Mutex` per account + snapshot + CAS + a short self-expiring cooldown —
> plus a **separate persistence queue** (teamclaude PR #96: coalescing the refresh is not enough, writing
> the result needs its own serialisation). Details in
> [R13 §4](13-community-findings.md).
>
> **The decision for Go is not reversed** — groups H (distributing the binary), B/I and E still stand, and
> pure-Go `modernc.org/sqlite` is what makes `GOOS=windows go build` possible without a cross toolchain
> (confirmed in caam, [R13 §8.4](13-community-findings.md)). **But this group stops being an advantage
> and becomes a tie**: both sides need to write the same pattern by hand.

### H · Distributing the binary — Go, and the weight went up with the team requirement

It is 3 people going towards fewer than 10, each on their own machine. Someone compiles for all of them:

| | Go | Rust |
|---|---|---|
| Cross-compilation | `GOOS=linux GOARCH=arm64 go build`, from any host, without installing anything | `rustup target add` + a linker per target |
| Truly static | default | requires `musl` and extra care |
| SQLite without C (R-46) | `modernc.org/sqlite`, pure Go | `rusqlite` with C bundled or from the system |

R-75 (ARM64) stops being a refinement when someone on the team uses another architecture.

### D · Strategy zoo (R-24…R-38) — Rust, comfortably

Fifteen features that are all variations of a state machine: stickiness, circuit breaker, cooldown TTL
per error class, storm control, combos. `enum` plus an exhaustive `match` makes the compiler
point out the forgotten case; in Go the strategy becomes a string and the forgotten case shows up in production.

### B/I · Memory hygiene — Rust, but less than it seems

`zeroize` wipes a secret from memory; Go's garbage collector does not give that guarantee.

On the **client** the argument is weak: the access token goes to disk in plaintext anyway — it is
the format Claude Code requires, according to [R9](09-credential-without-refresh-token-experiment.md).
On the **keyring server**, which keeps all the refresh tokens and never writes them to a client's disk,
the argument is real.

## 4. The tie-breaker: where each advantage falls in the schedule

```
Phase 0  Foundation     B, F           tie
Phase 1  Not losing     C ★            Go
Phase 2  Deciding       D (core), E    mixed, slight Go
Phase 3  Coordination   C ★, I, H ★    Go, with the memory caveat for Rust
Phase 4  Operating      H ★, I, J      Go
Phase 5  Surfaces       G              slight Go
Phase 6  Refinements    D ★★           Rust
```

**Go's advantages fall in phases 1 to 4 — the critical path. Rust's big advantage falls in phase 6**,
which R7 itself marks as "no deadline".

And what remains of group D in phases 2 and 3 is the simple part: R-26 (most headroom), R-27 (resets sooner),
R-32 (quota threshold). The state monsters — R-29 `smart`, R-30 combos, R-35 circuit breaker, R-36,
R-37 storm control — are all "caam only" or "better-ccflare only" and are at the end of the queue.

## 5. The local factor: Gentoo packaging

The overlay is maintained on this machine, which makes the cost concrete and recurring:

| | Go | Rust |
|---|---|---|
| Eclass | `go-module.eclass` | `cargo.eclass` |
| Dependencies in the ebuild | one dependency tarball | `CRATES=` enumerating **the whole** transitive tree |
| Cost per version bump | regenerate one tarball | regenerate hundreds of lines |

## 6. Verdict

**Go.**

Not by taste and not because it is easier: because its advantages coincide with the critical path of this
catalogue, and Rust's advantage coincides with the phase that may never come.

**What would reverse the decision:** if the architecture became a **relay**. Then throughput in the
request path and a permanent in-memory vault on the server would take charge, and Rust's two strong points
would move from phase 6 into the core. The experiment in [R9](09-credential-without-refresh-token-experiment.md)
is precisely what made that scenario unlikely.

**Debt taken on with the choice:** group D in Go is stringly-typed by nature. A cheap mitigation —
a single strategy table with an exhaustiveness test, so that adding a strategy without
handling it at every point fails in CI instead of in production.
