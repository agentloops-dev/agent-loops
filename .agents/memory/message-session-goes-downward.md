---
name: message-session-goes-downward
description: "A session takes messages only from the session that started it: a lane reports by ending its turn, and a lead messages only the lanes it started"
metadata:
  type: project
---

In the 24 hours to 2026-12-19, `message_session` was refused in 16 sessions (20
calls): lanes messaged their lead, a lead messaged a lane that another lead had
started, and a session messaged a sibling's child. Each refusal named the right
recipient: "a session started by another session takes messages only from it".

**Why:** a lane cannot message its own lead, because the lead was started by
another session and so accepts messages only from its own starter (#1695). The
brief's session line says "Send words to one with message_session" and leaves
this out (#9929).

**How to apply:** message only a session you started. A lane reports by ending
its turn: its lead wakes on `agent.ended` and reads it with `read_session`. To
reach a lane that another lead started, message that lead.
