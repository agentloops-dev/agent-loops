---
diataxis: explanation
devices: [mac, iphone, ipad, server]
description: What Dragon Rider is after the removals of December 2026, its parts, what the person and the agents do, what limits agents, and a table of the removed features and their issues.
---

# What Dragon Rider is

This page tells what Dragon Rider is after the removals that Alex chose on 2026-12-26. The
aim was to cut the product back to its core, and to keep the door open, so that a removed
feature can come back later.

Each removal has its own issue, with the label `removed`. The issue has a write-up of the
feature and the number of the pull request that removed it. To bring a feature back, start
from its write-up and revert that pull request. See
[What was removed](#what-was-removed-and-where-to-find-it).

## What it is

Dragon Rider lets **one person** run many coding agents at the same time, on their own
machines, and follow them from a Mac, an iPhone or an iPad.

The person starts sessions. Each session is one agent, on one runtime, in a folder or a
worktree, on one machine. Agents do the work, open pull requests, wait for events, and ask
the person only when they must. Workflows start agents by themselves, on a schedule or when
an event occurs.

## The parts

```mermaid
flowchart LR
  Mac[Mac app] --> CP[Control plane]
  Remote[Remote on iPhone and iPad] --> CP
  SignUp[Sign-up page] --> Hosted[Hosted at agentloops.dev]
  Hosted --> CP
  CP --> M1[This Mac: agentsd]
  CP --> M2[Linux and cloud machines: agentsd]
  M1 --> R[Runtimes]
  M2 --> R
  M1 --> F[Forges, trackers, connectors]
  M2 --> F
```

| Part | What it is |
| --- | --- |
| **Clients** | There are 2 clients: the **Mac app** and the **Remote** on iPhone and iPad. One **web page** stays, for sign-up and sign-in to Hosted only. There is no web client. |
| **The person** | Each control plane has one person, and each hosted account has one person. There are no teams, organisations, groups, bots, roles or invitations. |
| **Control plane** | It runs on the Mac (the default for the Mac download), in the person's own cloud, or at **Hosted** (agentloops.dev). Hosted gives each account its own isolated store. See [The control plane](control-plane.md). |
| **Machines** | This Mac, Linux hosts, and cloud machines from the machine providers (DigitalOcean, AWS, Google Compute Engine, Codespaces, Coder, Docker and the others), with warm pools and set-up scripts. A machine joins when the person approves it (the machine lock). |
| **Runtimes** | Claude, Codex, OpenCode, Grok, Cursor, Copilot, Gemini and Antigravity. Auto picks one. Allowances and keep-going handoffs stay. See [Runtimes](../reference/runtimes.md). |

## What the person does

On the Mac, the sidebar holds:

- **+ New session** and **Search**.
- **Needs you:** each question, permission ask, approval (connector, workflow, plugin,
  guarded file, archive), machine join and sign-in that waits for the person.
- **Messages:** messages from the person's connectors.
- **Work:** the forge's **Issues** and **Pull requests**, with their checks.
- **Connectors**, **Workflows** and **Machines**.
- **Reports:** **Cost** (Spend, Tokens, Time), **Velocity**, **Cycle time** and
  **Follow-on**. These are on the Mac only.
- **Artifacts**, **Pinned** and **Recent**.

In a chat, the person reads the agent's work, answers, attaches files, reviews changes,
edits files, uses a shell and looks at pages. Voice mode and Dictate stay. The Remote shows
the same sessions, Needs you, notifications, Live Activities and widgets. See
[The sidebar](../reference/sidebar.md).

## What the agents do

- **Sessions and worktrees:** agents start, move, message and archive sessions, each in its
  own worktree.
- **Leases:** an agent takes a lease before it uses a shared thing (a build, a simulator,
  the browser, the screen, CI). See [Leases on shared resources](leases.md).
- **Events and waits:** an agent waits for an event (a pull request merged, checks passed,
  an agent ended, mail received) and does not poll. See [Events](../reference/events.md).
- **Workflows:** a workflow starts an agent on a schedule, when an event occurs, or when
  the person starts it. See [Workflows](../reference/workflows.md).
- **Tools:** the app gives agents tools for questions, notices, secrets, outside accounts,
  the browser, the screen, artifacts, docs, machines and connectors. See
  [Agent tools](../reference/agent-tools.md).

## Integrations

- **Forges and trackers:** GitHub, GitLab, Bitbucket, Forgejo, Azure DevOps, Azure Boards,
  Jira and Linear. Each gives issues, pull requests, checks and events.
- **Monitoring:** Sentry and Better Stack.
- **Channels:** Slack, Google Chat, WhatsApp and email.
- **Connectors:** MCP servers from the registry, added by hand, or added to a project.
  Skills and marketplaces too.

See [Integrations](../reference/integrations.md).

## What limits and protects agents

There is no policy. These things limit and protect agents:

- The runtime's own **permission mode** and **sandbox**, and the **permission asks** in
  Needs you.
- **Approvals** of connectors, workflows and plugins, and **guarded files**.
- The **machine lock:** a machine joins only when the person approves it.
- **Plain settings:** connector tools (Allow, Ask or Off, and the project action grants for
  GitHub and Email), notice limits, the most sessions not archived, and commit trailers.
- **Secrets**, which stay with their machine and are read through the app, and the
  **audit**, which records secret reads and actions.

## What was removed, and where to find it

| Removed | Issue | Pull request that removed it |
| --- | --- | --- |
| The web UI, except the sign-up page | #10653 | #10671 |
| Links into the web UI from the Mac and the Remote (Open in Browser, web links, Serve to browsers) | #10652 | #10668 |
| The browser door: page listeners, Serve to browsers, browser codes, Web Push | #10670 | #10685 |
| Finance: cost centres, monthly statement, budgets, seat prices, spending limits, Read API, OpenCost, OTLP | #10654 | #10680 |
| Groups, bots, team workflows, catalogue governance, audit sinks | #10655 | #10693 |
| Organisation sign-in (OIDC), domain claims, SCIM | #10656 | #10695 |
| People, roles, invitations | #10657 | #10697 |
| Model Access (organisation keys and gateways), MDM pinning | #10658 | #10682 |
| All policy layers (Organisation, You, Folder) and Stop All | #10659 | #10690 |
| Achievements | #10660 | #10677 |
| Deployment: Deploys, Releases, the deploy model, deploy events, delivery reports, Deploy to Cloud Run | #10661 | #10684 |
| The CI and CD set-up tools: `set_ci_secret`, `set_ci_variable`, `set_environment_gate` | #10665 | #10669 |
| The Store sizes report and `stores/list` (the store bounds stay) | #10666 | #10692 |
| Autopilot and Work ▸ Next | #10645 | #10675 |
| The agents' GitHub bot (GitHub App) | #10643 | #10676 |

#10649 changed the rules and
the [Direction](direction.md) page to match. #10650
moved the reports that people used from the web to the Mac before the web client went.

## What stays the same

- The way this repository works: one issue, one pull request and one agent each; CI as the
  only gate; auto-merge; signed builds and TestFlight. These ship Dragon Rider, and they
  do not use the removed features.
- The control plane's own deploy scripts and the hosted service (`deploy/gcp`,
  `agents-hosted`).
- The data rules: each store has bounds, and records age out after 90 days. See
  [How data stores stay bounded](data-stores.md).
