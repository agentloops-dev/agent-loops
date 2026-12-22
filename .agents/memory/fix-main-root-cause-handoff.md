---
name: fix-main-root-cause-handoff
description: Fix main files a priority bug and starts no root-cause lane; Autopilot or a person starts it
metadata:
  type: project
---

On 2026-11-21, Fix main and the standing bug lane (#4207) both started lanes for
#6603 and #6619. This caused duplicate work.

File the quarantine bug with `bug`, `priority:medium`, no parent and no milestone.
Put the quarantine PR link and probable cause on the bug. Start no lane for it:
Autopilot (or a person) starts its lane in `forge/next` order. There are no leads
or standing epics since #10151 (2026-12-21).
