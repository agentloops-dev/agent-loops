---
name: browser-tool-argument-names
description: browser_click takes `target`, not `ref`; browser_find takes `text` or `regex`, not `query`; the browser tools are deferred, so load their schema first
metadata:
  type: project
---

The `browser_*` tools are deferred: their schema is not in the prompt until `ToolSearch` loads it (`select:mcp__agents__browser_click,mcp__agents__browser_find,…`). Agents that guess the arguments get them wrong. `browser_click` takes the snapshot reference in `target` (a call with `ref` fails: "expected string, received undefined → at target"). `browser_find` takes `text` (a case-insensitive substring) or `regex`, not `query`.

**Why:** on 2026-12-24, 3 sessions each called `browser_click` with `ref` and `browser_find` with `query`, and lost a call and a retry each time.

**How to apply:** before the first browser call in a session, load the schemas of the browser tools you will use with one `ToolSearch` call. See [[browser-screenshots-land-in-the-main-checkout]] and [[use-browser-tool-not-chrome]].
