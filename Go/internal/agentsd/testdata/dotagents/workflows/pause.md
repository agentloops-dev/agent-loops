---
name: Pause
on: manual
agent: labelled
enabled: false
to:
  labels: [lead]
deliver: steer
hold-starts: true
for: 11h
end-message: Pause ended. Check for other active holds before you start new work.
---

Land open pull requests. Fix their conflicts and failed checks. Start no new work.

When you have no open pull requests to land, use `wait_for_event` for
`workflow.completed` with `where: {workflow: pause}`. Check that Pause is still
active before you wait. Check for other active holds before you start new work.
