// The versions a holder announces before it renews, and the successors a
// leader names. Run by internal/coordinator's TestArbiterWorkerUnderNode.

import { test } from "node:test";
import assert from "node:assert/strict";
import { Arbiter, MAX_ACCOUNTS } from "./worker.js";

const b64url = (bytes) => Buffer.from(bytes).toString("base64url");

async function machine() {
  const pair = await crypto.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"]);
  const pub = b64url(new Uint8Array(await crypto.subtle.exportKey("raw", pair.publicKey)));
  return { pub, priv: pair.privateKey };
}

// rig is an arbiter with a clock the test moves: every request is one
// millisecond after the last, as a real key's must be.
function rig(t, leaders) {
  let now = 1_000_000_000_000;
  t.mock.method(Date, "now", () => now);
  const data = new Map();
  const storage = {
    async get(k) { return data.has(k) ? structuredClone(data.get(k)) : undefined; },
    async put(k, v) { data.set(k, structuredClone(v)); },
  };
  const a = new Arbiter({ storage }, { HOLDER_KEYS: leaders.map((l) => l.pub).join(",") });
  return {
    data,
    pass: (ms) => { now += ms; },
    async ask(m, path, fields) {
      now += 1;
      const text = JSON.stringify({ ts: now, ...fields });
      const sig = await crypto.subtle.sign({ name: "Ed25519" }, m.priv, new TextEncoder().encode("kyomei-arbiter-v1\n" + path + "\n" + text));
      const res = await a.fetch(new Request("http://arbiter" + path, {
        method: "POST", body: text, headers: { "kyomei-key": m.pub, "kyomei-signature": b64url(new Uint8Array(sig)) },
      }));
      return { status: res.status, ...(await res.json()) };
    },
  };
}

const TTL = 120_000;
const take = (r, m) => r.ask(m, "/v1/baton/take", { ttlMs: TTL });
const id = (n) => n.toString(16).padStart(16, "0");
const announce = (r, m, epoch, n, from, extra = {}) =>
  r.ask(m, "/v1/baton/announce", { epoch, account: Number.isInteger(n) ? id(n) : n, from, ...extra });

test("a successor is admitted while a leader names it, and only then", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader]);
  assert.equal((await take(r, laptop)).status, 403);
  assert.equal((await r.ask(leader, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(1), id(2)] }] })).status, 200);
  assert.equal((await take(r, laptop)).status, 200);
  assert.equal((await r.ask(leader, "/v1/successors", { successors: [] })).status, 200);
  assert.equal((await r.ask(laptop, "/v1/baton/refresh", { ttlMs: TTL, epoch: 1 })).status, 403);
  // The baton it held is free at once.
  assert.equal((await take(r, leader)).status, 200);
});

test("a successor cannot name successors", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader]);
  await r.ask(leader, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(1), id(2)] }] });
  assert.equal((await r.ask(laptop, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(1), id(2)] }] })).status, 403);
});

test("only the holder of a live lease announces", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader, laptop]);
  const { epoch } = await take(r, leader);
  assert.equal((await announce(r, laptop, epoch, 4, 0)).error, "lost");
  assert.equal((await announce(r, leader, epoch + 1, 4, 0)).error, "lost");
  assert.equal((await announce(r, leader, epoch, 4, 0)).version, 1);
  r.pass(TTL + 1);
  assert.equal((await announce(r, leader, epoch, 4, 1)).error, "lost");
});

test("a copy behind the announced version is refused, whoever holds the baton", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader, laptop]);
  let { epoch } = await take(r, leader);
  assert.equal((await announce(r, leader, epoch, 4, 0)).version, 1);
  // The leader announces a renewal and dies before its copy reaches laptop.
  assert.equal((await announce(r, leader, epoch, 4, 1)).version, 2);
  r.pass(TTL + 1);
  const taken = await take(r, laptop);
  assert.deepEqual(taken.versions, [{ account: id(4), version: 2, mine: false }]);
  const refused = await announce(r, laptop, taken.epoch, 4, 1);
  assert.deepEqual([refused.status, refused.error, refused.version], [409, "behind", 2]);
  // With the current copy it goes on, and then the leader is the one behind.
  assert.equal((await announce(r, laptop, taken.epoch, 4, 2)).version, 3);
  r.pass(TTL + 1);
  ({ epoch } = await take(r, leader));
  assert.equal((await announce(r, leader, epoch, 4, 2)).error, "behind");
});

test("the machine that announced and crashed may announce again", async (t) => {
  const leader = await machine();
  const r = rig(t, [leader]);
  let { epoch } = await take(r, leader);
  await announce(r, leader, epoch, 4, 0);
  ({ epoch } = await take(r, leader));
  assert.equal((await announce(r, leader, epoch, 4, 0)).version, 2);
});

test("a successor announces only the accounts it was named for, and hears when another was renewed", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader]);
  let { epoch } = await take(r, leader);
  await announce(r, leader, epoch, 1, 0);
  await announce(r, leader, epoch, 2, 0);
  await r.ask(leader, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(1)] }] });
  r.pass(TTL + 1);
  const taken = await take(r, laptop);
  assert.equal(taken.versions.length, 2);
  assert.equal((await r.ask(laptop, "/v1/roster", {})).versions.length, 2);
  assert.equal((await announce(r, laptop, taken.epoch, 2, 1)).error, "not-yours");
  assert.equal((await announce(r, laptop, taken.epoch, 2, 1, { fresh: true })).error, "not-yours");
  assert.equal((await announce(r, laptop, taken.epoch, 1, 1)).version, 2);
  // Taken off one account it stays a successor for the rest.
  await r.ask(leader, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(3)] }] });
  assert.equal((await announce(r, laptop, taken.epoch, 1, 2)).error, "not-yours");
  assert.equal((await announce(r, laptop, taken.epoch, 3, 0)).version, 1);
  r.pass(TTL + 1);
  assert.equal((await take(r, leader)).versions.length, 3);
});

test("a successor does not decide the epoch", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader]);
  await r.ask(leader, "/v1/successors", { successors: [{ key: laptop.pub, accounts: [id(1)] }] });
  assert.equal((await r.ask(laptop, "/v1/baton/take", { ttlMs: TTL, floor: Number.MAX_SAFE_INTEGER - 1 })).epoch, 1);
  r.pass(TTL + 1);
  assert.equal((await r.ask(leader, "/v1/baton/take", { ttlMs: TTL, floor: 7 })).epoch, 8);
});

test("an arbiter that lost its memory is another arbiter", async (t) => {
  const leader = await machine();
  const r = rig(t, [leader]);
  const { arbiter } = await take(r, leader);
  assert.match(arbiter, /^[0-9a-f-]{36}$/);
  assert.equal((await take(r, leader)).arbiter, arbiter);
  assert.equal((await r.ask(leader, "/v1/roster", {})).arbiter, arbiter);
  r.data.clear();
  assert.notEqual((await take(r, leader)).arbiter, arbiter);
});

test("a new login replaces whatever was announced", async (t) => {
  const [leader, laptop] = [await machine(), await machine()];
  const r = rig(t, [leader, laptop]);
  let { epoch } = await take(r, laptop);
  await announce(r, laptop, epoch, 4, 6);
  r.pass(TTL + 1);
  ({ epoch } = await take(r, leader));
  assert.equal((await announce(r, leader, epoch, 4, 0)).error, "behind");
  assert.equal((await announce(r, leader, epoch, 4, 0, { fresh: true })).version, 8);
});

test("a malformed announcement or list changes nothing", async (t) => {
  const leader = await machine();
  const r = rig(t, [leader]);
  const { epoch } = await take(r, leader);
  for (const [account, from] of [["4", 0], ["__proto__", 0], [null, 0], [4, -1], [4, 1.5], [4, Number.MAX_SAFE_INTEGER], [undefined, 0]]) {
    assert.equal((await announce(r, leader, epoch, account, from)).status, 400, JSON.stringify([account, from]));
  }
  const one = { key: leader.pub, accounts: [id(1)] };
  for (const successors of ["k", [null], [1], [{ ...one, key: "short" }], [{ key: leader.pub }], [{ ...one, accounts: ["4"] }],
    [{ ...one, accounts: Array(MAX_ACCOUNTS + 1).fill(id(1)) }], Array(33).fill(one)]) {
    assert.equal((await r.ask(leader, "/v1/successors", { successors })).status, 400);
  }
  assert.deepEqual(r.data.get("state").versions, {});
  for (let i = 1; i <= MAX_ACCOUNTS; i++) await announce(r, leader, epoch, i, 0);
  assert.equal((await announce(r, leader, epoch, MAX_ACCOUNTS + 1, 0)).error, "too-many-accounts");
});
