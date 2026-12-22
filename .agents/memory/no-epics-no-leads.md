---
name: no-epics-no-leads
description: Alex 2026-12-21 - no epics, leads or standing epics; Autopilot starts a lane per issue in forge/next order with an optional any-of label filter
metadata:
  type: project
---

On 2026-12-21 Alex asked to simplify Autopilot and work: no type of work is treated
differently. Alex chose to remove epics fully (product and process) and to remove leads.
Autopilot starts a lane per ready issue in `forge/next` order (on hold, priority, size, age,
blocked-by kept), at or above its minimum priority, with an optional "any of these labels"
filter. Issues: #10151 (process), #10152 (daemon), #10153 (lead targets), #10154 (clients),
#10155 (close the open epics; Alex decides).

**Why:** epics, leads and standing epics made two starters, cutovers and special cases.

**How to apply:** file issues with no parent, ordered by "blocked by"; never start a lead or
file an epic. Older memories, reviews and specs that say "lead", "epic" or #4207/#4208
describe the old process. See [[no-feature-flags]].
