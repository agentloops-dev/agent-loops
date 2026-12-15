---
name: walk-click-does-not-select-sidebar-rows
description: walk.py click never changes a sidebar List's selection (even key and in front); use walk.py select, or a real CGEvent click with the screen lease
metadata:
  type: project
---

`walk.py click` on a row of a sidebar `List(selection:)` (the project window's section list) reaches the row's hosting view but never changes the selection, also with the scratch window active and key (#9314, 2026-12-10). `walk.py select TEXT` does select, through AX, but selecting the row that is already selected calls no selection setter.

**Why:** a lane took a dead click for a broken feature, and the other way round.

**How to apply:** to pick a row, use `walk.py select`. To test what a real click does (a click on the selected row, a tap gesture on a row), take the `screen` lease while Alex is idle (`HIDIdleTime`), bring the scratch window in front (`osascript … set frontmost … unix id`), post a `CGEvent` left click at the window's frame plus the shot's point, then give the front back. The mouse's side buttons are the same with `otherMouseDown` and `mouseEventButtonNumber` 3 (back) or 4. Related: [[drive-a-scratch-window-by-pid-with-ax]].
