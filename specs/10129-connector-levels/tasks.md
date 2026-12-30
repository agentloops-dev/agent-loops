# Tasks for connector levels

**Inputs** — [Spec](spec.md), [implementation plan](plan.md), and
[technical design](technical-design.md). Paths for new packages, handlers, and tests are
where this plan proposes adding them.

Part 1 delivers project events and connector tools. Part 2 adds the same fine-grained
ACLs to Work APIs and connector tools. GitHub comes first and email second in each part.
Each task names its primary file or files. A `[P]` task can run alongside other marked
tasks in its group once the stated prerequisites are complete.

## Phase 1 — Setup

- [x] T001 Record transport capabilities (Kafka, replaced by the disk store in #10355) and admission test fixtures in `specs/10129-connector-levels/technical-design.md`. Pin the reviewed MCP Events Beta schema and Kafka client in `Go/internal/mcpevents` and `Go/go.mod` after checking client authentication for GCP, AWS and Azure.
- [x] T002 Align the go2lean tool, Lean dependency and lockfile on v0.33.0 in `Go/go.mod`, `Go/lakefile.toml` and `Go/lake-manifest.json`. Run the existing checks in `.github/workflows/go2lean.yml`.

## Phase 2 — Shared transport and admission

- [x] T003 [P] Add schema and method definitions for MCP occurrences, verified topic IDs, project delivery scope, lease generations and run receipts in `Packages/Wire/control.openrpc.json`, `Packages/Wire/daemon/workflows.openrpc.json` and `Packages/Wire/schema/workflows.schema.json`. Run `scripts/wire.sh gen`.
- [x] T004 [P] Implement and check the organisation and recipient isolation predicates with go2lean in `Go/internal/verified/connectorroute/route.go`. Include denial fixtures for a foreign organisation, inactive route and revoked recipient.
- [x] T005 Define the project connection, topic, route and admission state in `Go/internal/controlplane/records/projects.go`. Register stable topics by verified source and enforce project membership before accepting a route.
- [x] T006 Implement fenced project state commits and committed segments in `Go/internal/controlplane/projectevents.go`. Advance the batch pointer and its cursor in the same conditional write and recover after an ambiguous write.
- [x] T007 Implement the disk-store publish and consume path (was Kafka, #10355) in `Go/internal/controlplane/eventtransport.go`. Use scope keys, durable append and offset commits after processing state is durable. 
- [x] T008 Connect project subscriptions to the authenticated machine WebSocket in `Go/internal/controlplane/bus.go` and `Go/internal/agentsd/subscribe.go`. Replace the active wait set on reconnect and drop late deliveries to closed waits.
- [x] T009 Admit one run per project, workflow and canonical occurrence in `Go/internal/controlplane/projectevents.go`. Record the stable run ID and execution target before dispatch.
- [x] T010 Make session start and prompt enqueue idempotent by run ID in `Go/internal/agentsd/workflowruns.go` and `Go/internal/agentsd/workflowonce.go`. Recover the stored receipt on the same target after a lost response.
- [x] T011 Verify duplicate delivery, store conflicts, scope collision, reconnect, expired offsets and lost execution receipts in the project event transport and workflow fixtures.

## Part 1 — Events and tools

### Phase 3 — US1 — Organisation GitHub setup and delivery (P1)

**Independent check:** Install an organisation-owned GitHub App on a scratch project.
A PR event starts one workflow after retries, Work reads the PR through the control-plane
API, and the agent can discover the approved GitHub comment tool.

- [x] T012 [US1] Register an organisation-owned GitHub installation in `Go/internal/controlplane/platformconnectors.go`. Complete the manifest exchange on an authorised machine in `Go/internal/agentsd/forgegithub.go` and send only inbound verification settings and identifiers to the control plane.
- [x] T013 [US1] Implement signed GitHub webhook ingress and repository route lookup in `Go/internal/hosted/github.go` and `Go/internal/controlplane/platformevents.go`. Discard raw bodies and reject delivery to projects outside the verified organisation.
- [x] T014 [US1] Normalize the first GitHub PR events in `Go/internal/githubmcp/events.go` and `Go/internal/controlplane/platformevents.go`. Verify matching occurrence IDs before webhook and poll delivery can overlap.
- [x] T015 [US1] Expose approved GitHub MCP tools at session start in `Go/internal/agentsd/mcpservers.go` and `Go/internal/agentsd/acp/session.go`. Leave out unusable connectors and check the existing tool policy before execution.
- [x] T016 [US1] Move Work's GitHub forge API to `Go/internal/controlplane/forge.go` using `Packages/Wire/daemon/forge.openrpc.json`. Resolve approved project sources and send each request to one authorised provider executor in `Go/internal/agentsd/forge.go` or `Go/internal/agentsd/forgewrite.go`.
- [x] T017 [US1] Update Work's GitHub request routing in `Web/src/views/Work.tsx`, `Web/src/views/WorkActions.tsx` and `App/Sources/Work/ProjectWorkModel.swift`. Update `Remote/Sources/Work/RemoteWorkReads.swift` for parity where it reads the same forge API. Connect the GitHub installation and repository status to the platform admin entry in `Web/src/views/ConnectorSetup.tsx`.
- [x] T018 [US1] Check verified GitHub installation setup, rejected signatures, replay, two project routes, unavailable forge reads and a single comment execution in `Go/internal/controlplane/platformevents_test.go` and `Go/internal/agentsd/forgewrite_test.go`.

### Phase 4 — US2 — Project connector configuration and email (P1)

**Independent check:** Add one project mailbox to a two-machine project. Approve it on
each eligible machine, discover its tools, and process each email event once.

- [x] T019 [US2] Store project connector entries and their revisions in `Go/internal/controlplane/records/projects.go` and `Go/internal/controlplane/projects.go`. Authorise changes by project membership and retain secret references without copying values.
- [x] T020 [US2] Resolve project connector entries, approval digests, and missing credentials in `Go/internal/agentsd/mcpservers.go`. Apply folder overrides for interactive sessions and expose only approved Project connectors to workflow-started sessions.
- [x] T021 [US2] Add project connector configuration and availability to `App/Sources/MCPServers/ConnectorSetupView.swift` and `Web/src/views/ConnectorSetup.tsx` using the project's shared settings.
- [x] T022 [US2] Migrate Email event discovery, schemas, filters and bounded IMAP replay to the negotiated MCP Events contract in `Go/internal/emailmcp/front.go` and `Go/internal/emailmcp/events.go`.
- [x] T023 [US2] Wire mailbox polls to the project outbox and committed cursor in `Go/internal/agentsd/mcpevents.go` and `Go/internal/controlplane/projectevents.go`. Continue to expose mailbox tools in `Go/internal/emailmcp/tools.go`.
- [x] T024 [US2] Verify one project mailbox setup, per-machine approval, tool discovery, unavailable credentials and empty/truncated cursor responses in the project mailbox and Email connector fixtures.

### Phase 5 — US4 — Project leadership and polling handover (P2)

**Independent check:** Elect a leader from two folders, force a handover during a mailbox
poll, and resume from the committed cursor. The former leader cannot publish or move it.

- [x] T025 [US4] Elect one project folder under a renewable generation in `Go/internal/controlplane/busleases.go` and `Go/internal/controlplane/projectevents.go`. Bind grants to folder eligibility and advance the generation after expiry, including reacquisition by the same folder.
- [x] T026 [US4] Run project connector polls only on the elected folder in `Go/internal/agentsd/mcpevents.go` and `Go/internal/agentsd/mcpleases.go`. Stop work on lost eligibility and reject batches and cursor updates from the former leader.
- [x] T027 [US4] Resume each connector from the committed project cursor after handover in `Go/internal/agentsd/mcpeventclient.go`. Reconcile truncated histories and report connectors unavailable when approval or credentials are absent.
- [x] T028 [US4] Verify election races, stale publish refusal, replay after handover and duplicate run protection with the Email fixtures in `Go/internal/controlplane/busleases_test.go` and `Go/internal/controlplane/projectconnectors_test.go`.

### Phase 6 — US3 — Chat ingress without customer tunnels (P2)

**Independent check:** Send a Slack channel message and a WhatsApp message to configured
sources. The authorised project receives each event, other projects receive none, and
an interactive answer reaches its original wait.

- [x] T029 [US3] Register Slack apps, channels and inboxes and route signed message events by project in `Go/internal/controlplane/platformevents.go` and `Go/internal/slackmcp/events.go`. Check sender policy separately from the destination.
- [x] T030 [US3] Route Meta webhooks by verified WhatsApp receiving number in `Go/internal/controlplane/platformwhatsapp.go` and `Go/internal/whatsappmcp/platform.go`. Preserve message reads and workflow filters on the receiving machine. Keep the host listener until T032 verifies the live paths.
- [x] T031 [US3] Migrate Google Chat project polling and space filters in `Go/internal/googlechatmcp/events.go`. Correlate chat answers to the original authorised project wait in `Go/internal/agentsd/eventwaits.go`.
- [ ] T032 [US3] Verify channel and inbox isolation, correct question correlation and real-account message reads before switching source ownership in `Go/internal/controlplane/platformevents_test.go`, `Go/internal/slackmcp/events_test.go` and `Go/internal/whatsappmcp/whatsapp_test.go`. Moved to #10234; the Slack read path and channel checks pass on a real workspace, the rest is in #10349 (Slack webhook and button) and #10350 (WhatsApp).

### Phase 7 — US5 — Connector levels and status (P3)

**Independent check:** Open Connectors on Mac and web and identify each configured
connector's owner, level, approval status, and whether it can produce project events.

- [x] T033 [US5] Expose connector level, owner, leader and unavailable-source state in `Go/internal/controlplane/projectconnectors.go` and `Packages/Wire/control.openrpc.json`. Generate affected wire types.
- [x] T034 [P] [US5] Show levels and status in Mac Connectors and link to platform administration from `App/Sources/MCPServers/ConnectorSetupView.swift`.
- [x] T035 [P] [US5] Show levels and status in web Connectors and expose the platform admin view from `Web/src/views/ConnectorSetup.tsx`.
- [x] T036 [US5] Verify the Connectors tier and clarify setup, approvals and unavailable sources in `docs/reference/settings.md` and `docs/reference/feature-matrix.md`.

### Phase 8 — Migrate remaining sources and switch transport

- [ ] T037 [P] Migrate GitLab, Forgejo and Bitbucket MCP event contracts in `Go/internal/gitlabmcp/events.go`, `Go/internal/forgejomcp/events.go` and `Go/internal/bitbucketmcp/events.go`. Route Work operations for those providers through the project API in `Go/internal/controlplane/forge.go` when their event slices pass. Moved to #10230.
- [x] T038 [P] Migrate Azure Repos, Pipelines and Boards, plus Linear and Jira, to project-scoped event contracts. Check the Azure repository or Boards project, the Linear workspace and team, and the Jira site and project before delivering references.
- [x] T039 [P] Migrate Sentry and Better Stack to project event subscriptions with a cursor per event. Check project and monitor references before commit. Verify both independent OAuth tool entries with the catalog fixture. Live account verification remains in T058.
- [ ] T040 Check all 16 catalog entries and custom project event servers against discovery, transport, authorization and cursor readiness in `Go/internal/agentsd/mcpcatalog/agents.json` and `Go/internal/agentsd/mcpevents.go`. Complete remaining Work forge routing in `Go/internal/controlplane/forge.go`. Moved to #10230.
- [ ] T041 Retire user-scoped workflow launch and scheduling in `Go/internal/agentsd/workflows.go` and `Go/internal/agentsd/workflowruns.go`. Report inactive definitions, preserve their files and remove the user workflow editing surface on the clients that expose it. Moved to #10236.
- [x] T042 Keep approved disk recovery local by invoking it from the threshold crossing in `Go/internal/agentsd/events.go` and `Go/internal/agentsd/workflowruns.go`. Confirm it runs once while disconnected and is not restarted by the later health report.
- [ ] T043 Run the disk transport conformance and account for active subscriptions and pending work before cutover in `Go/internal/controlplane/eventtransport_test.go` and `specs/10129-connector-levels/technical-design.md`. Remove the disk event publisher, dispatcher and compatibility reader in `Go/internal/controlplane/bus.go` and associated deployment configuration. Moved to #10235. First slice: accounting in the design; removal in the steps listed in "What the old bus holds".
- [x] T044 Update the setup, migration and capability rows in `docs/explanation/connector-levels.md`, `docs/explanation/direction.md`, `docs/how-to/connect-a-platform.md`, `docs/how-to/add-a-connector-to-a-project.md`, `docs/how-to/use-whatsapp.md` and `docs-parts/integrations/`. Regenerate the integration reference.

## Part 2 — Fine-grained ACLs

### Phase 9 — US1 — GitHub ACLs (P1)

**Independent check:** A Work action and its GitHub MCP equivalent are both allowed for
an approved target and denied for a different repository. A revoked grant stops a queued write.

- [x] T045 [US1] Add canonical caller, operation, provider target and grant records in `Packages/Wire/control.openrpc.json` and `Go/internal/controlplane/connectorpolicy.go`. Generate wire types before using them.
- [x] T046 [US1] Apply one GitHub policy decision to Work and project MCP operations. Check the destination and current grant again in `Go/internal/agentsd/projectforge.go` and `Go/internal/agentsd/projectgithubmcp.go`.
- [x] T047 [US1] Verify policy parity, out-of-scope list rows and counts, and revocation before provider execution in `Go/internal/controlplane/platformevents_test.go` and `Go/internal/agentsd/githubbot_test.go`.

### Phase 10 — US2 — Email and remaining connector ACLs (P1)

**Independent check:** Grant a project workflow read access to one mailbox folder. It can
read that folder and gets no write or cross-folder access from the same grant.

- [x] T048 [US2] Enforce separate read, mark and move operations with mailbox and folder limits in `Go/internal/emailmcp/tools.go` and `Go/internal/controlplane/connectorpolicy.go`. Check both folders on a move.
- [x] T049 [US2] Verify mailbox access, approval for writes and denial outside the granted folder in `Go/internal/emailmcp/front_test.go`.
- [ ] T050 [US2] Apply the common action policy to GitLab, Forgejo, Bitbucket, Azure, Linear, Jira, Sentry and Better Stack tools and their Work methods where present in `Go/internal/agentsd/forgewrite.go`, `Go/internal/agentsd/hostedmcp.go` and `Go/internal/controlplane/forge.go`. Cover read-only tools and approved write destinations. Moved to #10231. Landed in #10299 (configured forges). Sentry and Better Stack (#10295): the owner's grant names `destinations` (`sentry:<org>`, `sentry:<org>/<project>`, `betterstack:<monitor>`), checked at the leader and the caller in `Go/internal/userconnector/destination.go`. Read or write is the tool's own classification and level (#10284). Landed in #10231: the configured routes already apply the policy; a test now covers each provider. Sentry and Better Stack tools: #10295.

### Phase 11 — US4 — Leader and user tool grants (P2)

**Independent check:** An interactive session can call its authorised user connector
through the leader. A different project member or a replacement leader without approval cannot.

- [ ] T051 [US4] Bind owner approval to the project, connector, operation and leader key in `Go/internal/controlplane/connectorpolicy.go` and `Go/internal/agentsd/hostedmcp.go`. Limit user connectors to interactive sessions. Moved to #10232. Landed in #10232: the owner-signed grant (`projects/setUserGrant`), `Go/internal/userconnector`; owner's own sessions only (other members: #10248). Landed in #10248: the grant names each other member's machine and keys (`members`, signed by the owner), and the leader, the relay and the lock check take a call from such a machine. Landed in #10307: the caller's side for another member. The member pins the root fingerprint of the owner's lock (`PinOwnerLock`; the owner tells them out of band), reads the owner's lock chain with `projects/ownerLock` and takes it only when its root is the pinned one, then checks the grant and takes the leader's sealing key from that lock and opens the result with `OpenResultFrom`. `projects/userGrants` gives a member's machine only the grants that name it. Landed in #10325: the daemon wire methods `daemon/lockFingerprint` (the owner reads the root fingerprint of their lock), `daemon/ownerLockPin`, `daemon/ownerLockPins` and `daemon/ownerLockUnpin` (the member pins, lists and removes), capability `host.lock-pins/1`. Through the control plane they work only on a machine that holds a lock, so the relay cannot set a pin. Landed in #10308: the owner picks a project member in Connector Tools (Mac, web), sees that member's machines and key fingerprints (`mcp/memberMachines`, read from the member's lock through `projects/memberLock` and checked as a chain), ticks the ones they checked with the member, and `mcp/approveUserGrant` names them in the grant (`members`) only when each key still has the fingerprint the owner saw. The screen that shows and pins a fingerprint on the member's side (#10336), grants for other people's sessions (#10339) and the session tool are follow-ups.
- [ ] T052 [US4] Check the grant, call ID and current leader generation on both sides of sealed calls in `Go/internal/agentsd/mcprelay.go`. Cover revoked recipients and ambiguous provider writes. Moved to #10232. Landed in #10232: both sides' checks in `Go/internal/agentsd/userconnectorcall.go` (not `mcprelay.go`, which is the poll relay). The control plane relay landed in #10246 (`projects/leaderCall`, `projects/leaderUserCall`); session tools are #10247.

### Phase 12 — US3 — Chat ACLs (P2)

**Independent check:** An authorised workflow can reply to its Slack thread or WhatsApp
conversation. It cannot post to a different destination with the same grant.

- [x] T053 [US3] Enforce Slack channel and thread, WhatsApp number and conversation, and Google Chat space grants in the providers' `projecttools.go` files. Check mode and destination for new messages, replies and templates.
- [x] T054 [US3] Verify destination changes in the three provider fixtures, and check revoked grants at the project connector boundary in `Go/internal/controlplane/connectorpolicy_test.go` and `Go/internal/controlplane/platformevents_test.go`.

### Phase 13 — US5 — ACL approvals and status (P3)

**Independent check:** Mac and web show the exact account, action, destination and payload
for an Ask decision. An approved call cannot be reused with modified arguments.

- [ ] T055 [US5] Surface standing grants, refusal reasons and call-specific approvals in `App/Sources/Folders/ConnectorToolsList.swift` and `Web/src/views/ConnectorTools.tsx`. Verify equivalent access and approval behavior in clients that offer the action. Moved to #10233.
- [x] T056 [US5] Document who may grant and revoke access and how Work and MCP share the policy in `docs/reference/policy.md` and `docs/reference/settings.md`.

## Phase 13b — Leader answers platform connector reads (#10626)

- [x] T059 [US4] Add `projects/leaderRead`, the sealed read relay to the current leader, in `Go/internal/controlplane/userconnectorrelay.go` and the daemon. #10628.
- [x] T060 [US4] WhatsApp history follows the project leader (`Go/internal/controlplane/platformwhatsapp.go`). #10629.
- [x] T061 [US4] WhatsApp `read_messages` and the workflow text filter answered by the leader (`Go/internal/agentsd/platformwhatsapp.go`). #10630.
- [x] T062 [US4] Slack `read_messages` answered by the leader. #10631.
- [x] T063 [US4] GitHub project reads answered by the leader (built with fakes; the live run stays with #10531). #10632.
- [ ] T064 [US4] Event sources shows the leader and each connector's read state, Mac and web. #10633.

## Phase 14 — Completion checks

- [x] T057 Record event and grant coverage for all 16 catalog entries. Check the worktree and machine MCP files for custom declarations and record the scope of that inventory in `specs/10129-connector-levels/technical-design.md`.
- [x] T058 Verify Hosted and self-hosted delivery, broker recovery, Work cache authorization and deployment cutover against the acceptance table in `specs/10129-connector-levels/technical-design.md`. Record results with the owning change. Done in #10237: results in "Acceptance results" in the technical design. Fixture and race checks pass. Rows that need a real account stay open in #10289, #10349, #10350, #10352 and #10326.

## Dependencies and parallel work

```mermaid
graph LR
  Setup[Setup] --> Foundation[Transport and admission]
  Foundation --> GitHub[US1 GitHub]
  GitHub --> Email[US2 Email setup and tools]
  Email --> Leader[US4 Email handover]
  Leader --> Chat[US3 Chat]
  Leader --> Levels[US5 Connector levels]
  Chat & Levels --> Migration[Remaining connectors and cutover]
  Migration --> GitHubACL[GitHub ACLs]
  GitHubACL --> EmailACL[Email ACLs then remaining tools]
  EmailACL --> LeaderACL[User tool grants]
  EmailACL --> ChatACL[Chat ACLs]
  LeaderACL & ChatACL --> Approval[Approval views]
  Approval --> Verify[Completion checks]
```

- T003 and T004 can proceed together after setup. T034 and T035 can proceed together
  after T033. T037–T039 can proceed together after the first event paths are stable.
- The first Email slice spans US2 and US4. US2 proves setup, tool discovery and initial
  delivery. US4 completes the same slice by proving handover and stale-writer refusal.
- Chat and connector visibility can proceed after the contracts they consume are stable.
  In Part 2, the chat ACLs and user-tool grant work can proceed independently after the
  shared policy and the first two connector slices are verified.
- Before any live cutover, record the state of committed input and outstanding runs.
  Production provisioning and cutover use the deployment's existing approval process.

## Implementation strategy

Start with T001–T018. On one scratch GitHub project, prove that a signed PR event reaches
the right project, starts one run after a retry, exposes the approved comment tool, and
appears in Work through the control plane. Then complete the Email handover slice. The
GitHub proof is the MVP validation point. Production cutover follows readiness checks
for all built-in and configured sources. Cross-project re-dispatch stays deferred.
