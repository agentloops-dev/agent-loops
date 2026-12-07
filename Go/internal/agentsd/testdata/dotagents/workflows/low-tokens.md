---
name: Low tokens
on: cost.allowance_low
until: cost.allowance_ok
match: [runtime, account]
agent: labelled
enabled: false
to:
  event-credential: true
deliver: steer
hold-starts: true
hold-starts-except-high: true
for: 24h
end-message: The Low tokens broadcast ended. Check the allowance before you start new work.
---

Finish the work in progress. Start new work or helper sessions only for
high-priority work. Use as few tokens as possible.

When you have no work in progress, use `wait_for_event` for
`cost.allowance_ok`. Set `where` to the runtime and account in the event.
Check that the broadcast is still active before you wait.
