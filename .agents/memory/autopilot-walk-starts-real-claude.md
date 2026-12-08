---
name: autopilot-walk-starts-real-claude
description: A scratch host once started real Claude leads from its own cache/tools copy; since #8289 launch.sh gives it fake runtimes only, unless --real-runtimes
metadata:
  type: feedback
---

On 2026-12-02 (#8278) a walk turned Autopilot on in a scratch root, with fake runtimes first on the
scratch shell's PATH. Autopilot still started two leads on a real Claude: the host had fetched its
own copy to `<root>/cache/tools/claude/…`, which a Mac host prefers to the PATH.

Since #8289, run-app's `launch.sh` starts the host with `AGENTS_TEST_RUNTIMES=$ROOT/fake-runtimes`:
the host starts runtimes from that folder only (no app copy, no PATH, no first-use install).

**Why:** a real runtime costs money and acts on files.

**How to apply:** walk with launch.sh's default. Use `--real-runtimes` only when a walk needs a real
runtime; then never turn Autopilot on, stop every started session, and after `stop.sh` check
`pgrep -fl run-<slug>` for a leftover runtime. Check `RUNTIMES=` in launch.sh's output. Related:
[[fake-runtime-needs-a-scratch-shell]].
