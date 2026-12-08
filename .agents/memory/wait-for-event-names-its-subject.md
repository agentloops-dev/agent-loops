---
name: wait-for-event-names-its-subject
description: "wait_for_event refuses `pr.merged` with no `pr`/`branch`/`fixes`/`mine`, `agent.ended` with no `agent`, and `agent.ended` beside other events"
metadata:
  type: project
---

In the 24 hours to 2026-12-06, 4 sessions had `wait_for_event` refused: 2 named
`pr.merged` with nothing that says which PR, 1 named `agent.ended` with no
`agent`, and 1 put `agent.ended` beside `issue.closed`, `pr.merged` and other
events.

**Why:** each event is about one subject, and a wait on `agent.ended` belongs to
that event alone, so a mixed list has no single subject to match.

**How to apply:** put the subject in `where` for every event, such as
`{"pr": 1234}`, `{"branch": "..."}`, `{"fixes": ["#1234"]}`, `{"agent": ["<id or
exact title>"]}` or `{"issue": [1234]}`, or pass `any: true` to wake on every
one. Call `agent.ended` on its own.
