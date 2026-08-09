#!/usr/bin/env python3
"""Logging forward proxy that makes a token refresh attempt observable.

Claude Code's OAuth refresh does not go through ANTHROPIC_BASE_URL, so the
capture server never sees it. Pointing HTTPS_PROXY here turns "did it try to
refresh?" from an inference into an observation: the CONNECT verb names its
target host in cleartext, before any TLS handshake.

SECURITY: only the CONNECT target (host:port) is recorded. Request headers are
drained without being logged, TLS is never terminated, and the tunnel is relayed
byte-for-byte without inspection -- so no token is observable even in principle.

PROBE_CONNECT_MODE=tunnel (default) relays upstream, which is what scenario 5
needs to reach a real invalid_grant. =refuse answers 502 without dialling out,
keeping a run fully offline.
"""
import json
import os
import select
import socket
import socketserver
import sys

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8766
OUT = sys.argv[2] if len(sys.argv) > 2 else "/dev/stdout"
MODE = os.environ.get("PROBE_CONNECT_MODE", "tunnel")

BUFSIZE = 65536


def record(event):
    with open(OUT, "a") as fh:
        fh.write(json.dumps(event) + "\n")


def relay(a, b):
    """Shuttle bytes between two sockets until either side hangs up."""
    socks = [a, b]
    try:
        while True:
            readable, _, errored = select.select(socks, [], socks, 30)
            if errored or not readable:
                return
            for src in readable:
                dst = b if src is a else a
                chunk = src.recv(BUFSIZE)
                if not chunk:
                    return
                dst.sendall(chunk)
    except OSError:
        return


class Handler(socketserver.StreamRequestHandler):
    timeout = 30

    def handle(self):
        try:
            request_line = self.rfile.readline(BUFSIZE).decode("latin-1").strip()
        except OSError:
            return
        parts = request_line.split()
        if len(parts) < 2:
            return
        method, target = parts[0], parts[1]

        # Drain the headers. They are never read into the record: a
        # Proxy-Authorization header would be exactly the kind of value this
        # probe must not touch.
        while True:
            line = self.rfile.readline(BUFSIZE)
            if not line or line in (b"\r\n", b"\n"):
                break

        if method != "CONNECT":
            record({"method": method, "target": target, "action": "rejected"})
            self.wfile.write(b"HTTP/1.1 501 Not Implemented\r\n\r\n")
            return

        record({"method": "CONNECT", "target": target, "action": MODE})
        if MODE == "refuse":
            self.wfile.write(b"HTTP/1.1 502 Bad Gateway\r\n\r\n")
            return
        self.tunnel(target)

    def tunnel(self, target):
        host, _, port = target.partition(":")
        try:
            upstream = socket.create_connection((host, int(port or 443)), timeout=15)
        except OSError as err:
            record({"target": target, "action": "connect_failed", "errno": err.errno})
            self.wfile.write(b"HTTP/1.1 502 Bad Gateway\r\n\r\n")
            return
        try:
            self.wfile.write(b"HTTP/1.1 200 Connection Established\r\n\r\n")
            self.wfile.flush()
            relay(self.connection, upstream)
        finally:
            upstream.close()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


if __name__ == "__main__":
    Server(("127.0.0.1", PORT), Handler).serve_forever()
