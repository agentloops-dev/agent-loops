---
name: fake-runtime-needs-a-scratch-shell
description: "AGENTS_TEST_SEARCH_PATHS is dead since the Go host and once started the real Grok; use AGENTS_TEST_RUNTIMES (launch.sh's default since #8289), not a scratch SHELL"
metadata:
  type: feedback
  modified: 2026-12-05T00:00:00.000Z
---

The Go agentsd (since #1314) ignores `AGENTS_TEST_SEARCH_PATHS`. On 2026-10-22 a scratch run with
it started the person's real Grok CLI until stopped with `agents/stop`. A scratch `SHELL` with the
fake first on its PATH fixed Grok, but not Claude, which a Mac host takes from its own copy in
`<root>/cache/tools` first ([[autopilot-walk-starts-real-claude]]).

Since #8289 the host reads `AGENTS_TEST_RUNTIMES=<dir>` and starts runtimes from `<dir>` only, by
executable name (`npx` is Claude). run-app's `launch.sh` sets it to `$ROOT/fake-runtimes` by default;
`scripts/install-fake-runtimes.sh <dir>` fills a folder of your own.

**Why:** a real runtime costs money and acts on files; the old override failed silently.
**How to apply:** before prompting a runtime on a scratch root, run `rpc.py $ROOT call runtimes/list`
and abort unless its `path` is in the fakes' folder. Related:
[[the-run-app-skill-is-how-to-test-a-change]].
