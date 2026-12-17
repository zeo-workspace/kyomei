# kyōmei — direction documents

> **What this folder is.** The project's contract: what we are going to build, with which rules, in
> which order. Written to be read **before** writing code, and consulted **while** writing it.
>
> **What it is not.** It is not the investigation. The 15 probes that produced these decisions are in
> [`../briefing/`](../briefing/README.md), and every claim here points to the measurement that supports
> it. When the two diverge, the briefing is the fact and this directory is the error — fix it here.

## Reading order

| # | Document | Answers |
|---|---|---|
| 1 | [Product](01-product.md) | What this problem is, whose it is, and what we explicitly **will not** do |
| 2 | [Architecture](02-architecture.md) | Coordinator and client · why a keyring and not a proxy · why the coordinator is fixed, and how failover is done |
| 3 | [Technology](03-technology.md) | Go, dependencies, the renewal pattern, build, packaging, observability |
| 4 | [Structure](04-structure.md) | Repository layout and boundaries between modules |
| 5 | [**Invariants**](05-invariants.md) | **The rules that are not negotiable.** Each with the damage it prevents and how to test it |
| 6 | [Interfaces](06-interfaces.md) | The contract for CLI, JSON, events, MCP, hooks and plugin |
| 7 | [Roadmap](07-roadmap.md) | The phases, what each one delivers and the definition of done |
| 8 | [Glossary](08-glossary.md) | Badge, keyring, epoch, slot — the vocabulary, fixed |
| 9 | [**ROADMAP**](ROADMAP.md) | **The executable plan**: task by task, with dependencies, gates and the `DO NOT` of each one |

The **ROADMAP** is read while implementing, next to code and commits
([Structure §4](04-structure.md)). It does not repeat the *why* — it points back here.
The other eight documents were written in Portuguese and translated to English on 2026-12-17.

**In a hurry and going to code?** [Invariants](05-invariants.md), [Roadmap §Phase 0](07-roadmap.md) and
the [ROADMAP §Stage 0](ROADMAP.md). They are the three that prevent the costly mistake.

## The project in one sentence

**kyōmei** is a credential keyring for Claude Code: a coordinator keeps the *refresh tokens* of several
subscriptions and hands short-lived badges to the team's machines, which never receive what rotates —
and so never destroy one another.

The name is 共鳴, *resonance*: several sources vibrating at the same frequency. The technical identifier
is `kyomei`, without the macron, because a Go *module path* is ASCII.

## The state of the decisions

Everything below is closed and measured. Reopening it requires counter-evidence, not preference.

> **The biggest of them was reopened and rewritten in the review of this overview.** Lease-based
> election fell into an epoch tie that kills an account for good; the way out was **going back to the
> fixed coordinator** and swapping automatic failover for a **manual procedure with a rehearsed
> backup**. The reasoning, with the three architectures compared, is in
> [Architecture §4.1](02-architecture.md) — it is the example of how counter-evidence reopens a closed
> decision.

| Decision | Where it was decided | Where it was measured |
|---|---|---|
| Keyring, not relay | [R7 §1.2](../briefing/07-feature-catalogue-and-schedule.md) | [R9](../briefing/09-credential-without-refresh-token-experiment.md), [R15 §4](../briefing/15-the-three-doors-measured.md) |
| Language **Go** | [R10 §6](../briefing/10-language-decision.md) | — |
| **Native** Windows, not WSL2 | session 4 | [R14 §6](../briefing/14-claude-code-native-surfaces.md) |
| Surfaces: CLI → TUI → Web → Wails | session 4 | — |
| **Tailscale** mesh | session 4 | — ⚠️ not measured |
| **Fixed coordinator**, on a designated machine | session 4, **revalidated** in the review of this overview | — |
| ~~Lease-based election~~ — **discarded**: the tie at N+1 kills the account | session 5, revised in the review | — |
| **Epoch + fencing**, now serving the manual failover | review of this overview | — |
| **Vault backup with rehearsed restore** | review of this overview | — |
| Subscription badge as the main path | session 5 | [R15 §3.4](../briefing/15-the-three-doors-measured.md) |
| Write to `~/.claude/` on the default path | session 4 | issue #30538 |
| The badge has a **minimum lifetime floor** and is reissued by kyōmei | review of this overview | [R11](../briefing/11-long-session-and-renewal-margin.md) |

## Conventions of these documents

- A **measured claim** comes with a link to the report and the number. A claim without a link is a
  design decision, and can be debated.
- An **unverified assumption** is marked `⚠️ not measured`. Never rely on one without saying so.
- What we **will not** build has its own place ([Product §5](01-product.md)) so it does not turn into a
  debate at every phase.
