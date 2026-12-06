---
name: approval-waits-hold-places
description: "A lane waiting on an event still counts toward the total until it is archived"
metadata:
  type: project
  modified: 2026-12-06T00:00:00.000Z
---

The policy limits starts by agents and automation when the total reaches `helpers.mostNotArchived` (#8543). A session waiting in `wait_for_event` keeps its place in the total until it is archived. A wait uses no compute or allowance. Archive sessions when their work is done.
