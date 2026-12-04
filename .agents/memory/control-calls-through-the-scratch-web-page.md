---
name: control-calls-through-the-scratch-web-page
description: rpc.py reaches only the host; send a control-plane method (providers/add with a preset's api, machineGroups/*) for a scratch walk over the paired web page's own WebSocket
metadata:
  type: reference
---

`rpc.py ROOT call` talks to the scratch host's socket, so a control-plane method such as
`providers/add` answers "Method not found" (#8128). The Mac and web forms cannot set a preset's
`api` (the address of a fake such as `fake-digitalocean.py`). For a scratch walk:

1. Pair the browser tools with the scratch web page (`agents-control code --client --browser --home $ROOT/control`, open `WEB_URL#code=…`).
2. `browser_evaluate` a patch of `WebSocket.prototype.send` that keeps `this` in `window.__ws`, then move to another page so the page sends a call.
3. Send `{"m":{"jsonrpc":"2.0","id":N,"method":…,"params":…}}` on `window.__ws` and read the frame with the same id.

Example: `providers/add` with `{"name":"Scratch DO","kind":"commands","commands":{"preset":"digitalocean-api","api":"http://127.0.0.1:<port>"},"secrets":{"DIGITALOCEAN_API_TOKEN":"scratch"}}`, then `machineGroups/register` and `approveInstall`. Installs to the fake's TEST-NET addresses fail after 3 tries, which gives failed members to show.

The provider's answer and the window name the carrying machine by its real host name. Crop or scroll shots so that no real name shows: the repository is public. Related: [[run-app-stop-glob-eats-sibling-tmp-dirs]].
