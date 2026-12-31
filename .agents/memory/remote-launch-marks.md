---
name: remote-launch-marks
description: The Debug Remote with -walk logs `perf <step> N ms since launch` from process start to the first list; first-list is the first idle main run loop, not the first row
metadata:
  type: project
---

The Debug simulator Remote launched with `-walk` writes `perf app-init|model|copy|copy-drawn|connect|first-row|connected|announced|identified|files|snapshot|first-list` lines to `remote.log` (`LaunchMarks`, #10121). Relaunch with `xcrun simctl launch <udid> com.alexecollins.agents.remote -walk` after `remote.sh up … -pair` once; no reinstall keeps the pairing.

**Why:** #10121 found that `first-list` (the first `beforeWaiting` after the first row) waits for the connection's catch-up. The main run loop does not sleep from launch until about `announced`. The rows themselves come from the local copy before the socket connects (`first-row`). About 1.1 s before `app-init` is the Debug dylib load (dyld_sim), not app code.

**How to apply:** report `first-row` and `first-list` separately. Throw away the first launch after an install (it is about 1 s slower). Take launches only at a load below about 10: the simulator's boot drives the load to 100 for minutes.
