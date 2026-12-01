---
name: Main is broken
on:
  - run.completed:
      server: github
      workflow: ci.yml
      branch: main
      conclusion: [failure, timed_out]
      anyone: true
until:
  - run.completed:
      server: github
      workflow: ci.yml
      branch: main
      conclusion: success
      anyone: true
agent: labelled
enabled: false
to:
  labels: [lead]
  not-labels: [fix-main]
deliver: steer
end-message: The warning ended. Check that CI on main passed before you push.
---

Stop pushes while CI on `main` is red. Leave the failure for the Fix main
workflow to repair.

If you have no other work, use `wait_for_event` for `run.completed` on GitHub
with `where: {workflow: ci.yml, branch: main, conclusion: success, anyone: true}`.
You can also wait for `workflow.completed` with
`where: {workflow: main-is-broken}` to hear when this warning ends for any
reason. Check the current CI result before you wait and before you push.
