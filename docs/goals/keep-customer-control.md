---
type: goal
ref: keep-customer-control
---

# Keep customers in control of their systems and data

## Intended outcome

Customers control their compute, repositories, AI access, and policies. They can use
Hosted, run their own control plane, or work on their Mac as a single user.

## Success criteria

- The same product supports Hosted, self-hosted, and single-user operation. The
  single-user Mac setup opens with a local control plane and requires no remote service.
- In Hosted and self-hosted setups, agents run on customer machines. A control plane
  store inspection shows no customer AI key or compute credential that the service can use.
- In a test with two organisations, a signed-in user can access their own records.
  Requests for the other organisation's records fail.
- A deployment check confirms TLS 1.2 or later for network connections and encryption
  at rest for data the service keeps. Retention checks confirm that the service keeps
  only the records it needs and removes expired records.

## Supporting decisions

- [Product direction: hosting, trust, and data principles](../explanation/direction.md#principles)
- [Decision on sealing customer secrets to their machines](https://github.com/agentloops-dev/agent-loops/issues/3401)
- [Decision on the single-user Mac setup](https://github.com/agentloops-dev/agent-loops/issues/4224)
