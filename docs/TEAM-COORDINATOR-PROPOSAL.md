# Proposal — a team coordinator reachable through a tunnel

**Status:** accepted and implemented on 2026-12-02 without a story, at the operator's request:
P1 (pair and pull), P2 (push) and P3's code (revocation with `--rotate`, health and readiness,
`contrib/` units); `make check` green, plus a smoke test of the real binaries on loopback. **Not
run:** P0's live probes, a real Cloudflare tunnel (the domain is still to be bought), and P4. It reopens one written decision —
[`overview/02-architecture.md` §5](overview/02-architecture.md#5-the-mesh), *"Tailscale, not
Headscale"* — and otherwise builds on the architecture as written: one designated coordinator, the
refresh token never leaves it, badges are the only credential that travels.

**Operator decisions this follows (2026-12-02):** the members are other people, not only the
operator's machines; the coordinator is `kyomeid`; the transport is **agnostic**, published first
through **Cloudflare Tunnel + Access** (`cloudflared` is already installed), with Tailscale left
possible without code changes; joining works like AnyDesk — the operator hands out an address and
confirms each person with a code.

The risk posture of sharing subscriptions between people is recorded once, in
[`overview/01-product.md` §6](overview/01-product.md#6-risk-posture), and is not restated here.

---

## 1. What changes, and what does not

| Stays as written | Changes |
|---|---|
| One designated coordinator; no election ([02 §4.1](overview/02-architecture.md)) | The coordinator is reachable over the public internet, behind a tunnel, instead of only inside a tailnet |
| The refresh token never travels — not encrypted, not in failover | Badges travel **encrypted to each member's key**, so the transport never holds a usable token |
| Epoch in the state from the first commit, client-side fencing ([02 §4.2](overview/02-architecture.md)) | Member identity is a key pair kyōmei manages, not a Tailscale node identity |
| The vault backup goes out of band (I-19) | Revocation is kyōmei's (`team revoke`), with Cloudflare Access as a second, independent lever |

**Why the transport cannot be trusted with the badge.** Cloudflare terminates TLS at its edge: an
HTTPS request through a tunnel is plaintext inside Cloudflare. A badge sent as-is would be readable
there — the I-9 problem, moved to a third party. Encrypting the badge to the member's public key at
the application layer makes the transport carry ciphertext only, and is what makes it
interchangeable: `cloudflared`, `tailscale serve` or a LAN address all see the same bytes.

---

## 2. The shape

```
member machine                         Cloudflare edge                    coordinator (operator)
──────────────                         ───────────────                    ──────────────────────
kyomei pull ──HTTPS──► Access (service token, per member) ──tunnel──► kyomeid @ 127.0.0.1:7650
   ▲   │                                                                   │ vault (refresh tokens)
   │   └─ signed request (Ed25519, member key)                             │ EnsureFresh / renew
   └──── badge sealed to the member (HPKE, X25519) + epoch ◄───────────────┘
writes ~/.claude/.credentials.json with the existing deliver path (locks, merge, atomic write)
```

`kyomeid` listens on loopback only. The tunnel (or `tailscale serve`) is the only way in; nothing is
bound to a public interface and no port is opened.

---

## 3. Pairing — the AnyDesk part

```
operator:  kyomei serve                                     # kyomeid on 127.0.0.1:7650
           (cloudflared publishes https://kyomei.<domain>)
member:    kyomei join https://kyomei.<domain> --name ana
           → creates the member keys locally, sends the public halves, prints:  K7-4QX
operator:  kyomei team pending                              # ana   K7-4QX   2 min ago
           kyomei team approve K7-4QX --accounts work,2     # after ana reads K7-4QX to you
member:    kyomei pull --watch                              # a systemd --user service from now on
operator:  kyomei team revoke ana [--rotate]                # her next request is refused
```

- **The code is the key's fingerprint**: the first 30 bits of SHA-256 over both public keys,
  base32. Comparing it out of band — voice, a message — is what stops someone between the member
  and the coordinator from enrolling their own key under her name. It is short because a human
  reads it; it is enough because a pending request expires in 15 minutes and the operator sees
  every one of them.
- **Member keys**: an Ed25519 key to sign requests and an X25519 key to receive badges, both
  generated on the member machine (`$XDG_CONFIG_HOME/kyomei/member.key`, 0600). The private
  halves never leave it.
- **Pending requests** are capped (default 5) and expire after 15 minutes; the join endpoint is
  rate-limited. Cloudflare Access in front means an anonymous visitor cannot reach it at all.

---

## 4. The protocol

| Endpoint | Who | Does |
|---|---|---|
| `POST /v1/join` | anyone past Access | stores a pending member `{name, signPub, encPub}`, answers the code |
| `GET /v1/badges` | an approved member, signed | for each account assigned to her: `EnsureFresh`, then the badge sealed to her `encPub` |
| `POST /v1/report` | an approved member, signed | session counts, and token totals if that machine turned them on (§8.3) |
| `GET /v1/wait?version=N` | an approved member, signed | long-poll, ≤ 90 s: returns when the badge version moves past `N` |
| `GET /healthz`, `/readyz` | the tunnel, local checks | never 5xx on an empty pool (I-13) |

**Request signature.** `Authorization: kyomei <memberID>:<ts>:<nonce>:<sig>`, where `sig` is
Ed25519 over `method \n path \n sha256(body) \n ts \n nonce`. The server rejects a `ts` more than
60 s away and a nonce seen in the last 120 s. mTLS is not an option behind a tunnel: Cloudflare
terminates TLS, so the client certificate would be Cloudflare's to check, not kyōmei's.

**Badge envelope.** HPKE (RFC 9180, `crypto/hpke` in the Go 1.26 standard library):
DHKEM(X25519), HKDF-SHA256, AES-256-GCM, with `info = "kyomei-badge-v1" | epoch | memberID`, so a
badge sealed for one member, or one epoch, does not open as another. Inside: the badge block
exactly as `credential.Badge` produces it (I-2), the identity block (I-8), `expiresAt`, `epoch`.

**No new dependency.** Ed25519, X25519, HPKE and HKDF are all standard library.

---

## 5. Renewal, revocation and the one gap that needs measuring

A renewal on the coordinator **revokes every access token issued before it** — measured 2026-11-28
against the real endpoint ("OAuth token revoked"). So the moment the coordinator renews an
account, every member holding that account's previous badge is holding a dead token.

- **The fix is push, not a faster poll.** Members keep a `/v1/wait` long-poll open; the coordinator
  bumps the badge version on every renewal and the member pulls within seconds. A 90 s long-poll
  stays under Cloudflare's 100 s origin timeout for proxied requests.
- **The residual gap** is the time between the renewal and the member's write — the request
  round trip, plus a member that was offline. What Claude Code does with a request in flight across
  that moment is **not measured**; it is the first probe of P0 (§8).
- **Revocation is the same mechanism used on purpose.** `team revoke ana` refuses her next request;
  `--rotate` also renews her accounts, which kills the badge she already holds. Everyone else on
  those accounts re-pulls through the long-poll. Without `--rotate`, her badge lives until it
  expires (5–8 h).
- **Cloudflare Access** is the second lever: deleting her service token cuts her at the edge even if
  kyōmei were misconfigured. Neither lever depends on the other.

---

## 6. Epoch and fencing, from the first commit

As written in [02 §4.2](overview/02-architecture.md): `kyomeid` reads the epoch from the vault and
increments it on start; every badge carries it; a member refuses a badge with an epoch lower than the
highest it has seen. With one coordinator behind one hostname, the case that needs it is the manual
failover — a restored coordinator that comes back while the old one still answers. The startup
guard (ask the mesh, exit 3) becomes *ask the hostname*: a second `kyomeid` behind the same tunnel
sees the higher epoch on `/readyz` and refuses to start.

---

## 7. Threat model

| If this is compromised | The attacker gets | Contained by |
|---|---|---|
| Cloudflare, or the tunnel | ciphertext, member names, timing | HPKE to the member key; no refresh token on the wire |
| A member machine | that member's badges until revoked | `team revoke --rotate`; Access token deleted |
| A replayed request | nothing new | timestamp window + nonce cache |
| Join spam | pending entries, capped and expiring | Access in front; rate limit; operator approval |
| The coordinator | every account — as today | backup with rehearsed restore (I-19); this proposal adds no new path to it |

**What this does not defend against:** a member who copies a badge out of her own
`.credentials.json` and hands it on. Nothing on the client side can; the badge's 5–8 h life and
`--rotate` bound the damage.

---

## 8. Phases

| Phase | Delivers | Gate |
|---|---|---|
| **P0 — probes** | Tunnel round trip and long-poll through Cloudflare (100 s limit); Claude Code's behaviour when its badge is revoked mid-request and rewritten seconds later | pasted probe output, CLI version recorded |
| **P1 — pair and pull** | `serve`, `join`, `team pending/approve/list/revoke`, `pull` (one-shot), signed requests, HPKE badges, epoch in state | unit + integration over loopback; a second vault never receives a refresh token (asserted) |
| **P2 — push** | `/v1/wait` long-poll, `pull --watch` as a `--user` service | a renewal reaches a member in seconds, measured |
| **P3 — operate** | `--rotate` revocation, health/ready endpoints, `contrib/` units for `kyomeid` and the member service, Cloudflare setup notes | revocation drill pasted |
| **P4 — other transports** | `tailscale serve` and LAN, documented, same binary | a pull over each |

Roadmap rows this would close or advance: 3.1 (transport — through a tunnel instead of a mesh), 3.2
(epoch and fencing), 3.5–3.6 (badges, now remote), 3.7–3.9 (invitation and revocation), 3.10
(encrypted distribution), 3.14 (`serve`, `join`, `team`). S5 is replaced by P0.

---

## 8.1 P0, measured — through a Cloudflare quick tunnel (2026-12-02)

`kyomeid serve` on loopback with a sandbox vault (two synthetic accounts, `--check-every 24h` so
nothing reached the real token endpoint), published with `cloudflared tunnel --url` (2026.11.0,
an anonymous `*.trycloudflare.com` hostname — no account, therefore no Access), and a member on
the same machine reaching it only through that hostname.

| Probe | Result |
|---|---|
| `/readyz` through the edge | 200 in 0.73 s (first request), then ~0.1 s |
| `join`, then `pull` | 0.18 s and 0.13 s; the pull before approval answered 403 → exit 3 |
| The badge written on the member | access token present, `refreshToken` absent |
| A `/v1/wait` held for the full 90 s | **200 after 90.0 s — no 524**: the hold fits under Cloudflare's 100 s |
| Push: `team assign` on the coordinator → new badge in the member's file | **1.3 s** (bounded by the 2 s `WaitPoll`) |
| A second `kyomeid --public-url <the hostname>` | refused, exit 3, `startup-guard-blocked`; the epoch stayed 1 |
| `team revoke` with `pull --watch` running | the watch ended on `unknown-member` |
| After stopping the tunnel | the hostname answers 530 |

**Then with a real account** (2026-12-02, Claude Code 2.1.334, `claude-haiku-5-5`): `kyomeid` on
loopback over the operator's own vault, a member in a scratch `CLAUDE_CONFIG_DIR` with
`pull --watch`, and `claude -p` running a task of three API calls separated by 25 s sleeps.

| UTC | |
|---|---|
| 23:37:35 | the task starts on the member's badge |
| 23:37:45.2–45.7 | `kyomei renew 3` — a real rotation; the access token the session holds is revoked (measured 2026-11-28) |
| 23:37:46.2 | `pull --watch` writes the new badge, 0.5 s after the renewal |
| 23:38:07 | the session's next API call, 22 s after the revocation — **succeeds** |
| 23:38:33 | the final call answers; `is_error: false` |

**The session crossed the revocation with no error surfaced.** Not distinguished: whether Claude
Code re-read the file on its own or met a 401 and re-read it then. The same renewal rewrote the
account's six local directories. The pairing request before approval, the approval and the
revocation of the probe member all ran against the real vault, which ends at epoch 1 with no
member.

**Found on the way — a release constraint:** kyomei 0.3.0 reads a vault written by this version,
but *writing* it drops the fields it does not know — `epoch`, `members`, `exportedAt`. A coordinator
must not share its vault with a 0.3.0 that writes (the redelivery timer, or Zeo's `deliver`): the
first such write forgets every member. Upgrade every writer together.

## 8.2 Access in front, measured — `kyomei.zeoeditor.dev` (2026-12-09)

A named tunnel (`kyomei`, ingress `kyomei.zeoeditor.dev` → `127.0.0.1:7650`), the Access
application `kyomei coordinator` (self-hosted, `service_auth_401_redirect` on) with one
`non_identity` policy naming one service token, and `kyomeid serve --public-url
https://kyomei.zeoeditor.dev` (0.7.0) on the real vault. The member ran on the same machine with its
own `XDG_CONFIG_HOME`/`XDG_DATA_HOME`/`XDG_STATE_HOME`; cloudflared 2026.11.0.

| Step | Result |
|---|---|
| `kyomeid` start | coordinator role taken, epoch advanced to 2 |
| `GET /healthz` without a service token | **401** from Access — the request never reaches `kyomeid` |
| `GET /healthz` and `/readyz` with the service token | 200 |
| `join … --access-id --access-secret-file` | `POST /v1/join` → 201; the same code on the member and in `team pending` |
| `team approve CODE --accounts 2`, then `pull` | badge written, `accessToken` present, `refreshToken` absent, epoch 2 |
| `team revoke` (no `--rotate`), then `pull` | exit 3, *the coordinator does not know this member* |
| policy and service token deleted, the same request | **302** to the Access login — cut at the edge; the app is left with no policy, which denies everyone |

Two things the drill taught: the health endpoints are `/healthz` and `/readyz`, not under `/v1/`;
and an API token for Access with a *Client IP Address Filtering* rule that does not match the
caller answers `10000 Authentication error`, exactly like a token with no permission at all.

## 8.3 People, and what their machines report (2026-12-24)

A member is one machine: one key pair. A **person** may have several, and it is people that
matter to an account, so a member may carry a person (`team person`, `--person` on `invite` and
`approve`; none means the member is its own). `me` is the operator, whose machine is this one.

`POST /v1/report` is how a member's `pull --watch` says what its machine does, once a minute at
most. It was added without raising the protocol: an older coordinator answers 404, and the member
asks again when that coordinator restarts, or after six hours.

| Part | Sent | What it is |
|---|---|---|
| `sessions` | always | live Claude Code sessions per team account; a count stands for 10 minutes |
| `usage` | only after `kyomei report-usage on` **on that machine** | whole days (UTC), per account and model: input, output, cache-read and cache-write tokens |

- **Numbers only.** The counter reads four things of a transcript line: message id, model, time and
  usage numbers. What it keeps on the member's disk names files and messages by hash.
- **Totals, not increments.** A report replaces the days it names, so one lost or sent twice
  changes nothing.
- **The account comes from kyomei's own history** of what each folder held, kept from the moment
  the choice is made; a change nothing recorded is counted as account 0, unknown.
- **A member can only write its own numbers.** Who is reporting is the signature's; accounts not
  assigned to it are left out, and every size and number is bounded before anything is kept.
- The coordinator keeps reports in `team-reports.json` beside its usage cache, 90 days, never in
  the vault. Nothing in them is a price or a limit.

## 9. Operator answers (2026-12-02)

| Question | Answer | Consequence |
|---|---|---|
| Hostname | **open** — a new domain will be bought for it. **Decided 2026-12-09: `kyomei.zeoeditor.dev`**, no purchase; a path (`zeoeditor.dev/kyomei/`) was rejected because the site's Worker owns that hostname and the routes and signatures assume the root | P0–P2 run over loopback; the hostname is needed from P3 |
| Access policy | **one service token per member** | the pull sends `CF-Access-Client-Id`/`-Secret`; the member stores them 0600 beside `member.key`; deleting a token cuts that member at the edge |
| Assignment | **a fixed set per member**, given at `team approve --accounts` | no dependency on Stage 2's strategy work; `team assign NAME REFS` changes it later |
| Where `kyomeid` runs | **this desktop** | renewal stops while it is off or suspended; members keep working on delivered badges for what is left of their 5–8 h. The `kyomeid` unit should start with the session and the health endpoint should say when the last renewal ran |

Still open: the domain. Nothing else blocks P0.
