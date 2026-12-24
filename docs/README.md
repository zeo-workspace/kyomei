# kyōmei documentation

Two directories, with different roles — and the difference matters.

| | What it is | When to read it |
|---|---|---|
| [**`overview/`**](overview/README.md) | **Direction.** What we are going to build, with which rules, in which order | before writing code, and while writing it |
| [**`briefing/`**](briefing/README.md) | **Investigation.** The 15 probes that produced those decisions, with the raw evidence | when you need to know *why* a decision is what it is, or to challenge it |

Outside the two, at the root of `docs/`: [`TEAM-COORDINATOR-PROPOSAL.md`](TEAM-COORDINATOR-PROPOSAL.md) —
a team coordinator over a tunnel (2026-12-02, accepted and implemented), which replaces §5 of the architecture.
[`RELEASING.md`](RELEASING.md) — how a release is signed, and the key replaced.

## The rule between the two

**The briefing is the fact; the overview is the interpretation.** When they diverge, the briefing is
right and the overview has an error to fix. Every measured claim in the overview points to the report
that supports it.

## Where to start

**Just arrived and going to build?**
[`overview/README.md`](overview/README.md) → [`overview/05-invariants.md`](overview/05-invariants.md)
→ [`overview/07-roadmap.md`](overview/07-roadmap.md).

**Want to understand where this came from?**
[`briefing/README.md`](briefing/README.md) → report
[06](briefing/06-handoff-and-project-brief.md) (the decisions and the 10 anti-patterns) →
[15](briefing/15-the-three-doors-measured.md) (the three authentication doors, measured).

**Going to touch credentials?**
[`overview/05-invariants.md`](overview/05-invariants.md), in full, before the first line.

## What else lives in the briefing

| Path | Content |
|---|---|
| [`briefing/scripts/`](briefing/scripts/) | The probes' apparatus — reusable in the project's tests |
| [`briefing/research/`](briefing/research/) | Raw material from the 13 projects analysed. `research/upstream/` is third-party work and is not versioned |
