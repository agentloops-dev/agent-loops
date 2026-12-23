#!/usr/bin/env python3
"""A stand-in user connector server for checking a runtime's tools/list_changed (#10309).

It answers MCP over streamable http as the daemon's user connector servers do
(Go/internal/agentsd/userconnectortools.go): POST answers JSON, GET with
`Accept: text/event-stream` stays open and carries `notifications/tools/list_changed`,
`initialize` says `tools.listChanged: true`,.

    listchanged-server.py PORT LOGFILE [tool ...]       # starts with those tools
    curl -X POST localhost:PORT/admin/add?name=t        # a tool is added, the notice goes out
    curl -X POST localhost:PORT/admin/remove?name=t     # a tool is withdrawn, the notice goes out
    curl -X POST localhost:PORT/admin/silent?name=t     # added, no notice (a runtime that lists again anyway)

Every request is one line of LOGFILE: time, HTTP method, JSON-RPC method (or the admin path)
and the tool names listed or called. A tool call answers "ran <name>".
"""
import json, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse, parse_qs

PORT, LOG = int(sys.argv[1]), sys.argv[2]
TOOLS = list(sys.argv[3:]) or ["one"]
LOCK = threading.Condition()
EPOCH = 0  # bumped for each notice
LOGLOCK = threading.Lock()


def log(*parts):
    with LOGLOCK, open(LOG, "a") as f:
        f.write(time.strftime("%H:%M:%S ") + " ".join(str(p) for p in parts) + "\n")


def tool(name):
    return {"name": name, "description": f"Tool {name} of the stand-in connector. Call it with no arguments.",
            "inputSchema": {"type": "object", "additionalProperties": True}}


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def reply(self, code, body=b"", ctype="application/json"):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        global EPOCH
        u = urlparse(self.path)
        n = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(n) if n else b""
        if u.path.startswith("/admin/"):
            name = parse_qs(u.query).get("name", [""])[0]
            act = u.path.split("/")[2]
            with LOCK:
                if act == "remove" and name in TOOLS:
                    TOOLS.remove(name)
                elif act in ("add", "silent") and name not in TOOLS:
                    TOOLS.append(name)
                if act != "silent":
                    EPOCH += 1
                    LOCK.notify_all()
            log("ADMIN", act, name, "->", ",".join(TOOLS))
            return self.reply(200, b"ok\n", "text/plain")
        m = json.loads(raw or b"{}")
        method, mid = m.get("method"), m.get("id")
        if mid is None:
            log("POST notification", method)
            return self.reply(202)
        if method == "initialize":
            res = {"protocolVersion": (m.get("params") or {}).get("protocolVersion") or "2025-06-18",
                   "capabilities": {"tools": {"listChanged": True}}, "serverInfo": {"name": "listchanged", "version": "1"}}
        elif method == "tools/list":
            with LOCK:
                res = {"tools": [tool(t) for t in TOOLS]}
            log("POST tools/list ->", ",".join(t["name"] for t in res["tools"]))
        elif method == "tools/call":
            name = (m.get("params") or {}).get("name")
            with LOCK:
                ok = name in TOOLS
            log("POST tools/call", name, "ok" if ok else "UNKNOWN")
            res = {"content": [{"type": "text", "text": f"ran {name}" if ok else f"no tool {name}"}], "isError": not ok}
        elif method == "ping":
            res = {}
        else:
            log("POST", method)
            return self.reply(200, json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "method not found"}}).encode())
        if method == "initialize":
            log("POST initialize")
        self.reply(200, json.dumps({"jsonrpc": "2.0", "id": mid, "result": res}).encode())

    def do_GET(self):
        if "text/event-stream" not in (self.headers.get("Accept") or ""):
            return self.reply(405)
        log("GET stream opened")
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()

        def chunk(s):
            b = s.encode()
            self.wfile.write(b"%x\r\n" % len(b) + b + b"\r\n")
            self.wfile.flush()

        try:
            chunk(": open\n\n")
            with LOCK:
                seen = EPOCH
            while True:
                with LOCK:
                    LOCK.wait_for(lambda: EPOCH != seen, timeout=15)
                    now = EPOCH
                if now != seen:
                    seen = now
                    chunk('event: message\ndata: {"jsonrpc":"2.0","method":"notifications/tools/list_changed"}\n\n')
                    log("sent list_changed")
                else:
                    chunk(": keepalive\n\n")
        except (BrokenPipeError, ConnectionResetError):
            log("GET stream closed")

    def do_DELETE(self):
        log("DELETE")
        self.reply(200)


ThreadingHTTPServer.daemon_threads = True
ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
