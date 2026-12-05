---
name: autopilot-walk-starts-real-claude
description: A scratch host with Autopilot on starts real Claude leads; a fake-first PATH does not stop it, as the host fetches its own Claude copy into cache/tools
metadata:
  type: feedback
---

On 2026-12-02 (#8278) a walk turned Autopilot on in a scratch root, with fake runtimes first on the
scratch shell's PATH and `runtimes/list` showing only fake paths. Autopilot's runs still started two
leads on a real Claude: the host had fetched its own copy to `<root>/cache/tools/claude/…`
(the runtime's app copy), which the PATH check does not show. They ran in the empty scratch repo until
the walk killed them. Any event (a forge write, Raise estimate, sign-in) kicks a run at once.

**Why:** a real runtime costs money and acts on files; [[fake-runtime-needs-a-scratch-shell]] is not
enough once Autopilot or any start can use the app's own copy.

**How to apply:** in a walk that turns Autopilot on, seed its rows and walk with no forge writes, or
watch `agents/list` and `agents/stop` every started session at once; after `stop.sh`, check
`pgrep -fl run-<slug>` for a leftover runtime and kill it.
