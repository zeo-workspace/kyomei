#!/usr/bin/env python3
"""Capture-only stand-in for api.anthropic.com, with a configurable status.

Sibling of ../tool-search-test/capture_proxy.py, which is frozen: it is the
artifact behind Test 10 and must keep answering 400 so that result stays
reproducible. This one adds the two things the credential probe needs.

  * A configurable response status. 400 is not a refresh trigger; 401 is. The
    reactive refresh path can only be exercised by answering 401.
  * An equality check against the seeded access token, so "reused the badge we
    planted" can be told apart from "obtained a different one". A boolean
    has_auth_header cannot distinguish those.

SECURITY: the authorization header is compared and then dropped. Its value is
never written to disk or printed. Only the boolean result of the comparison is
recorded, and the seeded token it is compared against is itself a fake.
"""
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8765
OUT = sys.argv[2] if len(sys.argv) > 2 else "/dev/stdout"
STATUS = int(os.environ.get("PROBE_STATUS", "400"))
SEEDED = os.environ.get("PROBE_SEEDED_TOKEN", "")

BODIES = {
    400: b'{"type":"error","error":{"type":"invalid_request_error",'
         b'"message":"capture-only probe server"}}',
    401: b'{"type":"error","error":{"type":"authentication_error",'
         b'"message":"OAuth token has expired"}}',
}


class Handler(BaseHTTPRequestHandler):
    request_index = 0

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
        Handler.request_index += 1

        length = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(length) if length else b"{}"

        # Compared, never stored. Both sides are fakes; the result is a boolean.
        presented = self.headers.get("Authorization", "")
        if presented.lower().startswith("bearer "):
            presented = presented[7:]
        api_key = self.headers.get("x-api-key", "")

        record = {
            "n": Handler.request_index,
            "path": self.path,
            "status_returned": STATUS,
            "has_auth_header": bool(presented or api_key),
            "auth_matches_seeded": bool(SEEDED) and presented == SEEDED,
            "used_api_key_header": bool(api_key),
            "body_bytes": len(raw),
        }
        with open(OUT, "a") as fh:
            fh.write(json.dumps(record) + "\n")

        body = BODIES.get(STATUS, BODIES[400])
        self.send_response(STATUS)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
