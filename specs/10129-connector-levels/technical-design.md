# Connector event routing and payload protection

**Status** — Design for #10129. Alex approved verification-only platform credentials
and organisation-owned Hosted Apps in FR-019 and FR-020.

See the approved [connector routes](#connector-routes) for provider-specific identifiers.
The [feature spec](spec.md) records the product decisions.
The [transport contract](#portable-event-transport) and [sequence diagrams](#sequence-diagrams)
are part of this design.

## Trust boundary

A platform event gets its Agent Loops organisation ID from a verified connection record.
The receiver sets that ID before it queues the event. A repository, channel, inbox, or
other provider identifier selects destinations only within that scope. Every record in a
shared queue carries the organisation ID. A delivery record gives the source organisation
and the authorised destination project. A subscription match alone does not authorise a
destination. People own connectors, approve access and act on events. They are not event
routing destinations.

Project polling derives its scope from the approved connector, its project and the
project leader lease. User connectors provide interactive tools only.
Machine events derive their scope from the machine and its session or folder records.
An installation event that has no verified organisation link can update setup state.
It cannot enter workflow delivery.

### Logical event streams

Give each published event an owning scope. The control-plane bus carries several
logical streams and preserves scope on publication, subscription, delivery and
deduplication.

| Source scope | Example | Project delivery |
| --- | --- | --- |
| Machine | The disk on machine A became low. | Projects with an approved subscription for machine A. A wait for machine B does not match. |
| Project | A check fails on a repository that the project registered. | Workflows and waits in that project. If a second project also registered the repository, give it its own delivery. |
| Organisation | An admin removes an App installation. | Update connector administration in the control plane. If the change is published for automations, deliver only to subscribed projects authorised for it. |

Set scope from trusted state. A machine event binds to the authenticated machine ID.
A project event binds to its verified route or elected producer. An organisation event
binds to its verified organisation or connection. A health workflow can subscribe to a
machine topic only with permission to see that machine. Project membership alone grants
no access to machine health events.

### Local machine recovery

Keep immediate recovery inside `agentsd`. Its disk monitor applies the existing low
and critical thresholds. On the relevant threshold crossing, it calls the approved
Free disk space workflow through the local workflow start path, subject to its existing
permissions and cooldown. For a volume and workflow, keep the last handled threshold
crossing in local state so repeated samples or reconnects do not restart the same recovery.
The built-in recovery workflow gets its trigger from this direct call. Reporting
`machine.disk_low` centrally does not also start that workflow.

When the control plane is unreachable, keep the local response and status available.
On reconnect, report current machine health. Do not replay a historical disk transition
as a fresh warning after the disk has recovered. Custom session waits and workflows for
published machine events depend on the same central subscription and delivery path as
other events. Local disk recovery does not depend on those subscriptions.

## Routing for current connectors

**Status** — Routing review approved by Alex. Workflows and event subscriptions are project-scoped.

This review covers all 16 entries in the [Dragon Rider connector catalog](../../Go/internal/agentsd/mcpcatalog/agents.json).
The proposed routes use the levels in the [connector spec](spec.md). They do not set a rollout order.

### Where events go today

An event-capable connector provides events to `agentsd` through `events/poll`. The workflow
or wait supplies the subscription and its filters. `agentsd` raises the event in the scope
of the subscribing folder. If the event supplies a channel sender, `agentsd` checks the
sender's link to a person before it raises the event. A polling lease can put a subscription
on another of that person's machines. See [event polling and dispatch](../../Go/internal/agentsd/mcpevents.go).

### How the proposed routes select a destination

- **Platform.** A verified installation, app, or endpoint identifies the Agent Loops
  organisation. Within that organisation, a registered repository, tracker team, channel,
  conversation or app inbox identifies the eligible Agent Loops projects. A linked chat
  sender can satisfy a workflow's actor policy.
  If more than one authorised project subscribes to the same source, each gets the
  event. If no route matches, discard the event. A workflow or wait applies its own
  filters and permissions after routing. On Hosted, each organisation owns its Apps.
  The shared receiver uses each connection's inbound verification credential.
- **Project.** An approved connector polls with the credentials on the machine that runs
  the subscription. Its project sets the source and supplies the destination scope. The
  project can set up its own connector even when another project uses the same source.
- **User.** The project leader machine can run a connector for its owner after approval.
  Interactive sessions can call its tools with the owner's permissions. Workflow tools
  and event subscriptions use project connections.
- **Folder.** An existing local entry keeps its folder scope and machine approval for
  interactive sessions. It can override a project entry of the same name for those
  sessions. To use a custom MCP server for a workflow or event subscription, set it up
  as a Project connector.

### Connector routes

| Connector | Event source today | Proposed destination and lookup |
| --- | --- | --- |
| GitHub | API polling for a repository. The folder's push remote is the default. | **Platform.** GitHub instance + verified installation ID → Agent Loops organisation. Repository ID → registered projects in that organisation. Use the same lookup for GitHub Enterprise Server, with its own instance address. The person's bot App and GitHub sign-in do not supply this route. |
| GitLab | API polling for a GitLab project by path or ID. The folder's push remote is the default. | **Platform candidate.** GitLab instance + configured webhook source → organisation. GitLab project ID → registered Agent Loops projects. Use the target repository for a merge request from a fork. Use the existing poll for event types the hook does not supply. |
| Forgejo | API polling for a repository on Forgejo or Gitea. The folder's push remote is the default. | **Project.** Match the configured instance and repository to subscriptions in the project. Codeberg and self-hosted instances can have repositories with the same name. |
| Bitbucket | Bitbucket Cloud API polling for `workspace/repository`. The folder's push remote is the default. | **Project.** Match the configured workspace and repository to subscriptions in the project. |
| Azure DevOps Repos and Pipelines | API polling for `organisation/project/repository` or `collection/project/repository`. Includes pipeline runs and deployments. | **Project.** Match the configured instance, organisation or collection, and Azure DevOps project. Match pull requests to their repository. Deliver pipeline events without a repository only to projects with an explicit pipeline subscription. |
| Azure Boards | API polling for work items in a configured Azure DevOps project, with an optional area filter. | **Project.** Match the instance, organisation or collection, and Azure DevOps project. Apply the configured area filter. A Repos route does not grant a Boards route. |
| Linear | API polling for a workspace, with an optional team filter. | **Platform candidate.** Verified workspace registration → organisation. Linear team ID → registered Agent Loops projects. Use Project polling until there is a platform route. |
| Jira | API polling for a Jira site, with an optional project-key filter. | **Platform candidate.** Verified site registration → organisation. Jira project ID → registered Agent Loops projects. Use Project polling until there is a platform route. |
| Email | One IMAP mailbox, with IDLE and polling. Subscriptions can filter folder, sender, recipient and subject. | **Project.** Configure the mailbox as a Project connector. The authorised project subscription selects the destination. The message's `To` header is a filter within that subscription. |
| Slack | A host connects to one Slack app by Socket Mode. Subscriptions filter channel, user or thread. | **Platform.** Match the verified app installation and workspace to the organisation. Route a channel or app conversation to projects authorised for that source. An all-authorised-channels filter stays within the project's channel grants. |
| Google Chat | A host pulls from the Chat app's Pub/Sub subscription. The connector filters by space and can include message text. | **Project polling.** Match the configured Chat app and space to the subscribed project. Use the Chat user for actor checks. A future platform route first binds the app to the organisation. |
| WhatsApp | Meta sends a webhook to the host connector for one WhatsApp Business number. | **Platform.** Match the registered app and receiving phone-number ID to the organisation. Route the inbox or configured conversation to the authorised project subscriptions. Use the sender identity for actor checks. |
| Sentry events | API polling for new and regressed issues in a Sentry organisation, with project, environment and level filters. | **Project.** Match the configured Sentry instance, organisation and project. Apply environment and level filters. |
| Sentry tools | The official remote MCP server supplies tools through OAuth. | **Tools only.** Use the User or Project entry and its authorisation. Event routing uses the separate Sentry events entry. |
| Better Stack events | API polling for incidents in a Better Stack team, with an optional monitor filter. | **Project.** Match the configured service and team, then the monitor ID. |
| Better Stack tools | The official remote MCP server supplies tools through OAuth. | **Tools only.** Use the User or Project entry and its authorisation. Event routing uses the separate Better Stack events entry. |

### Conditions for platform delivery

- Verify an installation before binding it to an organisation. GitHub's setup redirect
  carries an installation ID, but that ID alone does not prove the installer has access.
  Use verified installation and repository IDs on webhook delivery. Stop routing when
  GitHub removes the installation or its access to that repository.
  [GitHub setup URL](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/about-the-setup-url)
  · [GitHub webhook payloads](https://docs.github.com/en/webhooks/webhook-events-and-payloads)
- For chat, route by the registered source, such as a Slack channel or app DM conversation,
  or a WhatsApp Business inbox. A project can register the app inbox to receive otherwise
  unmatched DMs. Discard a message with no authorised project route. Apply sender restrictions
  within the project. Send `question.answered` only to the original wait in that project,
  with the same app and conversation and an authorised respondent.
- Route a small envelope. Before moving a chat connector to the platform, check that the
  receiving machine can retrieve what its workflows need. Today Google Chat and WhatsApp
  can filter on message text. WhatsApp's history is in the host connector's local store.
  The WhatsApp move needs a way to preserve those reads and filters before the host
  listener can stop. See the [integration reference](../../docs/reference/integrations.md#mcp-and-github).
- When polling and platform delivery overlap, match the same provider event across both
  sources before starting work. Check this for each connector before replacing its poll.

## Records and ownership

| Record | Contents and authority |
| --- | --- |
| Platform connection | Provider kind, provider instance, verified installation or endpoint ID, Agent Loops organisation ID, status and revision. An organisation admin links it after the provider proves their access. |
| Route | Connection ID, provider source ID, destination project ID, status and revision. The project must belong to the connection's organisation. Repository IDs are scoped to the provider instance. Chat sources are scoped to the app or installation. |
| Event envelope | Organisation ID, connection ID, source ID, global topic ID, event type, provider event ID, time, and the minimum subject and actor references needed for routing and permission checks. Optional sealed data is separate. |
| Delivery | Event identity, destination project ID, route revision, and subscription or wait ID. Keep the project ID through dispatch to the selected machine. |
| Project state | Organisation and project, leader folder and machine, generation, expiry, route and grant revisions, per-connector cursor references, and the head of the committed admission log. The control plane owns the conditional write. |
| Workflow run | Automatic run key, fixed run ID, workflow version, target folder and machine, admission evidence, and state. Retain the key through the automatic retry and reconciliation window. |
| User grant | Organisation, project, connector entry revision, owner, allowed caller identities, eligible leader machine, allowed operations and expiry or revocation. Credentials are provisioned on that machine by the owner. The grant contains no credential value. |

Use type-qualified project destination IDs such as `project:<id>`. Platform
identity comes from the configured provider instance and connection. Provider IDs from
two instances can collide. Use the existing wire schema generation for changes to event,
delivery, lease and remote-call records. Deploy the required scoped wire records at
cutover. Only machines that support the new wire contract can consume the new deliveries.

### Setup and revocation

An organisation admin links a connection from an authenticated control-plane session.
Verify the provider-side installation or endpoint and the admin's authority over it before
activating the binding. A callback parameter is setup input only. Each Hosted organisation
owns its App registrations and manages their installations at the provider. Bind the
verified provider instance, App registration and installation to one Agent Loops
organisation. Reject duplicate claims. Moving a binding requires removal and a fresh
verified link. The organisation can use a shared Hosted receiver with a separate endpoint
identifier and verification credential for each connection.

GitHub's manifest exchange returns the webhook secret together with the App's private
key and OAuth client secret. Complete that exchange on an authorised customer machine.
Send Hosted the verified connection identifiers and the inbound verification secret.
Keep the exchange code, full response and any API credentials on the customer side. The
machine verifies the installer's provider access using its existing connection and attests
the result over its authenticated Agent Loops link. Hosted binds that attestation to the
organisation admin's setup session before it activates the route.
See [GitHub App manifest registration](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest).

Store inbound verification secrets encrypted at rest and scope their use to the receiver
for that connection. The management interface can replace or revoke a credential without
returning its stored value. Under Principle 6 this is a narrow allowance for inbound
verification. A receiver with a symmetric webhook secret can also authenticate a message
as that connection. Scope that trust to the one connection and treat events as signals.
The customer machine checks provider state and uses its own authorisation before it acts
on the provider. Hosted cannot use the verification secret to obtain platform API access.

An admin registers a source against projects that belong to that organisation. For a chat
source, link the sender inside the verified workspace or receiving number. Verify both the
source and destination when the route is created. Keep route and grant revisions in the
project's authoritative state so removal can fence admission. An installation removal
blocks new webhook admission as soon as the connection is disabled. An organisation-wide
disconnect reports completion after it has disabled the affected project routes. A run
admitted before its route was disabled may already be in flight. Include that boundary in
the disconnect result and audit record.

## Portable event transport

**Decided** (Alex, 2026-12-23, #10355) — Use the MCP Events extension for event discovery,
subscriptions and the event occurrence format. Carry events between control-plane copies on a
disk store: an append-only log per partition in the control plane's own store, with
durable cursor checkpoints. There is no Kafka and no broker. The transport sits behind the
`projectEventTransport` interface in `Go/internal/controlplane/eventtransport.go`, so a
later backend can replace it. [MCP Events overview](https://modelcontextprotocol.io/extensions/events/overview)

**Decided** — Use one control-plane bus for published events and route them only to
projects. Keep disk recovery as a direct local action because it needs to
work during disconnection. It does not need a separate subscription service.

### Disk transport contract

- A record key (organisation, scope kind, project) picks one of 8 partitions, so a
  project's events keep their order. An offset is taken by a conditional create; one
  copy wins and the other tries the next offset.
- A partition keeps at most 1024 events. Publishing trims the oldest.
- A group's cursor per partition holds the next offset and a lease of 30 seconds. It moves
  by a conditional write after the handler's state is durable, so one copy at a time
  handles a partition and a restart resumes at the checkpoint.
- A partition with no checkpoint starts at its first retained event. A checkpoint before
  the first retained event stops consumption (`errProjectEventGap`) until it is reconciled.
- A record that fails validation goes to the quarantine document and is skipped.
- Run admission stays idempotent on the event identity, so a replay after a lost lease
  starts no second run.

Run the admission fixtures against the disk transport in
`Go/internal/controlplane/eventtransport_test.go`.

| Fixture | Expected observation |
| --- | --- |
| Two records for one scope and a record for a second scope | The first two share a partition and keep their append order. Each project receives only its accepted occurrences. |
| Retry an append after the acknowledgement is lost | Replaying the same occurrence yields the same run ID and at most one run for the project and workflow. |
| Consumer exits before it commits its offset | A replacement can read the record again. It commits the offset only after the processing state is durable. |
| A committed offset falls outside retention | The consumer reports a gap and starts reconciliation before accepting a later offset. |
| Two copies consume one store | Each event is handled once; a copy that loses the lease cannot move the checkpoint. |
| Two organisations use the same provider source ID | A route registered by the other organisation receives no delivery, even when both organisations share a partition. |

### What a topic means

| Term | Meaning | Example |
| --- | --- | --- |
| Scope | The authority and delivery boundary. | Organisation `org-42`, project `project-7` |
| Event topic ID | A globally unique, stable ID for a logical topic. | `urn:agentloops:topic:<authority-id>:<topic-id>` |
| Provider topic label | A readable name for the source resource. Labels can repeat. | GitHub repository `acme/api` |
| Event log | The retained transport log, kept in the control plane's store. | `v1/project-events/log/<partition>/<offset>` |
| Record key | The ordering key within the event log. | Encoded `(organisation, scope kind, scope ID)` |
| Consumer group | Replicas doing the same job share an offset per partition. Independent services use different groups. | `connector-dispatch-v1` |

#### Global topic identity

Give each topic a canonical ID in the form `urn:agentloops:topic:<authority-id>:<topic-id>`.
The authority ID is the stable UUID of the control plane. The control plane allocates
and persists the topic UUID once. Machine topics are bound to registered machine IDs.
A separate installation gets its own authority ID. A move or store replacement keeps
the original authority ID. A clone that will operate as a distinct deployment gets new
IDs before it publishes.

Register a central source topic against its owning scope, verified connection and stable
provider resource ID. Resolving the same registration returns the same topic ID. Two
organisations that both register `acme/api` get distinct topics. A repository rename
changes its label and keeps its ID. An event can reach multiple authorised project
destinations from one source topic. It keeps the source topic ID and carries a distinct
delivery scope for each destination. Subscriptions resolve a label in their authorised
scope during setup and store the ID. A topic ID identifies the stream. It grants no access.

Start with a small fixed set of partitions. Within a shared event log, route
using verified scope in the control plane. Store permissions protect access to the log. A record key or consumer group does not isolate tenants by itself.
Only trusted control-plane publisher and consumer services read the log.
Customer machines and workflow agents continue through the authenticated Agent Loops
API. Published machine events use the same event log and carry a machine scope.
Local recovery stays on the machine and calls its handler directly.

#### Client subscription boundary

A machine subscribes to the control plane for the event types and topic IDs it needs.
For example, it can ask for GitHub `checks.failed` for `acme/api` in its project. The
control plane derives the organisation and permitted destinations from the machine's
authenticated identity and records. The subscription narrows those destinations. It
does not grant access to a new project or organisation. The control plane pushes only
matching deliveries and invalidates access when the route, machine or project grant
changes. The native machine uplink can carry the same subscription rules for session
waits. An MCP-facing subscription uses the Events extension's discovery and delivery
methods. Both call the same authorisation and filter logic. See the current
[`bus/subscribe` and `bus/deliver` implementation](../../Go/internal/controlplane/bus.go).

A different backend can use the `projectEventTransport` boundary. It must support durable
publish, independent consumers, retry on unacknowledged work and a defined recovery method.

Order is the order the log accepts within a partition. Use the key to keep records
for one destination scope on the same partition. A consumer handles changes in assignment
without treating offsets as domain identities. There is no required order between scopes or
between provider occurrences delivered out of order.

### MCP Events at the connector boundary

Use the [Beta Events specification](https://github.com/modelcontextprotocol/ext-events/blob/main/specification/beta/events/events.mdx)
for revision `2026-07-28` or later. The conformance fixtures use the
[Beta schema pinned at commit 537c03d](https://github.com/modelcontextprotocol/ext-events/blob/537c03d0815f422ce2b347651185164d53abbd32/schema/beta/schema.json).
The local copy is in `Go/internal/mcpevents/testdata/events-beta/`. Negotiate `io.modelcontextprotocol/events` before using its methods.
Use `events/list` to discover each event name, its subscription argument schema, payload
schema and supported delivery modes. Validate the producer's payload and treat it as
outside data. Authorise the subscription against the source and destination using trusted
identity. Valid arguments can narrow access and do not grant it.

| Advertised mode | Connector behaviour |
| --- | --- |
| Poll | The project leader calls `events/poll` with the event name, validated arguments and last durable cursor. Save the response cursor only after committing the accepted batch. Stop polling when the project removes the subscription or the folder loses leadership. |
| Push | The leader opens `events/stream`. Commit delivered occurrences before advancing their cursor. Close or cancel the stream when the subscription ends or leadership changes. |
| Webhook | An authorised customer machine registers the scoped HTTPS callback with `events/subscribe`. The control plane verifies signed deliveries and acknowledges accepted occurrences after durable commit. Renew before the server's deadline and call `events/unsubscribe` when the subscription ends. |

Start with poll for MCP connector servers. Add push and MCP webhooks only when supported
by the connector and tested end to end. Direct GitHub, Slack or WhatsApp webhooks still
use provider-native verification. Their adapters publish the same occurrence format.
A webhook from GitHub is not itself an MCP webhook. Prefer one trigger source for each
event type during cutover unless both paths produce the same stable occurrence ID.

An Agent Loops project owns its upstream subscription state. Store it separately from
live session waits. A provider cursor is opaque and scoped to the connection, principal,
event name and arguments. A replacement leader resumes the same subscription using the
saved cursor only if it still has access. Handle `truncated: true` by surfacing a gap and
reconciling authoritative state. If replay is unavailable, reconnect from now. Transport
offsets are separate from upstream cursors. If Agent Loops exposes replay to an MCP client,
it issues its own subscription cursor and enforces the client's access and replay window.

The current [connector front end](../../Go/internal/mcpevents/front.go) advertises an
earlier polling draft. Upgrade first-party connector front ends and the consumer together.
Contracts and fixtures must pass the pinned Beta schema for negotiation, discovery,
delivery, errors and resumption before claiming compatibility.

### Publish and consume

Publish a versioned Agent Loops JSON record containing an MCP `EventOccurrence` and
separate trusted routing metadata. The occurrence carries `eventId`, `name`, `timestamp`
and schema-checked `data`. The record carries organisation, topic ID, connection and
delivery scope. Only Agent Loops supplies the routing metadata. Connector-supplied data
and MCP metadata cannot override it. 
1. **Publish.** A verified producer submits an envelope. The application supplies the
   trusted scope, destination and stable identity. A publisher writes the encoded event
   to its configured stream with the record key. The transport acknowledges only after a
   durable append. Retry an ambiguous append with the same identity. Duplicate records
   are possible. For ingress that has already committed an event and cursor together,
   write the envelope from the project's outbox and retire the pending entry after the
   log accepts it. The provider can receive success once that outbox entry is
   durable. This avoids a gap between advancing a cursor and publishing its events.
2. **Consume.** A service joins a named consumer group and receives the record with its
   partition and offset. It validates the envelope version and rechecks scope and access.
   It commits processing state before advancing the offset. A group advances a partition
   only through its highest contiguous processed offset. A partition without a checkpoint
   starts at its first retained event. An expired checkpoint requires reconciliation.
   Replicas share the work. They do
   not each get a copy of every record. Application subscriptions select the projects.
   The control plane delivers each project event to its eligible workflows and waits.
3. **Retry or quarantine.** Leave a transient failure uncommitted and retry with bounded
   backoff. An invalid or unsupported record gets a bounded quarantine record with its
   identity and reason, then the consumer advances. Quarantine cannot contain plaintext
   bodies, credentials or decrypted data. During a rebalance, a different replica can
   see the same record. Workflow starts still use the durable run claim and target receipt
   in the [technical design](#claim-a-workflow-run-once).
4. **Replay.** Resume from committed offsets after restart. Use a separate replay group
   for repair or comparison. Replayed records keep their original identity and scope.
   Repair mode reconciles state without automatically starting workflows outside the
   permitted replay window. The disk log gives the control plane a durable input log. Existing
   live waits retain their best-effort delivery semantics until a separate feature changes them.

#### Example managed record

The record key encodes `org-42 / project / project-7`. The occurrence ID stays
stable across webhook and polling. A delivery to another project keeps the same
occurrence ID and gets its own scope. The occurrence contains safe references. If an
authorised sealed payload is required, carry only the eligible sealed copy or its
scoped reference. Keep the upstream cursor in subscription state. It is not part of
this record.

~~~json
{
  "version": 1,
  "occurrence": {
    "eventId": "github-repo-381-check-942-attempt-1-failed",
    "name": "checks.failed",
    "timestamp": "2026-12-21T18:00:00Z",
    "data": { "repositoryId": "381", "checkId": "942", "attempt": 1 }
  },
  "routing": {
    "organisationId": "org-42",
    "connectionId": "conn-14",
    "scopeKind": "project",
    "scopeId": "project-7",
    "topicId": "urn:agentloops:topic:8a6d515f-c7e2-40a6-8ec5-a45353a052c9:242603e2-0c8d-4b7a-a448-28b35a33f8d6",
    "providerTopic": "acme/api"
  }
}
~~~

Workflow subscriptions match the occurrence name, validated arguments and trusted scope.
An MCP endpoint returns the occurrence and the applicable MCP delivery metadata.
Persisted deliveries and claims use trusted scope and the canonical occurrence identity.
Log offsets identify positions in a consumer group.

### Cutover from the old disk bus

1. The disk transport replaces the old disk bus's publisher, dispatcher, retained
   transport log and offset storage. Keep leases, provider cursors, route tables, pending
   outbox entries and durable run claims. These records coordinate work.
2. Prove the contract with the race tests in `eventtransport_test.go`: resume at a
   checkpoint, expired checkpoint, bounded log, two copies handling each event once and a
   forged record. Verify that direct local disk recovery continues while the control plane is
   offline.
3. Cut over at a maintenance boundary. Stop intake, finish or account for accepted work,
   and record the cutover point. Start the new release, confirm its dispatcher is ready,
   then reopen intake. There is no dual publishing and no live reader for the old log.
   Reconcile gaps against provider state. Check the workflow claims before starting any
   recovered run, and keep ordinary replay limits in force.
4. After cutover, pause consumption if the store is unavailable. Buffer only committed
   outbox work within its configured limit. Stop accepting new work when that limit or its
   age bound is reached. Existing local audit records are outside the event bus.

#### What the old bus holds, and where each part goes (#10235)

Alex decided on 2026-12-23 that the cutover rests on the fixture and race tests. The live
checks (#10289, #10349, #10350, #10352) stay open and do not gate it. The old bus
(`Go/internal/controlplane/bus.go`, `busleases.go`, `buswants.go`, and
`Go/internal/agentsd/bus.go`, `busdata.go`, `subscribe.go`) is more than a log. Remove it
in three steps, each its own pull request. No setting selects it: it has no deployment
variable or flag to remove. It is always on, and `AGENTS_CONTROL_EVENT_KAFKA_*` is gone
(#10361).

| Part of the old bus | Who uses it today | Account before removal | Where it goes |
| --- | --- | --- | --- |
| Subscriptions (`bus/subscribe`, in memory, one list for each machine) | Session waits and user workflow triggers on each machine. They are sent again when a machine connects. | None is stored. A restart loses them and each machine sends them again. A removed method makes an old machine's call fail. Record the count by machine before the cutover. | Project waits (`ProjectEventWait`) already use the project route. User workflow triggers end with #10236. |
| Pending work (`bus/publish` queue on a machine, 1,000 events or 16 MiB; deliveries not yet sent) | Machine events, such as a low-disk alert, and local audit signals. | Best effort by design (#4726): a machine that is not connected misses the event. Stop intake, let the queue drain once, and count what is dropped. Nothing else waits on the old bus. | Machine events stay on the machine's own disk record. Project events use the outbox and the transport. |
| Poll standby leases and wanted polls (`busleases.go`, `buswants.go`) | Elected polls for MCP event sources. | These coordinate work, so keep them (step 1 of the cutover). Move their state off `eventBus` first. | Project connector routes. |
| Stored log (`v1/bus/<bus>/log` and `ids`) | The Events page (`bus/log`) and dedupe. | Keep every record readable until the hourly sweep ages it out (90 days, count or 1 GiB). Do not delete a record because its method is gone. | The Events page reads the project event log. The old records stay readable through `bus/log` until age-out. Then delete the empty prefix. |
| Sealed copies (`busdata.go`) | Data sent to a machine of the person. | Sealed copies are in the stored log and age out with it. | Payload protection (see "Payload protection"). |

Progress (#10380, 2026-12-23): `bus/subscribe`, the subscription delivery and the publishing of
machine events are removed. A machine event stays on its own log. What the control plane still
publishes and delivers is the events of a poll that a machine holds, to the machines that stand
by on it (`bus/lease`, `bus/want`, `bus/publish`, `bus/deliver`). Its removal is #10420, and
`bus/log`, the sweep and the `v1/bus/` prefix go in #10421 after the last record has aged out.
Counts before cutover: subscriptions were never stored; an old machine's `bus/subscribe` now
fails and the machine logs it. No record was deleted.

Progress (#10420, 2026-12-24): `bus/publish`, `bus/deliver`, `bus/want`, `bus/wanted`, the poll
standby, the sealed copies and `events.relay/1` are removed. A subscription's poll is made on
the machine that holds it; a project's polls use `bus/project/lease`. `bus/lease` and
`events.leases/1` stay for one user, the machine lifecycle watcher, until it moves off them.
Stored `v1/bus/` records, leases and ids are untouched and stay readable through `bus/log`.

Progress (#10451, 2026-12-24): the machine lifecycle watcher moved to `machines/watch`
(`machines.watch/1`): one person-scoped watch in `v1/machine-watch/<person hash>.json`, with the
last look kept (at most 16 KiB) and handed over with it. The first take reads the old lease note
of `machines-lifecycle` once. `bus/lease`, `BusLease`, `BusLeased`, `BusProducerLease` and
`events.leases/1` are removed. Old lease files under `v1/bus/<bus>/leases/` are not deleted; the
sweep ages them out as before, and #10421 removes the empty prefix after 90 days.

Order: (1) move the project waits, poll leases and wanted polls off `eventBus` (#10378); (2) move
the Events page to the project event log on the Mac, the web and the Remote (#10379); (3) after
#10236 retires user workflow triggers (#10380), remove the publisher, dispatcher and the
`bus/publish`, `bus/subscribe` and `bus/deliver` methods, and keep `bus/log` and the
sweep until the last stored record has aged out. The final pull request removes them
too and deletes the `v1/bus/` prefix only when it is empty. No record is dropped
silently: the sweep's bounds are the same as today's.

Review acceptance before cutting over. Verify that store reachability,
record sizes and retention fit each target. Keep the operational choice of store, tier and
region separate from the application contract.

## From receipt to workflow

1. Verify the webhook using the connection's verification settings and the exact request
   body. Limit its size and validate the fields needed to route it. Keep request bodies out
   of logs, traces, queues and error reports.
2. Find the active connection from the verified provider instance and installation or
   endpoint. Set the organisation from that record. The shared receiver on Hosted sends
   envelopes only to the control plane for the organisation that owns the verified App.
3. Select active routes for that connection and source. For GitHub, a repository event
   uses its repository ID. For chat, match the channel, conversation or app inbox to
   project subscriptions. An answer must also match the original question in that
   project and its authorised respondent.
4. Match the workflow or wait's subscription and check its permissions. Verify the
   routed project before delivery, and check access again at workflow admission.
   Carry the route and grant revisions to the admission boundary. A workflow's actor
   filter cannot grant membership, a recipient key, or a route into another project.
5. Commit a small envelope to each eligible project's input before acknowledging that
   destination. On partial failure, retry the same envelope and skip destinations whose
   input is committed. Return success only once every destination has accepted it or has
   no active route. A no-match event is acknowledged and discarded. Transient store failures
   return a retryable error. Reject invalid signatures and malformed or oversized requests.
6. Publish committed input to the disk transport. Consumers recover from their
   committed offsets. The dispatcher sends notifications and live waits through their
   authorised streams. An offline machine can still miss a live wait notification.

When two project routes share the event log, preserve both destinations. Use separate
scoped delivery keys for the same occurrence. An event ID alone cannot identify a
project delivery.

### Identity across webhook and polling

A delivery ID deduplicates retries of one webhook. The canonical event ID identifies what
happened across transports. Use the provider instance, stable subject ID, event type and
the provider's occurrence ID. For example, a comment can use its stable comment ID. A
check transition needs an identifier for that particular run or attempt and transition.
Never derive identity from arrival time, machine identity, or the transport. Bind display
names separately so a repository rename does not produce a new event identity.

For each GitHub event type, prove with fixtures that webhook and polling produce the
same occurrence ID. When equivalence cannot be established, assign one trigger source
for that type and repository. A state refresh can still read GitHub without issuing a
second trigger. Keep polling enabled for types the platform does not supply. Turn off
the matching poll trigger only after the platform route is live.

## Work and the forge API

Move the client-facing `forge/*` API for Work to the control plane. Today `agentsd`
serves [forge reads](../../Go/internal/agentsd/forge.go) and
[forge writes](../../Go/internal/agentsd/forgewrite.go), and the control plane's
[`forge/listAll` handler](../../Go/internal/controlplane/fanall.go) queries multiple machines.
For migrated sources, Work connects to the project's control plane and gives it the
project or requested project set. The control plane owns source selection, routing,
aggregation and the API response. It looks up the approved project sources for Tasks,
Code review and CI, with each source keyed by its verified provider instance and stable
resource ID. A source available on three machines is queried once per authorized read.

The control plane checks the requesting person's access to each project and source.
It selects an online machine that can use the required provider connection for that
caller. Prefer the project leader when it has the correct credentials and approval.
Reuse the existing forge provider code on the selected machine as an internal executor.
The machine checks the caller and operation before using its credential. A Work action
uses the requesting person's authorised identity. A workflow's connector tool uses its
own approved identity. Moving the public API to the control plane does not put provider
API keys on the control plane.

For a list across projects, read each authorised source once when projects share both
the source and the applicable read context. Keep pagination cursors bound to the caller,
source, query and project scope. Combine results and report errors per source. If a source
has no authorised machine, Work can show its device-cached results as stale. Hide cached
results if the caller loses access. When a registered forge connection is unavailable,
report the problem in Work. A legacy machine connection is available only for a source
that has no matching project registration.

Events such as `pr.opened` can invalidate the Work cache for the source. The next read
gets the PR's current state from the provider. The control plane does not keep event
bodies or build a new persistent copy of PR descriptions and comments. Work can keep its
existing device cache. Operational logs omit PR content and comment bodies.

For a write, send the exact project, object and operation to one authorised executor.
Bind the execution request to a stable action ID. If delivery or the response is ambiguous,
check the result on that executor before trying another. The control plane must not issue
the same comment to multiple machines. Remove the public host-targeted path for each
forge when its Work operations move. Other clients use the same control-plane contract
for the Work operations they already support.

### Forge API access control

Part 1 applies the existing project, connector and provider permissions to every
control-plane forge method. Part 2 applies the shared
[connector action ACLs](#part-2-connector-action-acls) to Work and MCP.

Map each forge method and corresponding MCP tool to the same canonical operation on
the same provider instance and resource. For example, a Work `forge/comment` request
and a GitHub MCP comment call both check the permission to comment on the exact PR.
A Work action uses the signed-in person's identity. An agent call uses its session or
workflow identity. Change of entry point cannot broaden the caller's grant.

Resolve project and target IDs before authorisation. For Work lists, check summaries
and counts, filter authorised sources before reading or aggregating them. Avoid leaking
restricted source names through totals or error details. Bind cursors to the caller
and scope and recheck access when serving another page. For a write, bind approval to
the operation, target and arguments. The selected machine rechecks the grant and its
provider credentials immediately before executing it. Apply these checks to internal
provider calls made on behalf of Work as well.

## Project leader machine

Use one renewable leader lease per `(organisation ID, project ID)`. The holder is a
registered folder ID on a specific authenticated machine. The machine that hosts this
folder is the project leader machine. That folder runs project-wide
connector polls and reconciles their cursors. Platform webhook ingress can still accept
events while the project has no leader. Interactive sessions in other project folders
can call an owner's user connector through the leader when the owner authorises it.
Only project connectors run polls and supply tools to project workflows.

Use the existing [producer lease](../../Go/internal/controlplane/busleases.go) as a
reference for conditional storage writes and cursor handover. Its current scope is one
person and one poll. The project lease must span people and folders in the same project.
The control plane checks membership, folder registration and connector eligibility
before it grants or renews the lease. A connector that needs an approval or secret stays
unavailable on an elected folder that lacks it. Expose that state rather than borrowing
another machine's credentials.

- Store the holder, expiry and a generation number. Every new grant increments the
  generation, including a grant back to the same folder after release or expiry.
  Renewal within the same tenure keeps it. Preserve the generation across release.
  Start with the existing producer lease's five-minute duration and renew at least once
  per minute. Release promptly on planned stop. Use the control plane's time for expiry.
- A project poll includes its lease generation when it publishes events or commits a
  cursor. Validate the holder and generation at the commit boundary. A former leader can
  finish an in-flight read, but its result cannot publish or move the cursor after handover.
  When a poll yields events, record acceptance before advancing past them. Use stable
  event IDs so a new leader can safely repeat the read. Protect cursor writes and event
  admission with the same fence. A check followed by an unconditional write leaves a race.
- On release, expiry or loss of eligibility, another folder can take the lease. Keep
  connector cursors with the project and connector, so the next leader resumes the same
  source. If no folder qualifies, pause project polling until one qualifies. Existing
  workflow sessions remain on their machines.
- Check races between two candidates, lease expiry during an in-flight poll, reacquisition
  by the same folder, credential or membership removal, and restart after a cursor write.
  The isolation predicates below do not establish distributed election or failover.

### Commit protocol

The current [store](../../Go/internal/controlplane/store/store.go) supports a condition on
one object per write. It cannot atomically compare the lease object and write a different
cursor or run object. Keep lease, access revisions and commit heads in one compact project
state record. Serialize project mutations on that record with `Absent` on creation and
`Matching(etag)` on updates. Include the project record's revision in cached route results.
On a conflict, re-read project state and recheck the caller, access and generation before
retrying. An old writer cannot commit after the new grant changes the state record.

For a poll batch, stage an immutable segment containing the bounded event envelopes and
proposed cursor. Commit it by advancing its pointer and cursor together in a conditional
write to project state. Advancing that pointer admits the batch. Readers never act on an
unreferenced segment. If the store write times out, check for the segment ID before retrying.
After a crash, resume from the committed cursor and replay any committed segment whose
dispatch is incomplete. Sweeping can remove abandoned staged segments only after they
can no longer be referenced by an in-flight commit. Keep state compact by sealing completed
segments into bounded log partitions and retaining the current checkpoint.

Project eligibility and connector readiness are separate. A leader can serve the project
while one of its connectors is unavailable. Keep cursors per connector scope, owner and
source. On a grant change, cancel background polling and queued tool calls for the former
holder. If the state store is unavailable, pause new poll commits and workflow starts.

## Claim a workflow run once

The lease limits who polls. A durable run claim prevents duplicate starts even when
the same event arrives by webhook and polling, matches several subscriptions, or
arrives again after handover. Use one key for the organisation, project, stable workflow
ID and canonical provider event ID. A different project or workflow gets its own claim.

Commit the run claim under the same project state revision as its admission checks.
The committed admission entry assigns the stable run ID, target and workflow version.
Use the same staged-segment protocol for a bounded admission batch. The project state
points to committed claims and their compacted lookup partitions. Concurrent continuations
read that index before committing. Each target accepts an idempotent start request carrying
the run ID, and records the dispatch receipt with the local session creation or prompt
enqueue. A second request for the same run ID on that target returns the saved receipt.
The current [workflow start path](../../Go/internal/agentsd/workflowruns.go) needs this
adapter for managed connector events.

If the target loses its connection after an ambiguous start, retry the same run ID on
that target or look up its receipt. Transfer the run to another machine only when the
old target can prove it did not start it or a durable cancellation receipt proves it
cannot start it. Keep an unresolved run pending and report it. A timeout is not proof
the session never started. Record wait completion by wait ID. Put manual runs in a
separate identity space so an operator can explicitly run the workflow again.

## Payload protection

| Path | Where plaintext is available | What the control plane keeps |
| --- | --- | --- |
| Direct provider webhook | The receiver can read the request while it verifies and extracts the envelope. | Only the envelope. The destination machine uses its own provider permissions to fetch details. |
| Event produced on a person's machine | The producing machine and authorised recipients in the destination project. | The envelope and sealed copies for eligible recipients. Reuse the existing sealing and signed-payload checks. |
| Provider event that must keep its original payload private from Hosted | A receiver under the customer's control verifies the webhook and seals the data before sending it to Hosted. Authorised destination machines can open their own copies. | The envelope and sealed copies. Add this path only after defining how the customer authorises the receiver and its recipient keys. |

The existing bus binds its sealed copy to a person, recipient machine and event ID,
and the recipient verifies the producing machine's signature against the person's lock.
Reuse that proof of machine identity and check project access before selecting recipient
keys. A customer receiver serving an
organisation needs its own approved producer and recipient binding before it can use an
organisation route. Its authenticated associated data must cover the organisation,
event identity, destination scope and recipient key identity. Use the existing sealing
library and an unambiguous encoding. Keep private keys at the recipients. A new or
rotated key applies to subsequent deliveries. Revocation stops new deliveries to that key.
See [the current bus sealing implementation](../../Go/internal/agentsd/busdata.go).

Start GitHub with direct, envelope-only ingress. Delivery needs webhook verification
credentials. Agents fetch details with their existing credentials. Under this ingress
design the receiver sees request plaintext briefly. A
requirement that Hosted never see it needs the customer receiver path. For WhatsApp and
Google Chat, identify which reads and filters depend on pushed text before changing their
ingress. Keep the current path for workflows until their text needs are covered.

For interactive remote calls to a user connector, the control plane routes from an
authorised project machine to the current leader machine. Bind the sealed call and reply to the
organisation, project, connector owner, caller, leader generation and request ID. The
leader must verify the caller's access and apply the owner's tool approvals. A leader
eligible to poll for a project does not automatically gain access to personal credentials.
The owner approves the destination and makes credentials available to that machine.
A replacement that lacks either keeps that connector unavailable. Treat a timed-out
write as having an unknown outcome. Automatic retry needs a confirmed idempotent operation.

### Recipient and call authorisation

The current machine lock attests machines for one person. A shared leader must be
explicitly authorised by the connector owner for that project. Use an owner-approved
grant that binds the project, connector revision, caller identities, operations and
recipient public key.
Both endpoints validate that grant against an identity they already trust. A public key
supplied only by the relay is insufficient. A different leader or rotated key needs a
matching grant before receiving credentials or opening calls. A grant for Tool A does not
authorise Tool B, and a grant to run a tool does not authorise another project to read its
events. For the first release, use credentials provisioned directly on each authorised
host. Automatic credential transfer between leaders is out of scope.

The leader validates the caller, operation and current generation before starting a call.
Bind the reply to the same call identity and return it only to its initiating caller.
After revocation, stop new calls and drop queued calls. An operation already started may
have made an external change. Report the result or its unknown status without retrying
under a new key. Use the existing signing and sealing libraries and their verified test
fixtures. Keep user private keys, plaintext arguments, and plaintext results off the
control plane. The customer webhook receiver follows the same principle with its own
explicit producer trust and customer-approved recipient keys. It is a later slice.

### Platform connector reads on the leader (#10626)

A platform or project connector read is answered by the project's leader machine. Today the
machine that registered the inbox or holds the token answers: WhatsApp's `Receiver` keeps the
history and runs `read_messages` and the workflow text filter (`projectWhatsAppFilter`); a
session on another machine cannot read it. Slack and GitHub reads use the credential of the
machine that makes the call. Decisions, settled 2026-12-26:

| Read | Moves? | Why |
| --- | --- | --- |
| WhatsApp `read_messages` | **Yes, first.** | The history is local to one machine. The leader keeps it, so one machine answers for every folder. |
| WhatsApp workflow text filter (`MatchStoredMessage`, run in `selectProjectChatTrigger`) | **Yes, with the history.** | The run starts on the leader, which holds the message text it filters on. No other machine sees the text. |
| WhatsApp send, reply, template and question | No. | Writes keep today's path and ACLs. Only the inbox's sender number and verification are per machine. |
| Slack `read_messages` (channel and thread) | **Yes, second.** | Needs the bot token. The leader holds the project's Slack token; a caller borrows none. The Slack API is the history, so no local store moves. |
| GitHub reads (`list_*`, item, checks) | **Yes, third, after #10531.** | Needs the App installation token, which the live GitHub App run settles (how a platform route reaches a project). |
| Google Chat message filter | No. | Not a platform connector read; its Pub/Sub pull stays on the poller. |
| User connector calls | Already on the leader (#10232). | Unchanged. |

**One relay.** Add `projects/leaderRead`, beside `projects/leaderCall` (`userconnectorrelay.go`).
It carries a sealed read signed by the calling machine for the current leader, bound to the
organisation, project, platform connector, caller, leader machine, generation and request ID. The
relay checks what `userCallRefusal` and `userCallRoute` check, with two differences: the
authority is the project's own route and the Allow/Ask/Off level from `projects/checkAction`, not
an owner's user grant, and the caller may be any machine with a folder in the project. It reads
routing members only. It never sends a call twice. A call that went out and was not answered is
unknown, as for `leaderCall`. The sealed arguments and the sealed result stay closed to the
control plane. No hosted copy of plaintext exists beyond the sealed call. The leader checks the
caller, project, connector, generation and the `checkAction` level again before it reads.

**The leader holds the credential or history, or the connector is unavailable.**

- A leader without the credential (WhatsApp access token and inbox settings, the Slack bot
  token secret, the GitHub installation access) or without the WhatsApp history reports the
  connector **unavailable**: the reply says which, in the refusal reasons that Event sources
  already shows (`no leader`, `wrong leader`, and a new `no credential on the leader`). No other
  machine's credential or history is borrowed or sent.
- **WhatsApp history follows the leader.** The inbox endpoint names the machines that verified
  it (each did `connections/whatsAppPlatformVerify` with the same business account and number
  and holds the secrets), not one `Receiver`. The control plane delivers each message
  (`WhatsAppProjectMessage`) to the **current leader** if it is one of those machines, and
  the leader keeps it. If the project has no leader or the leader is not one of them, the
  webhook is not acknowledged (the retryable failure that `keepWhatsAppProjectHistory` already
  returns), so Meta sends it again, up to its retry window, and no text is kept on the control plane.
  After a handover, the new leader has the history from its tenure only; messages before it stay
  on the former leader's disk. A read for an older message says the history starts at a
  time (the leader's first kept message) rather than inventing an answer. Moving or copying old history
  between machines is out of scope for the first release, as credentials are.
- **The workflow text filter runs on the leader.** `selectProjectChatTrigger` for WhatsApp runs
  on the leader's daemon, which holds the text, and the run starts there. A filtered trigger whose
  message is not in local history does not match and records why (as `projectWhatsAppFilter`
  does today); it does not read another machine.
- A stale leader cannot answer: the generation in the sealed read is checked on both sides, and
  a former leader refuses a read for a newer generation.

The session's tool call keeps its existing interface (`read_messages`, the Slack and GitHub
tools). The session's own daemon routes the call: if it is on the leader, it answers
locally; otherwise it sends `projects/leaderRead`. Show the leader on Event sources (Mac and
web) as for polling: the leader folder and machine, and per connector whether the leader can
read it.

Thin slices, each blocked by the one before:

1. `projects/leaderRead` relay and the leader's handler, with a fake connector (no provider).
2. WhatsApp history follows the leader (`Receivers`, delivery to the leader, history start).
3. WhatsApp `read_messages` and the workflow text filter answered by the leader.
4. Slack `read_messages` answered by the leader.
5. GitHub reads answered by the leader (after #10531).
6. Event sources shows the leader and each connector's read state (Mac and web).

### Part 2 connector action ACLs

Use each connector's own tools, such as Slack message send, WhatsApp reply or template
send, and GitHub PR comment. Apply the same authorisation rules for interactive sessions
and workflow runs. Add destination and argument limits to the existing
[Allow, Ask and Off policy](../../docs/reference/policy.md#connector-tools).
Work's forge methods share the policy for equivalent actions. See
[forge API access control](#forge-api-access-control) for Work reads and aggregation.

The caller's authenticated session or workflow run determines its identity and project.
A connector grant specifies the approved caller, connector account, operation, destination
and allowed arguments. It can be limited to a run or expiry. The effective permission is
the intersection of the organisation and project policy, the connector owner's grant,
the runtime's permissions, and the provider credential's permissions. The sender of a
message and the author of a PR are actors in the event. The session or workflow retains
its own tool identity when it acts in response.

| Tool | Example of a narrow grant |
| --- | --- |
| Slack message send | A support session can reply in the event's thread in one approved workspace and channel. New top-level messages or mentions require their own permission. |
| WhatsApp reply | A support workflow can reply from the approved business number to the conversation that triggered the run. Template sends and new recipients require separate permissions. |
| GitHub PR comment | A review workflow can comment on the triggering PR in one registered repository. The grant covers the comment operation. |

Match targets using canonical provider identifiers. A channel name, repository URL or
phone number in model output does not grant access. Bind a reply-only grant to the exact
conversation or PR in the verified triggering event. Check the proposed payload against
the grant, including templates, mentions or attachments when the operation supports them.
When the effective policy is Ask, show the person the acting identity, operation, exact
destination and proposed content. A one-time approval is valid for that exact call.
Only an authorised person can grant standing access, within their own authority.

Enforce the grant on the machine that holds the provider credential, immediately before
execution, for both local and relayed calls. Keep credentials behind that connector's
execution boundary. A destination check on an MCP tool does not protect an unmediated
shell command that can use the same credential. Include any such credential path in
the same enforcement boundary before claiming a restriction on the whole session.
Unknown or ambiguous target fields cannot satisfy a narrow standing grant. Deny the call
or request approval for a resolved target according to the enclosing policy.

A control-plane tool may request a missing Agent Loops grant or provider permission.
It records approval and status. An authorised customer machine applies provider changes
using an administrator's credential. A session cannot use the request to approve its own
access or to get the administrator's credential. Record the caller, operation,
canonical destination, approval, provider result and request ID. Keep message bodies and
credential values out of operational logs.

## Sequence diagrams

### Set up an organisation-owned App

```mermaid
sequenceDiagram
  actor Admin as Organisation admin
  participant CP as Control plane
  participant Host as Authorised customer machine
  participant GitHub
  Admin->>CP: Start setup for this organisation
  CP-->>Admin: Return connection endpoint and setup ID
  Admin->>GitHub: Create and install the organisation-owned App
  GitHub-->>Host: Return the manifest exchange code
  Host->>GitHub: Exchange the code and verify installation access
  GitHub-->>Host: Return App credentials and installation details
  Host->>CP: Attest installation and send inbound verification secret
  CP->>CP: Match setup session and activate the organisation binding
  Admin->>CP: Register the repository for eligible projects
```

The customer machine handles the full manifest response. The control plane receives the
verification secret and connection identifiers. See [setup and revocation](#setup-and-revocation).

### Receive a platform event and start a workflow

```mermaid
sequenceDiagram
  participant Provider as Platform provider
  participant Ingress as Webhook receiver
  participant State as Project state and outbox
  participant Publisher as Outbox publisher
  participant Log
  participant Dispatch as Control-plane dispatcher
  participant Target as Workflow machine
  Provider->>Ingress: Send signed webhook
  Ingress->>Ingress: Verify connection and resolve organisation and topic ID
  alt Eligible project routes
    loop Each eligible project
      Ingress->>State: Commit scoped envelope with stable occurrence ID
    end
    Ingress-->>Provider: Acknowledge durable acceptance
    Publisher->>State: Read committed outbox entry
    Publisher->>Log: Publish scoped CloudEvent
    Log-->>Publisher: Acknowledge append
    Publisher->>State: Mark outbox entry published
    Log->>Dispatch: Deliver scoped MCP event occurrence
    Dispatch->>State: Recheck access and claim workflow run
    alt First valid admission
      State-->>Dispatch: Return durable run ID and target
      Dispatch->>Target: Start or enqueue this run ID
      Target-->>Dispatch: Return durable receipt
    else Run already claimed
      State-->>Dispatch: Return existing run ID
      Note over Dispatch: Recover the same run if needed
    end
    Dispatch->>Log: Commit checkpoint after saving processing state
  else Verified event with no route
    Ingress-->>Provider: Acknowledge and discard
  end
```

A start request with a lost reply retries the same run ID on the same target. An invalid
webhook is rejected at verification. A transient failure to commit a destination causes a
retryable response. See [receipt to workflow](#from-receipt-to-workflow).

### Recover disk space while disconnected

```mermaid
sequenceDiagram
  participant Monitor as Local disk monitor
  participant Host as agentsd
  participant Recovery as Approved disk recovery workflow
  participant CP as Control-plane bus
  Monitor->>Host: Report low threshold crossing for volume A
  Host->>Host: Check local approval, cooldown and crossing state
  Host->>Recovery: Start authorised recovery directly
  Note over Host,Recovery: This path works while disconnected
  opt Machine reconnects
    Host->>CP: Publish current machine health for A
    CP->>CP: Deliver only to subscriptions authorised for A
  end
```

### Start and complete a session wait

```mermaid
sequenceDiagram
  actor Session
  participant Host as agentsd
  participant CP as Control-plane bus API
  Session->>Host: Wait for event type and topic ID
  Host->>Host: Record the active wait and its filter
  Host->>CP: Replace machine subscription list with wait filter included
  CP->>CP: Authorise the scope and install the accepted filters
  CP-->>Host: Confirm subscription update
  alt Matching event delivered
    CP->>Host: Deliver matching event to this machine
    Host->>Host: Complete the active wait once
    Host-->>Session: Resume with the event
  else Timeout or cancellation
    Host->>Host: Close the active wait
    Host-->>Session: Return timeout or cancellation
  end
  Host->>CP: Replace subscription list without the closed wait
  Note over Host,CP: Other waits and workflow filters stay active
```

`agentsd` ignores a late delivery for a wait that has closed. On reconnect it sends the
current list. A live wait can miss events during disconnection. See
[the client subscription boundary](#client-subscription-boundary).

### Hand over project leadership during a poll

```mermaid
sequenceDiagram
  participant A as Former leader folder
  participant CP as Control-plane lease manager
  participant State as Project state
  participant B as New leader folder
  A->>CP: Acquire leadership
  CP->>State: Commit generation 8 and holder A
  CP-->>A: Return generation 8 and saved cursor
  A->>A: Start polling from saved cursor
  B->>CP: Acquire leadership after expiry
  CP->>State: Commit generation 9 and holder B
  CP-->>B: Return generation 9 and committed cursor
  A->>CP: Submit delayed batch with generation 8
  CP->>State: Check holder and generation at commit
  CP-->>A: Reject stale result and cursor
  B->>B: Poll from committed cursor
  B->>CP: Submit batch and cursor with generation 9
  CP->>State: Commit batch pointer and cursor together
  CP-->>B: Acknowledge committed batch
```

If A commits before B acquires the lease, B receives the newer committed cursor. Run
claims handle a provider occurrence that is seen again after takeover. See the
[project commit protocol](#commit-protocol).

### Read events from an MCP connector

```mermaid
sequenceDiagram
  participant Leader as Project leader machine
  participant MCP as MCP connector server
  participant State as Project state and outbox
  Leader->>MCP: Discover io.modelcontextprotocol/events support
  Leader->>MCP: events/list
  MCP-->>Leader: Event names, schemas and supported delivery modes
  Leader->>Leader: Validate project subscription and saved cursor
  Leader->>MCP: events/poll with name, arguments and saved cursor
  MCP-->>Leader: Occurrences, response cursor and truncation status
  alt Replay range intact
    Leader->>State: Commit occurrences and cursor under current generation
    State-->>Leader: Confirm committed batch
  else Cursor range truncated
    Leader->>State: Record gap with the accepted occurrence batch
    Leader->>MCP: Read authoritative state through authorised tools
  end
```

The same lease fence applies to empty poll batches that advance the cursor. A response
without a replay cursor starts from now after reconnect. See
[MCP Events at the connector boundary](#mcp-events-at-the-connector-boundary).

### Call a user connector from an interactive session

```mermaid
sequenceDiagram
  participant Caller as Agent machine
  participant Relay as Control-plane relay
  participant Leader as Project leader machine
  participant Provider as Platform API
  Caller->>Relay: Resolve leader and check owner-approved grant
  Relay-->>Caller: Return current leader generation and authorised key
  Caller->>Relay: Send sealed call bound to scope and request ID
  Relay->>Leader: Forward sealed call to the authorised leader
  Leader->>Leader: Open call and check caller, grant and generation
  alt Call authorised
    Leader->>Provider: Run connector tool with owner credentials
    Provider-->>Leader: Return tool result
    Leader->>Relay: Send sealed result bound to the same request
    Relay-->>Caller: Deliver sealed result to the initiating machine
  else Grant, credentials or leader no longer valid
    Leader-->>Relay: Report connector unavailable
    Relay-->>Caller: Return status
  end
```

The caller checks the returned key against the owner-approved grant. The relay sees the
routing information. The endpoints alone open tool arguments and results. See
[recipient and call authorisation](#recipient-and-call-authorisation).

## Rollout and operating limits

Projects subscribe directly to the approved sources they need. A shared dispatcher
project that reads an event and publishes a new event to another project is deferred.
For that follow-up, route setup must verify that the receiving workflow can read the
source through its own approved connector. At dispatch, check the referenced object
under the destination's execution identity before accepting the event. For a Slack
message that links to a GitHub pull request, check the original Slack message and any
GitHub reference required by the receiving workflow. Use an authorised destination
machine to verify access. Keep content and provider credentials off the control plane.
If access is missing or cannot be verified, leave the item in triage and identify the
missing source connection or permission. Recheck access when the workflow dereferences
the source because access can change after dispatch.

At cutover, retire the user workflow runner, trigger and schedule registrations, and the
user workflow configuration surface. Report which definitions become inactive. Leave
their files untouched. Project workflows have their own definitions and approved
project connections. There is no automatic import or substitute user workflow scope.

### Part 1 webhooks and tools

Deliver verified webhooks, project event routing and provider-specific MCP tools.
Use the existing project access, connector approvals, tool policy and provider
permissions. Tool calls use the approved provider identity on an authorised machine.
Verification-only credentials remain on the control plane. Event admission does not
change tool permissions or grant access to a provider account. If a shared leader call
would need a new credential delegation mechanism, keep that call unavailable until the
mechanism can enforce the owner's approval.

1. **GitHub.** Start with the smallest event set whose poll and
   webhook IDs agree in fixtures. Verify installation setup and multiple projects for one
   repository on a scratch control plane. Use the project-scoped admission path before
   activating routes for existing workflows. Use an organisation-owned App and verify that
   only inbound verification credentials cross into Hosted during setup and operation.
   Make the GitHub tools available through MCP at session start under existing approvals.
   Move Work's GitHub reads and writes to the control-plane forge API and use the existing
   machine connector as the provider executor.
2. **Email.** Use a mailbox configured as a Project connector. The elected folder polls
   it through MCP Events and checkpoints the cursor under the current lease. Verify that
   a second machine resumes from the committed cursor during handover without starting a
   second workflow for the same message. Expose the email connector's existing mailbox
   tools with their current approvals. IMAP is the source for this slice.
3. **Remaining catalog connectors.** Migrate every entry in the [routing table](#connector-routes).
   Move Slack and WhatsApp ingress after their message reads, filters and interactive
   replies pass. Keep WhatsApp's host listener until those workflows can use the
   replacement. Include Google Chat, GitLab, Forgejo, Bitbucket, Azure Repos and Pipelines,
   Azure Boards, Linear, Jira, and the separate Sentry and Better Stack event and tool
   entries. A connector can keep polling or streaming when that is its supported source.
   Tool-only entries migrate through tool discovery and calls.

For each source change, verify the elected folder has access and the expected connector.
Preserve a compatible cursor. Otherwise establish a new baseline and report any gap the
provider cannot fill. Account for committed input before switching the trigger source for
an event type. Webhook and polling occurrences both publish through the disk transport.

Inventory configured entries alongside the built-in catalog. For each project entry,
check provider identity, source scope, required approval, enabled tools, subscription
filters and the cursor handover. A custom MCP server's tools continue through normal MCP
discovery. A custom event producer must negotiate the selected MCP Events extension to
enter the new event path. Show which project sources need an upgrade before cutover.
Keep secret values on authorised machines and carry over only the names and settings
needed to reconnect. Each project must have a ready source or an explicit report of
why it is unavailable. Prepare connector slices before the hard transport cutover so
there is one active event transport and one trigger source for each event type.

#### Catalog coverage before cutover

| Catalog entry | Project event path | Project tool grants and remaining checks |
| --- | --- | --- |
| GitHub | Signed GitHub App webhook for a registered repository. | Work and MCP share grants for lists, item reads, checks and PR comments. Verify the live installation. |
| GitLab | Polls one configured project on the selected GitLab server. | Work and project MCP share grants for lists, item reads, comments, label and assignee changes, status changes, merge request approvals, and release reads. Verify a live project and complete the remaining Work actions. |
| Forgejo | Polls one repository on the selected Forgejo server. | Work and project MCP share grants for lists, item reads, comments, label and assignee changes, status changes, pull request reviews, and release reads. Verify a live repository and complete the remaining Work actions. |
| Bitbucket | Polls one repository in the configured Bitbucket Cloud workspace. | Work and project MCP share grants for lists, item reads, comments, status changes, pull request reviews and issue label changes. Verify a live repository and complete the remaining Work actions. |
| Azure Repos and Pipelines | Polls one repository in the configured organisation and project. | Work and project MCP share grants for pull request lists, reads, comments, label changes, status changes and reviews. Verify repository and pipeline activity on a live account. |
| Azure Boards | Polls work items in the configured organisation and project. | Work and project MCP share grants for work item lists, reads, comments, label changes and status changes. Verify a live project and its area filters. |
| Linear | Polls one team after it verifies the token's workspace. | Work and project MCP share grants for issue lists, reads, comments, label changes and status changes. Verify a live workspace. |
| Jira | Polls one project key on the configured HTTPS site. | Work and project MCP share grants for issue lists, reads, comments, label changes and status changes. Verify a live project. |
| Email | The elected machine polls IMAP and commits the cursor. | Separate grants cover read, mark and move. A move checks both folders. Verify a live mailbox. |
| Slack | Signed webhook for a verified app, workspace and channel. A button response must match the original message and thread for the project. | Grants cover reads, new messages, thread replies and questions in new or existing threads. Fixtures check the signature, the project and channel, and the linked user. Verify live history and button replies before cutover. |
| Google Chat | The elected machine polls a dedicated Pub/Sub subscription and checks the configured space. The workflow machine applies space, text and direct-message filters. The control plane receives only references. It holds the first authorized answer for the original session and exact wait, including when the answer comes before the wait. | Grants cover reads, new messages, thread replies and questions in new or existing threads. Fixtures verify space and sender checks, reply routing and early answers. Public space reads require the read-only scope with Workspace admin approval. Live history and answer checks remain before cutover. [Google Chat message access](https://developers.google.com/workspace/chat/api/reference/rest/v1/spaces.messages/get) |
| WhatsApp | Signed webhook for a verified business number. The receiving machine stores message history. An answer goes through the registered inbox and must refer to the original message in the approved conversation. | Grants cover reads, new messages, replies, templates and questions by conversation. Fixtures verify webhook signatures, inbox scope and answer matching. Verify live history and button replies before cutover. |
| Sentry events | Polls one project in the configured organisation. New and regressed issues have separate cursors. | The poller exposes only event references. Verify a live project, including the required environment and level filters. |
| Sentry tools | Tools only. | The catalog fixture checks the separate OAuth endpoint. Live sign-in and common tool grants remain open. |
| Better Stack events | Polls one monitor in the configured team. Start and resolution events have separate cursors. | The poller exposes only event references. Verify a live monitor. |
| Better Stack tools | Tools only. | The catalog fixture checks the separate OAuth endpoint. Live sign-in and common tool grants remain open. |

Project reviews check the pull request's head and the grant before the write.
Bitbucket and Azure Repos check the head before sending the vote. A request for
changes on either service posts the review text as a comment first. If the vote
fails, the comment can still be present.

Work and MCP use project read grants for pull request diffs on GitLab, Forgejo,
Bitbucket and Azure Repos. The failed-check log grant is separate and applies to
GitLab, Bitbucket and Azure Repos.

The project merge grant covers immediate merge and auto-merge where the provider
offers it. The executor checks the current pull request head before a merge.
Rerunning failed checks, marking a draft ready and cancelling auto-merge each
need a separate grant. The executor checks the current state before it acts.

This worktree's `.agents/mcp.json` declares the bundled GitHub and Email servers.
The machine's personal MCP file has no entries. Thus these two files have no
custom event server that needs a contract upgrade. The GitHub and Email entries
still need the organisation App and project mailbox settings on deployments that
use the old paths. Inventory other project and machine settings before cutover.

### Part 2 fine-grained ACLs

Add policy for the caller, connector account, operation, destination and arguments.
Enforce it on the credential-holding machine for session and workflow calls, including
sealed calls relayed through the control plane. Add owner-approved delegation for
personal connectors on shared leaders, exact-call approvals, standing grants, and
revocation checks. The [connector action ACL design](#part-2-connector-action-acls)
specifies what the next part must check.

1. **GitHub.** Authorise each repository operation and destination for Work, sessions
   and workflows. Start with a scoped Work read and a PR comment. Verify that a comment
   grant cannot post to a different PR or repository through either entry point.
2. **Email.** Scope grants to the project mailbox. Separate read and search tools from
   actions that change the mailbox, such as marking a message read or moving it. Check
   the source folder and, for moves, the destination folder.
3. **Remaining catalog connectors.** Apply the same policy model to every remaining
   connector tool. Verify allowed, refused and approval-required targets for each
   supported write operation. Verify read scopes for tools without write operations.

Reuse the bus's retention policy as the ceiling for completed envelope and claim records.
Use age, byte and count limits. Reject or pause intake before exceeding the budget instead
of dropping pending claims or shrinking the deduplication window while retries can still
arrive. Set a finite automatic replay deadline per source that fits inside claim retention.
Older deliveries go to reconciliation, without an automatic workflow start. Reserve queue
space for pending work, and stop admitting more for a saturated project. Sweeping may
remove completed records only after their replay deadline. Report queue age and storage
use per project without including payloads.

Admins need to see connection status, route count and last accepted event. Project members
need the leader folder and machine, the last successful poll, unavailable connectors and
pending runs that need reconciliation. Record who changed an installation, route or user
grant and when a lease changed hands. Measure ingest-to-admission latency, duplicate claims,
stale-generation refusals, missing grants and the age of the oldest pending segment. Use
internal identifiers in operational logs and keep provider message bodies out of them.

## Validation with go2lean v0.33.0

Put the production route and recipient predicates in a small pure Go package under
`Go/internal/verified`. Keep provider decoding, signature verification, storage and network
calls at the edges. The Go code that delivers events and selects encryption recipients
must call the functions that Lean checks. Give the functions typed, verified connection
and recipient records. Test how the callers construct those records.

| Contract | Required result |
| --- | --- |
| Organisation isolation | Every selected route has the event's verified organisation, connection and source. A record from another organisation cannot add a destination. |
| Active access | Inactive connections, inactive routes, wrong source IDs and revoked recipients select no destination. Selection uses the access records supplied for that dispatch. |
| Correct fan-out | Every eligible destination in the supplied records can be selected. Each destination subscription is selected at most once. |
| Recipient isolation | A key is selected only for an authorised machine in the accepted destination scope. Envelope-only events select no keys. |
| Minimal envelope | The projection from verified fields to the envelope has no body, message text or credentials. The production queue accepts the envelope type. |

Add integration tests for verified webhook setup and receipt, duplicate retries, polling
overlap, route removal with an event already queued, and two organisations with colliding
provider IDs. Test that a valid recipient can open its sealed fixture, that a different
recipient cannot, and that the receiver does not persist plaintext. Verify the actual
store's conditional writes under concurrent delivery. These tests cover the obligations
at the edges of the pure Go contracts.

| Acceptance check | Required observation |
| --- | --- |
| Two tenants on one Hosted receiver | Colliding source identifiers cannot route across organisations. The Apps have separate owners and credentials. Two registered projects in the correct organisation both receive the event. |
| Chat sender belongs to several projects | Only the project subscribed to the inbox or conversation receives the event. Sender identity can restrict the trigger and cannot add a destination. |
| Retire user workflows at cutover | User-scoped definitions, triggers and schedules cannot start a run. Their files remain inactive. Approved project workflows continue to run using project connections. |
| Disk recovery during a control-plane outage | A starts its approved local recovery workflow once for the crossing. After reconnect, an authorised subscriber receives A's current health. A wait for B does not match, and reporting A's health does not restart local recovery. |
| GitHub manifest setup | The customer machine performs the code exchange. Hosted receives the scoped webhook credential and identifiers. App private keys, OAuth client secrets and API tokens do not appear in Hosted requests, records or logs. |
| Work through the control plane | Two machines have folders for the same authorised source. Work gets one result set from the control plane. An unavailable source is visible as such. A comment uses one authorised machine and an ambiguous response does not send it to a second machine. |
| Work and MCP access control | A restricted repository is absent from Work results, totals and follow-up pages. For the same caller and target, the same action grant applies to a Work comment and its MCP equivalent. Revocation stops a queued comment before it reaches the provider. |
| MCP discovery and resumable polling | An opted-in project discovers a descriptor, filters with valid arguments and receives schema-valid occurrences. A retry uses the same event ID. An expired cursor reports truncation and triggers reconciliation. |
| Two folders contend and a former leader resumes | One grant wins. The old generation cannot publish an event or move a cursor. Reacquiring with the same folder gets a new generation. |
| Crash after staging or during a conditional commit | Uncommitted segments stay invisible. A committed pointer advances the cursor and records output together. A retry does not write the batch twice. |
| Webhook, poll and two matching subscriptions | All attempts converge on one automatic run ID. Distinct check attempts and distinct workflow IDs can each run. |
| Run dispatched, receipt lost and target offline | Recovery cannot start a second session or enqueue the same prompt twice. The unresolved run stays pending. |
| Route or grant revoked while work is queued | A former revision cannot admit a new run after the project-state change. A leader without an approved key cannot receive a personal payload or execute a new personal tool call. |
| Overnight outage or queue saturation | Pending claims remain recoverable, and late provider retries outside the replay deadline cannot start old runs. |
| Real-account compatibility | Direct GitHub ingress meets the feature's latency target for supported types. Chat keeps its required message reads and reply semantics before cutover. |

### Implementation checks before cutover

| Area | Local evidence | Open check |
| --- | --- | --- |
| Hosted and self-hosted event delivery | GitHub webhook fixtures cover signed ingress and project scope. A two-copy fixture wakes a poll from a wait on the other copy. [Webhook fixtures](../../Go/internal/controlplane/platformevents_test.go) · [Two-copy fixture](../../Go/internal/controlplane/mesh_test.go) | Check delivery on both deployments with separate test organisations and record ingress-to-admission time. |
| Transport recovery | A consumer fixture stops at a retention gap. The Email fixture resumes from the committed cursor after handover. [Consumer fixture](../../Go/internal/controlplane/eventtransport_test.go) · [Email fixture](../../Go/internal/controlplane/projectconnectors_test.go) | Check a managed broker with an expired offset, a restart and pending work. Record the subscription and run counts before and after recovery. |
| Work access | GitHub and GitLab fixtures check access and the executor. A GitLab response with a foreign repository returns no list. A registered source with an inactive route returns a source error. [Work route fixtures](../../Go/internal/controlplane/projectconnectors_test.go) | Check access removal and cache visibility in running clients on both deployments. |
| Chat | Fixtures check channel and inbox scope, linked users, and replies to the originating wait. [Webhook fixtures](../../Go/internal/controlplane/platformevents_test.go) · [Early answer fixture](../../Go/internal/controlplane/projectchatquestions_test.go) | Read live history and answer a question on each provider. Check that the wait on the originating session resumes. |
| Workflow recovery and disk alerts | The receipt fixture checks for a duplicate prompt. The disk alert fixture checks that local recovery runs once during a control-plane outage. [Receipt fixture](../../Go/internal/agentsd/workflowonce_test.go) · [Disk fixture](../../Go/internal/agentsd/workflowruns_test.go) | Record pending work and active user definitions on the deployment before source ownership changes. Check that approved project workflows continue after cutover. |

### Acceptance results (#10237, T058, 2026-12-24)

Run on a Mac under the build lease with `go test -race -count=1` on `./internal/controlplane/...`,
`./internal/agentsd/`, `./internal/hosted/...`, `./internal/emailmcp/...`, `./internal/githubmcp/...`,
`./internal/userconnector/...` and `./internal/verified/...`: all pass. `TestProjectEventTransport*`
also passes 20 of 20 with `-race -count=20`. No row failed, so no bug was filed. A fixture proves
a row; a row that needs a real outside account stays open on its issue (Alex, 2026-12-23: live
checks do not gate the cutover, #10235).

| Row (area) | Result | Owning change |
| --- | --- | --- |
| Hosted and self-hosted delivery: signed ingress, project scope, two copies, two tenants with colliding IDs | Pass on fixtures (`platformevents_test.go`, `mesh_test.go`, `TestProjectWaitStartsPollingAcrossCopies`). Separate real test organisations and the ingress-to-admission time: open. | T013, T014 (#10164); live: #10289 |
| Broker recovery on the disk store: resume at checkpoint, expired checkpoint, bounded log, two copies once each, forged record, age-out | Pass (`eventtransport_test.go`, 20 of 20 under `-race`). No Kafka or broker is used (#10355), so a managed-broker check does not apply. Pending work and subscription counts: subscriptions are never stored and machines send them again; the old bus queue is best effort (see "What the old bus holds"). | T007, T011 (#10355) |
| Leader contention, stale publish refused, crash during commit, replay after handover | Pass (`busleases_test.go`, `projectconnectors_test.go`, `projectevents_test.go`). | T006, T025–T028 |
| Run claimed once, receipt lost, route or grant revoked while queued | Pass (`projectevents_test.go`, `workflowonce_test.go`, `workflowruns_test.go`, `connectorpolicy_test.go`). | T009, T010, T045–T047 |
| Work cache authorization: foreign repository absent from list, totals and pages; inactive route is a source error; one executor for a comment | Pass on GitHub and GitLab fixtures (`projectconnectors_test.go`, `configuredprojectforge_test.go`, `githubbot_test.go`). Access removal in a running client on both deployments: open. | T016, T046, T047; live: #10326 |
| Chat sender in several projects, answer reaches its wait | Pass on fixtures (`platformevents_test.go`, `projectchatquestions_test.go`). Live provider reads and answers: open. | T029–T031; live: #10349, #10350 |
| Disk recovery during a control-plane outage | Pass (`workflowruns_test.go`, in `./internal/agentsd/`). | T042 |
| Retire user workflows | User workflow launch and scheduling is not retired yet; #10236 owns it. The old bus no longer carries their triggers (#10380). | T041 (#10236) |
| Cutover of the old bus | Publisher, dispatcher, `bus/subscribe`, `bus/publish`, `bus/deliver`, poll standby and sealed copies are removed (#10380, #10420). `bus/lease`, `bus/log` and stored `v1/bus/` records stay until age-out, then #10421 removes the prefix. No deployment variable remains. | T043 (#10235, #10380, #10420) |
| Real-account compatibility and latency target | Open. | #10289, #10349, #10350, #10352, #10326 |

Align the Go tool, the Lean dependency and its lockfile to v0.33.0 in a separate toolchain
change. Regenerate the translated files and run the existing go2lean CI checks for the
upgrade and the new contracts. The previous pins were v0.13.0 in `Go/go.mod` and v0.6.0 in
`Go/lakefile.toml`. The scratch isolation prototype pins v0.33.0 without changing the
main module. It uses verified organisation and source records as inputs and represents
each destination with a type-qualified project ID, such as `project:<id>`.

The upstream v0.33.0 binary translated both predicates with Go 1.24.0. `go2lean needs`
reported zero missing library models and zero unsupported constructs. The generated
proof attempts still need a Lean check. Run `go tool go2lean check ./...` under the build
lease once the prototype or production predicates are ready for verification. The project
lease, provider checks, and cryptographic library stay outside these pure predicates.
[go2lean v0.33.0 release](https://github.com/kitproj/go2lean/releases/tag/v0.33.0)
· [repository verification workflow](../../.github/workflows/go2lean.yml)

## Design review

| Severity | Finding | Disposition |
| --- | --- | --- |
| High | Checking a lease and then writing a separate cursor permits a stale leader to publish after handover. The current store conditions apply to one object. | Addressed in the design by one conditional project-state commit that makes the event segment and cursor visible together. Verify this against the real store. |
| High | A workflow lock can expire after a target has started work but before the caller receives its reply. The current workflow path starts or prompts the agent before it records the result. | Addressed in the design by a durable run claim and a target-side receipt. Confirm receipt atomicity for new sessions and standing or triggering workflows before enabling managed triggers. |
| High | A project lease gives a machine authority to poll, but does not give it the right to use a person's credentials. The existing machine lock is person-scoped. | Addressed in the design by owner-approved, key-bound grants and direct credential provisioning. Shared-leader personal calls depend on this feature. |
| High | Webhooks and polling can refer to the same provider action with different identifiers. Chat workflows also depend on plaintext that may not be retrievable later. | GitHub ships by event type after identity checks. Unsupported overlap uses one trigger source. Chat cutover stays pending until payload reads and filters have a supported path. |
| Medium | One person's bus deduplicates by event ID. A design that reuses an unscoped delivery can suppress a second project or expose an event to the wrong workflow. | Keep project destinations on the delivery. Use separate scoped keys or preserve all eligible destinations in one delivery record. Reject new scoped deliveries to older consumers. |
| Medium | Blocking intake at queue capacity protects the duplicate-run guarantee but can increase catch-up time. | Bound unfinished work per project, expose queue age, and load-test the conditional project state under concurrent lease renewals, provider retries and workflow claims. |

**Review result:** The GitHub envelope path and the project-leadership protocol have enough
detail to plan implementation. Implementation still needs the store race tests, durable
target receipts, and the Lean proof check. The chosen Hosted setup uses organisation-owned
Apps and verification-only credentials. A project may use envelope-only routing without
enabling sealed chat payloads or shared-leader personal tools.
