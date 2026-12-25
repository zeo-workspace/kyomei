// A local stand-in for workerd, for the tests: serves worker.js over HTTP on
// loopback with an in-memory Durable Object namespace. Not a deployment path.
//
//   node arbiter/dev.mjs --keys K1,K2 [--state FILE] [--roster FILE]
//
// Prints "listening http://127.0.0.1:PORT" on stdout once it serves. --state
// and --roster seed the stored baton and roster from JSON files (to test a
// foreign format). Holders may name a plain-http loopback tunnel here, which a
// deployed arbiter refuses.

import { createServer } from "node:http";
import { readFileSync } from "node:fs";
import worker, { Arbiter } from "./worker.js";

const args = process.argv.slice(2);
const opt = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};

const data = new Map();
if (opt("--state")) data.set("state", JSON.parse(readFileSync(opt("--state"), "utf8")));
if (opt("--roster")) data.set("roster", JSON.parse(readFileSync(opt("--roster"), "utf8")));
const storage = {
  async get(k) {
    return data.has(k) ? structuredClone(data.get(k)) : undefined;
  },
  async put(k, v) {
    data.set(k, structuredClone(v));
  },
};

const env = { HOLDER_KEYS: opt("--keys") ?? "", ALLOW_LOOPBACK_ORIGIN: "1" };
const instance = new Arbiter({ storage }, env);
// A stub, as workerd gives one: fetch(input, init) arrives as a Request.
const stub = { fetch: (input, init) => instance.fetch(new Request(input, init)) };
env.ARBITER = { idFromName: (n) => n, get: () => stub };

const server = createServer(async (req, res) => {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  const request = new Request(`http://${req.headers.host}${req.url}`, {
    method: req.method,
    headers: req.headers,
    body: req.method === "GET" || req.method === "HEAD" ? undefined : Buffer.concat(chunks),
  });
  // workerd lets waitUntil work finish after the answer; here it finishes
  // first, so a test that reads the roster next sees it.
  const pending = [];
  let response;
  try {
    response = await worker.fetch(request, env, { waitUntil: (p) => pending.push(p) });
  } catch (err) {
    console.error(err);
    response = new Response(JSON.stringify({ error: "internal" }), { status: 500 });
  }
  const body = Buffer.from(await response.arrayBuffer());
  await Promise.all(pending);
  res.writeHead(response.status, Object.fromEntries(response.headers));
  res.end(body);
});
server.listen(0, "127.0.0.1", () => {
  console.log(`listening http://127.0.0.1:${server.address().port}`);
});
process.stdin.on("end", () => process.exit(0));
process.stdin.resume();
