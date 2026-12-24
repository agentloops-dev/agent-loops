---
name: Fix failed checks
on:
  - checks.failed:
      server: github
agent: new
cooldown: 5m
labels: [dev-loop]
permission-mode: approve-for-me
enabled: false
when-done: archive
---

A pull request's checks failed (#10408). The event's data says which pull request, branch,
run and jobs. Follow the `fix-failed-checks` skill (`.agents/skills/fix-failed-checks/SKILL.md`)
from step 1 to the end, with the `github` server's tools. Fix on the PR's own branch with a
fix push (no `ci` lease, AGENTS.md "Landing a change"). Never rerun a job (#5754), never
weaken a check, never force-push and never push to `main`.
