// Drives the Arbiter Durable Object class directly, with request bodies that
// dev.mjs cannot produce (it buffers each body before the Worker sees it).
// Run by internal/coordinator's TestArbiterWorkerUnderNode: node --test.

import { test } from "node:test";
import assert from "node:assert/strict";
import { Arbiter } from "./worker.js";

const b64url = (bytes) => Buffer.from(bytes).toString("base64url");

async function holder() {
  const pair = await crypto.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"]);
  const pub = b64url(new Uint8Array(await crypto.subtle.exportKey("raw", pair.publicKey)));
  return { pub, priv: pair.privateKey };
}

function arbiter(keys) {
  const data = new Map();
  const storage = {
    async get(k) { return data.has(k) ? structuredClone(data.get(k)) : undefined; },
    async put(k, v) { data.set(k, structuredClone(v)); },
  };
  return new Arbiter({ storage }, { HOLDER_KEYS: keys.join(",") });
}

async function signedTake(h, ts = Date.now()) {
  const path = "/v1/baton/take";
  const text = JSON.stringify({ ts, ttlMs: 60000 });
  const sig = await crypto.subtle.sign({ name: "Ed25519" }, h.priv,
    new TextEncoder().encode("kyomei-arbiter-v1\n" + path + "\n" + text));
  return new Request("http://arbiter" + path, {
    method: "POST", body: text,
    headers: { "kyomei-key": h.pub, "kyomei-signature": b64url(new Uint8Array(sig)) },
  });
}

// A body that sends one chunk and then never ends; pulled counts the bytes
// the arbiter asked for.
function streaming({ chunk = 1024, forever = true, total = Infinity } = {}) {
  const counter = { pulled: 0 };
  const stream = new ReadableStream({
    pull(controller) {
      if (counter.pulled >= total) return controller.close();
      if (forever && counter.pulled > 0) return new Promise(() => {}); // stalls
      counter.pulled += chunk;
      controller.enqueue(new Uint8Array(chunk));
    },
  }, { highWaterMark: 0 });
  return { stream, counter };
}

function rawPost(key, stream) {
  return new Request("http://arbiter/v1/baton/take", {
    method: "POST", body: stream, duplex: "half",
    headers: { "kyomei-key": key, "kyomei-signature": "x" },
  });
}

const within = (ms, p) => Promise.race([p, new Promise((_, no) => setTimeout(() => no(new Error(`no answer within ${ms} ms`)), ms))]);

test("a stranger's body that never ends does not stall the next request", async () => {
  const h = await holder();
  const a = arbiter([h.pub]);
  const stranger = await holder();
  const { stream } = streaming();
  const stuck = a.fetch(rawPost(stranger.pub, stream));
  const res = await within(2000, a.fetch(await signedTake(h)));
  assert.equal(res.status, 200, await res.text());
  const refused = await within(2000, stuck);
  assert.equal(refused.status, 403);
});

test("a listed key's body that never ends does not stall the next request", async () => {
  const h = await holder();
  const other = await holder();
  const a = arbiter([h.pub, other.pub]);
  const { stream } = streaming();
  a.fetch(rawPost(other.pub, stream));
  const res = await within(2000, a.fetch(await signedTake(h)));
  assert.equal(res.status, 200, await res.text());
});

test("a stranger's huge body is not read", async () => {
  const a = arbiter([(await holder()).pub]);
  const { stream, counter } = streaming({ chunk: 64 * 1024, forever: false, total: 64 * 1024 * 1024 });
  const res = await within(2000, a.fetch(rawPost((await holder()).pub, stream)));
  assert.equal(res.status, 403);
  assert.ok(counter.pulled <= 64 * 1024, `pulled ${counter.pulled} bytes`);
});

test("a listed key's huge body is read no further than the limit", async () => {
  const h = await holder();
  const a = arbiter([h.pub]);
  const { stream, counter } = streaming({ chunk: 1024, forever: false, total: 64 * 1024 * 1024 });
  const res = await within(2000, a.fetch(rawPost(h.pub, stream)));
  assert.equal(res.status, 413);
  assert.ok(counter.pulled <= 8 * 1024, `pulled ${counter.pulled} bytes`);
});
