// A local stand-in for workerd, for the tests: serves worker.js over HTTP on
// loopback with an in-memory Durable Object namespace. Not a deployment path.
//
//   node arbiter/dev.mjs --keys K1,K2 [--state FILE]
//
// Prints "listening http://127.0.0.1:PORT" on stdout once it serves. --state
// seeds the stored state from a JSON file (to test a foreign format).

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
const storage = {
  async get(k) {
    return data.has(k) ? structuredClone(data.get(k)) : undefined;
  },
  async put(k, v) {
    data.set(k, structuredClone(v));
  },
};

const env = { HOLDER_KEYS: opt("--keys") ?? "" };
const instance = new Arbiter({ storage }, env);
env.ARBITER = { idFromName: (n) => n, get: () => instance };

const server = createServer(async (req, res) => {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  const request = new Request(`http://${req.headers.host}${req.url}`, {
    method: req.method,
    headers: req.headers,
    body: req.method === "GET" || req.method === "HEAD" ? undefined : Buffer.concat(chunks),
  });
  const response = await worker.fetch(request, env);
  res.writeHead(response.status, Object.fromEntries(response.headers));
  res.end(Buffer.from(await response.arrayBuffer()));
});
server.listen(0, "127.0.0.1", () => {
  console.log(`listening http://127.0.0.1:${server.address().port}`);
});
process.stdin.on("end", () => process.exit(0));
process.stdin.resume();
