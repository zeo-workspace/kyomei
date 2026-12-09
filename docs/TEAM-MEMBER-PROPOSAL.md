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

## 4. M3 — a folder with the member's own login

When `pull` or `join` meets a folder holding a login kyomei did not write:

```
kyomei: /home/nei/.claude holds your own Claude login (you@example.com).
kyomei: import it into your keyring first -- it stays yours and kyomei keeps it renewed:
          kyomei import --config-dir /home/nei/.claude
        then choose what this folder uses: `kyomei pull --config-dir …` (team) or
        `kyomei deliver REF --config-dir …` (one of yours). Or pull into another --config-dir.
```

`pull --import-own` does both steps in one, after a confirmation on a terminal. Nothing is ever
overwritten without the import having succeeded first.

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

## 7. Smaller changes

- `team revoke NAME` rotates by default (ends the badges the member holds); `--keep-badges` for the
  old behaviour. A removed person keeping hours of access is the surprising default.
- `kyomei status` on a member: coordinator reachable or not, last badge, time left on each folder's
  badge — the question a member asks when the leader's desktop is asleep.

## 8. The contract Zeo will consume (later)

Zeo keeps calling the CLI with `--json`; no cryptography in Zeo:

| Zeo surface | kyomei call |
|---|---|
| accounts page and per-project picker (both roles) | `list --json` — own and team accounts, `source` tells them apart |
| a project on a team account | `deliver t4 --config-dir <project folder> --json` |
| "Join a team" field | `join --invite - --code-file -` |
| leader's team page | `team pending/list --json`, `team invite --json`, `team assign`, `team revoke` |
| the member's health | `status --json` |

## 9. Phases

| Phase | Delivers | Gate |
|---|---|---|
| **M1** | member secrets in the Secret Service, migration, `--store-file` | unit (fake bus) + a live run on the member; `member.json` greps clean of the three fields |
| **M2** | `team invite`, `join --invite`, proof, coordinator pin | integration over loopback; a wrong code fails, a reused invite fails, a replayed proof fails; one live invite through Access |
| **M3** | import suggestion and `--import-own` | the first member's case reproduced: own login preserved in the vault, folder written |
| **M4** | folder map, multi-folder watch, `list`/`deliver` with team accounts | two folders, one renewal, both rewritten; `redeliver`/`tick` never touch a team folder; a manual `deliver` moves it and says so, and the next renewal leaves it alone |
| **M5** | `/v1/quota`, team pool swap | a swap between two assigned accounts measured; no usage call from the member |

Each phase is a release of kyomei; the leader and every member move together (the 0.4.0 rule:
a writer that does not know a field drops it).

## 10. Open

- D-Bus library (§2): godbus or `secret-tool`.
- Invite validity default: 24 h proposed.
- Whether the Cloudflare API token for `team invite` is worth keeping on the leader's machine at
  all, versus creating each service token by hand once per member.
