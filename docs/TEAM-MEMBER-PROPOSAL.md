# Proposal — the member side of the team: invites, secrets at rest, folders, swap

**Status:** proposed on 2026-12-09, after the first real member (a second person, on Gentoo) joined
`kyomei.zeoeditor.dev` through Cloudflare Access ([TEAM-COORDINATOR-PROPOSAL.md §8.2](TEAM-COORDINATOR-PROPOSAL.md)).
**Scope: kyomei only.** Zeo's integration follows once these phases are tested; §8 records the
contract it will consume so nothing here has to change for it.

**Operator decisions this follows (2026-12-09):**

| Question | Answer |
|---|---|
| Secrets a member machine keeps | encrypted at rest, not plain JSON |
| Swap in a folder fed by the team | among **team accounts only** by default; mixing with the member's own accounts is an explicit per-folder opt-in |
| Joining | one pasted string carrying everything, unlocked by a short code |
| A folder already holding the member's own login | kyomei becomes the keyring: offer to import that login, then write the folder correctly |
| Order | kyomei first, tested; Zeo afterwards |
| Secret Service access | `godbus` (pure Go), not `secret-tool` |
| Before M1 | vault backup to external services, linger and no suspend, the import hint, a mandatory minimum protocol version (M0) |
| Who renews | three modes on one mechanism — leader, Worker, or a network of members (§10) |
| Successors in mode 3 | **chosen** by the leader by default; "every member" is a network setting, with a warning |

---

## 1. What the first member showed

- `kyomei pull` refused `~/.claude` because it held the member's own login (a refresh token kyomei
  did not write, `internal/coordinator/deliver.go:30`). Right to refuse; wrong to stop there: the
  message names no way forward, although `kyomei import --config-dir DIR` already is one.
- The member's `kyomei list` shows only the **local vault** — accounts whose refresh token that
  machine holds. The team account arrives by `pull` and appears nowhere a tool can list it.
- `member.json` is plain JSON (0600) holding the Ed25519 seed, the X25519 key and the Access
  secret. A backup of the home directory carries all three.
- `pull --watch` serves **one** folder. A second project, or a jail's folder, needs a second unit.
- The member's local vault held two accounts that are also in the leader's vault. The operator
  confirmed they are the member's **own logins** (independent OAuth grants), so the two vaults do
  not consume each other's refresh tokens — but they draw on the same quota with no coordination.
  §6 keeps the two pools apart for that reason.

## 2. M1 — member secrets in the Secret Service

`member.json` keeps only what is not secret: `url`, `memberId`, `name`, `highestEpoch`, the
folder map (§5). `signSeed`, `encKey` and `accessSecret` move to one Secret Service item:

```
label:      kyomei team member (kyomei.zeoeditor.dev)
attributes: service=kyomei  kind=member  member=<memberId>
secret:     JSON {signSeed, encKey, accessSecret}
```

- **Locked keyring:** `pull --watch` waits and retries (the session unlocks at login); a one-shot
  `pull` exits 2 with "the keyring is locked".
- **No Secret Service** (a headless machine): `join` refuses unless `--store-file` is given, which
  keeps today's 0600 file and says so on every start. A silent fallback would undo the point.
- **Migration:** a 0.7.0 `member.json` with secrets in it is moved into the keyring on the next
  run, and the fields are removed from the file in the same write.
- **Dependency:** the standard library has no D-Bus. Options — (a) `github.com/godbus/dbus/v5`,
  pure Go, the usual choice; (b) exec `secret-tool` with an argument list, no new Go module but a
  runtime dependency on libsecret's tools. **Recommended: (a)**, justified here per the
  constitution; to be weighed in the story.

Not in scope: encrypting with a key file beside the data. It turns one readable file into two.

**Implemented 2026-12-09**, unreleased, with `godbus`. What the code settled:

- A locked keyring is exit **3** (blocked) for a one-shot `pull`, not 2: in this CLI 2 means
  "nothing to do" and must not look red, 3 must.
- kyomei **never raises an unlock prompt**. Its callers are a timer and a service as often as a
  terminal, and a prompt nobody sees is a hang. Locked is reported; the watch waits.
- The session with the keyring is `plain`: the secret crosses the user's own session bus
  unencrypted. That bus is a local socket only the user opens -- the boundary the keyring's own
  unlock relies on -- so the Diffie-Hellman variant was left out.
- `join` asks the keyring whether it exists **before** contacting the coordinator, so a refused
  join leaves no request waiting there; and every store is read back before it counts.
- Measured on KWallet's ksecretd (Plasma 6): the client against the real service, and a join,
  approve and pull with the built binaries. gnome-keyring and oo7 were not measured.

## 3. M2 — the invite: one string, one spoken code

**Leader:** `kyomei team invite NAME --accounts REF[,REF] [--valid 24h] [--confirm]`

1. creates the member's Cloudflare Access service token through the API (token read from the
   Secret Service, `service=cloudflare account=kyomei-access`; without one, `--access-id` and
   `--access-secret-file` take a token made by hand);
2. adds the service token to the app's policy;
3. records a pending invite on the coordinator: `{inviteId, name, accounts, expiresAt, proofKey}`;
4. draws an 8-character code (Crockford base32, 40 bits) and prints the invite and the code.

**The string:** `kyomei1.` + base64url(`salt ‖ nonce ‖ AES-256-GCM(payload)`), the key derived
from the code with argon2id (RFC 9106's 64 MiB profile, already used by `export`). Payload:

```json
{"v":1,"url":"https://kyomei.zeoeditor.dev","name":"nei","inviteId":"…",
 "accessId":"….access","accessSecret":"…","coordinatorSignPub":"…","expiresAt":"…"}
```

**Member:** `kyomei join --invite STRING` asks the code without echo (or `--code-file`), decrypts,
generates its keys, stores the secrets (M1) and posts `/v1/join` with `inviteId` and a proof —
HMAC-SHA256 over its two public keys under `proofKey`, itself derived from the code. A valid
proof on a live invite is **approved with the invite's accounts**; `--confirm` keeps the operator's
explicit approval. The invite is consumed by the first valid join.

**Why a code apart from the string:** whoever reads the message alone holds ciphertext. Guessing
costs one argon2id run (~0.1 s, 64 MiB) per try against 2⁴⁰ codes, inside a 24 h, single-use
window. The code also replaces today's read-back comparison.

**Also gained:** `coordinatorSignPub` pins the coordinator. Today a member trusts whatever answers
at the URL behind TLS — which Cloudflare terminates. With the pin, every coordinator answer is
checked against the key the invite carried.

The current `join URL --name` stays for a coordinator without Access or without the API token.

**Implemented 2026-12-09**, unreleased. What the code settled, and what it left out:

- **The Access service token through the Cloudflare API** (steps 1 and 2 of the leader's list)
  came the same day, after the rest: `kyomei team access --account-id ID --app-id ID` names the
  application, and an invite without `--access-id` then makes the token and a policy of its own
  per member (`kyomei member NAME`, Service Auth, the next free precedence). A policy per member,
  not one shared list, so that revoking one member is a delete and never an edit of what admits
  the others. `team revoke` removes both. Orphans -- an invite that expired unused -- are listed
  by `team access --sweep` and removed with `--apply`, by the two name prefixes only kyomei
  gives: the first member's token, made by hand as `kyomei-nei`, is not one of them. **Measured
  against Cloudflare on 2026-12-09**, on the application in front of `kyomei.zeoeditor.dev`, from
  a scratch vault: `team invite` made token `kyomei-member-probe` and policy `kyomei member probe`
  at precedence 2, beside the hand-made pair at 1; the edge refused a request without the pair
  and answered 200 with the one in the line (`TestLiveInviteAccessPair`); `team revoke` removed
  both, the sweep then found nothing, and the first member's token and policy were as before.
- The invite's id is drawn before sealing and the proof key comes out of sealing: `enc` and
  `proof` are two HKDF expansions of one argon2id output, so the proof key the coordinator stores
  opens no invite.
- **Every** answer is signed, for every member; only a member whose invite carried the key
  checks. The signature covers a nonce sent with the request, so a recorded answer is not an
  answer to a later request.
- The coordinator's key is in the vault and in the backup, with the public address: a restored
  coordinator has to be the one its members pinned.
- A typed code forgives what hearing does to it: case, the dash, spaces, O for 0, I and L for 1.
- The member's name is the invite's; what a join request says is ignored. A second invite for a
  name replaces the first.
- Measured with the built binaries over loopback: invite, a wrong code (nothing sent), the join,
  a pull with no approval, and a second machine refused. **Not measured: a join through
  Cloudflare Access** -- the public address is served by the installed 0.7.0 until the release,
  so only the invite's Access pair was checked at the edge, not the join behind it.

## 4. M3 — a folder with the member's own login

When `pull` or `join` meets a folder holding a login kyomei did not write:

```
kyomei: coordinator: the directory holds its own login, not a kyomei badge: /home/nei/.claude
  To keep that login -- in your own keyring, where kyomei renews it from then on --
  and hand this folder to the team, close any Claude Code running on it and run:
    kyomei pull --import-own
  Or leave it alone and pull into another --config-dir
```

`pull --import-own` does both steps in one. Nothing is ever overwritten without the import having
succeeded first.

**Implemented 2026-12-09**, unreleased. What the code settled:

- **The flag is the confirmation.** There is no second prompt on a terminal: `pull --watch` runs
  under systemd with nobody to answer, and a flag typed on purpose already says yes. The refusal
  without it prints the exact command.
- It is one step, not `import` then `pull`: the login is stored and the badge written under the
  folder's locks in one go, so there is no moment in which the folder holds the member's own badge
  and their redelivery timer could claim it. No delivery is recorded for the folder.
- **The host's own `~/.claude` is allowed**, which `import` still refuses. What protected the host
  there is applied here instead: a folder with a Claude Code session running on it is refused
  (exit 3) -- the session holds the same single-use refresh token in memory.
- The login is matched to a vault slot by `accountUuid`, or by its refresh token when the folder
  has no identity; one already in the vault and newer there is left as it is.

## 5. M4 — many folders, one member service

- `pull --config-dir DIR [--account REF]` **registers** DIR in `member.json`'s folder map
  (`{dir: account}`); `kyomei forget --config-dir DIR` drops it.
- `pull --watch` with no folder serves **every registered folder**: one long-poll, every badge
  for an account written to each folder that takes it.
- A folder is owned by exactly one source — the one that keeps rewriting it. Without an owner,
  `pull --watch` would put the team account back at the next renewal, minutes after the member
  chose one of their own, and the manual choice would seem to vanish.
- **A manual command moves the owner.** `deliver 3 --config-dir DIR` on a team folder makes it a
  local folder (the team stops writing it); `pull --config-dir DIR` on a local folder makes it a
  team folder. Typing the command is the intent, so no `--take` flag: kyomei only says that the
  owner changed. The automatic paths (`redeliver`, `tick`, `pull --watch`) never move an owner.
- `kyomei list --json` gains the team accounts, `"source":"team"`, `"slot":"t4"`, so one listing
  answers "what can this machine use". `deliver t4 --config-dir DIR` is `pull`'s registration
  under another name — the one Zeo already calls.

**Implemented 2026-12-09**, unreleased. What the code settled:

- **`teamAccounts` is beside `accounts`, not inside it.** The patches Zeo ships read every entry
  of `accounts` as a local slot with a `number`; a team account among them would be offered as
  one. `source` and `slot` are on the new entries only.
- The team's accounts in `list` come from the member file, written at each fetch: a listing never
  waits on the coordinator, and shows what was offered last.
- The member file is now written by several commands at once (the watch, a pull, a deliver), so
  each change is a locked read-modify-write of its own fields; the watch reads the folder map
  again on every pass.
- `pull --watch` with no folder on a machine that registered none serves the host's Claude Code
  and registers it -- what `kyomei-pull.service` did in 0.7.0 keeps working.
- A one-shot `pull` with no `--config-dir` still writes the host only; "every registered folder"
  is the watch's.
- Not measured: two folders through the built binaries (the suite drives the real CLI code
  against an httptest coordinator, with real files).

## 6. M5 — usage and swap for team folders

Two events that are easy to confuse:

| Event | How often | What happens |
|---|---|---|
| **The badge expires** | every few hours | the coordinator renews the **same** account and pushes the new badge; `pull --watch` writes it in seconds (measured: 0.5 s, the open session kept working). Exists since 0.4.0 — no swap |
| **The account's usage window fills** (5 h or weekly) | when usage crosses the folder's threshold | **swap**: the folder is rewritten with another account that has room |

- The coordinator already reads usage for its accounts (`quota`). New: `GET /v1/quota` (signed)
  answers the cached reading of the accounts **assigned to that member** — never others'.
  Members do not call Anthropic's usage endpoint for team accounts: N members polling one hot
  account is how a 429 starts.
- `policy --config-dir DIR --pool team` (the default for a team folder): when a window crosses the
  threshold, the member asks for another of its assigned accounts. `--pool team,own` opts that
  folder into mixing with the member's own accounts: the member's kyomei picks the account with
  the most room among both, reading team accounts' usage from the coordinator and its own
  accounts' usage itself. In a mixed folder the owner is the member's kyomei, which writes team
  badges (pull) and its own (deliver) as the choice moves:

  ```text
  09:00  DIR uses t4 (team)
  13:10  t4 reaches 91 %  -> the most room is own account 3 (12 %) -> DIR uses 3
  17:40  3 reaches 90 %   -> t4's window has reset (5 %)          -> DIR uses t4
  ```

  Mixing is opt-in because it spends the member's own quota to cover the team's.
- A member assigned one account has nothing to swap to; `policy` says so instead of pretending.

**Implemented 2026-12-09**, unreleased -- the team pool. What the code settled, and left out:

- **`--pool team,own` came the same day**, after the team pool. The two sets of account numbers
  share one decision by giving the member's own accounts negative numbers inside it (the team's 4
  and the member's own 4 are different accounts); nothing outside the swap pass sees them. The
  folder's owner changes with the choice, in the order that never leaves two writers: onto an own
  account, the delivery is recorded by the call that writes the badge and the watch skips the
  folder from then on; back to the team, the delivery is dropped first. Mixing names its pool, so
  the same-plan rule does not apply to it. The member's own usage is whatever its own `kyomei
  tick` last read -- the watch does not poll the provider, for the member's accounts either --
  and an account with no fresh reading is never chosen. The host's own Claude Code is refused:
  it changes account through `switch`, which has rules a swap pass does not follow.
- The decision is `strategy.Decide` unchanged -- freshness (15 min), cooldown (5 min), margin
  (10 points), same plan unless a pool is named -- so a team folder and a local one move by the
  same rules.
- The member asks once per wait: at most every 90 s, and on every renewal. No request at all when
  no team folder has a policy.
- `kyomeid` reads usage on its own renewal check; before this only `kyomei tick` did, and a
  coordinator run by the daemon alone had no readings to give. An account a member receives
  counts as in use, which is what puts it on the faster cadence.
- A team folder's policy lives in the member's own policy file, keyed by the folder; the team's
  account numbers in `--pool` are written `t1,t2` or `1,2`.
- **Not measured: a real swap, team or mixed.** The suite swaps on readings written into the coordinator's
  cache; whether Anthropic's numbers move a real folder at the right moment needs two real
  accounts and a session burning one of them.

## 7. Smaller changes

- `team revoke NAME` rotates by default (ends the badges the member holds); `--keep-badges` for the
  old behaviour. A removed person keeping hours of access is the surprising default.
- `kyomei status` on a member: coordinator reachable or not, last badge, time left on each folder's
  badge — the question a member asks when the leader's desktop is asleep.

**Implemented 2026-12-09**, unreleased, both. `team revoke` removes the member first and renews
after: an account that cannot be renewed leaves the member removed, its badge alive, and the
command saying which and exiting 1. `status` reads the folders from disk and asks only `/readyz`,
so it answers with the coordinator down and with the keyring locked; it reports a folder whose
badge expired, and one a login of its own took.

## 8. The contract Zeo will consume (later)

Zeo keeps calling the CLI with `--json`; no cryptography in Zeo:

| Zeo surface | kyomei call |
|---|---|
| accounts page and per-project picker (both roles) | `list --json` — own and team accounts, `source` tells them apart |
| a project on a team account | `deliver t4 --config-dir <project folder> --json` |
| "Join a team" field | `join --invite - --code-file -` |
| leader's team page | `team pending/list --json`, `team invite --json`, `team assign`, `team revoke` |
| the member's health | `status --json` |

## 9. M0 — before M1

Four changes the coordinator needs before anything else. **Implemented 2026-12-09**, unreleased;
what the code settled differently from the first draft of this section is marked.

- **Vault backup to external services.** `kyomei backup setup --to REMOTE --passphrase-file FILE`
  seals the vault (argon2id + AES-256-GCM) and hands it to `rclone` (Google Drive, Backblaze B2, S3
  and others), keeping the last N copies. A refresh token is single-use and changes at every
  renewal, so a day-old backup holds dead tokens: `kyomeid` and `kyomei tick` compare a fingerprint
  of what a backup would hold with the last one taken, on every check, and upload when it differs
  -- which catches a renewal made by any process, within a minute. `backup drill` downloads the
  newest, restores it into a scratch vault and records the date; `backup status` shows it
  (ROADMAP 3.3: a backup never restored proves nothing).
  - *Settled in code:* a backup is its own export kind, not `export`. A full export marks the
    accounts as moved away; a backup must leave them renewing. And it carries the **epoch and the
    approved members**: a member refuses a coordinator below the epoch it has seen, so a restore
    holding only the accounts would be refused by every member.
  - *Deferred to M1:* the passphrase comes from a 0600 file, not the Secret Service -- that client
    arrives with M1 and takes this secret with the member's.
- **Linger and no suspend.** `kyomeid.service` documents `loginctl enable-linger` and `kyomeid`
  warns at start when it is off; while members hold badges it takes a systemd-logind `sleep` lock
  and says why.
  - *Settled in code:* mode **block**, not delay. A delay lock postpones a suspend by seconds
    (`InhibitDelayMaxSec`); the badges die hours into the sleep. Measured from a user unit on
    2026-12-09: polkit allows the block lock to a user's own inactive session. Not measured: that a
    desktop's idle suspend honours it.
- **The import hint** in the own-login refusal (§4's first half), shipped on its own.
  - *Settled in code:* superseded the same day by M3 -- the refusal names `pull --import-own`
    (§4), which replaced a three-command hint (`import`, `forget`, `pull`) that could not cover
    the host's own `~/.claude`.
- **A mandatory minimum protocol version.** Every request and answer carries `Kyomei-Protocol`;
  the coordinator refuses a member below its minimum with "upgrade kyomei to X" (HTTP 426), and a
  member refuses a coordinator below its own. A security fix can then retire every older peer at
  once.
  - *Settled in code:* the member's number is part of what it signs and the coordinator's is bound
    into each sealed badge, so an intermediary cannot raise either. Protocol 2 is the minimum from
    this release: 0.7.0 on either side is refused.

## 10. Availability — who renews

**The problem.** The coordinator is the leader's desktop. Asleep, off or offline, nobody renews;
members keep working for what is left of their badges (up to ~8 h), then stop.

**The constraint.** A refresh token is single-use and rotates at every renewal (`R5 → R6`, `R5`
dies; measured for Anthropic on 2026-11-28). Two renewers holding the same token means one of them
— possibly both, depending on the provider's reuse handling — loses the account. The worst case is
recoverable: a browser login (`kyomei add`) starts a fresh chain. Still, the design keeps it rare.

### 10.1 One mechanism: the renewal baton

Exactly one process renews at a time: the holder of the **baton**, a lease with an expiry
(2 min proposed) and an epoch. The holder refreshes it every minute; a holder that cannot refresh
**stops renewing before the lease ends** — that ordering is what prevents two renewers. Taking a
free baton advances the epoch, and every peer refuses a lower one (the fencing that exists since
0.4.0). Today's coordinator is this mechanism with one possible holder.

**A1 implemented 2026-12-09**, unreleased: the baton inside today's coordinator. What the code
settled:

- The baton is an interface (`Take`, `Refresh`, `Release`) with one implementation, in the
  machine's own vault beside the epoch. A2 adds the second, behind the same three calls.
- **Taking the baton is what advances the epoch**; `TakeRole` no longer does it on its own. A
  coordinator that cannot take it never serves, under any epoch.
- The lease is two renewal checks long (2 min at the default `--check-every 1m`), so one missed
  refresh is not the end of it. Renewing stops a quarter of the lease before its end, 30 s at
  most: the time a renewal already started may take to land.
- "Stops renewing" covers both paths: the timer, and a member's request -- which hands out an
  account as stored while its token is still worth handing out, and answers `not-renewing` for
  one that would need a renewal.
- The holder's name is a random id in a file of its own, under the state directory. Not in the
  vault: a vault restored elsewhere must be another holder, and waits for the lease. A crash and
  restart is the same holder and takes its baton back at once; a clean stop releases it.
- A holder that finds the baton taken exits 3 and stays down: serving on would offer members an
  epoch they already refuse.
- Measured with the built binary on a scratch vault: a second coordinator refused while the
  first holds the baton, the first back after `kill -9` under the next epoch, and the second in at
  once after the first stopped cleanly. The gate -- no renewal with 20 s of lease left and no way
  to refresh -- is a test with an injected fault.

### 10.2 The arbiter: a Worker with no secrets

Members sit behind NAT and cannot find each other; `kyomei.zeoeditor.dev` points at one machine's
tunnel. Both problems go to a Cloudflare Worker with a Durable Object that holds **no credential**:

- **the baton** — `take`, `refresh`, `release`, strongly consistent in one Durable Object;
- **the route** — `kyomei.zeoeditor.dev` becomes the Worker, which forwards to the holder's own
  tunnel (`r-<memberId>.zeoeditor.dev`). Badges stay HPKE-sealed end to end, so the Worker sees
  ciphertext and metadata only;
- **the roster** — who is online, for the leader's view and the alarms.

Its load is a few requests a minute, which should fit the free plan (Workers + SQLite-backed
Durable Objects) — to be confirmed by spike S-A. A Worker that is down stops failover, not renewal:
the current holder keeps renewing locally until its lease ends, then waits.

### 10.3 Three modes

| Mode | Who may take the baton | Who holds the refresh tokens |
|---|---|---|
| **1. Leader** | the leader only | the leader only — today's design |
| **2. Worker renews** | the Worker only; the leader keeps administering (approve, assign, revoke) | the Worker, encrypted in its Durable Object. Needs the paid plan and spike S-B |
| **3. Network of members** | the leader first; when it is gone, an online **successor** | the leader and the successors — each copy HPKE-sealed to that successor's key and **re-sent at every renewal**, since a copy one rotation old is dead |

In mode 3 a successor that was offline comes back with a dead token and an old epoch; it may not
take the baton until it has received the current copy. Mode 3 is built (§10.7); mode 2 is not.

### 10.4 Successors

- **Default: chosen.** `kyomei team successor NAME [--accounts REF,…]`; `--all` makes every member
  a successor, as a network setting.
- **The warning, shown when a successor is added:**
  > nei will hold the refresh token of account 4. If you remove nei later, cutting them off needs an
  > immediate rotation, and if nei used the token first, a new login plus "sign out of all sessions"
  > at the provider. Continue?
- The leader is notified every time a successor takes the baton.

### 10.5 Revoking a successor

1. `team revoke NAME` on a successor **renews every account it held at once** (`R5 → R6`) and sends
   `R6` to the remaining successors only. Its `R5` is dead.
2. **The race.** A successor that used its copy first now holds the chain, and the leader's next
   renewal fails with `invalid_grant`. kyomei raises an alarm naming the account, and guides the
   only real fix: a new login (`kyomei add`) **and** revoking the provider's sessions (for Claude,
   the Claude Code sessions in claude.ai settings), because a new login starts a new chain without
   ending the old one.
3. **Providers differ.** kyomei is multi-provider; not every provider rotates refresh tokens
   (Google's typically do not). Each provider carries a `rotatesRefresh` flag. Where it is false,
   revoking a successor always needs a new login and the provider-side revocation, and the
   successor warning says so. Values per provider are measured (spike S-C), never assumed.

### 10.6 The Access service token's expiry

A member's Access service token has its own expiry (the first member's: 2027-01-08). Expired, the
member is stopped at the edge. `kyomei team list` shows each expiry; the leader is warned 14 days
before, and `team renew-access NAME` extends it (API token) or takes a new one made by hand. The
leader's **API** token is a different thing: it only creates and extends service tokens, and its
expiry never disconnects a member.

### 10.7 A3 as built (2026-12-24)

Unreleased, and proved only on this machine: the tests run the real Worker under `node` and the real
daemon and commands over loopback. Nothing ran on Cloudflare.

**What the leader does.** `kyomei team successor nei --accounts 4` asks first, then names nei's
signing key to the arbiter. nei runs `kyomei standby --tunnel-url URL`, a service of its own.
`team successor nei --remove`, or `team revoke nei`, takes it back.

Taking a copy back is done when a renewal **announced to the arbiter** (below) has ended it, not when
nei leaves the list:

- With kyomeid running here, the command renews the accounts at once. With kyomeid stopped, the vault
  remembers the open copy, kyomeid ends it at its next check with the baton, and it does not start without
  `--arbiter` until then.
- If nei renewed after this machine did, nei has the only login that works. `--remove` refuses: start
  kyomeid here first, with nei online, and it takes that login back. `team revoke` does not wait, and says
  which accounts need a new login.
- `team successor --remove --force`, with or without a name, is for an arbiter that is gone for good. It
  ends the copies without it. With a name and the arbiter there, it gives up a login only that member has.
  An arbiter that answers and refuses this machine is not gone, and nothing changes: list this machine's
  key in its `HOLDER_KEYS` first (`kyomeid arbiter-key`).

**The rule that protects the accounts.** The baton alone is not enough: a machine can check its lease,
be suspended, and use the token when it wakes, with another holder already at work. So the arbiter
also keeps a **version per account**:

1. The holder **announces** a renewal before it uses the refresh token. The arbiter answers with the
   next number, and refuses whoever does not hold the baton. It takes a successor's announcement only for
   the accounts the leader named it for.
2. From then on every copy with a lower number is out of use, whether the renewal landed or not: that
   token may be spent.
3. The account is named by a hash of its id. The arbiter never sees an e-mail, a name or a token.
4. A login that comes out of a backup is checked against that number too, even when the last renewal was
   this same machine's. Nothing renews that login before `kyomeid` made the check.
5. A renewal that was announced is finished and saved, even if whoever asked for it is gone.

The numbers mean nothing to another arbiter. So each arbiter has an id, made with its first state, and the
vault keeps it. With a copy out, `kyomeid` does not go on with an arbiter that has another id -- a new one,
or the same after losing its memory -- and exits 3. Going on would make every old login look current. The
way out is the old arbiter or, if it is gone for good, `team successor --remove --force` and naming the
successors anew. A successor then drops the copies it had: they were numbered by the old one.

Every process of a machine goes through that gate, the timers and the commands typed by hand included:
the vault keeps the lease beside the accounts. `kyomei list` says when a copy is out of use
(`poolStatus` `behind` in its JSON).

**How it runs.**

| Moment | What happens |
|---|---|
| All well | nei fetches the copy after every renewal, over the member protocol, sealed to a key of its vault |
| The leader goes silent | after 10 min (`--after`) nei asks the arbiter. If nobody holds the baton, and nei answers through its own tunnel, nei takes it |
| nei stands in | it renews the accounts it has, and serves badges and usage. Members accept its answers, because the leader signed a permission for nei's key: 30 days, renewed with every copy |
| The leader returns | it asks nei for the baton. nei hands over the logins it renewed first, and only then lets go |
| nei cannot go on | it steps down when its tunnel stops answering, its lease or its permission ends, or none of its copies can be renewed |
| Something is lost | a leader that finds an account `behind`, with no copy to be had, says so and asks for a new login. That login replaces every copy |

**Restoring the leader from a backup.** The backup carries what it needs: the keys, the successors, the
numbers and the arbiter's id. It does not carry this machine's key for the arbiter: on a new machine,
list the new one in `HOLDER_KEYS` first (`kyomeid arbiter-key`). And it may be old:

- *Older than a renewal.* The leader sees that its login is `behind`, does not use it, and takes the newer
  one from the successor that has it.
- *Older than the naming.* The leader does not know that nei is a successor. While it waits for a login it
  deletes nobody's copy: nei is told to ask again (503 `copy-behind`), not that it is no successor. Name nei
  again and nei gives the login. If nei stands in at that moment, name it before starting `kyomeid`, which
  otherwise finds the baton held by a machine it does not know.
- *Older than a renewal nobody else has.* The login is spent: log in again.

With several successors, each one serves and renews only the accounts it holds, and one that stands in
says nothing about the rest: it answers `standing-by`, never `unknown-member`, to whoever it does not
know, and neither the leader nor another successor takes from it an account it was not given.

**What a successor cannot do.** It admits no member, invites nobody, revokes nobody and takes no usage
report (503 `standing-by`): the vault with the team in it is still the leader's. Removing or exporting
an account that a successor holds is refused until the copy is taken back.

**Differences from the plan above.**

- §10.3 says a copy is *re-sent* at every renewal. The successor fetches it instead: members have no
  address to be sent anything at.
- `--all` as a network setting (§10.4) was left out. Each successor holds full logins; each one is a choice.
- `rotatesRefresh` per provider (§10.5) was left out: kyomei has one provider, and it rotates.
- The leader is told of a change of hands by the `succession` event and by the log, not by a desktop
  notice.

**Limits to know.**

- A successor is trusted with the accounts it holds as much as the leader. kyomei cannot stop a
  dishonest one; it can only make its copy useless by renewing first (§10.5).
- Members update first. One that joined by invite and runs an older kyomei refuses a successor's answers.
- Members must use the arbiter's address. One that uses the leader's tunnel does not see a successor.
- A member revoked by the leader is cut off at a successor that is standing in only when the successor
  next fetches the copy, that is, once the leader is back.
- A leader whose tunnel is down but which still reaches the arbiter keeps the baton: nobody stands in.
- An arbiter that is down stops the renewal of shared accounts. Their badges are handed out while they
  have 30 min left. Accounts nobody else holds are renewed as before.
- A successor that renewed and never comes back takes the only live login with it: log in again.
- A successor takes the baton when any one of its copies is usable. The accounts it does not hold, or whose
  copy is out of use, wait for the leader. That includes one the leader renewed in the last seconds before
  it went, before the successor fetched it.
- A successor can answer in the leader's name, so a dishonest one can hand members badges of its choice.
  It cannot end their service: an epoch raises what a member remembers only when the leader itself said it,
  and a successor has no say in the arbiter's epochs.
- After a stop between an announcement and its renewal, only the machine that announced can go on with that
  account. If its disk is lost too, log in again.
- An arbiter that lost its memory stops the leader until somebody types the command above.
- A removed successor keeps its signed permission until it ends, up to 30 days. The arbiter no longer lets
  it take the baton, so only whoever controls the arbiter could still lead members to it.
- A successor's tunnel sees what any holder's does: the members' Access tokens, in clear.
- Bring a vault back with `kyomei restore`, never by copying an old `vault.json` over it: only a restore
  marks the logins as old.
- The dates of `kyomei plan-ends` stay on the leader. Whether a plan has ended a successor asks itself.

**Unproved.** That Access admits a member's token on the Worker's forwarded request, and that a 90 s
wait passes through it (both from A2); S-D, what Anthropic does with a rotated-out token; and the gate
of this phase as written, a leader killed in the middle of a real turn.

## 11. Phases

| Phase | Delivers | Gate |
|---|---|---|
| **M0** | backup through rclone, linger + sleep inhibitor, import hint, minimum protocol version | a backup restored into a scratch vault; an old member refused with the upgrade message |
| **M1** | member secrets in the Secret Service (godbus), migration, `--store-file` | unit (fake bus) + a live run on the member; `member.json` greps clean of the three fields |
| **M2** | `team invite`, `join --invite`, proof, coordinator pin | integration over loopback; a wrong code fails, a reused invite fails, a replayed proof fails; one live invite through Access |
| **M3** | `--import-own` | the first member's case reproduced: own login preserved in the vault, folder written |
| **M4** | folder map, multi-folder watch, `list`/`deliver` with team accounts | two folders, one renewal, both rewritten; `redeliver`/`tick` never touch a team folder; a manual `deliver` moves it and says so, and the next renewal leaves it alone |
| **M5** | `/v1/quota`, team pool swap | a swap between two assigned accounts measured; no usage call from the member |
| **A1** | the baton inside today's coordinator (mode 1, formalised) | a holder that cannot refresh stops renewing before its lease ends (fault-injected) |
| **A2** (built 2026-12-21, not deployed) | the arbiter Worker: baton, route, roster | spike S-A; two coordinators racing for the baton, one wins, the other never renews |
| **A3** (built 2026-12-24, not deployed; §10.7) | mode 3: successors, token copies at every renewal, revocation with rotation, race alarm, provider flags | spikes S-C, S-D; leader killed mid-turn, a successor takes over, a member's session continues |
| **A4** | mode 2: the Worker renews (optional) | spike S-B |

Each phase is a release of kyomei; the leader and every member move together (the 0.4.0 rule:
a writer that does not know a field drops it).

**Spikes, before the phase that needs them:**

- **S-A** — the arbiter's load and cost on the free plan. **Half done 2026-12-09: the arithmetic,
  from Cloudflare's published limits; nothing was run** (`wrangler` is not installed here).
  - Free plan, per day (Workers and Durable Objects pricing pages, read 2026-12-09): 100,000
    Worker requests, 10 ms CPU each, 50 subrequests each; for SQLite-backed Durable Objects
    100,000 requests, 13,000 GB-s, 100,000 rows written, 5 million read.
  - Load: the holder refreshes the baton once a minute, 1,440 requests and as many rows written.
    A member through the Worker makes one `/v1/wait` per 90 s (960), as many `/v1/quota` when a
    folder has a policy (960), and a handful of `/v1/badges`: about 1,930 a day.
  - So the request limit is what binds: (100,000 - 1,440) / 1,930 is about **51 members**, if the
    Worker asks the Durable Object for the holder on every request, or the same with the holder
    cached in the isolate for the lease's length and the object asked only by the baton. Rows
    written stay near 1,440, 1.4 % of the limit.
  - Still to measure, with the Worker running: that a 90 s long-poll held through a free-plan
    Worker is not cut; CPU per forwarded request against the 10 ms limit; that the object is
    billed no duration between refreshes.
  - **Found while counting:** "a Worker with no secrets" does not hold as written. Each holder's
    tunnel sits behind Access, so a Worker that forwards to it needs something Access admits --
    a service token, which is a credential. Either the Worker holds one (it opens no badge, but
    it is a secret), or the holders' hostnames are admitted another way. A2 has to decide this
    before it is built.
  - **Decided 2026-12-21: pass-through.** The Worker relays the member's own
    `CF-Access-Client-Id`/`-Secret` on the forwarded request; each holder's Access admits the
    members' service tokens, and the arbiter's own hostname has no Access. The Worker stores no
    secret. Unproved until a live run: that Access accepts the token on a Worker subrequest.
- **S-B** — can a Worker call Anthropic's token endpoint, and from which egress?
- **S-C** — per provider: does a renewal rotate the refresh token?
- **S-D** — with a throwaway account: what does Anthropic do when a rotated-out refresh token is
  used — refuse only that request, or revoke the whole chain?

## 12. Open

- Invite validity default: 24 h proposed.
- Whether the Cloudflare API token for `team invite` stays on the leader's machine, or service
  tokens are made by hand once per member (`team invite` accepts both).
- Baton lease length: 2 min proposed — shorter fails over faster, longer tolerates a flaky link.
