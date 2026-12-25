// The kyomei arbiter (docs/TEAM-MEMBER-PROPOSAL.md §10.2, phase A2): a
// Cloudflare Worker and one Durable Object that hold the renewal baton for
// several coordinators. It holds no account credential -- only who has the
// baton, until when, under which epoch, and the last request time per key.
//
// Every request is signed by a coordinator's Ed25519 key. Admitted are the keys
// listed in HOLDER_KEYS (comma-separated, base64url of the 32-byte public key)
// -- the leaders -- and the successors a leader names. The holder IS the key: a
// coordinator restarted with the same key takes its own baton back at once.
//
//   POST /v1/baton/take     {"ts","ttlMs","floor","origin"}  -> {"arbiter","epoch","ttlMs","versions"}
//   POST /v1/baton/refresh  {"ts","ttlMs","epoch"}           -> {"epoch","ttlMs"}
//   POST /v1/baton/release  {"ts","epoch"}                   -> {}
//   POST /v1/baton/announce {"ts","epoch","account","from","fresh"} -> {"version"}
//   POST /v1/successors     {"ts","successors":[{"key","accounts"}]}   (a leader's key only) -> {}
//   POST /v1/roster         {"ts"}  -> {"arbiter","now","holder","versions","coordinators","members"}
//
// The announcement (phase A3): a refresh token is single-use and several
// machines hold a copy, so the holder announces each renewal BEFORE making it.
// The number it gets is the version of the token that renewal leaves behind. A
// copy with a lower version than the arbiter's may already be spent, whether
// or not the renewal landed, and is never used -- save by the machine that made
// that announcement and stopped before recording it, whose copy is all there
// is. "account" is a hash of the account's id; no token, name or e-mail ever
// comes here. A successor announces only the accounts it was named for, and has
// no say in the epoch ("floor"). It hears of every version: that is how it learns
// that a copy it still has was ended.
//
// "arbiter" is a random id made with the first state. The versions mean nothing
// to an arbiter that is another one, or lost its memory: by the id a coordinator
// tells, and does not go on as if nobody had renewed.
//
// The route: every other request on a member path (MEMBER_ROUTES) is forwarded
// unchanged to the holder's "origin" -- its own tunnel, named in its take --
// and the answer comes back unchanged. Members sign their requests for the
// coordinator, not for the arbiter; their Cloudflare Access headers are relayed
// as they came (the holder's Access checks them), and nothing is stored. A
// member the holder answered 200 is noted in the roster, at most once a minute.
//
// Headers: Kyomei-Key (base64url public key), Kyomei-Signature (base64url
// Ed25519 signature over "kyomei-arbiter-v1\n" + path + "\n" + body).
//
// Plain JavaScript with no dependency: the same file runs in workerd and,
// for the tests, under node (dev.mjs).

export const FORMAT = 1;
export const MAX_LEASE_MS = 10 * 60 * 1000;
export const CLOCK_SKEW_MS = 60 * 1000;
const MAX_BODY = 4096;
// The list of successors, which only a leader sends, names accounts too.
const MAX_LIST_BODY = 256 * 1024;
const BODY_WAIT_MS = 10 * 1000;
const DOMAIN = "kyomei-arbiter-v1\n";
const OPS = new Map([
  ["/v1/baton/take", "take"],
  ["/v1/baton/refresh", "refresh"],
  ["/v1/baton/release", "release"],
  ["/v1/baton/announce", "announce"],
  ["/v1/successors", "successors"],
  ["/v1/roster", "roster"],
]);
const MAX_ORIGIN = 512;
export const ROSTER_FORMAT = 1;
export const SEEN_EVERY_MS = 60 * 1000;
export const FORGET_AFTER_MS = 30 * 24 * 60 * 60 * 1000;
const MAX_MEMBERS = 1000;
export const MAX_ACCOUNTS = 256;
export const MAX_SUCCESSORS = 32;

// The member wire (internal/mesh): path -> the methods it takes.
const MEMBER_ROUTES = new Map([
  ["/v1/join", "POST"],
  ["/v1/badges", "GET"],
  ["/v1/wait", "GET"],
  ["/v1/quota", "GET"],
  ["/v1/report", "POST"],
  ["/v1/succession", "GET, POST"],
  ["/v1/handback", "POST"],
  ["/healthz", "GET"],
  ["/readyz", "GET"],
]);
// The paths a member signs: a 200 there means the holder knows the member.
const SIGNED_ROUTES = new Set(["/v1/badges", "/v1/wait", "/v1/quota", "/v1/report", "/v1/succession"]);
// Hop-by-hop headers (RFC 9110 §7.6.1) belong to one connection, not the request.
const HOP = ["connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "te", "trailer", "host", "content-length"];
const ACCOUNT_ID = /^[0-9a-f]{16}$/;
const MEMBER_ID = /^kyomei ([A-Za-z0-9_-]{1,64}):/;

function json(status, body) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function fromB64url(text) {
  const b64 = text.replace(/-/g, "+").replace(/_/g, "/");
  const bin = atob(b64 + "=".repeat((4 - (b64.length % 4)) % 4));
  return Uint8Array.from(bin, (c) => c.charCodeAt(0));
}

export function allowedKeys(env) {
  return new Set(
    String(env.HOLDER_KEYS || "")
      .split(",")
      .map((k) => k.trim())
      .filter(Boolean),
  );
}

async function verify(key, signature, message) {
  try {
    const raw = fromB64url(key);
    const sig = fromB64url(signature);
    if (raw.length !== 32 || sig.length !== 64) return false;
    const pub = await crypto.subtle.importKey("raw", raw, { name: "Ed25519" }, false, ["verify"]);
    return await crypto.subtle.verify({ name: "Ed25519" }, pub, sig, new TextEncoder().encode(message));
  } catch {
    return false;
  }
}

function field(body, name, { min = 0, optional = false } = {}) {
  const v = body[name];
  if (v === undefined && optional) return undefined;
  if (!Number.isSafeInteger(v) || v < min) {
    throw new BadRequest(`field "${name}" must be an integer >= ${min}`);
  }
  return v;
}

class BadRequest extends Error {}

// successorsField answers the list as key -> its accounts.
function successorsField(body) {
  const list = body.successors;
  if (!Array.isArray(list) || list.length > MAX_SUCCESSORS) throw new BadRequest(`field "successors" must be a list of at most ${MAX_SUCCESSORS}`);
  const named = {};
  for (const s of list) {
    if (typeof s?.key !== "string" || !/^[A-Za-z0-9_-]{43}$/.test(s.key)) throw new BadRequest('field "successors" must hold base64url public keys');
    if (!Array.isArray(s.accounts) || s.accounts.length > MAX_ACCOUNTS || !s.accounts.every((a) => typeof a === "string" && ACCOUNT_ID.test(a))) {
      throw new BadRequest(`field "successors" must hold at most ${MAX_ACCOUNTS} accounts each, of 16 hexadecimal digits`);
    }
    named[s.key] = [...new Set(s.accounts)];
  }
  return named;
}

// versionsFor is every announced version as key sees it: "mine" says that key
// made the last announcement, so nobody else can have spent that token.
function versionsFor(st, key) {
  return Object.entries(st.versions ?? {}).map(([account, v]) => ({ account, version: v.version, mine: v.by === key }));
}

// originField checks a holder's tunnel: https, scheme host and port only. Plain
// http is taken only to loopback, and only where env.ALLOW_LOOPBACK_ORIGIN is
// set (dev.mjs): a deployed arbiter never forwards to itself.
//
// An origin on the arbiter's own host is refused: with
// global_fetch_strictly_public the Worker's fetch goes through the front door,
// and there that host is the Worker itself. Loopback (tests) differs by port.
function originField(body, env, self) {
  const v = body.origin;
  if (v === undefined || v === null) return null;
  const bad = (why) => new BadRequest(`field "origin" ${why}`);
  if (typeof v !== "string" || v.length > MAX_ORIGIN) throw bad(`must be a URL of at most ${MAX_ORIGIN} characters`);
  let u;
  try {
    u = new URL(v);
  } catch {
    throw bad("must be a URL");
  }
  const loopback = ["127.0.0.1", "localhost", "[::1]"].includes(u.hostname);
  if (!(u.protocol === "https:" || (u.protocol === "http:" && loopback && env.ALLOW_LOOPBACK_ORIGIN))) {
    throw bad("must be https");
  }
  if (u.username || u.password || u.search || u.hash || u.pathname !== "/" || /[?#]/.test(v)) {
    throw bad("must be a scheme, a host and a port, nothing more");
  }
  if (u.hostname === self.hostname && (!loopback || u.port === self.port)) {
    throw bad("must not be the arbiter itself: name the holder's own tunnel");
  }
  return u.origin;
}

// readBounded reads a request body as text, stopping -- and cancelling the
// stream -- past limit bytes (413) or after waitMs (408).
async function readBounded(request, limit, waitMs) {
  if (!request.body) return "";
  const reader = request.body.getReader();
  const chunks = [];
  let size = 0;
  let timer;
  const late = new Promise((resolve) => {
    timer = setTimeout(() => resolve("late"), waitMs);
  });
  try {
    for (;;) {
      const next = await Promise.race([reader.read(), late]);
      if (next === "late") return json(408, { error: "too-slow", detail: `the body did not arrive within ${waitMs / 1000} s` });
      if (next.done) break;
      size += next.value.byteLength;
      if (size > limit) return json(413, { error: "too-large", detail: `the body is over ${limit} bytes` });
      chunks.push(next.value);
    }
  } finally {
    clearTimeout(timer);
    reader.cancel().catch(() => {});
  }
  const all = new Uint8Array(size);
  let at = 0;
  for (const c of chunks) {
    all.set(c, at);
    at += c.byteLength;
  }
  return new TextDecoder().decode(all);
}

// Arbiter is the Durable Object. One instance ("baton") holds the state; its
// operations are serialised by a promise chain, so a read and the write that
// follows are never interleaved with another request's.
export class Arbiter {
  constructor(ctx, env) {
    this.storage = ctx.storage;
    this.env = env;
    this.queue = Promise.resolve();
  }

  // Everything a request can make wait -- its body arriving, the signature
  // check -- happens before it joins the queue. Only the state's read and
  // write are serialised, so a sender that never finishes its body holds up
  // nobody but itself.
  async fetch(request) {
    const path = new URL(request.url).pathname;
    // Reached only from this file's Worker, never from outside: the Worker
    // hands the object nothing but OPS paths and these two.
    if (path === "/internal/route") return this.route();
    if (path === "/internal/seen") {
      const { member } = await request.json();
      return this.serial(() => this.seen(member));
    }
    const checked = await this.admit(request);
    if (checked instanceof Response) return checked;
    return this.serial(() => this.decide(checked));
  }

  async known(key) {
    if (allowedKeys(this.env).has(key)) return true;
    const st = await this.storage.get("state");
    return Object.hasOwn(st?.successors ?? {}, key);
  }

  serial(work) {
    const run = this.queue.then(work);
    this.queue = run.catch(() => {});
    return run;
  }

  // route answers the holder's tunnel while its lease runs, or {}.
  async route() {
    const st = await this.storage.get("state");
    if (!st || st.format !== FORMAT || !st.holder || !st.origin || Date.now() >= st.expiresAt) return json(200, {});
    return json(200, { origin: st.origin });
  }

  // seen notes that the holder answered member 200. The stored time moves at
  // most once per SEEN_EVERY_MS; a member unseen for FORGET_AFTER_MS is dropped.
  async seen(member) {
    if (typeof member !== "string" || !/^[A-Za-z0-9_-]{1,64}$/.test(member)) return json(400, { error: "bad-request" });
    const roster = await this.storage.get("roster");
    if (roster !== undefined && roster.format !== ROSTER_FORMAT) {
      return json(500, { error: "unknown-format", detail: `stored roster has format ${roster.format}, this arbiter reads ${ROSTER_FORMAT}` });
    }
    const r = roster ?? { format: ROSTER_FORMAT, members: {} };
    const now = Date.now();
    if (now - (r.members[member] ?? 0) < SEEN_EVERY_MS) return json(200, {});
    r.members[member] = now;
    const kept = Object.entries(r.members)
      .filter(([, at]) => now - at < FORGET_AFTER_MS)
      .sort((x, y) => y[1] - x[1])
      .slice(0, MAX_MEMBERS);
    r.members = Object.fromEntries(kept);
    await this.storage.put("roster", r);
    return json(200, {});
  }

  async admit(request) {
    const path = new URL(request.url).pathname;
    const op = OPS.get(path);
    if (request.method !== "POST" || !op) {
      return json(404, { error: "not-found", detail: `no ${request.method} ${path}` });
    }
    // The key is a header: refuse a stranger before reading any of its body.
    const key = request.headers.get("kyomei-key") || "";
    const signature = request.headers.get("kyomei-signature") || "";
    if (!(await this.known(key)) || (op === "successors" && !allowedKeys(this.env).has(key))) {
      await request.body?.cancel().catch(() => {});
      return json(403, { error: "key-not-allowed", detail: "this key is not in HOLDER_KEYS, nor a successor a leader named" });
    }
    const text = await readBounded(request, op === "successors" ? MAX_LIST_BODY : MAX_BODY, BODY_WAIT_MS);
    if (text instanceof Response) return text;
    if (!(await verify(key, signature, DOMAIN + path + "\n" + text))) {
      return json(401, { error: "bad-signature" });
    }
    return { op, key, text, self: new URL(request.url) };
  }

  async decide({ op, key, text, self }) {
    let body;
    try {
      body = JSON.parse(text);
      if (body === null || typeof body !== "object" || Array.isArray(body)) {
        throw new BadRequest("the body must be a JSON object");
      }
      body.ts = field(body, "ts", { min: 1 });
      if (op === "take") body.origin = originField(body, this.env, self);
      if (op === "take" || op === "refresh") body.ttlMs = field(body, "ttlMs", { min: 1 });
      if (op === "successors") body.successors = successorsField(body);
      if (op === "announce") {
        if (typeof body.account !== "string" || !ACCOUNT_ID.test(body.account)) {
          throw new BadRequest('field "account" must be 16 hexadecimal digits');
        }
        body.from = field(body, "from");
        if (body.from >= Number.MAX_SAFE_INTEGER) throw new BadRequest('field "from" is too large');
      }
      if (op === "take") {
        body.floor = field(body, "floor", { optional: true }) ?? 0;
        // The epoch is the leaders' to push up: past the end of the integers
        // no leader could take the baton any more.
        if (!allowedKeys(this.env).has(key)) body.floor = 0;
        // The next epoch is floor + 1; past 2^53 - 1 it would stop rising.
        if (body.floor >= Number.MAX_SAFE_INTEGER) {
          throw new BadRequest(`field "floor" must be below ${Number.MAX_SAFE_INTEGER}`);
        }
      }
      else if (op !== "roster" && op !== "successors") body.epoch = field(body, "epoch", { min: 1 });
    } catch (err) {
      return json(400, { error: "bad-request", detail: err instanceof BadRequest ? err.message : "the body is not JSON" });
    }

    const now = Date.now();
    if (Math.abs(body.ts - now) > CLOCK_SKEW_MS) {
      return json(401, { error: "stale", detail: "the request time is more than 60 s from the arbiter's clock" });
    }

    const state = await this.storage.get("state");
    if (state !== undefined && state.format !== FORMAT) {
      // Written by another version: refuse, never overwrite.
      return json(500, { error: "unknown-format", detail: `stored state has format ${state.format}, this arbiter reads ${FORMAT}` });
    }
    const st = state ?? { format: FORMAT, epoch: 0, holder: null, expiresAt: 0, lastTs: {} };
    st.arbiter ??= crypto.randomUUID();
    if (body.ts <= (st.lastTs[key] ?? 0)) {
      return json(401, { error: "replayed", detail: "the request time is not after this key's last request" });
    }
    // Asked again here: a leader may have removed the key while this request
    // was being read.
    st.successors ??= {};
    st.versions ??= {};
    const theirs = allowedKeys(this.env).has(key) ? undefined : Object.hasOwn(st.successors, key) ? st.successors[key] : null;
    if (theirs === null) {
      return json(403, { error: "key-not-allowed", detail: "this successor was removed" });
    }
    st.lastTs[key] = body.ts;
    // Presence is a baton request: reading the roster is not being online.
    st.seenAt ??= {};
    if (op !== "roster") st.seenAt[key] = now;

    let status = 200;
    let reply = {};
    const ttlMs = Math.min(body.ttlMs ?? 0, MAX_LEASE_MS);
    if (op === "roster") {
      const roster = await this.storage.get("roster");
      if (roster !== undefined && roster.format !== ROSTER_FORMAT) {
        return json(500, { error: "unknown-format", detail: `stored roster has format ${roster.format}, this arbiter reads ${ROSTER_FORMAT}` });
      }
      const holding = st.holder && now < st.expiresAt;
      reply = {
        arbiter: st.arbiter,
        now,
        holder: holding ? { key: st.holder, epoch: st.epoch, expiresAt: st.expiresAt, origin: st.origin ?? null } : null,
        versions: versionsFor(st, key),
        // Only keys still listed, and only members seen within FORGET_AFTER_MS:
        // the stored maps are pruned on write, which may not have come yet.
        coordinators: Object.entries(st.seenAt)
          .filter(([k]) => allowedKeys(this.env).has(k) || Object.hasOwn(st.successors, k))
          .map(([k, at]) => ({ key: k, lastSeen: at })),
        members: Object.entries(roster?.members ?? {})
          .filter(([, at]) => now - at < FORGET_AFTER_MS)
          .map(([id, at]) => ({ id, lastSeen: at })),
      };
    } else if (op === "take") {
      if (st.holder && st.holder !== key && now < st.expiresAt) {
        status = 409;
        reply = { error: "held", holder: st.holder, expiresAt: st.expiresAt };
      } else {
        st.epoch = Math.max(st.epoch, body.floor) + 1;
        st.holder = key;
        st.origin = body.origin;
        st.expiresAt = now + ttlMs;
        reply = { arbiter: st.arbiter, epoch: st.epoch, ttlMs, versions: versionsFor(st, key) };
      }
    } else if (op === "announce") {
      const known = st.versions[body.account];
      if (st.holder !== key || st.epoch !== body.epoch || now >= st.expiresAt) {
        status = 409;
        reply = { error: "lost" };
      } else if (theirs && !theirs.includes(body.account)) {
        status = 409;
        reply = { error: "not-yours" };
      } else if (known && known.version > body.from && known.by !== key && body.fresh !== true) {
        // A renewal was announced that this copy does not have.
        status = 409;
        reply = { error: "behind", version: known.version };
      } else if (!known && Object.keys(st.versions).length >= MAX_ACCOUNTS) {
        status = 400;
        reply = { error: "too-many-accounts" };
      } else {
        const version = Math.max(known?.version ?? 0, body.from) + 1;
        st.versions[body.account] = { version, by: key };
        reply = { version };
      }
    } else if (op === "successors") {
      st.successors = body.successors;
      const stays = new Set([...allowedKeys(this.env), ...Object.keys(body.successors)]);
      for (const map of [st.lastTs, st.seenAt]) {
        for (const k of Object.keys(map)) if (!stays.has(k)) delete map[k];
      }
      if (st.holder && !stays.has(st.holder)) {
        st.holder = null;
        st.origin = null;
        st.expiresAt = 0;
      }
    } else if (op === "refresh") {
      if (st.holder !== key || st.epoch !== body.epoch) {
        status = 409;
        reply = { error: "lost" };
      } else {
        st.expiresAt = now + ttlMs;
        reply = { epoch: st.epoch, ttlMs };
      }
    } else if (st.holder === key && st.epoch === body.epoch) {
      st.holder = null;
      st.origin = null;
      st.expiresAt = 0;
    }
    await this.storage.put("state", st);
    return json(status, reply);
  }
}

// noted is this isolate's memory of members already reported, so a member's
// every request does not cost the object a request of its own.
const noted = new Map();

function memberOf(request) {
  const m = MEMBER_ID.exec(request.headers.get("authorization") || "");
  return m ? m[1] : null;
}

function noteSeen(stub, member, ctx) {
  const now = Date.now();
  if (now - (noted.get(member) ?? 0) < SEEN_EVERY_MS) return;
  if (noted.size >= MAX_MEMBERS) noted.clear();
  noted.set(member, now);
  const sent = stub
    .fetch("https://arbiter/internal/seen", { method: "POST", body: JSON.stringify({ member }) })
    .then((r) => r.body?.cancel())
    .catch(() => {});
  ctx?.waitUntil?.(sent);
}

async function forward(request, env, ctx, url, stub) {
  const { origin } = await (await stub.fetch("https://arbiter/internal/route")).json();
  if (!origin) {
    await request.body?.cancel().catch(() => {});
    return json(503, { error: "no-holder", detail: "no coordinator holds the renewal baton right now" });
  }
  const headers = new Headers(request.headers);
  for (const h of HOP) headers.delete(h);
  let upstream;
  try {
    upstream = await fetch(origin + url.pathname + url.search, {
      method: request.method,
      headers,
      body: request.method === "GET" ? undefined : request.body,
      duplex: "half",
      redirect: "manual",
    });
  } catch {
    // The tunnel's name is the holder's, not the caller's to learn.
    return json(502, { error: "holder-unreachable", detail: "the coordinator holding the renewal baton did not answer" });
  }
  // Every coordinator answer states its protocol. One that does not is the
  // holder's edge -- an Access login redirect, a tunnel-down page -- and names
  // the tunnel: the caller gets the arbiter's own answer instead.
  if (!upstream.headers.has("kyomei-protocol")) {
    await upstream.body?.cancel().catch(() => {});
    if ([301, 302, 303, 307, 308, 401, 403].includes(upstream.status)) {
      return json(403, { error: "refused-at-holder", detail: "the holder's Cloudflare Access refused this request: check the member's service token" });
    }
    return json(502, { error: "holder-unreachable", detail: "the coordinator holding the renewal baton did not answer" });
  }
  const member = memberOf(request);
  if (upstream.status === 200 && SIGNED_ROUTES.has(url.pathname) && member) noteSeen(stub, member, ctx);
  const out = new Headers(upstream.headers);
  for (const h of HOP) out.delete(h);
  out.delete("content-encoding");
  out.delete("set-cookie"); // a cookie's Domain would name the tunnel
  return new Response(upstream.body, { status: upstream.status, headers: out });
}

export default {
  async fetch(request, env, ctx) {
    const url = new URL(request.url);
    const stub = env.ARBITER.get(env.ARBITER.idFromName("baton"));
    if (OPS.has(url.pathname)) return stub.fetch(request);
    if (MEMBER_ROUTES.get(url.pathname)?.split(", ").includes(request.method)) return forward(request, env, ctx, url, stub);
    await request.body?.cancel().catch(() => {});
    return json(404, { error: "not-found", detail: `no ${request.method} ${url.pathname}` });
  },
};
