---
type: goal
ref: deliver-to-production
---

# Deliver priority work at a predictable cost

## Intended outcome

Agents plan, prioritise, and deliver work from a request. A lead can see when
work is likely to land, what it may cost, and how those forecasts change.

## Success criteria

- With Autopilot enabled, a request becomes an epic with issues. The lead starts
  ready issues in priority order, respects dependencies, and stays within the
  project's limits.
- An agent opens a pull request that links to its issue. Required checks pass before
  the change merges. The release and deploy use the customer's CI or machines.
- A person can see the deploy and any required approval. They can trace the deployed
  version to its issue and pull request in Lineage.
- A production health signal can start a workflow that files or updates a linked
  bug. The release or deploy that produced the signal is visible from the bug.
- A lead can see a delivery range for an epic and an estimate of its cost before
  work finishes. The forecasts use available history and update as work
  progresses. The lead can compare the forecasts with actual delivery and cost.

## Supporting decisions

- [Product direction: from idea to production](../../docs/explanation/direction.md#from-idea-to-production)
- [Decision on delivery and health in Lineage](https://github.com/agentloops-dev/agent-loops/issues/3579)
- [Autopilot start rules and limits](../../docs/explanation/autopilot.md)
- [Forecasting, estimates, and cost reports](../../docs/reference/reports.md)
- [Product direction: workflows with existing tools](../../docs/explanation/direction.md#bringing-other-tools-in)
