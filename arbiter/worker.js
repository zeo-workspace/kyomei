// The kyomei arbiter (docs/TEAM-MEMBER-PROPOSAL.md §10.2, phase A2): a
// Cloudflare Worker and one Durable Object that hold the renewal baton for
// several coordinators. It holds no account credential -- only who has the
// baton, until when, under which epoch, and the last request time per key.
//
// Every request is signed by a coordinator's Ed25519 key, and only keys listed
// in HOLDER_KEYS (comma-separated, base64url of the 32-byte public key) are
// admitted. The holder IS the key: a coordinator restarted with the same key
// takes its own baton back at once.
//
//   POST /v1/baton/take     {"ts","ttlMs","floor"}  -> {"epoch","ttlMs"}
//   POST /v1/baton/refresh  {"ts","ttlMs","epoch"}  -> {"epoch","ttlMs"}
//   POST /v1/baton/release  {"ts","epoch"}          -> {}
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
const DOMAIN = "kyomei-arbiter-v1\n";
const OPS = new Set(["take", "refresh", "release"]);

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

// Arbiter is the Durable Object. One instance ("baton") holds the state; its
// operations are serialised by a promise chain, so a read and the write that
// follows are never interleaved with another request's.
export class Arbiter {
  constructor(ctx, env) {
    this.storage = ctx.storage;
    this.env = env;
    this.queue = Promise.resolve();
  }

  async fetch(request) {
    const run = this.queue.then(() => this.handle(request));
    this.queue = run.catch(() => {});
    return run;
  }

  async handle(request) {
    const path = new URL(request.url).pathname;
    const op = path.startsWith("/v1/baton/") ? path.slice("/v1/baton/".length) : "";
    if (request.method !== "POST" || !OPS.has(op)) {
      return json(404, { error: "not-found", detail: `no ${request.method} ${path}` });
    }
    const text = await request.text();
    if (text.length > MAX_BODY) return json(413, { error: "too-large" });

    const key = request.headers.get("kyomei-key") || "";
    const signature = request.headers.get("kyomei-signature") || "";
    if (!allowedKeys(this.env).has(key)) {
      return json(403, { error: "key-not-allowed", detail: "this coordinator's key is not in HOLDER_KEYS" });
    }
    if (!(await verify(key, signature, DOMAIN + path + "\n" + text))) {
      return json(401, { error: "bad-signature" });
    }

    let body;
    try {
      body = JSON.parse(text);
      if (body === null || typeof body !== "object" || Array.isArray(body)) {
        throw new BadRequest("the body must be a JSON object");
      }
      body.ts = field(body, "ts", { min: 1 });
      if (op !== "release") body.ttlMs = field(body, "ttlMs", { min: 1 });
      if (op === "take") {
        body.floor = field(body, "floor", { optional: true }) ?? 0;
        // The next epoch is floor + 1; past 2^53 - 1 it would stop rising.
        if (body.floor >= Number.MAX_SAFE_INTEGER) {
          throw new BadRequest(`field "floor" must be below ${Number.MAX_SAFE_INTEGER}`);
        }
      }
      else body.epoch = field(body, "epoch", { min: 1 });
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
    if (body.ts <= (st.lastTs[key] ?? 0)) {
      return json(401, { error: "replayed", detail: "the request time is not after this key's last request" });
    }
    st.lastTs[key] = body.ts;

    let status = 200;
    let reply = {};
    const ttlMs = Math.min(body.ttlMs ?? 0, MAX_LEASE_MS);
    if (op === "take") {
      if (st.holder && st.holder !== key && now < st.expiresAt) {
        status = 409;
        reply = { error: "held", holder: st.holder, expiresAt: st.expiresAt };
      } else {
        st.epoch = Math.max(st.epoch, body.floor) + 1;
        st.holder = key;
        st.expiresAt = now + ttlMs;
        reply = { epoch: st.epoch, ttlMs };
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
      st.expiresAt = 0;
    }
    await this.storage.put("state", st);
    return json(status, reply);
  }
}

export default {
  async fetch(request, env) {
    const stub = env.ARBITER.get(env.ARBITER.idFromName("baton"));
    return stub.fetch(request);
  },
};
