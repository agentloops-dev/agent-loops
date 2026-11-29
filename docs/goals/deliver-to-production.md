---
type: goal
ref: deliver-to-production
---

# Deliver work from idea to production

## Intended outcome

A person describes a change. Agents plan the work, deliver it, and bring production
problems back into the project's work.

## Success criteria

- With Autopilot enabled, a request becomes an epic with issues. A lead starts ready
  work in dependency order and within the project's limits.
- An agent opens a pull request that links to its issue. Required checks pass before
  the change merges. The release and deploy use the customer's CI or machines.
- A person can see the deploy and any required approval. They can trace the deployed
  version to its issue and pull request in Lineage.
- A production health signal can start a workflow that files or updates a linked
  bug. The release or deploy that produced the signal is visible from the bug.

## Supporting decisions

- [Product direction: from idea to production](../explanation/direction.md#from-idea-to-production)
- [Decision on delivery and health in Lineage](https://github.com/agentloops-dev/agent-loops/issues/3579)
- [Autopilot start rules and limits](../explanation/autopilot.md)
