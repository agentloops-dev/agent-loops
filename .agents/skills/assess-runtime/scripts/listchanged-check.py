#!/usr/bin/env python3
"""Check that a runtime acts on tools/list_changed (#10309).

    listchanged-check.py ROOT RUNTIME FOLDER LOGFILE PORT [--silent] [--next-turn]

Needs a scratch root (run-app's launch.sh --real-runtimes) and listchanged-server.py running
on PORT with LOGFILE, named `lcserver` in FOLDER/.agents/mcp.json and approved there.
The agent lists the server's tools, calls `one`, and waits (a shell loop until the checker says go). Meanwhile the server
adds `two`, withdraws `one` and sends the notice (--silent: adds `two` and sends none). The agent then
calls `two` and `one`: in the same turn, so the runtime cannot have restarted. With --next-turn the
change is made between two turns instead (the runtime may start again, and so list again anyway).
Prints the server's own log (did the runtime open the stream, list again, call `two`?) and what
the agent said. Answers permission cards with allow-once.
"""
import json, os, sys, time, urllib.request
sys.path.insert(0, os.path.join(os.path.dirname(__file__), "../../run-app/scripts"))
from rpc import Client

root, runtime, folder, log, port = sys.argv[1:6]
silent = "--silent" in sys.argv


def admin(act, name):
    urllib.request.urlopen(urllib.request.Request(f"http://127.0.0.1:{port}/admin/{act}?name={name}", method="POST"), timeout=5).read()


def settle(c, agent, seconds):
    end = time.time() + seconds
    time.sleep(3)
    while time.time() < end:
        for p in c.call("permissions/pending", {}) or []:
            allow = next((o["optionID"] for o in p["options"] if o["kind"] == "allow_once"), None)
            if allow:
                c.call("permissions/answer", {"permissionID": p["id"], "optionID": allow})
        a = next((x for x in c.call("agents/list", {"includeArchived": False}) if x["id"] == agent), None)
        if a and a.get("state") in ("finished", "stopped", "failed"):
            return a.get("state")
        time.sleep(2)
    return "timeout"


def said(c, agent):
    page = c.call("agents/transcript", {"agentID": agent, "limit": 60})
    out = []
    for e in page.get("entries", []):
        s = json.dumps(e)
        out.append(s[:400])
    return out


c = Client(root)
open(log, "w").close()
CALLS = ("Then call the tool `two` of lcserver, and then its tool `one`. If a tool is not in your tool list, "
         "check the server's tools again before you give up. Reply in one line: what you saw and what each call answered.")
START = "Use the MCP server named lcserver. List the tools it offers, then call its tool `one`. "
nextturn = "--next-turn" in sys.argv
GO = log + ".go"
if os.path.exists(GO):
    os.remove(GO)
prompt = START + ("Reply with the tool names you saw." if nextturn else
                  f"Then run the shell command `until [ -e {GO} ]; do sleep 2; done` and wait until it ends. " + CALLS)
agent = c.call("agents/start", {"runtimeID": runtime, "cwd": "file://" + os.path.abspath(folder), "prompt": prompt})


def change():
    admin("silent" if silent else "add", "two")
    if not silent:
        admin("remove", "one")


if nextturn:
    print("turn 1:", settle(c, agent, 240))
    mark = len(said(c, agent))
    change()
    time.sleep(5)
    c.call("agents/prompt", {"agentID": agent, "text": CALLS, "attachments": []})
    print("turn 2:", settle(c, agent, 240))
else:
    mark = 0
    end = time.time() + 180
    while time.time() < end and "tools/call one" not in open(log).read():
        time.sleep(1)
    time.sleep(8)  # the agent is in its sleep now
    change()
    time.sleep(3)
    open(GO, "w").close()
    print("turn:", settle(c, agent, 300))
print("--- server log ---")
print(open(log).read())
print("--- transcript (after turn 1) ---")
for line in said(c, agent)[mark:]:
    print(line)
print("agentID", agent)
