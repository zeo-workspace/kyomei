# 4 · Repository structure

## 1. Layout

```
kyomei/
├── cmd/
│   ├── kyomei/              CLI — the main binary
│   ├── kyomeid/             daemon: coordinator + local server
│   └── kyomei-hook/         tiny executable called by the Claude Code hooks
│
├── internal/
│   ├── credential/          ⚠️  THE CORE. Read, merge, write, lock.
│   │   ├── file.go              atomic read and write
│   │   ├── merge.go             merge by key, preserving mcpOAuth
│   │   ├── lock.go              the 3 locks, in Claude Code's order
│   │   └── identity.go          the oauthAccount subobject of .claude.json
│   ├── vault/               per-slot vault, encrypted · backup and restore
│   ├── refresh/             renewal: CAS under lock + persistence queue
│   ├── quota/               /api/oauth/usage, AIMD policy, weekly projection
│   ├── strategy/            account choice — single table, exhaustiveness test
│   ├── coordinator/         epoch, fencing, startup guard, badge
│   ├── mesh/                transport between nodes (Tailscale)
│   ├── sensor/              reads what Claude Code leaves on disk: transcript token counts; failed turns
│   ├── platform/            what differs between Linux and Windows
│   └── observability/       slog, otel, redaction
│
├── api/
│   └── schema/              versioned JSON contracts — see Interfaces
│
├── surface/
│   ├── cli/                 commands and output
│   ├── tui/                 bubbletea            (USE flag: tui)
│   ├── web/                 served by the daemon (USE flag: daemon)
│   ├── mcp/                 MCP stdio server     (USE flag: mcp)
│   └── gui/                 Wails                (USE flag: gui)
│
├── plugin/                  Claude Code plugin: hooks + MCP + commands + skills
├── packaging/
│   ├── gentoo/              ebuild
│   ├── systemd/             --user units
│   └── windows/             registry and managed settings
├── docs/
│   ├── overview/            these documents
│   └── briefing/            the investigation that produced them
└── testdata/                synthetic credentials for the tests
```

> **Note on `vault/` and `coordinator/`.** The vault is **local to the designated machine** and is not
> replicated; what leaves it is the encrypted backup, out of band ([I-19](05-invariants.md)). The
> `coordinator/` shrank when the election was dropped: with no lease and no state transfer, what is left
> is epoch, fencing and the startup guard ([Architecture §4](02-architecture.md)). **There is no consensus
> package in this layout, and that is on purpose.**

## 2. Boundaries that are not crossed

| Rule | Reason |
|---|---|
| **`internal/credential` knows nothing about the network.** Only file, lock and merge | it is the module where a bug destroys someone's credential. The smaller the surface, the better it is tested |
| **`internal/refresh` is the only one that renews.** Nobody else calls the token endpoint | there is a single irreversible operation in the system; it has a single owner in the code too |
| **`surface/*` does not talk to `internal/*` directly** — it goes through an application facade | four surfaces will diverge if each one reimplements the decision |
| **`internal/platform` is the only one with `runtime.GOOS`** | the rest of the code should not know which system it is on |
| **Nothing in `internal/` writes to `stdout`** | stdout is CLI data; diagnostics go to stderr |

## 3. Build order

It mirrors the [Roadmap](07-roadmap.md), and is not negotiable for the first two:

```
1. internal/credential   ← first, with the invariance test before the code
2. internal/vault
3. internal/refresh
4. internal/quota + internal/strategy
5. internal/coordinator + internal/mesh
6. surface/*             ← CLI first, always; the others consume what it exposes
```

**The CLI is the reference surface.** TUI, web and GUI are clients of the same JSON contract; if something
only exists in the TUI, it is in the wrong place.

## 4. Conventions

- **Everything written in English**: code, comments, identifiers, error messages, commits, the
  repository README, these direction documents and the briefing (translated from Portuguese on
  2026-12-17).
- One package, one responsibility. If the name needs an "and", it is two packages.
- A public package's error is typed, not a loose `errors.New` — the caller needs to be able to tell
  "account in quarantine" from "network went down".
- `testdata/` never contains a real credential. The synthetic tokens follow the format
  (`sk-ant-oat01-` + 95 characters) so that format validation sees what it expects.
- **`.epic` in `.gitignore` before the first commit.**
- **The repository is called `kyomei`** — directory, module path (`github.com/lucascouts/kyomei`) and
  README. The previous name carried *proxy*, which is exactly what was **not** chosen
  ([Architecture §1](02-architecture.md)). Never use `kyōmei` in anything machine-readable: a Go module
  path is ASCII.
