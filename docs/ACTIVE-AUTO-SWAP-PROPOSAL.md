# Proposal — one account for everything, swapped when it fills

**Status:** proposed on 2026-12-16 and reshaped the same day by the operator's model (§3). Nothing
built. **Scope:** kyomei. Zeo is one of kyomei's clients: for a user who runs Zeo, Zeo shows and
changes what kyomei holds, through kyomei's commands, and keeps no account logic of its own
(patches 0373–0379 already work this way). Everything below works the same from the CLI with no Zeo
installed.

**The goal, in the operator's words: as simple as possible for the user.**

## 1. What happened

On 2026-12-16 the first team member lost access mid-session. Their machine had sixteen Zeo
project folders. kyomei had heard of four. The other twelve held a badge written once, never
renewed and never swapped. The member's host `~/.claude` still held their own Pro login. The
session that failed ran on it and hit Pro's 5-hour limit. The team's four Max accounts have no
5-hour window at all: `/api/oauth/usage` answers `"five_hour": null` for them, measured the same
day.

The operator expected one active account for every folder, swapped automatically when it fills.
That is claude-swap's model, and kyomei does not have it.

## 2. claude-swap and kyomei 0.9.0

claude-swap 1.7.0 (2026-12-14), from its README and `docs/session-mode.md`:

| | claude-swap | kyomei 0.9.0 |
|---|---|---|
| Unit of choice | **one** active account: `~/.claude` | the active account (`switch`) **and** one account per folder |
| Who follows the active account | everything that runs Claude Code without its own config dir | folders bound `--active`, the default for a folder first delivered with no REF |
| Automatic swap | `cswap auto`: off until turned on, **global**. At 90 % of the 5 h or 7 d window it switches **the active account** (thresholds per account, a separate weekly line, a cooldown and hysteresis) | `tick` / the member's `pull --watch`: **per folder**, only for a folder with its own `policy`, moved with `Deliver` (`internal/coordinator/swap.go:34`) |
| Per-folder accounts (`cswap run`, `cswap map`) | fixed: `auto` never moves them | moved one by one, each by its own policy |

**A defect underneath.** The accounts-sync proposal behind 0.9.0 (workspace hub,
`docs/ACCOUNTS-SYNC-PROPOSAL.md`, *Risks*) says a folder following the active account moves with
"the quota swap run by `tick` on the host". The code does not do that.
`redeliverFollowers` runs only from `kyomei switch` (`cmd/kyomei/switch_cmd.go:47,86`). A policy on
the host swaps it through `Deliver`, which neither changes the active account nor moves the
followers.

## 3. The model (operator, 2026-12-16)

### 3.1 First run: every account kyomei can see is managed by kyomei

- On a machine whose Claude Code already holds a login, kyomei's first command **offers to import
  it**. From then on kyomei renews its tokens. It is a **personal** account, listed and selectable
  like any other.
- With no login, the user adds one through the CLI (`kyomei add`).
- A member who joins a team and keeps their own login on the host gets the same offer at
  `join`/`pull`/`status`. This was the case on 2026-12-16.

### 3.2 The member chooses a mode

| Mode | The active account rotates among | Manual choices |
|---|---|---|
| **personal** | the member's own accounts | switch the active account; bind any folder to any own account |
| **team** | the team accounts assigned to them | only what the coordinator allows (§3.4) |
| **mixed** | team accounts **first**, own accounts only once every team account is over its threshold | own accounts: free. Team accounts: as the coordinator allows |

The mode is the member's own setting (`kyomei mode personal|team|mixed`). A machine that never
joined a team is in personal mode and sees nothing of the rest.

### 3.3 Who decides a team account swap: the coordinator, spreading members

- `kyomeid` decides, **per member**, which team account is that member's active one. It
  distributes members across the accounts with room. When a member's account reaches the
  threshold, it moves **that member** to the account with the most headroom.
- The member's `pull --watch` receives the decision and runs a local `switch`. The host and every
  folder following the active account move together, in place, under Claude Code's locks. Nothing
  restarts (`inplace-swap-probe`, `midturn-swap-probe`).
- Members do not all burn the same account at once, and no member machine needs the provider's
  usage numbers. The coordinator already reads them (`/v1/quota`, M5).
- The decision is today's `strategy.Decide` (most headroom, ≥ 10 points better, 5 min cooldown, a
  missing window counts as 0 %), applied per member and weighted by how many members already sit on
  each account.

### 3.4 Thresholds and permissions

- **Team accounts:** the threshold is the coordinator's (`kyomei team policy --five-hour 90
  --weekly 90`). **Own accounts:** the member's (`kyomei policy --active …`).
- The coordinator holds two switches, for **one member or all**, meaningful only when the team has
  more than one account:
  - **choose-active**: the member may pick their active team account by hand;
  - **bind-folder**: the member may bind a folder, in Zeo or not, to a specific team account.
- With a switch off, the member's team choices follow the coordinator. A folder already bound to a
  team account goes back to **following the active account**. Bindings to own accounts are never
  touched: the switches govern team accounts only.

```
kyomei team allow  NAME|--all  choose-active|bind-folder
kyomei team forbid NAME|--all  choose-active|bind-folder
```

### 3.5 New folders follow the active account

A folder kyomei has not seen follows the active account (0.9.0 already makes `--active` the default
for an unbound folder). For a Zeo user, Zeo registers each project's folder when it creates it. For
a CLI user, `kyomei status` lists the folders under the known roots that kyomei is not serving.

## 4. Changes, in order

| # | Change | Fixes |
|---|---|---|
| C1 | An automatic swap of the host goes through `switch`, so followers move (§2's defect) | the gap between 0.9.0's intent and its code |
| C2 | `policy --active` on a member's own accounts (personal mode, and the own half of mixed). **Off by default**, as in claude-swap | the `cswap auto` case for one person |
| C3 | Import offer at first run, `join`, `pull` and `status` (§3.1) | the member whose host kept a Pro login |
| C4 | `kyomei mode` (§3.2) | — |
| C5 | Coordinator per-member placement and swap; `team policy` (§3.3, §3.4) | "swap for the whole team at 90 %" |
| C6 | `team allow/forbid` and the revert to following (§3.4) | the coordinator's control |
| C7 | `status` exits **1** when a registered badge has expired or no `pull --watch` ran in ten minutes, and names `systemctl --user enable --now kyomei-pull` | the disabled service on 2026-12-16 |
| C8 | `pull`/`deliver --config-dir` refuses a Zeo project directory whose `claude/` child is the real folder, and names it | two folders registered one level too high on 2026-12-16 |

The protocol gains the member's mode and the coordinator's placement and switches. Under the 0.4.0
rule (a writer that does not know a field drops it), the coordinator and every member move to this
release together. The minimum protocol version enforces that.

## 5. What it does not change

- A per-folder policy on a folder bound to an own account behaves as today.
- A `switch` still pauses an open session on the host behind *"This session belongs to another
  account"*. Zeo's projects are not affected because each has its own config dir. See §7.

## 6. Tests it needs

- C1: a policy swap of the host moves every following folder; a bound folder is untouched.
- C5: three fake members and four accounts. Placement spreads them. One account crosses the
  threshold, and only its members move, to the account with most headroom weighted by occupancy.
  The cooldown holds.
- C6: `forbid bind-folder` returns a member's team-bound folder to following, and leaves an
  own-bound folder alone. `forbid choose-active` refuses a manual `switch tN` with a message that
  names the coordinator.
- Mixed mode: own accounts are chosen only when every team account is over the threshold.
- C7, C8: exit codes and messages.
- Live, before release: the coordinator and one member; a low team threshold triggers a placement
  move. The member's host and two following folders move, a bound folder does not, and an open
  session continues.

## 7. Operator decisions

| Question (2026-12-16) | Answer |
|---|---|
| C2 on by default after an upgrade? | **Off**; `status` and Zeo's AI Accounts page say it exists |
| A host that keeps its own login | **Offer to import it**, so kyomei manages it with every other account, own or team |
| Who decides a team swap | **The coordinator, spreading members** across the accounts with room (§3.3) |
| Mixed mode order | **Team first**, own accounts only when every team account is over its threshold |
| Thresholds | **Coordinator for team accounts, member for own accounts** |
| A switch turned off | Team-bound folders **go back to following** the active account; own-bound folders stay as they are |
| Zeo | a client of kyomei, for users who run Zeo; no account logic of its own |
| Set Claude Code's `disableAccountDialog` on a switch? | **Yes, as an option**, off unless asked for. Built on 2026-12-24 as `kyomei claude-settings --account-dialog=skip`: a choice of the user's settings, not something a switch does |
