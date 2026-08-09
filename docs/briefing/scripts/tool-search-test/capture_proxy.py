#!/usr/bin/env python3
"""Capture-only stand-in for api.anthropic.com.

Records what Claude Code puts in the request body's `tools` array, then fails
the request. Never forwards anything upstream.

SECURITY: authorization headers are read to confirm presence and then dropped.
Their values are never written to disk or printed.
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

OUT = sys.argv[2] if len(sys.argv) > 2 else "/dev/stdout"
PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8765


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # silence per-request stderr noise

    def do_HEAD(self):
        self.send_response(200)
        self.end_headers()

    def do_GET(self):
        self.send_response(404)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"type":"error","error":{"type":"not_found_error"}}')

    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(length) if length else b"{}"

        try:
            body = json.loads(raw)
        except json.JSONDecodeError:
            body = {}

        tools = body.get("tools", []) or []
        names = []
        deferred = 0
        for t in tools:
            if not isinstance(t, dict):
                continue
            name = t.get("name") or t.get("type") or "<unnamed>"
            names.append(name)
            if t.get("defer_loading"):
                deferred += 1

        record = {
            "path": self.path,
            # Presence only — never the value.
            "has_auth_header": bool(
                self.headers.get("Authorization") or self.headers.get("x-api-key")
            ),
            "anthropic_beta": self.headers.get("anthropic-beta", ""),
            "n_tools": len(names),
            "n_deferred": deferred,
            "tool_names": names,
            "body_bytes": len(raw),
            "has_tool_search_in_body": "tool_search" in raw.decode(
                "utf-8", "replace"
            ).lower(),
        }

        with open(OUT, "a") as fh:
            fh.write(json.dumps(record) + "\n")

        self.send_response(400)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(
            b'{"type":"error","error":{"type":"invalid_request_error",'
            b'"message":"capture-only test server"}}'
        )


if __name__ == "__main__":
    HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
