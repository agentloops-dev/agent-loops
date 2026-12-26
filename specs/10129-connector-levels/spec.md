# Feature Specification: Connector levels (platform, user, project)

**Feature Branch**: `agents/10129-connector-levels`

**Created**: 2026-12-21

**Status**: Draft

**Issue**: #10129 (spike). Feature labels: `feature:integrations`, `feature:events`.

**Input**: Alex, 2026-12-21: "I think there are three levels. Platform: a single integration
for a platform, e.g. Slack or WhatsApp, which means ingress for messages for that platform
into the control plane. User: MCP for the user. Project: MCP for the project. Many
connectors make best sense at the platform level. E.g. github.com speaks to
control.agentloops.com. github.<x>.com would speak to agentloops-control.<x>.com."

## Context

The approved [connector routing review](technical-design.md#connector-routes) gives the source, destination, and
matching rules for each catalog entry.
The [technical design](technical-design.md) describes scoped delivery, payload protection,
and the contracts to verify with go2lean.

### What is there now (audit, 2026-12-21)

- **Two levels, not three.** A connector entry is in a folder's `.agents/mcp.json`
  (approved on each machine) or in the person's `~/.agents/mcp.json` (kept in the person's
  settings on the control plane and sent to each of their machines). The organisation can
  only limit connectors (marketplace allowlist, Allow/Ask/Off for each tool). It cannot
  add one.
- **The level is the folder, not the project.** Two folders of one project on two machines
  each have their own file and their own approvals.
- **No platform sends to the control plane.** The forge, tracker and monitor connectors
  (GitHub, GitLab, Bitbucket, Forgejo, Azure DevOps, Linear, Jira, Sentry, Better Stack)
  poll the platform every 30–60 s from a host, with the person's token. Slack uses Socket
  Mode and Google Chat uses Pub/Sub pull, both from the host. The control plane's only
  webhook is Stripe billing.
- **WhatsApp is the only webhook**, and it is on the host: the MCP server listens on a
  local port, behind a tunnel that the person runs. Only one session's copy can use the
  port.
- **One poller for each person, not for each platform.** A lease on the person's bus lets
  one of their machines poll. Ten people on one repository make ten pollers, with ten
  rate limits.
- **The daemon refuses push-only events** ("offers X only by push or webhook, which this
  version doesn't take").

### Decisions this spec keeps

- #60 (2026-10-02): outside events come as real webhooks on the control plane once it is
  public, not by a tunnel. A GitHub App made by the manifest flow. Only people with access
  can start work. Only a title or summary goes into a prompt; the agent reads the body
  itself.
- #4726 (2026-11-11): webhooks are an epic of their own. The control plane cannot read an
  event's `data`. Delivery is best effort.
- #1223: channels are MCP servers, not adapters. Agents reply with MCP tools.
- `docs/explanation/direction.md`: Principles 5 (customers bring their own), 6 (the control
  plane holds nothing it could misuse), 7 (keep the minimum).

## Terms

- **Platform connector:** one integration between one platform instance (github.com,
  github.x.com, one Slack workspace) and one control plane. The platform sends its events
  to the control plane. It is set up once, by an admin, for all the organisation's people.
- **User connector:** an MCP server owned by one person for interactive session tools.
  It cannot supply workflow tools or event subscriptions.
- **Project leader machine:** the machine that hosts the project's elected folder.
  A person's usual machine can hold this role when its folder is elected.
- **Project connector:** an MCP server for one project, on every folder of that project, on
  every machine. It replaces the folder level as the level that people set up.
- **Platform instance:** one address of a platform: github.com, or the GitHub Enterprise
  Server at github.x.com. Each one is a separate platform connector.
- **Event envelope:** the small record that a platform event becomes: platform instance,
  global topic ID, type, the object's id (repository and number, channel and message id), time, actor id.
  No body or comment text.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - An admin connects GitHub once for the organisation (Priority: P1)

An organisation admin opens **Connectors ▸ Platforms**, chooses GitHub, and gives the
address (github.com, or a GitHub Enterprise Server). They install the App on the
organisation's repositories. From then on, a pull request's checks failing, a review, or a
label on an issue reaches the control plane within seconds, and the workflows and waits of
the project that holds that repository start. No person's machine polls GitHub for it.

**Why this priority**: GitHub is where most work starts and ends. It is the case Alex named.
It removes one poller for each person and gives events in seconds, not in 30–60 s.

**Independent Test**: Connect a test GitHub organisation to a scratch control plane. Add a
label to an issue. A workflow on `issue.labelled` in the project of that repository starts
within 10 s, and no machine made a call to GitHub for it.

**Acceptance Scenarios**:

1. **Given** an admin and no GitHub platform connector, **When** they connect github.com
   and install the App on two repositories, **Then** Connectors ▸ Platforms shows GitHub as
   connected, with the two repositories.
2. **Given** a connected GitHub and a project registered for repository R, **When** a
   check fails on a pull request in R, **Then** a `checks.failed` event reaches that
   project's workflows and waits within 10 s.
3. **Given** a connected GitHub, **When** a request comes to the webhook address with a
   wrong signature, **Then** the control plane refuses it, raises no event and records the
   refusal.
4. **Given** a self-hosted control plane at agentloops-control.x.com, **When** its admin
   connects the GitHub Enterprise Server at github.x.com, **Then** github.x.com sends to
   agentloops-control.x.com and to no other address.
5. **Given** two projects registered for repository R in the organisation that linked the
   installation, and a third project with a checkout of R in a different organisation,
   **When** GitHub sends an event for R, **Then** the first two projects receive the event.
   The third project receives no event.
6. **Given** a registered repository, **When** GitHub removes the installation's access
   to it, **Then** the route stops delivering events and the page shows the loss of access.
7. **Given** two Hosted organisations, **When** each admin connects GitHub, **Then** each
   organisation owns its own App registration and can rotate its webhook credential or
   remove its App independently.
8. **Given** an organisation completes App setup and receives an event, **When** the
   receiver's inputs and records are inspected, **Then** it has the inbound verification
   credential and receives no App private key, OAuth client secret, or platform API token.

---

### User Story 2 - A project's connectors are the same on every machine (Priority: P1)

A person adds a connector to a project once. Every folder of the project, on every machine
of every person in the project, has it after one approval on each machine.

**Why this priority**: A project with folders on a Mac and a cloud machine has two
`.agents/mcp.json` files today. They go out of step, and an agent on one machine has tools
that the other does not.

**Independent Test**: A project with folders on two machines. Add a connector to the
project from the web page. Both folders list it, and each machine asks for approval once.

**Acceptance Scenarios**:

1. **Given** a project with folders on machines A and B, **When** a person adds a project
   connector, **Then** both folders list it as waiting for approval, and after approval an
   agent in each folder can call its tools.
2. **Given** a folder that has its own `.agents/mcp.json` entry with the same name as a
   project connector, **When** a session starts, **Then** the folder's entry is used, and
   the Connectors page says that it hides the project's entry.
3. **Given** a project connector that names a secret, **When** a machine has no value for
   it, **Then** the connector is left out on that machine and the page says which secret
   is missing; no other machine's value is used.
4. **Given** a connector that advertises MCP Events, **When** a project subscribes with
   valid arguments, **Then** only matching occurrences can start the workflow. After a
   restart, the connector resumes from the last committed cursor if the source can replay it.
5. **Given** a signed-in Slack connector approved for the project, **When** an interactive
   session or a workflow-started session starts, **Then** its runtime discovers the Slack
   tools through MCP, including each tool's name, description and input schema.
6. **Given** a connector still needs sign-in or approval, **When** either kind of session
   starts, **Then** its runtime does not receive that connector and the Connectors page
   shows what is missing.
7. **Given** Slack's send tool is available and the session is allowed to send only to
   one channel, **When** the session tries a different channel, **Then** the tool call
   follows the permission policy for that destination before any message is sent.

---

### User Story 3 - A chat platform's messages come in with no tunnel (Priority: P2)

An admin connects a Slack workspace or a WhatsApp number as a platform connector. A
project subscribes to a channel, a conversation or the app's inbox. Incoming messages
reach that project's workflows and waits without a tunnel or a host listener. Agents
reply with the platform's MCP tools.

**Why this priority**: WhatsApp needs a tunnel today and works for one session only. Slack
needs one Socket Mode connection for each app. Both break when the one Mac that holds it
sleeps.

**Independent Test**: Connect a test WhatsApp number to a scratch control plane. Send a
message with all of the person's machines asleep except one cloud machine. The cloud
machine's `message.received` wait wakes within 10 s.

**Acceptance Scenarios**:

1. **Given** a project subscribed to a connected WhatsApp inbox, **When** an eligible
   message comes to that number, **Then** a `message.received` event reaches that project's
   workflows and waits.
2. **Given** a Slack sender is linked to a person in a different project, **When** they
   post to a channel subscribed by the Support project, **Then** the event reaches Support
   if its sender policy permits it. The sender link grants no route to the other project.
3. **Given** the WhatsApp connector of today in a folder, **When** the platform connector is
   on, **Then** the app tells the person that the host listener is no longer used.
4. **Given** an app conversation with no authorised project subscription, **When** a
   message arrives, **Then** no workflow starts.

---

### User Story 4 - One project leader machine runs the project's connectors (Priority: P2)

The elected folder's machine runs the project's connectors. An interactive session
in another folder can also call an authorised user tool through the leader. That tool
and its secrets stay under the owner's permissions.

**Independent test:** Register two folders for one project. Authorise a Project email connector
on both machines. Check that only the elected folder's machine polls. Send an email
during leader handover and check that the same workflow starts once.

**Acceptance scenarios**:

1. **Given** two eligible folders in one project, **when** both request leadership,
   **then** one becomes leader and only it can publish project poll results.
2. **Given** an interactive session on another project machine, **when** the owner authorises a call
   to their user connector, **then** the leader runs it under that person's approvals.
3. **Given** a new leader, **when** the previous leader submits a poll result or cursor,
   **then** the control plane rejects the stale submission.
4. **Given** the new leader lacks the owner's approval or credentials, **when** an agent
   requests that user connector, **then** the app reports it as unavailable.
5. **Given** the same provider event reaches a workflow through two subscriptions or
   after handover, **when** both attempt to start the workflow, **then** only one gets
   the claim for that event and workflow.
6. **Given** a session in any folder of the project, **when** it reads WhatsApp messages
   (or a Slack channel, or GitHub), **then** the control plane routes the read to the current
   leader and the leader answers from its own history or credential (#10626).
7. **Given** a leader that lacks the WhatsApp history or a connector's credential,
   **when** a session reads that connector, **then** the read reports the connector unavailable
   and no other machine's credential or history is used.
8. **Given** a WhatsApp message arrives and the project has no leader, **when** the webhook
   is received, **then** it is not acknowledged, so the platform retries, and the control plane keeps
   no text.

---

### User Story 5 - A person sees which level each connector is at (Priority: P3)

On Connectors, each connector says its level (Platform, Project, Folder, You) and who set
it up. A person can see why an agent has a tool, and where to change it.

**Why this priority**: Three levels without a label make "why does this agent have this
tool?" hard to answer.

**Independent Test**: With one connector at each level, the Connectors page on the Mac and
the web page shows four rows with four different levels.

**Acceptance Scenarios**:

1. **Given** one connector at each level, **When** a person opens Connectors, **Then** each
   row says its level, and only rows the person can change have Edit.

---

### Edge Cases

- A platform event is about a repository that no project registered. The control plane drops it
  and keeps no record of its contents.
- Two projects in the organisation register the same repository. Both receive the event.
- The control plane is down when the platform sends. The platform's own retry brings it
  back; if that fails, the event is lost (best effort, #4726), and the next reconcile of
  the consumer finds the state.
- The admin removes the App from a repository on the platform. Events stop; the page shows
  the repository as no longer installed.
- A leader folder goes offline or is removed. Another eligible folder can take over after
  release or expiry. A user connector stays unavailable until the new leader has the owner's approval and credentials.
- A project with one eligible folder can elect it without a second machine.
- A person leaves the organisation. Revoke their connector grants and access to project
  subscriptions. Eligible project workflows can continue under their approved credentials.
- A platform connector and a project connector for the same platform both raise the same
  event. Duplicate events are dropped by their id, so a workflow starts once.
- A Mac-only control plane (the Mac download's default) has no public address. A platform
  connector cannot be set up on it; the page says why and offers to connect Hosted or a
  self-hosted control plane. Project connectors that poll still work.
- The webhook signing secret is changed on the platform. Requests fail the signature check
  until the admin gives the new one; the page shows "signature failing since <time>".

## Requirements *(mandatory)*

### Functional Requirements

**Levels**

- **FR-001**: The system MUST have three connector levels that people set up: Platform
  (organisation), Project and User. The folder file stays as a fourth, local level that
  can hide a project entry of the same name.
- **FR-002**: When two levels have an entry with the same name, the order MUST be: the
  app's own server, then Folder, then Project, then User. The first wins. A Platform
  connector raises events; it MUST NOT give tools of its own to a session.
- **FR-003**: Every Connectors page (Mac and web) MUST show each connector's level and
  who added it.
- **FR-004**: Connector event discovery and delivery MUST use the negotiated MCP Events
  extension. Validate subscription arguments and event data against the connector's
  advertised schemas. Publish the same event occurrence format for native webhooks,
  with routing scope assigned by Agent Loops.
- **FR-005**: At session start, `agentsd` MUST pass eligible connector servers to the
  runtime in the ACP session request. Interactive sessions can use eligible folder,
  project and user entries. Workflow-started sessions use only Project connectors.
  The runtime MUST discover tools through MCP `tools/list`. A connector that needs
  sign-in, credentials or approval MUST be left out until it is eligible.

**Platform connectors**

- **FR-010**: Only an organisation admin MUST be able to add, change or remove a platform
  connector.
- **FR-011**: A platform connector MUST name one platform instance by its address
  (github.com, github.x.com). A self-hosted control plane MUST accept a platform instance
  at any address.
- **FR-012**: The platform connector MUST provide a public webhook address on the control
  plane that identifies the organisation's connection. The receiver MUST verify the
  request's signature before it uses the event to select a route.
- **FR-013**: The control plane MUST turn each accepted request into an event envelope and
  MUST then drop the request body. It MUST NOT keep bodies, comments or message text
  (Principle 7, #4726 decision 1).
- **FR-014**: The control plane MUST identify the Agent Loops organisation from the
  platform instance and the verified installation, app, or endpoint. It MUST deliver
  connector events only to authorised projects in that organisation. Chat messages
  match project subscriptions to channels, conversations or app inboxes. The sender
  identity can restrict who can trigger work. It MUST NOT select the destination.
  Chat answers MUST match the original wait in its project and an authorised respondent.
  Discard an event with no matching project route. See
  [connector routing](technical-design.md#connector-routes) for each source.
- **FR-015**: An event from a platform connector MUST start work only when its actor has
  access to the object (#60 decision 2), unless the workflow says otherwise.
- **FR-016**: The machine that runs the work MUST read anything more than the envelope (a
  pull request's body, a message's text) itself, with the person's own credentials, as now.
- **FR-017**: Events MUST have the same types as the polling connectors (`checks.failed`,
  `issue.labelled`, `message.received`, …), so workflows can keep their triggers. Each
  matching subscription MUST receive a provider event at most once, including when it
  arrives both by webhook and by polling.
- **FR-018**: When a platform connector covers a repository or a chat, the machines MUST
  stop polling the platform for the same events for that object, and poll only as a
  catch-up, at most once every 30 minutes.
- **FR-019**: The control plane MUST receive and keep only the platform credentials
  needed to verify inbound events or their setup challenges. It MUST NOT receive App
  private keys, OAuth client secrets, or platform API tokens for these connectors.
  Operations that require platform API access MUST use credentials on an authorised
  customer machine.
- **FR-020**: Each Hosted organisation MUST own and administer its own platform App
  registrations. It MUST be able to install or remove its Apps and rotate their webhook
  credentials independently of other organisations. Hosted MAY provide a shared webhook
  service that verifies and routes events for those registrations.
- **FR-021**: A control plane with no public address MUST refuse to set up a platform
  connector and MUST say why.

**Project connectors**

- **FR-030**: A person in a project MUST be able to add, change and remove a project
  connector from the Mac and the web page.
- **FR-031**: The control plane MUST keep project connector entries with the project and
  send them to every machine with a folder of that project. An entry MUST name secrets and
  never hold a value.
- **FR-032**: Each machine MUST approve a project connector entry, by its digest, before
  any session uses it, as for folder entries now. A change to an entry MUST ask again.
- **FR-033**: A machine MUST NOT be able to add or change a project connector for other
  machines; only a person's client can (as for user connectors now).

**Project leadership and user connectors**

- **FR-035**: Each project MUST have at most one leader folder at a time. An eligible
  folder MUST be able to take over when the current lease is released or expires.
- **FR-036**: The project leader machine MUST be the only producer of poll results for
  the project's connectors. A user connector MUST run only for interactive calls, with
  its owner's approval and credentials.
- **FR-037**: An authorised interactive session in the project MUST be able to call the owner's user
  connector through the project leader machine. The call MUST apply the owner's permissions.
- **FR-038**: The control plane MUST route calls only within the authorised project and
  user scope. The control plane MUST NOT be able to read tool arguments or results.
- **FR-039**: The control plane MUST reject poll results and cursor updates from a former
  leader. The same provider event MUST start each eligible workflow at most once in
  that project, including across subscriptions, retries and leader handovers.
- **FR-044**: In Part 2, connector tool calls from sessions and workflows MUST use the
  caller's identity and permissions. Before an external write, the executing machine MUST check
  the connector account, operation, destination and applicable argument limits. An
  event, source link or tool listing MUST NOT grant write access by itself.

**Migration**

- **FR-040**: Existing folder and user entries MUST keep their names and settings.
  The person MUST NOT have to enter those settings again after project leadership is added.
- **FR-041**: The app MUST offer to move a folder entry that is the same in all of a
  project's folders to a project connector, and MUST NOT move it without the person.
- **FR-043**: Existing user entries MUST keep their owner and settings. The app MUST
  show the project leader machine and whether the owner has authorised it to run the entry.
- **FR-042**: The WhatsApp host listener MUST stay until the platform connector preserves
  message reads and text filters for existing workflows. The docs MUST then describe how
  to move to the platform connector.
- **FR-045**: Workflows, scheduled runs and event subscriptions MUST belong to a project.
  Retire user-scoped workflow definitions from execution at cutover. Disable their
  triggers and schedules. Existing definition files stay inactive and MUST NOT be
  automatically copied into projects. Workflow sessions MUST use project-approved tools.
- **FR-046**: The rollout MUST cover every built-in connector in the connector catalog.
  Part 1 MUST carry over its supported tools and project event sources. Part 2 MUST
  apply the new ACL checks to its tools. Keep tool-only connectors available as tools.
  Before cutover, show any connection, approval, or server upgrade that a project still
  needs. If a cursor cannot resume, show the affected source and recovery status.
- **FR-047**: For each migrated forge, the control plane MUST serve Work's `forge/*`
  API. Work MUST be able to read and act on approved project sources without choosing
  a machine. Provider operations MUST execute on an authorised customer machine. If no
  such machine is reachable, Work MUST report which source is unavailable. Part 1 MUST
  enforce the caller's existing project, connector and provider permissions.
- **FR-048**: In Part 2, the control plane MUST enforce ACLs for Work's forge API reads
  and writes. Check the caller, project, connector account, operation and target. Use the
  same action and destination rules as the corresponding MCP tool. List and aggregate
  responses MUST exclude sources the caller cannot read. The authorised machine MUST
  recheck the applicable grant before calling the provider.
- **FR-049**: The project's leader machine MUST answer reads of platform and project
  connectors for every folder in the project: WhatsApp messages and the workflow text
  filter first, then Slack channel reads and GitHub reads. The control plane MUST route
  a read only to the current leader, checking the generation on both sides, and MUST NOT keep
  plaintext beyond the sealed call. A leader without the credential or history MUST report the
  connector unavailable and MUST NOT borrow another machine's. Event sources MUST show
  the leader. See "Platform connector reads on the leader" in the technical design.

### Key Entities

- **Platform connector:** organisation, platform kind (GitHub, GitLab, Slack, WhatsApp, …),
  platform instance address, webhook address, what it covers (repositories, workspace,
  number), state (connected, signature failing, removed), who added it.
- **Platform route:** verified installation, app, or endpoint, platform instance,
  Agent Loops organisation, source identifier and eligible project.
- **Project connector:** project, name, entry (command or address, arguments, named
  secrets), digest, who added it.
- **Event occurrence:** stable event ID, name, timestamp and schema-defined data. Agent
  Loops carries the verified topic and delivery scope with the occurrence for routing.
- **Approval:** machine, entry digest, level (folder or project), allowed or denied.
- **Project leader lease:** organisation, project, holder folder, machine, generation and expiry.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A GitHub event on a covered repository starts a workflow within 10 s in 95 %
  of cases (today: 30–60 s).
- **SC-002**: For a repository covered by a platform connector, calls to the platform for
  events fall by 90 % or more, whatever the number of people in the project.
- **SC-003**: An admin connects GitHub for an organisation in under 5 minutes, with no
  command and no hand-made webhook.
- **SC-004**: A WhatsApp or Slack message wakes a waiting agent with no tunnel and no
  listener on any person's machine.
- **SC-005**: Adding one connector to a project with folders on 3 machines takes one add
  and one approval for each machine; no file is edited by hand.
- **SC-007**: In a two-machine project, retries and leader handover start each matching
  workflow at most once for the same provider event.
- **SC-008**: A call from another project machine returns within 2 s more than the same
  call made on the project leader machine.
- **SC-006**: A check of the control plane's store finds no event body, comment or message
  text.

## Docs *(mandatory)*

- `docs/explanation/connector-levels.md` — change: add the three levels and the order of
  precedence; rename today's "levels" (Tools, Events, Views, Workflows, Tested) to
  "capabilities" so the word "level" has one meaning.
- `docs/explanation/direction.md` — change: document the inbound verification credential
  allowed by FR-019 and the organisation ownership rule in FR-020.
- `docs/how-to/connect-a-platform.md` — add: connect GitHub, GitHub Enterprise Server,
  Slack or WhatsApp for an organisation.
- `docs/how-to/add-a-connector-to-a-project.md` — add.
- `docs/how-to/use-whatsapp.md` — change: no tunnel once the platform connector exists.
- `docs/reference/integrations.md` — change: a Level column (Platform, Project, User) for
  each integration.

## Assumptions

- **Part 1** delivers webhooks, MCP Events routing and session-start connector discovery.
  Tool calls use existing project, connector and provider permissions.
- **Part 2** adds ACLs for connector actions and destinations in Work, sessions and
  workflows, including argument limits and scoped approvals as specified in FR-044 and FR-048.
- Projects subscribe directly to approved connector sources in the first release.
  Shared dispatcher projects and workflow publishing to other projects are follow-up work.
- Each part ships in slices. GitHub is first and email is second in both parts.
  The email event slice uses project-scoped IMAP polling. The remaining catalog
  connectors follow in later slices, using the delivery modes their sources support.
- Part 1 moves Work's forge API to the control plane, beginning with the GitHub slice.
  Each subsequent forge slice moves its Work operations to the same API.
- The control-plane bus routes published events to projects over the disk transport. Machine and
  organisation identifiers can identify an event's source. They do not create personal
  subscriptions. The rollout removes the disk transport and its compatibility paths.
  `agentsd` starts approved local disk recovery directly, even while disconnected.
- Topics have globally unique IDs. Subscriptions match those IDs. Display
  names may repeat, and renaming a source preserves its topic ID.
- The per-person agents' bot App (`connections/githubbot.go`) is a different thing and
  does not change. Its future is #7743 and #5002, which are on hold.
- Tools stay in MCP servers on the machines (#1223). A platform connector only brings
  events in.
- An IMAP mailbox used for events must be configured as a Project connector. User
  connectors can provide mailbox tools to interactive sessions.
- **Principle 1 ("nothing relies on the Mac"):** any eligible project folder can lead.
  If the elected folder is on a Mac, a different eligible folder can take over when
  its lease ends. A connector needs approved credentials on the new leader to resume.
- The relay of a machine with no sign-in (`bus/want`, #4731) is the start of the call path
  in FR-037.
- The Mac-only control plane does not get platform connectors (no public address).
- Clients: the Platforms page is Web + Mac link (an admin page, AGENTS.md). Project
  connectors are Mac + web.
