# Implementation plan for connector levels

**Branch** `agents/10129-connector-levels` · [Specification](spec.md)

## Summary

Part 1 delivers project event subscriptions, native webhooks, MCP Events discovery and
delivery, connector tools, and Work's control-plane forge API. Part 2 adds shared ACLs
for Work APIs and connector tools. Both parts start with GitHub and then email. Every
catalog entry migrates in a later slice if it is outside those first two slices.

## Technical context

- **Stack.** Go 1.26.12 for `agents-control`, `agents-hosted` and `agentsd`. Existing
  Swift and TypeScript clients keep their Work and Connectors entry points. Define
  wire types in `Packages/Wire` and generate client types with `scripts/wire.sh gen`.
- **Transport.** MCP Events defines occurrences and the connector subscription
  protocol. Kafka is the shared transport behind the existing authenticated machine
  WebSocket. The project store coordinates leadership, cursors and run claims. The
  Kafka cutover removes the disk event transport. Direct disk recovery stays in `agentsd`.
- **Libraries.** Reuse `modelcontextprotocol/go-sdk` v1.8.0, the repository's existing
  forge clients, and `go-imap/v2` for email. Use the official MCP Events Beta schema
  pinned to a reviewed commit. The pure-Go BSD-3-Clause `franz-go` client is the Kafka
  candidate. Check producer, consumer and authentication behaviour on GCP, AWS and
  Azure before pinning it in `Go/go.mod`. Measure runtime and dependency cost in that
  change. Use go2lean v0.33.0 for the pure routing and recipient predicates after the
  Go and Lean toolchain pins agree. [MCP Go SDK releases](https://github.com/modelcontextprotocol/go-sdk/releases)
  · [franz-go](https://github.com/twmb/franz-go)
- **State and custody.** Reuse store conditional writes for the project's commit
  boundary. The control plane holds inbound webhook verification credentials. Approved
  customer machines hold provider API credentials and execute tool and forge operations.
- **Validation.** Use the design's fixtures and acceptance checks for tenant isolation,
  replay and retry, connector migration, Work ACL parity, and stale leaders. Use its
  GitHub latency goal and broker conformance checks before the production cutover.

## Constitution check

The spec supplies acceptance scenarios. The design defines the records, contracts,
scope checks and verification steps. The plan keeps provider credentials on customer
machines, uses project-bound access, and requires negotiated MCP capabilities. Record
operational state and refusal reasons without keeping message bodies. Use generated wire
types and update the relevant client parity and documentation records in each slice.

## Project structure

| Area | Implementation location |
| --- | --- |
| Event transport, project admission, forge API and route records | `Go/internal/controlplane/` and `Go/internal/hosted/` |
| Machine execution, session discovery and existing provider clients | `Go/internal/agentsd/` and `Go/internal/mcpevents/` |
| First two connector sources | `Go/internal/githubmcp/` and `Go/internal/emailmcp/` |
| Verified decisions | `Go/internal/verified/` and `.github/workflows/go2lean.yml` |
| Wire schemas and affected clients | `Packages/Wire/`, `App/Sources/`, `Remote/Sources/`, and `Web/src/` |

## Delivery order

1. Establish the common wire, routing and durable admission foundations.
2. Prove GitHub end to end on a scratch control plane. Deliver `pr.opened` to the
   authorised project, start one run under retry, expose the comment tool, and serve
   Work reads through the control plane.
3. Add project definitions and prove email polling, cursor commits and leader handover.
4. Migrate the remaining catalog connectors and verify custom connectors. Switch the
   shared transport only after accounting for every enabled source and retiring
   user-scoped workflows. Keep one active transport.
5. Apply new ACLs to GitHub, then email, then all remaining tools and forge APIs. Use
   equivalent rules for the same operation through Work and MCP.

The [technical design](technical-design.md) is the source for the
[records](technical-design.md#records-and-ownership),
[contracts](technical-design.md#portable-event-transport),
[sequence diagrams](technical-design.md#sequence-diagrams), and
[validation scenarios](technical-design.md#validation-with-go2lean-v0330).
