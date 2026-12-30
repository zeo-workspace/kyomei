// A plain-HTTP reverse proxy in front of the Anthropic API that records, per request, WHICH
// credential carried it -- as the first 12 hex digits of the bearer token's SHA-256, never the
// token. Pointed at by ANTHROPIC_BASE_URL, it shows which account a running Claude Code session
// used for each request of a turn. Usage: node token-hash-proxy.mjs PORT LOGFILE
import http from "node:http";
import https from "node:https";
import { createHash } from "node:crypto";
import { createWriteStream } from "node:fs";

const [, , port, logPath] = process.argv;
const UPSTREAM = "api.anthropic.com";
const log = createWriteStream(logPath, { flags: "a" });
const write = (event) => log.write(`${JSON.stringify(event)}\n`);
const credential = (header) => {
  const match = /^Bearer\s+(\S.*)$/i.exec(header ?? "");
  if (!match) return header ? "non-bearer" : "none";
  return createHash("sha256").update(match[1]).digest("hex").slice(0, 12);
};

let sequence = 0;
http
  .createServer((request, response) => {
    const id = ++sequence;
    const started = Date.now();
    const base = {
      id,
      method: request.method,
      path: request.url.split("?")[0],
      tok: credential(request.headers.authorization),
    };
    write({ event: "start", at: new Date(started).toISOString(), ...base });
    const upstream = https.request(
      {
        host: UPSTREAM,
        port: 443,
        method: request.method,
        path: request.url,
        headers: { ...request.headers, host: UPSTREAM },
      },
      (reply) => {
        response.writeHead(reply.statusCode, reply.headers);
        reply.pipe(response);
        reply.on("end", () =>
          write({ event: "end", at: new Date().toISOString(), ms: Date.now() - started, status: reply.statusCode, ...base }),
        );
      },
    );
    upstream.on("error", (error) => {
      write({ event: "error", at: new Date().toISOString(), code: error.code ?? "unknown", ...base });
      if (!response.headersSent) response.writeHead(502);
      response.end();
    });
    request.pipe(upstream);
  })
  .listen(Number(port), "127.0.0.1", () => write({ event: "listening", port: Number(port) }));
