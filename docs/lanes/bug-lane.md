---
type: lane
ref: bug-lane
forge: github
query: 'repo:agentloops-dev/agent-loops is:issue is:open no:parent-issue label:bug -label:epic'
order: forge-next
---

# Bug lane

## Rationale

Give open bugs with no parent a lead. Bugs with a parent go to that epic's lead.

Take one issue at a time. Take a ready, available high-priority bug first.
When none is ready and available, take a medium-priority bug. Keep low-priority
bugs and bugs with no priority visible in the lane.

[Standing bug epic #4207](https://github.com/agentloops-dev/agent-loops/issues/4207)
