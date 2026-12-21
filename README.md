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
[`docs/briefing/`](docs/briefing/). Both were written in Portuguese and translated to English on
2026-12-17; [`ROADMAP.md`](docs/overview/ROADMAP.md) is the executable plan read next to the code.

## Status

**Pre-alpha.** The `kyomei` CLI is a working *local* keyring -- one machine, no mesh: accounts in an
encrypted vault, renewal under a compare-and-swap, and badges (access tokens without their refresh
token) delivered into Claude Code configuration directories. `kyomeid` and `kyomei-hook` still only
print their version.

| Stage | What it delivered | State |
|---|---|---|
| B · Bootstrap | Go module, package skeleton, architectural boundary test, local quality gate, pre-push hook, synthetic fixtures, redaction-in-the-logger observability | ✅ Done |
| 0.1 | The credential invariance comparator and the hundred-switch harness — the instrument every later Stage 0 delivery is judged by | ✅ Done |
| Local slice (2026-11-28) | Atomic write (0.2.1–0.2.2), key-wise merge (0.3.1), Claude Code's three locks (0.4.1–0.4.2), re-read under lock (0.5), identity-only `.claude.json` (0.6), the encrypted versioned vault (0.7), `list`/`add`/`import`/`remove` (0.9, 0.12), exit codes and `--json` (0.11), renewal with CAS and quarantine (1.1, 1.2, 1.4, 1.7), and from Stage 3 only badge issuance without a refresh token (3.5) -- local, with no coordinator, epoch or mesh | ✅ Done; proved live 2026-11-28 on CLI 2.1.332 (badge used, file untouched; renewal rotates and persists; a renewal revokes the previous access token; a running session re-reads the rewritten badge) |
| `alias` (0.13) | Rename an account: `kyomei alias REF NAME` | ✅ Done (b179e58) |
| Renewal health and login notices (2026-12-02) | Each account records its last renewal, last failure code, failures in a row and when it was quarantined; `list --json` exposes them with `needsLogin`; `deliver --json` answers `needs-login` on stdout; a `renew-failed` event; the desktop is told (zeo-systray's socket, else `notify-send`) at most once a day per account; a delivery that renews rewrites the account's other directories | ✅ Done on `feat/relogin-notify`; not released, not live-probed (tests use a fake token endpoint) |
| Quota and automatic swap (2026-12-03) | `quota` (one reader per account, AIMD cadence, cache outside the vault), `policy` per config dir, `tick` swapping in place at a threshold to the account with the most room | ✅ Done on `feat/quota-swap`; the in-place swap probed live, the reader read the real endpoint |
| The rest of Stage 0–2 | `switch` of the host's own login, `which`, the property tests, `suggest` | — |

[`docs/overview/ROADMAP.md`](docs/overview/ROADMAP.md) carries the full sequence, its dependencies,
and the gate that closes each stage.

## Using it (local keyring)

```sh
kyomei add --alias work                 # a fresh login in a scratch dir (browser), stored in the vault
kyomei list                             # number, alias, e-mail, auth status, directories served
kyomei deliver work --config-dir DIR    # DIR/.credentials.json gets the access token only
kyomei import --config-dir DIR          # move DIR's existing login into the vault, leave a badge
kyomei redeliver                        # rewrite every badge with under an hour left (exit 2: none)
kyomei quota --refresh                  # each account's plan, 5 h / weekly / per-model use, pace
                                        # bars, login health, folders taking it (● running)
kyomei policy --config-dir DIR --five-hour 90 --weekly 90
                                        # DIR moves to the account with the most room at 90 %
kyomei tick                             # the timer's run: redeliver, read due usage, swap
kyomei forget --config-dir DIR          # stop serving DIR, e.g. a scratch dir you deleted (exit 2: not listed)
kyomei switch work                      # the host's own Claude Code now uses work -- the active
                                        # account (exit 2: already); tN takes a team account
kyomei bind --config-dir DIR work       # DIR uses work (--active: follows the active account,
                                        # --own-login: kyomei takes its badge out
                                        # and writes nothing there)
kyomei deliver --config-dir DIR         # DIR gets what it is bound to; unbound, the active account
kyomei disable work                     # out of the automatic swap and picks; still renewed, still
kyomei enable work                      # an explicit choice
kyomei hold --config-dir DIR --for 4h   # no automatic swap moves DIR until then (--off: now; --list)
kyomei prune                            # records of folders that no longer exist; --apply drops them
kyomei export work --out F              # move work to an encrypted file; it stops renewing here
kyomei export --access-only --out F     # copy every account's badge; nothing changes here
kyomei restore F                        # merge an export into this vault (exit 2: nothing newer)
kyomei reactivate work                  # let an exported account renew here again
kyomei restore --host 3                 # give ~/.claude account 3's full login back (refresh token
                                        # included); kyomei stops renewing it (exit 2: already)
kyomei move-dir OLD NEW                 # a folder moved: show which records would follow it;
kyomei move-dir OLD NEW --apply         # re-key them (exit 2: nothing recorded under OLD)
```

`add` is a separate login, not a copy: a copy shares one single-use refresh token and kills its
twin, a second login is a token family of its own. `import` and `deliver` refuse the host's own Claude Code
(`~/.claude`, or `$CLAUDE_CONFIG_DIR`); `switch` is what writes it. The first `switch` moves the
host's own login into the vault, so the host is left holding a badge and the refresh token lives in
one place; the switch takes Claude Code's own three locks, so it is safe beside a running session. One case is refused (exit 3): while the host still holds
its own full login, a `switch` with a Claude Code running on `~/.claude` would leave that session and
the vault sharing one single-use refresh token, so kyomei names the PIDs and asks you to close them
first. Once the host holds a badge, switching beside a running session is fine.

**Leaving kyomei.** `restore --host REF` is the way back: the host's Claude Code gets REF's whole
login -- the one the first `switch` adopted, usually -- refresh token included, and keeps working
with no kyomei timer behind it. Because a refresh token is single-use, the vault stops renewing REF
from then on (`list` shows it `exported`); a later `switch` takes it back. What the host files held
is copied to `$XDG_STATE_HOME/kyomei/host-backups/` first. It refuses a host that has a full login
kyomei did not write (a `claude /login` since -- restoring would end it) and, without `--force`, an
account other folders or team members still take, because they would lose it within hours.

**A moved folder.** kyomei keys deliveries, bindings, policies and team folders by the folder's path.
When a Zeo project moves, its Claude Code folder does too: `move-dir OLD NEW` lists the records that
would follow it and `--apply` re-keys them (folders under OLD move too). It never moves anything on
disk and never touches Zeo's or Claude Code's own files. `contrib/systemd/` has a `--user` timer that runs `tick` every minute (it ran `redeliver` every ten
minutes until 0.5.0; the unit kept its name).

**The automatic swap** moves a folder in place: `tick` rewrites the badge under Claude Code's
locks and a running session uses the new account on its next request -- proved live on
2026-12-03 (`docs/briefing/scripts/inplace-swap-probe/`), no restart. Usage is read once per
account per machine, every 5 min (2 min while a window is past 70 %, up to 30 min after a 429),
and cached in `$XDG_STATE_HOME/kyomei/quota.json`; policies live in
`$XDG_DATA_HOME/kyomei/policy.json`. The target is the account in the policy's pool that would lose the most
quota at its weekly reset -- the room left in the watched windows, per hour to that reset -- among
those at least 10 points under the current one, never within 5 min of the last swap; with no such
account the folder stays and the policy is marked exhausted (`policy --list`, event
`quota-exhausted`).

**A long task** is protected with `hold --config-dir DIR --for 4h`: until then no automatic swap moves
the folder, and one that follows the active account stays when that changes, then catches up. A
command that names the folder (`deliver REF`, `bind`) still moves it. The hold ends by time alone.

**What the swap never picks on its own** (0.11.0; an account you name by hand is always taken):

- An account with **paid extra usage** on, or not known to be off. `policy --config-dir DIR
  --allow-extra-usage` lifts it for one folder. It picks the target only: a folder whose own
  account fills, with nowhere to go, stays there, and is billed if that account has extra usage on.
- An account whose **login is refused**: a 401 that a freshly renewed token gets too. It is paused
  (`quota`, a desktop notice, event `account-paused`) until a read succeeds or you log in
  again. A 403 may mean other things, so it pauses nothing.

**Several people on one account** is the pattern reported before account bans. `team list`,
`team approve`, `team assign` and `team invite` name every account two or more machines take (a
member seen in the last day, or a folder of this machine). It warns; it blocks nothing.

**Which account a folder uses** is kyomei's to say, not a frontend's (0.9.0, hub
`docs/ACCOUNTS-SYNC-PROPOSAL.md`). A folder is bound to an account, to the *active* one -- the
account the host's Claude Code holds, set with `switch` -- or to its own login. A `deliver` that
names an account binds the folder to it; one that names none writes what the folder is bound to,
and an unbound folder follows the active account from then on, so a later `switch` moves it too.
Bindings and disabled accounts live in `$XDG_DATA_HOME/kyomei/placement.json`, outside the vault, so
an older kyomei writing the vault cannot drop them. A binding remembers the account's identity: when
its account leaves -- removed, or the slot now holds another login -- the folder is not moved behind
your back; `list` names it, `list --json` carries it in `orphanedBindings` with the accounts of the
same e-mail as `candidates`, and `deliver` refuses it with the `bind` that fixes it. `list --json`
also answers `activeAccount` (`"2"`, or `"t4"` for a team account), `disabled` per account,
`folders` (binding and what each holds) and `watchPaths`, the files a frontend watches to re-read.

A folder with a login of its own keeps it: `deliver` stores that login in the vault before it writes the
badge, and says which account it became. With a Claude Code running on it, `deliver` refuses (exit 3).
`bind` fails when the folder's badge could not be written; the binding itself is recorded.

A login lasts about 30 days. From three days before its end kyomei says so once a day, and `list --json`
has it as `loginExpiresAt`. An account no folder uses is renewed too: the timer reads its usage.

When a renewal fails, the account says so: `kyomei list --json` carries `needsLogin` and the
failure's code, `kyomei deliver --json` prints `{"error":{"code":"needs-login","account":N}}`
with exit 3, and the desktop is told -- through zeo-systray's socket when it runs, else
`notify-send` -- when an account needs a fresh `kyomei add`, or when renewals keep failing with
under half an hour left. At most once a day per account; `KYOMEI_NO_NOTIFY=1` turns it off. A
notice names the account by number and alias, never by e-mail.

`export` writes a file encrypted under a passphrase (argon2id, then AES-256-GCM), asked twice on
the terminal or read with `--passphrase-file FILE` (`-` for stdin) -- never from an argument. A full
export *moves* the accounts, because a refresh token is single-use: two vaults renewing the same
account log each other out. So the exported accounts stop renewing and delivering here (`list`
shows `exported`, `renew`/`deliver` exit 3) until `restore` brings them back or `reactivate` says
the other copy is gone. `--access-only` copies badges instead: the receiver can use each one until
it expires and never renews it. `restore` never downgrades an account that can renew to a badge, and
never replaces a token with an older one.

`backup` is the copy for the day the machine is lost, and it is not an export: nothing moves, the
accounts keep renewing here.

```sh
rclone config                                           # once: a remote for Drive, B2, S3...
kyomei backup setup --to gdrive:kyomei --passphrase-file ~/.config/kyomei/backup.pass
kyomei backup status                                    # last backup, whether it is current, last drill
kyomei backup drill                                     # download the newest, open it, restore it into a scratch vault
kyomei restore kyomei-backup-….json                     # on the new machine, after `rclone copy`
```

After `setup`, `kyomeid` (and `kyomei tick`, for a machine without it) takes a new backup whenever
the vault changed -- in practice after every renewal, because a refresh token is single-use and a
copy older than the last renewal restores a dead login. The file carries the accounts, the approved
members and the epoch, so a restored coordinator is one its members accept. Keep the passphrase
somewhere other than this machine; the file holding it must be mode 0600. An account that was
renewed after the newest backup comes back with a dead refresh token: `kyomei add` logs it in again.

### A team (coordinator and members)

One machine -- the coordinator -- keeps the vault and runs `kyomeid serve`; the others are members
that receive badges only. The refresh token never leaves the coordinator; every badge leaves it
sealed to the member's own key (HPKE), so whatever carries it -- a Cloudflare tunnel, a tailnet, a
LAN -- sees ciphertext. Design and threat model: [`docs/TEAM-COORDINATOR-PROPOSAL.md`](docs/TEAM-COORDINATOR-PROPOSAL.md).

```sh
# coordinator
kyomeid serve --listen 127.0.0.1:7650            # contrib/systemd/kyomeid.service
cloudflared tunnel --url http://127.0.0.1:7650   # or a named tunnel on your hostname, behind Access
kyomei team pending                              # name and pairing code of each join request
kyomei team approve K7Q-4XZ --accounts work      # after the member reads you the same code
kyomei team revoke ana                           # remove a member; its accounts are renewed, which kills its badge

# member
kyomei join https://kyomei.example.com --name ana \
  --access-id ID --access-secret-file secret     # the Access pair only if Access is in front
kyomei pull --watch                              # contrib/systemd/kyomei-pull.service
kyomei status                                    # coordinator reachable? badges left? watch running? (exit 1: needs you)
```

The shorter way in is an invite: one line to send and a code to say.

```sh
# coordinator: prints the line on stdout and the code on stderr
kyomei team invite ana --accounts work --access-id ID --access-secret-file secret
# member: pastes the line, types the code it was told
kyomei join --invite kyomei1.gkhl…
kyomei pull --watch
```

The line is ciphertext; its key comes from the code, so send the line by any message and say the
code -- never both in the same place. It works once, for 24 hours (`--valid`), and a valid join is
approved at once with the invite's accounts (`--confirm` keeps `team approve`). A member that
joined this way also checks every answer against the coordinator's key the invite carried.

`pull` writes the host's Claude Code (or `--config-dir DIR`) and refuses a directory that holds a
login of its own; `pull --import-own` keeps that login in the member's own vault first (close
Claude Code on the folder before running it). `--watch` holds a long-poll open and rewrites the badge within seconds of each
renewal on the coordinator -- a renewal revokes every earlier access token, so this is what keeps
members working through it. A member refuses a coordinator answering with an older epoch than it
has seen. Revoked or never approved: exit 3.

Each folder pulled into is remembered, and one `kyomei pull --watch` with no `--config-dir` keeps
all of them current. A folder has one owner: `deliver REF --config-dir DIR` hands a team folder
to one of the member's own accounts, `pull --config-dir DIR` hands a local folder to the team,
and both say so; nothing automatic moves one. `kyomei list` shows the team's accounts as `t1`,
`t2`…, which `deliver` also takes.

A team folder can have a policy like any other: `kyomei policy --config-dir DIR --five-hour 90`
makes the watch move it to another of the member's team accounts when the 5-hour window reaches
90 %. The numbers come from the coordinator (`/v1/quota`), which reads usage for the accounts its
members receive; a member never asks the provider about a team account. `--pool team,own` lets
the folder also move to one of the member's own accounts, and back -- opt-in, since it spends the
member's own quota to cover the team's.

A member machine keeps its two private keys and its Access secret in the desktop keyring (the
Secret Service: gnome-keyring, KWallet, oo7), not in `member.json`; a file from 0.7.0 is moved on
the first run. kyomei never pops an unlock prompt: with the keyring locked a `pull` exits 3 and
`pull --watch` waits. On a machine with no keyring, `join --store-file` keeps the keys in
`member.json` (0600) and every run says so.

Both sides state a protocol number and refuse a peer below their minimum, so a release that fixes
something on the wire retires every older peer at once: the coordinator and the members upgrade
together, and whoever is behind is told which release to install (exit 3).

The coordinator has to be reachable all day, because a badge lasts hours and nothing else renews
it. `kyomeid` therefore blocks suspend while members hold badges (`systemd-inhibit --list` shows
the lock and its reason; `--inhibit-sleep=false` opts out) and warns when linger is off -- run
`loginctl enable-linger` once so the service outlives your logout.

With the application named once -- `kyomei team access --account-id ID --app-id ID`, and a
Cloudflare API token in the keyring under `service=cloudflare account=kyomei-access` (Access: Apps
and Policies Edit, Access: Service Tokens Edit) -- `team invite` makes each member's service token
and its policy itself, and `team revoke` removes them.

**Cloudflare, once:** create a named tunnel (`cloudflared tunnel create kyomei`), route a hostname
to `http://127.0.0.1:7650`, and put a Cloudflare Access application in front of it with a
*Service Auth* policy -- one service token per member, handed to them with the address. Access is
a second lock at the edge; kyomei's own signatures are the first, and work without it.

**Several coordinators, one renewer (A2, not deployed).** `kyomeid serve --arbiter URL` keeps the
renewal baton in the arbiter -- a Cloudflare Worker with one Durable Object, in [`arbiter/`](arbiter/)
-- instead of in this machine's vault, so coordinators on different machines race for it and exactly
one renews; the others exit 3 until its lease ends or it stops cleanly. The arbiter holds no account
credential, only who has the baton, until when, and under which epoch. Each coordinator signs its
requests with an Ed25519 key of its own (`$XDG_STATE_HOME/kyomei/arbiter.key`, 0600); the arbiter
admits only the public keys listed in its `HOLDER_KEYS`:

```sh
kyomeid arbiter-key                               # on each coordinator: the key to list
# arbiter/wrangler.toml: HOLDER_KEYS = "KEY1,KEY2"; then deploy it yourself (wrangler deploy)
kyomeid serve --arbiter https://arbiter.example.dev --tunnel-url https://r-a1.example.dev
kyomeid roster --arbiter https://arbiter.example.dev   # the holder, each coordinator and member, online or not
```

With `--tunnel-url` -- this machine's own tunnel -- members use the arbiter's address instead: it
forwards each member request (`/v1/join`, `/v1/badges`, `/v1/wait`, `/v1/quota`, `/healthz`,
`/readyz`, nothing else) unchanged to the tunnel of whichever coordinator holds the baton, and answers
503 `no-holder` when none does. An answer from the holder's edge rather than its kyomeid -- an Access
refusal, a tunnel down -- becomes 403 `refused-at-holder` or 502 `holder-unreachable`, so the tunnel's
name never reaches the caller. The member's Cloudflare Access headers are relayed as they came, so
each holder's tunnel keeps its Access application admitting the members' service tokens; the Worker
stores no secret. Leave Access off the arbiter's own hostname: the holder's Access does the checking.
A member the holder answered is noted in the roster, at most once a minute; `kyomeid roster` shows it
online when seen within 3 minutes, named from this machine's vault.

`arbiter/wrangler.toml` turns on `global_fetch_strictly_public`: without it a Worker's `fetch()` to
a host in its own zone goes straight to the origin, past WAF and Access, and the arbiter and the
tunnels share a zone -- the holder's Access would never check the member's token. A `--tunnel-url`
on the arbiter's own host is refused (the Worker would call itself). The flag does nothing under node
or a local workerd: only a deployed run proves Access still refuses a member without a valid token.

**The arbiter's address is open, and its quota is shared.** With no Access on it, anyone on the
internet can send it requests, and on the free plan every one of them counts against the account's
100,000 Worker requests a day (reset at 00:00 UTC). Once they are spent Cloudflare answers error 1027
until the reset, and both the route and the baton's renewal stop: members get no badges, and the
holder stops renewing when its lease runs out. To narrow this:

- Serve the Worker on a custom domain of the zone (a Custom Domain or a route), never on workers.dev.
  `wrangler.toml` sets `workers_dev = false` and `preview_urls = false`: the zone's rules do not
  cover the `*.workers.dev` address or preview URLs, where requests would go unthrottled.
- Add one rate-limiting rule on the zone (Security > WAF > Rate limiting rules) for the arbiter's
  hostname, counting by IP. The free plan allows one rule, a 10 s period and a 10 s block: set the
  request count a little above what one coordinator or member sends in 10 s. It reduces what one
  address can spend; it does not stop many addresses, so the quota can still run out.
- Watch the Worker's daily request count in the dashboard; the paid plan has no daily cap.

The Worker has been run only under node by the tests, never in workerd or on Cloudflare: that Access
admits a member's token on the Worker's forwarded request, and that a 90 s `/v1/wait` passes through
it, are unproved.

The vault is `$XDG_DATA_HOME/kyomei/vault.json` (AES-256-GCM); its key is
`$XDG_CONFIG_HOME/kyomei/vault.key` (0600), in another directory so a copy of the data alone carries
no key. `KYOMEI_VAULT` and `KYOMEI_KEY` override both.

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

The arbiter tests run `arbiter/worker.js` under `node`; without `node` on `PATH` they fail, naming it.

`go test -race` needs cgo, which is why the gate sets `CGO_ENABLED` per stage rather than globally.

**`staticcheck`, `gitleaks` and `opengrep` must be on `PATH`.** A missing one fails the gate by name
with its installation command, rather than skipping quietly.

## Layout

```
cmd/          the three binaries: kyomei (CLI), kyomeid (daemon), kyomei-hook
arbiter/      the arbiter Worker (plain JS, no dependency) and dev.mjs, its local stand-in for tests
internal/     ten packages, one responsibility each — see docs/overview/04-structure.md
testdata/     synthetic credential templates; never a real token, not even an expired one
scripts/      check.sh, the gate itself; build-release.sh, the release archive (x86-64-v1)
.githooks/    pre-push, which runs it
```

The boundaries between those packages are enforced by `architecture_test.go`, not by this paragraph:
`internal/credential` may not reach anything network-shaped, the token endpoint may appear only in
`internal/refresh`, `runtime` only in `internal/platform`, and nothing under `internal/` writes to
stdout. Boundaries stated in a document erode; boundaries with a red test do not.

## Contributing

Everything written in this repository is in English — code, comments, identifiers, error messages,
commit messages. `docs/overview/` and `docs/briefing/` included: they were the one exception, in
Portuguese, until their translation on 2026-12-17.

Run `make check` before pushing. It runs anyway via the pre-push hook, once `make hooks` has been run.

## License

Apache-2.0 — see [`LICENSE`](LICENSE).
