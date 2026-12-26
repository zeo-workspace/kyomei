# Changelog

All notable changes to kyomei are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

A release is the git tag `v<X.Y.Z>`; the binaries print the version injected at build time.
Changes are recorded under `## [Unreleased]` as they land, and that section is renamed to
`## [X.Y.Z] — YYYY-MM-DD` when the tag is cut. The entries for 0.1.0 and 0.2.0 were
reconstructed from their tags and the git log on 2026-12-02, when this file was created.

Zeo consumes kyomei as a CLI (`list --json`, `add`, `deliver`, `redeliver`, `renew`, `remove`,
and since 0.10.0 `restore --host` and `move-dir`) through its patches `0218`/`0219` and later;
a change to that contract names Zeo here.

## [Unreleased]

## [0.13.0] — 2026-12-26

**Update for this one:** a kyomei stopped in the middle of a renewal could lose the login (Fixed, below).

Members and the coordinator can be updated in any order: the protocol is unchanged, and a coordinator that
does not know the new report is asked again when it restarts, or after six hours. The exception is a second
coordinator: before naming one, update every member, because one on 0.12.0 refuses a successor's answers.
The dependencies are unchanged.
**Zeo:** `policy` gains `--early`, and keeps the folder's value when a caller omits it, as it does for
`--allow-extra-usage`; `policy --list --json` gains `early`; a swap's `reason` can be `early`;
`tick --json` gains `failures`; `status --json` gains `reportUsage`; `team list --json` gains `person`
and `sharedAccounts[].people`, where one entry means one person's machines. Notices carry the new reason
`account_blocked`, which a tray that does not know it shows as a refused login.
Each account of `list --json` and `quota --json` gains `planEnded`, `planStatus`, `planCheckedAt` and
`planEndsAt`, a team account `planEndsAt` only, and `quota --json` gains `pool`. The `reason` of a swap and
of a redirected `deliver` can be `plan-ended`. There is then no window to name: `window` is empty in the
redirect, and absent from the swap and, as `exhaustedWindow`, from `policy --list --json`.

### Added

- `policy --early` also swaps a folder before its threshold, when a watched window would be full within
  ten minutes at the speed it is filling. Off unless asked for. With nowhere to go the folder stays, and
  is not reported as exhausted.
- `claude-settings [--config-dir DIR] [--account-dialog=ask|skip] [--report-failures=on|off]` shows or
  changes two choices in Claude Code's own settings, both off unless asked for. Every other key and the
  order of the file are kept. A `settings.json` that is a link is not written: the error names the file.
  - `--account-dialog=skip` stops Claude Code asking whether to continue a conversation on the account a
    folder was moved to. The conversation then continues there, and that account's organization receives
    its history. It sets `CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG`, which Anthropic does not document.
  - `--report-failures=on` adds a `StopFailure` hook, so a turn that ends for its account's limit or
    login makes that account's usage due on the next `tick`. The read still decides: the hook moves no
    folder and pauses no account.
- A desktop notice when a session reports its account as on hold, unpaid or barred by its organization.
  Event `session-failure`.
- `kyomei-hook stop-failure`, the hook itself. The release archive, the `.deb` and the `.rpm` now carry
  `kyomei-hook`.
- The team by person. `--person` on `team invite` and `team approve`, and `team person NAME P`, say whose
  machine a member is (`me`: the operator). `team list` groups machines, `team revoke --person P` removes
  them all and renews each account once, and the shared-account warning counts people. An older kyomei
  that writes the vault drops `person`.
- `report-usage on` counts the tokens Claude Code uses in kyomei's folders, from then on, and a member's
  `pull --watch` sends the coordinator daily totals per account and model. Off by default, and each
  machine chooses for itself. Numbers only: no text, path, title or time of day leaves the machine, and
  the member's own accounts stay out of it. `team usage [--days N] [--json]` shows them by person.
- `pull --watch` tells the coordinator how many Claude Code sessions run on each team account, always.
- `resets [REF] [--json]` lists each account's banked usage-limit resets: how many are left, until when,
  the windows they empty, and whether one can be used now. `resets use REF [GRANT]` uses one, after asking
  (`--yes` without a terminal). Nothing automatic ever does. A request whose answer was lost is kept in
  `resets.json` and sent again with the same ids, never replaced by another. Event `limit-reset`. The
  endpoint is undocumented and is reported to answer only Claude Code itself; kyomei says its own name
  there, so it may list none where Claude Code's `/limit-reset` shows some.
- `plan-ends REF DATE` records when an account's plan stops working (`REF none` clears it, `plan-ends`
  lists them). The automatic swap then counts what is left of the week to that date when it comes before
  the weekly reset, so the account is used up first. A date that has passed changes nothing: `list` and
  `quota` say so, and how to clear it. An older kyomei that writes `placement.json` drops the dates.
- An account whose plan has ended (`canceled`, `expired`, `incomplete_expired` or `unpaid`) is out of the
  automatic swap, and a folder with a policy leaves it at once, with reason `plan-ended`. kyomei learns it
  from `/api/oauth/profile`, asked after an account's usage read, at most once a day, or once an hour while
  the plan is ended. It keeps the status word and the time, and nothing else of the answer. A question that
  fails changes nothing. Events `plan-ended` and `plan-resumed`. Members learn it from their coordinator
  once both are updated; until then an updated coordinator keeps an older member off the account.
- A forecast at the end of `quota`, and `pool` in `quota --json`: for the accounts of each plan together,
  when none of them has room and when one has again, up to 7 days ahead, at the speed of their last
  readings. It counts the accounts the automatic swap could use and names the others with the reason. It
  says it does not know when that speed was not measured. Per-model windows are not in it.
- Releases are signed from this one on. `scripts/sign-release.sh` lists every file in
  `kyomei-X.Y.Z-SHA256SUMS` and signs that list with a key pair, with nothing sent to a public log.
  `scripts/verify-release.sh` checks a download with `bash`, `openssl` and `sha256sum`, and refuses
  anything changed, unlisted or unsigned. The key is `packaging/release-key.pub`; the SHA-256 of its DER
  form is `b9be1b97ad15f62d206bf7aa8114404f8bb28799afbce01f5b5cb32611690f8b`. 0.12.0 and
  earlier are not signed. `make check` now needs `openssl` and `cosign`.
- `scripts/build-deps.sh` makes the archive of Go modules the Gentoo package reads, which was made by hand.
- A `.deb` and an `.rpm` for x86-64 beside the release archive, with the same binaries, the systemd user
  units and the licences of what is compiled in. `scripts/build-packages.sh` makes them from the archive.
  The 0.12.0 release carries them too, added on 2026-12-21.
- A second coordinator. `team successor NAME --accounts REF` lets a member keep a copy of those accounts'
  logins, after asking; that member runs `kyomei standby --tunnel-url URL`, stands in when the coordinator
  has been silent for 10 minutes, and gives everything back when it returns. `team successor NAME
  --remove` and `team revoke` renew the accounts, which ends the copy; the first refuses while that member
  has the only login that works. `kyomeid` ends by itself a copy that was taken back while it was stopped,
  and does not start without `--arbiter` before that. The arbiter lets each successor renew its own accounts
  only. A coordinator restored from an old backup, or started with an arbiter that has lost its memory,
  neither uses a spent login nor deletes a successor's. It needs the arbiter below, a
  tunnel per machine, and every member on this release. Event `succession`; unit
  `contrib/systemd/kyomei-standby.service`. Nothing ran on Cloudflare yet; the limits are in
  `docs/TEAM-MEMBER-PROPOSAL.md` §10.7.
- `list --json` gains `copyBehind`, and `poolStatus` the value `behind`: another machine renewed the
  account since this copy was made, so it is not used until the newer copy arrives or somebody logs in.
- `kyomeid serve --access-id ID --access-secret-file F`: the token to reach a successor's tunnel with,
  when it is behind Cloudflare Access.
- `kyomeid serve --arbiter URL` keeps the renewal baton in an arbiter Worker (`arbiter/`, phase A2)
  so several coordinators race for it and one renews; `kyomeid arbiter-key` prints the key to list in
  its `HOLDER_KEYS`. Without the flag nothing changes. The Worker is not deployed and has run only
  under node; `make check` now needs `node`.
- The arbiter routes: with `kyomeid serve --tunnel-url URL` too, members use the arbiter's address and
  are forwarded to the baton holder's own tunnel, their Access headers relayed (the Worker stores no
  secret). `kyomeid roster --arbiter URL` lists the holder, the coordinators and the members the holder
  answered, each online (seen within 3 min) or offline. Unproved on Cloudflare.
- `arbiter/wrangler.toml` turns on `global_fetch_strictly_public` (so the holder's Access checks the
  relayed member token) and turns off workers.dev and preview URLs; a `--tunnel-url` on the arbiter's
  own host is refused. The README describes the open address's shared request quota and the per-IP
  rate-limit rule.

### Changed

- The automatic swap weighs an account's room by the Claude Code sessions already on it, on this machine
  and on the members', so folders leaving a full account together spread over the others instead of all
  landing on one.
- `disable` on the coordinator names the members that still receive the account. It never reached them, each
  machine choosing for itself, and nothing said so.

### Fixed

- A renewal that has begun is always finished and saved. When whoever asked for it left in the middle -- a
  member's machine closing its connection, Ctrl+C, `kyomeid` stopping -- the new login could be thrown
  away although Anthropic had already ended the old one, and the account needed a new login. Every release
  up to 0.12.0 has this. `kyomeid` now waits up to 70 seconds for a renewal before it exits.
- `remove` forgets the account's cached usage reading. A later login that took its number was shown, and
  weighed by the automatic swap, with the usage of the account before it until its own first read.
- A lock file of a kyomei that is still running is not taken for abandoned right after the machine wakes
  from a suspend: its holder gets 6 seconds to show that it is there.

## [0.12.0] — 2026-12-20

The vault format, the team protocol and the dependencies are unchanged. **Zeo:** `bind` exits non-zero
when the folder's badge could not be written (3 when the folder is busy or the account needs a login),
where it used to exit 0; the binding is recorded either way. `deliver` exits 3 on a folder whose own
login a running Claude Code is using, where it used to overwrite it; `delivered` gains `keptLogin` and
`adopted`. `list --json` gains `loginExpiresAt` per account and `heldUntil` per folder. Notices carry
the new reason `login_expiring`, which a tray that does not know it shows as a refused login.

### Added

- `hold --config-dir DIR --for 4h` keeps a folder on its account until then: no automatic swap moves
  it, and a folder that follows the active account stays, then catches up. `--off` ends it, `--list`
  shows them. A command that names the folder still moves it. `move-dir` takes the hold along.
- `prune [--under DIR] [--apply]` drops the bindings, policies and holds of folders that no longer
  exist. A dry run unless `--apply`. Event `records-pruned`.
- A desktop notice from three days before an account's login ends, once a day. The date is the one the
  credential carries, and follows the token endpoint when its answer gives one.

### Fixed

- `deliver` over a folder with a login of its own stores that login in the vault first. It used to write
  the badge over it, and the login was lost.
- `bind` no longer reports success when the folder kept its old badge, and `switch` no longer says a
  folder moved when it did not.
- Redelivery, the automatic swap and a member's watch no longer wait long for a busy folder.

### Changed

- The release's linux-amd64 binaries are built for x86-64-v1, every 64-bit x86 CPU, by
  `scripts/build-release.sh`, which refuses one that does not start on an emulated first-generation
  CPU. 0.10.1 went out for v4 and needs AVX-512; 0.11.0 runs on any x86-64.

## [0.11.0] — 2026-12-19

**Update the machine that runs `kyomeid` first.** Members take their accounts' usage from it, and an
older coordinator does not say whether extra usage is off: a 0.11.0 member reads that as unknown, and
its automatic swap finds no account to go to until the coordinator is updated.

The vault format and the team protocol are unchanged, and so are the dependencies. **Zeo:**
`quota --json` gains `extraUsage` (`on`, `off`, `unknown`) and `pausedAt`; `policy` gains
`--allow-extra-usage`, and keeps the folder's value when a caller omits it; `policy --list --json`
gains `exhaustedHeld`, `extra-usage` when the only accounts with room were skipped for that.

### Added

- The automatic swap never picks an account with paid extra usage on, or not known to be off.
  `policy --config-dir DIR --allow-extra-usage` lifts it for one folder. Naming an account by hand
  still takes it. The rule is about the target: a folder is not moved off an account because that
  account has extra usage on.
- An account whose login is refused (401) even with a freshly renewed token is paused: the automatic
  swap skips it, `quota` says so, and the desktop is notified. A read that succeeds, or a
  new login, resumes it. Folders already on the account are not moved.
- `team list`, `team approve`, `team assign` and `team invite` warn about accounts that two or more
  machines take. `team list --json` gains `sharedAccounts`.
- Events `account-paused` and `account-resumed`.

### Changed

- The automatic swap picks the account that would lose the most quota at its weekly reset (room left
  per hour to the reset), where it used to pick the one with the most room. The 10-point margin and
  the 5-minute wait between swaps are unchanged.

## [0.10.1] — 2026-12-19

Every installation should move to this release. The vault format is unchanged, and so is the
protocol; `golang.org/x/sys`, already in the module set, is now a direct dependency, so the deps
archive is 0.10.0's. **Zeo:** `bind --own-login` and `remove` now take the badge out of the folder,
and exit non-zero when they could not (3 when the folder's locks stayed held).

### Changed

- `kyomei bind --config-dir DIR --own-login` takes kyomei's badge, and the identity that came with
  it, out of DIR; everything else in both files stays, and a login of DIR's own is not touched. It
  used to leave the badge to expire.
- `kyomei remove REF` does the same in every folder REF was delivered to. The host's own Claude
  Code keeps its badge, and the command says so.
- Both say that a setup token stays valid until it is revoked in the Claude account's settings.

### Fixed

- Reading and writing the files of a configuration directory, and its locks, is stricter about
  what counts as a regular file, and a file over 64 MiB is refused.

## [0.10.0] — 2026-12-18

Two commands Zeo needs (hub `docs/SPIKE-6.79-6.82.md`): a way back out of `switch` for the host's
Claude Code (§6.79), and a way for a moved project folder to keep what kyomei recorded for it
(§6.82). The vault format is unchanged -- no field added, none dropped -- so a kyomei 0.9.x writing
the same vault loses nothing. **Zeo:** two new commands; nothing Zeo already reads changed meaning,
except that `list --json`'s `activeAccount` is `null` while the host holds a login handed back.
Zeo 0.63.0 calls both (patches `0394`/`0395`: `restore --host REF --json`, `move-dir OLD NEW --apply
--json`) and needs this release. No protocol change and no new dependency: the deps archive is
0.9.0's module set.

### Added

- `kyomei restore --host REF [--force] [--json]` gives the host's Claude Code (`~/.claude`, or
  `$CLAUDE_CONFIG_DIR`) REF's **full** login back, refresh token included, and stops renewing REF
  here -- the same mark a full `export` sets, because a refresh token is single-use. Until now the
  first `switch` adopted the host's own login and the only way back was another badge, which needs
  kyomei's timer to stay logged in. It runs under Claude Code's three locks, as `switch` does, and
  copies both host files to `$XDG_STATE_HOME/kyomei/host-backups/<UTC time>/` (0600) before writing.
  It refuses, writing nothing: a full login on the host that kyomei did not write (a `claude /login`
  since), a badge the vault does not know, an account with no refresh token (a setup token), and --
  unless `--force` -- an account other folders or team members take, naming them. Exit 2 when the
  host already holds REF's own login; 3 on a held lock, or REF exported or quarantined. A later
  `switch` takes the login back into the same slot, which renews again.
- `kyomei move-dir OLD NEW [--apply] [--json]`: a folder moved, so every record kyomei keys by its
  path -- the vault's deliveries, `placement.json`'s bindings, `policy.json`'s policies, and a
  member's team folders (`member.json` `folders` and `mixed`) -- is re-keyed from OLD, and from the
  folders under it, to NEW. A dry run unless `--apply` (the convention of `team access --sweep`);
  each line is `would move|moved  STORE  FROM  TO`. Exit 2 when nothing is recorded under OLD; 1
  when OLD and NEW are the same or nested, either is or holds the host's Claude Code, or NEW already
  has a record in some store -- checked in every store before anything is written. Only kyomei's own
  records change: the folder itself, Zeo's tables and Claude Code's files are the caller's.
- Events `host-restored` and `dir-moved`.

### Changed

- An exported account is never the active account: `list --json` answers `activeAccount: null`
  while the host holds a login kyomei handed out.
- `switch` meeting the host's full login of a slot that was handed out (`restore --host`, a full
  `export`) takes it back into that slot -- the same login or a renewed one -- and clears the
  exported mark; an older login is still refused.

## [0.9.2] — 2026-12-17

What kept the team swap from working on the first team member's machine on 2026-12-17: the host
had no policy, so the active account never swapped; the folders following it had policies of their
own -- written by Zeo's `claude_accounts.swap` default at each project start (patch `0255`) -- so a
policy moved a folder away and its binding moved it back, twice within an hour; ten policies sat on
folders kyomei delivers nothing to, their pools naming accounts removed days before.

### Fixed

- A folder bound to follow the active account no longer swaps on a policy of its own: `tick` and
  `pull --watch` leave it to its binding (reason `follows-active`), and it moves when the host does.
- `policy --config-dir DIR` with thresholds refuses a folder that follows the active account (exit
  1), naming the host's policy as the one that moves it. **Zeo:** patch `0255` hands every project
  folder its swap policy at start; for such a folder that call now fails, which Zeo logs as
  `swap_policy_unset` at info level and the start goes on.
- `bind --config-dir DIR --active` drops the folder's own policy, and says so on stderr.
- `policy --list` names the account a folder holds as a slot (`t4` for a team folder, `4` for an
  own one, `-` for none) instead of `account 0` for every team folder; the JSON gains `slot`.

### Added

- `policy --list` notes what keeps a policy from acting: ignored (follows the active account), does
  nothing (no account delivered there), a pool naming gone accounts; the JSON gains `notes`.
- `status` prints notices, each with the command that settles it, without exiting 1: the active
  account is a team folder with no policy (so it never swaps), a follower with a policy of its own,
  a policy on a folder kyomei delivers nothing to, a pool naming gone accounts, a folder bound to
  an account that is gone. The JSON gains `notices`.

## [0.9.1] — 2026-12-16

What went wrong for the first team member on 2026-12-16 (docs/ACTIVE-AUTO-SWAP-PROPOSAL.md, C1,
C7, C8): the watch was off, one folder had been expired for three hours while `status` exited 0,
and two Zeo projects were registered one level above their Claude Code folder. Nothing here changes
the protocol, so a member and the coordinator need not upgrade together. **Zeo:** `status --json`
gains fields; nothing Zeo reads changed meaning.

### Fixed

- An automatic swap that moves the host's Claude Code -- `tick`'s, or a member watch's team swap --
  now moves every folder following the active account with it, as `switch` does. In 0.9.0 the host
  moved alone and its followers stayed on the account that had filled.

### Added

- `kyomei status` exits **1** when something needs the member: a team folder's badge has expired,
  or no `kyomei pull --watch` has run in ten minutes. Each problem names its fix (`kyomei pull
  --config-dir DIR`, `systemctl --user enable --now kyomei-pull`). `status --json` gains
  `watch: {running, lastPassAt}` and `problems`. A watch leaves its mark on every pass, in
  `pull-watch.alive` beside the usage cache.
- `deliver`, `bind`, `pull` and `policy` refuse a Zeo project's directory
  (`…/zeo/projects/<name>/`) that has a `claude/` folder inside, and name that folder: Zeo's agent
  reads `claude/`, so a badge written one level up reaches nobody.

## [0.9.0] — 2026-12-16

Accounts sync (hub `docs/ACCOUNTS-SYNC-PROPOSAL.md`): kyomei holds which account each folder
uses, the active account and the disabled ones, so a frontend keeps no account reference a CLI
change could leave pointing at nothing -- on 2026-12-15 a member removed his own account 4 with
the CLI, kept the team's t4, and Zeo still asked for 4. **Zeo:** `list --json` gains fields and
`deliver` without REF, `bind`, `disable`/`enable` and `switch tN` are new; nothing Zeo reads
today changed meaning.

### Added

- `kyomei bind --config-dir DIR REF|--active|--own-login [--json]`: which account DIR uses. A DIR
  that already holds a badge gets the new choice's at once.
- `kyomei deliver --config-dir DIR` with no REF writes what DIR is bound to; an unbound DIR gets
  the active account and follows it from then on (exit 2: DIR keeps its own login; exit 1 with no
  active account, or when DIR's account left).
- `kyomei switch tN` logs the host's Claude Code in as a team account (a member machine), keeping
  a login of its own in this machine's keyring first, as `pull --import-own` does.
- A `switch` moves every folder bound to `--active` that holds a badge onto the new account.
- `kyomei disable REF` / `kyomei enable REF`: held out of the automatic swap -- own and, on a
  member, the team's accounts -- and of every automatic pick; renewed as before, still an explicit
  choice (claude-swap's `disable`/`enable`).
- `list --json`: `activeAccount` (`"2"` or `"t4"`, null when the host holds none of them),
  `disabled` per own and team account, `folders` (`configDir`, `binding`, `holds`),
  `orphanedBindings` (`configDir`, `was`, `email`, `candidates`: the accounts with the same
  identity, never re-bound on kyomei's own) and `watchPaths`. `list` marks `active`/`disabled` in
  the status column and names orphaned bindings on stderr with the command that fixes each.

### Changed

- `deliver REF --config-dir DIR` binds DIR to REF, the way a deliver typed by hand already moved a
  folder between a member's own accounts and the team's.
- A `switch` to an own account takes the host out of the team's folders, so the member's watch does
  not write the team's badge back over it.
- `remove` forgets the removed account's disabled entry; a binding to it stays, as an orphan.

Bindings and disabled accounts live in `$XDG_DATA_HOME/kyomei/placement.json` (`KYOMEI_PLACEMENT`),
outside the vault: an older kyomei writing the vault does not drop them.

## [0.8.0] — 2026-12-09

The member-side proposal, M0 to M5 and its smaller changes, and the first step of availability,
A1 (`docs/TEAM-MEMBER-PROPOSAL.md` §9, §2 to §7, §10.1). **The coordinator and every member move to this release together**: it raises the wire's minimum
protocol, so a 0.7.0 peer on either side is refused with the sentence telling it to upgrade.

### Added

- **A mandatory minimum protocol version.** Every request and answer carries `Kyomei-Protocol`.
  The coordinator refuses a member below its minimum with HTTP 426 `upgrade-required` and the
  release to upgrade to, before it looks at the signature; a member refuses a coordinator below
  its own. The member's number is inside what it signs and the coordinator's is bound into each
  sealed badge, so nothing between the two can raise either. This release speaks protocol 2 and
  accepts nothing lower: 0.4.0 to 0.7.0 sent no header and count as 1. `pull` exits 3 on either
  refusal, and `pull --watch` ends when the coordinator retired this build instead of retrying.
- **A vault backup that follows renewals** (ROADMAP 3.3.1 to 3.3.3): `kyomei backup setup --to
  REMOTE --passphrase-file FILE [--keep N]` copies the vault, encrypted (argon2id, AES-256-GCM),
  to any `rclone` remote -- Google Drive, Backblaze B2, S3, a directory. `kyomeid` and `kyomei
  tick` take a new one whenever the vault holds something the last backup does not, which is
  after every renewal: a refresh token is single-use, so a copy taken before the last renewal
  restores a dead login. Each upload is read back before it counts; the last N are kept and
  nothing else in the remote is touched. `kyomei backup` forces one (exit 2: still current),
  `backup status` shows the last backup, whether it is current, and the last drill, `backup
  drill` downloads the newest, opens it and restores it into a scratch vault, and dates that.
  The passphrase file must be readable by its owner only; it moves to the Secret Service with the
  member's secrets (proposal M1).
- **A backup restores a coordinator, not only its accounts.** The file is a third export kind,
  `backup`: unlike a full export it changes nothing in the source, and it carries the epoch and
  the approved members. `kyomei restore FILE` gives the accounts their slots, maps each member's
  assignments to them by identity (never by the old slot number), and starts from the backed-up
  epoch -- members refuse a coordinator below the epoch they have seen, so a restore from zero
  would be refused by all of them. 0.7.0 refuses the kind rather than drop the team silently.
- **`kyomeid` blocks sleep while members hold badges**: a systemd-logind lock (`sleep`, mode
  `block`) held for as long as some approved member receives an account, visible with its reason
  in `systemd-inhibit --list`, and released when nobody does. `--inhibit-sleep=false` opts out.
  It also warns at start when linger is off (`loginctl enable-linger`).

- **Joining with one line and a spoken code** (proposal M2). `kyomei team invite NAME --accounts
  REF[,REF]` approves a join in advance and prints two things: a line to send by any message --
  the coordinator's address and key, the member's name and its Cloudflare Access pair
  (`--access-id`, `--access-secret-file`), encrypted with AES-256-GCM -- and an 8-character code to
  **say**, from which the key is derived with argon2id. `kyomei join --invite LINE` asks the code
  without echo (or `--code-file`), and joins with an HMAC proof that stands in for the pairing
  code: a valid proof on a live invite is the approval, with the invite's accounts and name, so
  there is no code to read back and no `team approve`. An invite works once and for `--valid`
  (24 h); `--confirm` keeps the operator's approval, and `team approve CODE` then needs no
  `--accounts`. `team list` shows invites waiting and `team revoke NAME` cancels one. Every way
  an invited join fails gives one answer (exit 3). `join URL --name` stays as it was.
- **`team invite` makes the member's Cloudflare Access token itself.** `kyomei team access
  --account-id ID --app-id ID` names the Access application in front of the coordinator; from
  then on an invite without `--access-id` creates the member's service token
  (`kyomei-member-NAME`, one year) and a Service Auth policy admitting it, and puts the pair in
  the line -- the secret is kept nowhere on the coordinator. `team revoke` removes both, for a
  member and for an invite nobody used. The API token is read from the keyring
  (`service=cloudflare account=kyomei-access`), sent in the Authorization header only, and
  never printed. `team access --sweep` lists what kyomei made there that no member or invite
  refers to any more -- an invite that expired unused -- and `--apply` removes it; it goes by the
  names only kyomei gives, so a token made by hand is never touched. Measured against Cloudflare
  on 2026-12-09: made, accepted at the edge, removed.
- **Members that joined by invite pin the coordinator.** The coordinator signs every answer with
  an Ed25519 key kept in the vault, over a nonce the member sent with the request, and a member
  whose invite carried that key refuses any answer not signed by it -- TLS ends at Cloudflare,
  this does not. The key and the public address travel in a backup, so a restored coordinator is
  still the one its members pinned. A member that joined by address pins nothing, as before.
- **Many folders, one member service** (proposal M4). Every folder a member pulls into is
  registered in `member.json` with the account it takes, and one `kyomei pull --watch` with no
  `--config-dir` keeps all of them current from a single long-poll: a renewal on the coordinator
  reaches each folder within seconds, and a folder registered while the watch runs is served
  from the next renewal. A folder that cannot be written does not stop the others. On a machine
  that registered none, `pull --watch` serves the host's Claude Code, as 0.7.0 did.
- **A folder has one owner, and only a command typed by hand moves it.** A team folder is
  written by `pull`; a local one by `deliver`, `redeliver` and `tick`. `deliver REF --config-dir
  DIR` on a team folder makes it the member's own and says so; `pull --config-dir DIR` on a local
  folder makes it the team's, dropping the member's delivery record, and says so. The automatic
  paths never cross: the watch reads only the folder map, the timer only the vault. `forget
  --config-dir DIR` drops a folder from either.
- **`list` shows the team's accounts**: `list --json` gains `teamAccounts` -- `slot` (`t4`),
  `number`, `source: "team"`, `email`, `expiresAt`, `folders` -- read from the member file with no
  network call, and the plain listing a row each. `deliver t4 --config-dir DIR [--json]` is
  `pull`'s registration under the name a surface that already calls `deliver` uses.
- **A team folder swaps among the team's accounts** (proposal M5). `kyomei policy --config-dir
  DIR --five-hour N --weekly N [--pool team]` on a team folder makes `pull --watch` move it to
  another account the operator assigned this member when its account's usage crosses the
  threshold -- the same decision a local folder gets (freshness, cooldown, margin, same plan),
  on the coordinator's numbers: the new `GET /v1/quota` answers a member the cached usage of the
  accounts it is assigned and of no other. A member never calls the provider's usage endpoint
  for a team account. `kyomeid` now reads usage itself on its renewal check, and counts an
  account some member receives as in use, so its reading is at most a few minutes old. One
  request per wait (90 s at most), none when no team folder has a policy. A member with one
  assigned account is told there is nothing to swap to.
- **A mixed folder: the team's accounts and the member's own.** `--pool team,own` on a team
  folder lets it move to one of the member's own accounts when the team's are full, and back
  when a team window resets -- whichever has the most room, across plans, since mixing is asked
  for by name. The team's usage comes from the coordinator and the member's own from the
  member's own kyomei (`kyomei tick`); an account with no recent reading is never chosen. The
  folder's owner moves with the choice and is never two at once: on an own account the member's
  vault records the delivery and the team's watch skips the folder, renewals on the coordinator
  included; back on the team the delivery is dropped before the team's badge is written. A
  `deliver` typed by hand ends the mixing, a `pull` typed by hand puts the folder back on the
  team. Opt-in, and said when it is turned on: it spends the member's own quota to cover the
  team's. Refused for the host's own Claude Code, which changes account with `switch`.
  `status` says when a folder is on an own account.
- **`kyomei status`** on a member machine: whether the coordinator is reachable (through Access
  when the member has a pair) and its epoch, where the member's keys are kept, and each team
  folder with its slot and how long its badge has left -- or that the badge expired, or that a
  login of its own took the folder. The folders are read from disk, so they are answered with
  the coordinator down or the keyring locked. `--json` for a surface; exit 2 on a machine that
  joined no coordinator.
- **The renewal baton** (proposal A1). A refresh token is single-use, so exactly one process may
  renew at a time: the holder of a lease with an expiry and an epoch. `kyomeid` takes it with
  the role -- that is what advances the epoch now -- and refreshes it on every renewal check; a
  holder that cannot refresh it **stops renewing before the lease ends** (with a quarter of the
  lease, 30 s at most, to spare), on the timer and on a member's request alike: an account that
  needs no renewal is still served, one that does answers `not-renewing`. The lease is two
  renewal checks long, two minutes at least. Another coordinator on the same vault is refused
  while the lease lives (exit 3) and takes over when it runs out, under a higher epoch; the one
  that lost it notices at its next check, renews nothing more, and exits 3. A coordinator that
  crashed takes its own baton back at once -- its identity is a file of its own
  (`$XDG_STATE_HOME/kyomei/instance`), which a backup does not carry -- and a clean stop gives
  the baton back. With one machine holding the refresh tokens this changes no outcome: it is the
  mechanism the next steps (an arbiter, successors) put somewhere several machines reach.
- **A member's secrets live in the desktop keyring** (proposal M1). `join` puts the machine's two
  private keys and its Cloudflare Access secret in one Secret Service item (`service=kyomei
  kind=member member=<id>`; gnome-keyring, KWallet's ksecretd and oo7 answer the same API), reads
  it back before trusting it, and leaves `member.json` with only what is not secret. A
  `member.json` written by 0.7.0 is moved on the first run, the fields leaving the file only
  after the keyring returned them unchanged. kyomei never raises an unlock prompt: a locked
  keyring is exit 3 for a one-shot `pull`, and `pull --watch` waits for it, since a service
  starts before its user has unlocked anything. On a machine with no keyring `join` refuses
  before contacting the coordinator unless `--store-file` is given, which keeps the 0600 file and
  says so on every run; a 0.7.0 file on such a machine keeps working and says why.
  New dependency: `github.com/godbus/dbus/v5` (the standard library has no D-Bus).

### Fixed

- **A member could be left holding a revoked badge until the next renewal.** In a `/v1/badges`
  answer the badges were sealed from one read of the vault and the version computed from a
  later one. A renewal by another process between the two -- `kyomei renew`, the timer -- sent
  the old badge under the new version: the member then waited on a version that was already
  current, with a token the renewal had revoked. The version is now read first, so a badge is
  never older than the version it is sent under; the worst case is one extra fetch. Present
  since 0.4.0, found through a watch test that failed once in sixteen runs.

### Changed

- **`team revoke NAME` ends the member's badges by default.** It renews the accounts the member
  received, which revokes every access token handed out before, and rewrites the coordinator's
  own folders. A removed person keeping hours of access was the surprising default.
  `--keep-badges` is the old behaviour; `--rotate`, 0.7.0's opt-in, is still accepted. When an
  account cannot be renewed the member is removed all the same, the command names the badges
  left alive, and exits 1.

- **`pull` into a folder holding a login of its own keeps it instead of losing it** (proposal
  M3). The refusal used to end in "log it out", the one step that loses the login. It now names
  `kyomei pull --import-own`, which stores that login in the member's own vault -- kyomei renews
  it from then on, `kyomei list` shows it -- and only then writes the team's badge. It works on
  the host's own `~/.claude`, which `import` leaves alone, under the rule that protects it
  there: a folder with a Claude Code running on it is refused (exit 3), since its refresh token
  would end up in two places. Nothing is written unless the vault kept the login first, and no
  delivery is recorded for the folder, so the member's own timer does not write it back. Found
  by the first real member on 2026-12-09.

### Zeo

Nothing in the contract Zeo reads changed (`list --json`, `add`, `deliver`, `redeliver`, `renew`,
`remove`): the team's accounts are a new top-level `teamAccounts` beside `accounts`, never inside
it, because the shipped patches read every entry of `accounts` as a local slot. A Zeo that wants
to offer them reads `teamAccounts` and calls `deliver tN`. One behaviour to know: a `deliver REF`
of the member's own account onto a team folder takes the folder from the team -- which is what a
project whose settings name an own account asks for. `backup` and the new `restore` output are
for the operator.

## [0.7.0] — 2026-12-07

### Added

- **A one-year setup token as an account** (ROADMAP 3.13): `kyomei add --setup-token` stores a
  token minted by `claude setup-token` -- read from `--token-file F`, `-` for stdin, or the
  terminal with echo off, never from an argument -- and prints what it costs. It is delivered
  like any badge and swaps in place (probe of 2026-12-06), but it is never renewed (`renew`
  refuses it), its usage is never read (the usage endpoint refuses its inference-only scope), so
  the automatic swap never picks it, and its expiry is counted from the day it was added. The
  timer warns once a day in its last 30 days. `list --json` gains `longLived`; the journal gains
  `setup-token-added`.

## [0.6.0] — 2026-12-06

### Upgrade notes

- **`deliver --json` gains two optional fields**, `delivered.requested` and `delivered.redirect`
  (`reason`: `kept` or `over`, `window`, `percent`), present only when the folder's policy wrote
  another account than the one asked for. `delivered.account` is, as before, the account in the
  folder. Zeo (`0218`) reads `delivered.account`; a Zeo that names the settings' account instead
  shows the wrong one after a redirect.

### Fixed

- **An agent start no longer undoes the automatic swap.** Zeo delivers its settings' account at
  every agent start; one minute after the swap moved a folder off an account at its limit, the
  next start put it back (measured 2026-12-06: delivered 09:20:01, swapped 09:20:00, twelve
  folders). `kyomei deliver` now decides like the tick, minus the cooldown: an asked account
  that is over the folder's threshold is not written -- the folder keeps the account the swap
  gave it, or moves to the one with the most room -- and a line on stderr says so. An asked
  account under its threshold is written as before, so a choice made by hand holds until the
  account reaches the limit, and a folder returns to its settings' account once that one has
  room again.
- **The swap stays on the folder's plan** unless its pool names the accounts: an account on
  another subscription or rate-limit tier may refuse the model or the context size the session
  is using.
- **`quota-swap` and `quota-exhausted` name the folder** (`configDir`) in the journal.
- **A relative `CLAUDE_CONFIG_DIR` still names the host.** With a relative value the host's
  directory and `--config-dir` never compared equal, and `kyomei deliver 1 --config-dir <it>`
  overwrote the host's full login with a badge. Both are absolute now, as Claude Code resolves
  the variable itself.

### Changed

- **`kyomei switch` refuses to adopt the host's login while a session holds it** (exit 3, naming
  the PIDs; nothing is written). The first switch moves the host's full login, refresh token
  included, into the vault; a Claude Code already running there keeps renewing its own copy, so
  the two would share one single-use refresh token and whichever renewed second lost the
  account. A badge is still rewritten freely.

### Added

- **Mid-turn swap probe** (`docs/briefing/scripts/midturn-swap-probe/`): a badge rewritten in
  place is used by the very next request, inside a turn too (2026-12-06, Claude Code 2.1.332).

## [0.5.1] — 2026-12-03

### Upgrade notes

- **No vault or contract change**: `list --json` and `quota --json` are as in 0.5.0. Plus releases
  after 0.41.2 read a kyomei folder's usage bars from `kyomei list --json` instead of asking the
  usage endpoint, so update kyomei first: an older kyomei reads an account in use only every
  5 minutes.

### Changed

- **An account a running Claude Code uses is read every 3 minutes**, and no account more often
  than that (the hot-window floor was 2 minutes). kyomei becomes the one reader of an account's
  usage: the ACP adapter reads its bars from kyomei's cache instead of asking the endpoint from
  every session, which on 2026-12-03 spent the account's ~30 reads an hour and left kyomei with
  `http-429` on the one account all the sessions used. 20 reads an hour leaves room for a manual
  `--refresh`. A 429 is still waited out, in use or not.

- **`kyomei quota` without `--json` is now a full view of each account**, in the spirit of
  claude-swap's `cswap list`: the plan by name (`Max 20x`), a bar per window with `┃` where even
  use would stand now, the reset as a date and a countdown, `(ahead of pace)`, when the usage was
  read and when it is read next, whether the account needs a login (with the `kyomei add` to run),
  and the folders that take it — the ones with a Claude Code running marked `●` and named by the
  folder they work in. `--verbose` adds each folder's configuration directory. The Claude Code
  processes running on a login kyomei does not deliver are listed at the end. The running ones
  are found in `/proc` (a `claude` process and its `CLAUDE_CONFIG_DIR`); `--json` is unchanged.

## [0.5.0] — 2026-12-03

### Upgrade notes

- **The timer now runs `kyomei tick` every minute.** The unit keeps its name, so an enabled
  `kyomei-redeliver.timer` stays enabled; after the upgrade run `systemctl --user daemon-reload`
  (or re-copy the units from `contrib/systemd/` if you installed them by hand).
- **No vault change**: usage and policies live in files of their own (`$XDG_STATE_HOME/kyomei/
  quota.json`, `$XDG_DATA_HOME/kyomei/policy.json`), so 0.4.0 and 0.5.0 can write the same vault.
- Zeo 0.44.0 reads `kyomei quota --json` and `kyomei policy`; an older Zeo ignores both.

### Added

- **`kyomei quota [--refresh [--all]] [--json]`**: each account's plan and usage -- the 5-hour and
  weekly windows with their reset times, the per-model weekly limits, extra usage, how far each
  weekly window runs ahead of its time (`pacePoints`) and when it fills at that pace
  (`projectedFullAt`). kyomei is the one reader of `/api/oauth/usage` per account on the machine:
  readings are cached in `$XDG_STATE_HOME/kyomei/quota.json` (outside the vault) and each account
  is read at most every 5 min, every 2 min while a window is past 70 %, backing off to 30 min on a
  429 (Zeo 0.43.0's incident: N projects polling one account). A token about to expire is renewed
  first, and the account's badges are rewritten, as a renewing delivery does.
- **`list --json`** gains `plan` and `usage` per account (both optional). Zeo's Claude Accounts
  page reads them (Zeo `0254`).
- **Automatic swap.** `kyomei policy --config-dir DIR [--five-hour N] [--weekly N]
  [--model NAME=N]... [--pool REF,...]` gives a folder thresholds; `kyomei tick` moves a folder
  whose account reached one to the account in its pool with the most room (lowest use across the
  watched windows, at least 10 points under the current one, never within 5 min of the last swap),
  **in place**: the badge is rewritten under Claude Code's locks and a running session uses the new
  account on its next request -- no restart (`docs/briefing/scripts/inplace-swap-probe/`, live
  2026-12-03). With no account to move to, the folder stays and its policy is marked exhausted
  once per episode (`policy --list`, event `quota-exhausted`); each swap is a `quota-swap` event.
  Policies live in `$XDG_DATA_HOME/kyomei/policy.json` (`KYOMEI_POLICY`), outside the vault.

### Changed

- **The `kyomei-redeliver` timer runs `kyomei tick` every minute** (it ran `redeliver` every ten).
  The units keep their names, so an enabled timer stays enabled; copy the new unit files and
  `systemctl --user daemon-reload`.

### Fixed

- **A lock left by a kyomei that died is taken at once**, not after its 60 s staleness. Zeo killed
  a `deliver` inside Claude Code's locks on 2026-12-03 (a dropped launch), and every delivery into
  that folder failed `blocked` for the next minute. A held lock now has `<lock>.kyomei-owner` beside
  it (pid, process start time, the lock directory's inode); a lock whose recorded kyomei no longer
  runs and that nobody touched since is removed. Temporary files a killed writer left
  (`.<name>.kyomei-*`, older than a minute) are removed on the next write.

## [0.4.0] — 2026-12-02

### Upgrade notes

- **Move every program that writes the vault to 0.4.0 at once** -- the redelivery timer, Zeo's
  calls to `deliver`, any script. kyomei 0.3.0 reads a vault written by 0.4.0, but when it
  writes one it drops the fields it does not know: the coordinator's `epoch` and `members`, and
  an account's `exportedAt`. A forgotten 0.3.0 writer removes every team member on its first
  write, and lets an exported account renew again.
- Zeo is unaffected by the new `list --json` fields: it ignores fields it does not read.

### Added

- **`kyomei export` / `kyomei restore`** carry accounts between vaults in a file encrypted under a
  passphrase (argon2id, RFC 9106's 64 MiB profile, then AES-256-GCM; nothing in clear, I-9). A
  full export moves the accounts: their refresh tokens are single-use, so the source marks them
  `exported`, drops their deliveries and refuses to renew or deliver them (exit 3) in the same
  locked update that read them. `--access-only` copies badges -- no refresh token -- and leaves the
  source untouched. `restore` keeps the newer token, never downgrades a renewable account to a
  badge, and exits 2 when nothing was newer. `kyomei reactivate REF` lets an exported account
  renew here again.
- **`list --json`** gains `exportedAt` and `accessOnly`, and `poolStatus` the value `exported`.

- **A team coordinator.** `kyomeid serve` holds the vault, renews the accounts its members
  receive and serves their badges over HTTP on loopback, for a Cloudflare tunnel, a tailnet or a
  LAN to publish (`docs/TEAM-COORDINATOR-PROPOSAL.md`). Members join with `kyomei join URL --name`
  and a pairing code the operator compares and approves (`kyomei team pending/approve/assign/
  revoke [--rotate]/list`); `kyomei pull [--watch]` writes the badge and, watching, rewrites it
  within seconds of each renewal. Requests are Ed25519-signed with a timestamp and a nonce; badges
  are HPKE-sealed to each member's X25519 key, bound to the member and the epoch; no refresh
  token ever leaves the coordinator. Every start of `kyomeid` advances the epoch, and a member
  refuses an older one. `kyomeid serve --public-url` refuses to start (exit 3) when another
  coordinator already answers there. `contrib/systemd/` gains `kyomeid.service` and
  `kyomei-pull.service`.
- Three catalog events: `member-join-requested`, `member-approved`, `member-revoked`.

### Fixed

- The package's own tests pass under Portage (`FEATURES=test`): the tray notifier's test bound
  its socket under a temporary directory whose path passed the 108-byte `sun_path` limit inside
  an ebuild's `TMPDIR`. Broken since 0.3.0, test-only.

### Dependencies

- `golang.org/x/crypto` (argon2) and `golang.org/x/term` (passphrase without echo): the standard
  library has neither a password KDF nor a way to turn terminal echo off. The team coordinator
  adds none: Ed25519, X25519 and HPKE (`crypto/hpke`, Go 1.26) are standard library. Packagers
  now need the Go module sources: the release carries them as `kyomei-0.4.0-deps.tar.xz`.

### Tested

- Through a Cloudflare quick tunnel: a 90 s long-poll held without a 524, and a member's badge
  rewritten 1.3 s after a change on the coordinator. With a real account: a Claude Code session
  kept working across a renewal that revoked its token -- the member had the new badge 0.5 s
  later (`docs/TEAM-COORDINATOR-PROPOSAL.md` §8.1).

### Known issues

- **A first `switch` while a Claude Code session is running on the host login** can leave the
  vault and that session sharing one single-use refresh token (unchanged from 0.3.0; story 004).
  Run the first `switch` with no Claude Code session open on the host login.
- Cloudflare Access in front of `kyomeid` is documented but not yet exercised.

## [0.3.0] — 2026-12-02

### Added

- **`kyomei switch REF`** points the host's own Claude Code (`~/.claude`, or
  `$CLAUDE_CONFIG_DIR`) at a vault account: an atomic sequence that takes Claude Code's
  locks, re-reads, archives, merges and writes a badge, then releases. The refresh token stays
  in the vault. The first `switch` adopts the host's existing login into the vault. Exit 2
  when the account is already active. `import` and `deliver` keep refusing the host's own
  folder; `switch` is the one command that writes it (story 003).
- **`list` reports the active account** (`activeAccountNumber`), derived from the host's
  badge, and `redeliver` rewrites the host badge with the others.
- **An account that needs a login says so.** Each account in the vault now keeps its renewal
  health, written under the vault lock on every renewal that reaches the token endpoint:
  `lastRenewedAt`, `lastRenewError` (a failure *code* -- the endpoint's OAuth error code,
  `http_<status>`, `unreachable` or `malformed_response`; never a response body),
  `consecutiveFailures`, `quarantinedAt` and `notifiedAt`. All optional, so a vault written
  before them reads unchanged. A fresh `kyomei add` of the account clears all but
  `lastRenewedAt`.
- **`list --json` exposes that health** and a derived `needsLogin` (the account is quarantined:
  only a fresh login brings it back). `schemaVersion` stays 1; the fields are additive. Zeo's
  Claude Accounts page (`0219`) can read them.
- **`deliver --json` answers a needs-login failure on stdout** --
  `{"schemaVersion":1,"error":{"code":"needs-login","account":N}}` -- beside the exit 3 it
  already had, so Zeo (`0218`) can offer the login instead of parsing stderr.
- **A `renew-failed` WARN event** for a renewal that failed for a reason that may pass
  (network, 5xx, rate limit). It used to leave nothing but a stderr line; the account keeps
  its tokens and the event carries the failure code and the count.
- **The desktop is told.** After a failed renewal the CLI notifies when an account becomes
  needs-login, and for a failure that may pass once the token has under 30 minutes left; at
  most once a day per account (`notifiedAt`), and a new quarantine always notifies. The notice
  goes to zeo-systray's socket (`$XDG_RUNTIME_DIR/zeo-systray.sock`, the datagram
  `{"account_needs_login":{"number":N,"alias":...,"reason":"refused"|"renewal_failing"}}`)
  and otherwise to `notify-send --app-name=kyomei --urgency=critical`. A zeo-systray that
  predates the datagram accepts it on the socket and then discards it as malformed, so the
  notice is lost there: run a daemon with the `account_needs_login` variant. It names the account by number and alias only -- never an e-mail; an
  alias containing `@` is left out. `KYOMEI_NO_NOTIFY=1` turns it off.
- `kyomei switch REF` logs the host's own Claude Code in as REF under Claude Code's three locks,
  moving the host's own login into the vault the first time (story 003). `list` reports the
  active account (`activeAccountNumber`), and `redeliver` keeps the host's badge fresh through
  the switch sequence.
- The host's real files and locks are resolved per layout (`~/.claude` + `~/.claude.json`, or
  `CLAUDE_CONFIG_DIR`), and lock 1 is released while lock 2 is contended, as Claude Code does.
- `kyomei forget --config-dir DIR` on top of story 003 (the 0.2.0 tag carries the same change
  without it).

### Changed

- **A delivery that renews brings the account's other directories along.** A renewal revokes
  the account's previous access token, so `Deliver` now rewrites the account's other recorded
  directories with Redeliver's own judgement (a vanished one is forgotten; one holding a login
  of its own again is reported and forgotten, never overwritten). `kyomei deliver` no longer runs a full `redeliver` afterwards: other
  accounts' badges are the timer's business, not an agent start's, and the full pass could
  renew -- and fail -- accounts the caller never named.
- A failed renewal's error now names its cause from a fixed vocabulary; the token endpoint's
  `error` field reaches a message only when it reads as an OAuth error code.

### Known issues

- **A first `switch` while a Claude Code session is running on the host login** can leave the
  vault and that session sharing one single-use refresh token: the session may later rotate
  the chain and write the full login back over the badge (seen in the 2026-12-01 probe,
  harmless there because nothing was adopted). Until story 004 guards it, run the first
  `switch` with no Claude Code session open on the host login.

## [0.2.0] — 2026-12-01

### Added

- `kyomei forget --config-dir DIR` drops one directory from the redelivery list and nothing else:
  no renewal, no badge written or removed. It matches the cleaned absolute path and exits 2 when
  the directory was not listed. Asked for Zeo's subscription e2e, which deletes the scratch
  directory it delivered to.

## [0.1.0] — 2026-11-28

### Added

- The local keyring: an encrypted, versioned vault (AES-256-GCM, its key in another directory),
  `add` (a fresh login in a scratch directory), `import --config-dir`, `list [--json]`,
  `remove`, `alias REF NAME`, and the exit codes 0/1/2/3.
- Renewal under a compare-and-swap on the vault, persisting the rotated refresh token in the same
  locked update, with quarantine on `invalid_grant`; `renew REF`.
- Access-token-only badges delivered into Claude Code configuration directories (`deliver`,
  `redeliver`), merged key by key and written atomically under Claude Code's locks; a systemd
  `--user` timer that runs `redeliver` every ten minutes.
- The foundation it stands on: the architectural boundary test, the local quality gate and
  pre-push hook, synthetic credential templates, redaction-in-the-logger observability with a
  closed event catalog, and the credential invariance comparator with its hundred-switch
  harness.
- `SECURITY.md`; the project is licensed Apache-2.0.

[Unreleased]: https://github.com/zeo-workspace/kyomei/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/zeo-workspace/kyomei/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/zeo-workspace/kyomei/releases/tag/v0.1.0
