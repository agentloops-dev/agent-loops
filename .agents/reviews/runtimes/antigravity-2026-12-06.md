# Antigravity 1.5.2, 2026-12-06 (weekly runtime check)

1.4.5 → 1.5.2, on main 6b85e47f4a, run 2026-12-06-164842, by `scripts/nightly-runtimes.py` (#39, #1284).

| Step | Result |
| --- | --- |
| update | passed |
| build | passed |
| tests | passed |
| install | passed |
| handshake | passed |
| tools | passed |
| turn | **failed** (default model) |

## Assessment (#47)

Not assessed: it failed at turn.

```
agent C0A72E35-A905-48FA-AA00-51D1EEAEEE46 on the default model: finished, and the reply had no OK in it
{"id": "C0A72E35-A905-48FA-AA00-51D1EEAEEE46", "revision": 9, "runtimeID": "antigravity", "cwd": "file:///tmp/run-n39-164842/work", "title": "Reply with the single word OK and nothing else. Do not use a\u2026", "state": "finished", "runtimeSessionID": "agy_acp_server-86c71ee5-8419-49b4-a989-2bb64a9dd26e", "startOptions": {"values": {}, "extraArguments": []}, "advertisedOptions": [{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "agy_acp_server-smart", "options": [{"name": "agy_acp_server-fast", "value": "agy_acp_server-fast"}, {"name": "agy_acp_server-smart", "value": "agy_acp_server-smart"}]}, {"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": "default", "options": [{"name": "default", "value": "default"}, {"name": "acceptEdits", "value": "acceptEdits"}, {"name": "bypassPermissions", "value": "bypassPermissions"}]}], "availableCommands": [], "createdAt": 818300957.728283, "lastActivityAt": 818300957.886684, "isUnread": true, "endedReason": "endTurn", "report": {"outcome": "done", "message": "You said: You are Antigravity; I am Alex.", "at": 818300957.886683}, "effectiveSandbox": {"state": "none", "requested": "runtime"}, "madeInRoot": "3D27CA97-B1C6-412B-8E10-880305DAD3AB", "levels": {"model": "balanced", "permission": "ask"}, "project": "p-pl4is36q463j", "refsRevision": 1}
replied: You said: You are Antigravity; I am Alex. In a question to me (a form card, a turn ending on my answer, a question in a reply), write "Antigravity (this agent) will…" and "Alex, do you want…?", never a bare "I"
```
