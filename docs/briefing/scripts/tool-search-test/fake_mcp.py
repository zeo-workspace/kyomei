#!/usr/bin/env python3
"""Minimal stdio MCP server exposing N synthetic tools.

Used to check whether Claude Code sends tool schemas inline or defers them
behind tool search. Does nothing else: every tool call returns a stub.
"""
import json
import sys

N_TOOLS = 60


def tools():
    return [
        {
            "name": f"fake_tool_{i:02d}",
            "description": (
                f"Synthetic tool number {i} used only to inflate the tool count "
                "so that tool-search behaviour becomes observable. It performs no "
                "action and returns a fixed stub response."
            ),
            "inputSchema": {
                "type": "object",
                "properties": {
                    "query": {"type": "string", "description": "Arbitrary input."},
                    "limit": {"type": "integer", "description": "Arbitrary bound."},
                },
                "required": ["query"],
            },
        }
        for i in range(N_TOOLS)
    ]


def send(msg):
    sys.stdout.write(json.dumps(msg) + "\n")
    sys.stdout.flush()


def main():
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except json.JSONDecodeError:
            continue

        method = req.get("method")
        req_id = req.get("id")

        # Notifications carry no id and expect no reply.
        if req_id is None:
            continue

        if method == "initialize":
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {
                    "protocolVersion": req.get("params", {}).get(
                        "protocolVersion", "2025-06-18"
                    ),
                    "capabilities": {"tools": {"listChanged": False}},
                    "serverInfo": {"name": "faketools", "version": "1.0.0"},
                },
            })
        elif method == "tools/list":
            send({"jsonrpc": "2.0", "id": req_id, "result": {"tools": tools()}})
        elif method == "tools/call":
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {"content": [{"type": "text", "text": "stub"}]},
            })
        else:
            send({
                "jsonrpc": "2.0",
                "id": req_id,
                "error": {"code": -32601, "message": f"unsupported: {method}"},
            })


if __name__ == "__main__":
    main()
