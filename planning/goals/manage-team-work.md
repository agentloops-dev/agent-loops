---
type: goal
ref: manage-team-work
---

# Give enterprise teams control over agent work

## Intended outcome

An organisation can control access, data, and spending across its projects and
machines. Its administrators can see who took an action and investigate problems.

## Success criteria

- An organisation's report reader can see usage, cost, and time by person, project,
  and machine. A total across machines agrees with the figures those machines report.
- An audit record for an action on a machine identifies the person and client that
  made the request.
- An administrator can set a policy and budget on the control plane. A machine allows
  a request within those limits and refuses one that exceeds them.
- A user with access to one organisation can read its records. Requests for
  records in a second organisation fail.
- An organisation can use Hosted or run its own control plane. Its agents run on
  its machines. A store inspection confirms the control plane has no AI key or
  compute credential it can use on the customer's behalf.
- Deployment checks confirm TLS 1.2 or later and encryption at rest for the
  data the service keeps. Retention checks confirm that expired records are
  removed. In the single-user Mac setup, the local control plane works without
  a remote service.

## Supporting decisions

- [Product direction: organisation reports](../../docs/explanation/direction.md#reports)
- [Product direction: hosting, trust, and data principles](../../docs/explanation/direction.md#principles)
- [Decision on audit records and attribution](https://github.com/agentloops-dev/agent-loops/issues/996)
- [Decision on organisation policy and budgets](https://github.com/agentloops-dev/agent-loops/issues/998)
- [Decision on sealing customer secrets to their machines](https://github.com/agentloops-dev/agent-loops/issues/3401)
- [Decision on the single-user Mac setup](https://github.com/agentloops-dev/agent-loops/issues/4224)
