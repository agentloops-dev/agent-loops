# Dead-code review baseline

This file records confirmed false positives. Each entry names the analyzer, declaration
or path, and why the code is live. It is empty until the first complete scan confirms a
false positive. Do not add broad suppressions to make a scan quiet.

Tool pins for the first scan:

- Periphery: removed in #6526 (was 3.8.0)
- `golang.org/x/tools/cmd/deadcode` v0.49.0
- Knip: pinned in `Web/package.json` since #6337 (6.45.1)

## Confirmed false positives

Added 2026-10-27 (first run, `2026-10-27.md`).

### deadcode (Go)

- `Go/internal/agentsd/wake.go` `(*waker).Settings`, `Go/internal/controllink/hostkey.go`
  `HostKeyService`, and in `Go/internal/mac/` `power.go` (`ReadPower`, `HoldAwake`,
  `Hold.Release`), `signin/claude.go` (`NewClaude`, `readKeychain`, `askTheMacsClaude`,
  `isExecutable`, `loginPath`) and `signin/relays.go` (`Relays.SignIn`, `Grant`, `Port`,
  `Stop`, `write`): unreachable only in a linux scan. Their callers are in `_darwin.go`
  files; the `GOOS=darwin` scan reaches them. Scan with `GOOS=darwin` as well before
  reading any `internal/mac` finding.

Added 2026-10-29 (`2026-10-29.md`, the first complete `GOOS=darwin -test` scan):

- `Go/internal/agentsd/procstatus.go` `readProcStatus`: unreachable only in a darwin
  scan. Its caller is `roles_linux.go` (`sshSessions`). The mirror of the entry above:
  read a darwin finding against the linux scan.
- Functions that only the non-test scans list (`deadcode ./...` without `-test`), such as
  the fakes in `s3store/s3fake`, `signin/signintest` and `store.NewMemory`: tests reach
  them, so they are test hooks, not dead. Only a `-test` finding is a candidate.

### Periphery (Swift)

- Periphery was a gate from #6336 until #6526 (2026-11-21) removed it. There is no Swift
  dead-code gate, and `.periphery-allowed.txt` is gone with its reasons (its last version
  is at `4d0babef5`). A Swift declaration kept on purpose is a line in this file again
  (changed 2026-11-24).

### Knip (Web)

- Since #6337, Knip is a gate on every PR (`scripts/lint.sh knip`, in `web:lint`), not this
  review's: a web file, export or dependency kept on purpose is an entry in
  `Web/knip.config.js`, with why. The old entry here (an export that a test names) is settled
  there: the config reads a test's `load("src/…")` as an import (added 2026-11-19).

### Compatibility search

- `Go/internal/agentsd/guarded.go` (the loop after "A file the app no longer keeps"):
  drops a record for any path that is not guarded; the general rule, live.
- `Packages/AgentsKit/Sources/AgentsKitCore/Model/Folder.swift` `unknownFields`: forward
  compatibility between machines on different versions; not migration code.
- "A host (or daemon) too old to know the method": a client and a host of different
  versions, which is live in v0.x; not migration code.
- `App/Sources/Control/ControlConfig.swift` `retiredFileKey` and
  `Remote/Sources/Link/ControlPlaneLink.swift` (the `control-client-key` comment, #1031):
  they delete a key that an older build kept where backups copied it. A secret clean-up,
  live; not migration code (added 2026-10-29).
- The #58 cut-off is v0.13.0 (Alex, 2026-10-30, #2981 D2: 1; it was spec 051). A shim
  for a build older than v0.13.0 is dead: the shims that said "after the #58 cut-off
  (051)" go in #3030 (the daemon's replies), #3031 (records on disk) and #3032 (the #111
  grant). A shim for v0.13.0 or later is live. `WorkOutcome.x-legacy` (#2531) went in
  #2981 (D1: 1).
- `Go/wire/rename.go` `OldMethodName`, read in `Go/internal/agentsd/localpath.go` and
  `Go/internal/controlplane/rpc.go`: receivers accept `machine/*` and `machines/*` under
  their old `host/*` names, step 1 of the two-release rename that the open issue #2653
  tracks. Live: it is the rename, not migration code. It goes in #2653's step 3
  (added 2026-10-30).
- The policy layers' first-start move (#2957 FR-012, research R9):
  `Go/internal/agentsd/policyyours.go` `firstStartMoveLocked` and `moveAsideLocked`.
  They read the v0.14 settings files (`limits.json`, `workflow-limit.json`,
  `display.json`'s notice keys, the archive switch, `runtime-environment.json`) once into
  your policy layer. Migration code by a decision in the spec, because a limit that went
  away without a word would make the rules looser. Live while a v0.14 machine can still
  start v0.15 for the first time; propose its removal once v0.15 is the oldest supported
  release (added 2026-10-31).
- The organisation policy's `modeCeiling` move (#2957 T035):
  `Go/internal/controlplane/policy.go` `migrateModeCeiling`. It reads a stored
  organisation policy's old `modeCeiling` into `permissionMode` once and signs a new
  version, by the same decision as the first-start move above (a limit that went away
  without a word would make the rules looser). Live while the control plane can hold a
  policy written before it; propose its removal with the first-start move
  (added 2026-11-12).
- `Packages/AgentsKit/Sources/AgentsKitCore/Files/Leftovers.swift` and
  `Shared/UI/Voice/KokoroVoice.swift` `link(from:)` (#3747): they delete files that an
  older copy of the app left on the device (TextEdit copies, old voice-model links). A
  clean-up of the device, as `retiredFileKey`; not migration code (added 2026-11-12).
- `Go/internal/controlplane/people.go` `saveForgeLogins` and `peopleList` ("the local
  owner's own record may not exist yet", "before the migration has written the local
  owner", #994): `records.Migrate` runs at every start (`service.go`), so a new control
  plane has no people record until then. The first start of a new store, not a shim for
  an old build; live (added 2026-11-19).
- deadcode needs `GOTOOLCHAIN` set to `go.mod`'s Go (as `Go/scripts/go.sh` sets it) when
  it runs in a clean environment. Without it, the Mac's newer Go runs `go list` for a
  deadcode built with the older one, and the scan fails with "packages contain errors"
  (added 2026-11-19).
- `Packages/AgentsKit/Sources/AgentsKitCore/Model/AppTool.swift` `retiredAgentTools`,
  `retiredWriterTools`, `retiredPublishEvent`, `retiredPins` and `retiredEndOfTurn`
  (read in `isServedByTheApp` and `PermissionRequest.swift`): the names of tools that old
  conversations called, so that they draw as the app's own calls. Live while such a
  conversation can be kept: 90 days (#6706). The newest is #6623 (2026-11-22), so
  propose the removal of each list 90 days after its tools went (added 2026-11-24).
- `Go/internal/agentsd/retention.go` `RetentionKeepForForever` in `setRetention`, and
  `RetentionSettings.KeepFor.forever` in Swift (#6706): an older client or host of another
  version, live in v0.x. `Go/cmd/loops/lock.go` `readLock`'s `methodNotFound` ("a control
  plane from before the lock") is the same: peers of different versions (added 2026-11-24).
- `Go/internal/agentsd/trailerhook.go` `refreshTrailerHooks`: each start also gives every
  worktree the hooks folder's names of now, not only those from before #6529
  (added 2026-11-24).
- `Go/internal/controlplane/records/types.go`, `router.go` and Swift's `Grant.swift` "a
  legacy client's bare lines": the Remote sends bare lines (#3225, #3235); live
  (added 2026-11-24).
- `WireRef.legacy` and the web page's `legacyRef`: they turn a ref to the form that the
  words and addresses are made from (before #4800), for refs of now; live
  (added 2026-11-24).
- `App/Sources/Walk/WalkAX.swift` `legacy`, `SimDeviceLegacyHIDClient` and
  `ssh.FingerprintLegacyMD5`: names of outside APIs (added 2026-11-24).
- `Packages/AgentsKit/Sources/AgentsKitCore/Daemon/DaemonAPI.swift` method names and error
  codes that no Swift client uses yet (for example `agentsSummarise`, `setupScriptChanged`):
  they mirror the OpenRPC documents, and `WireSchemaTests` compares the two. Not dead
  while the wire has the method or code. A missing caller is a parity question
  (added 2026-11-26).
- `DaemonAPI+Meetings.swift` `meetingsSegments` and `meetingsChanged`: the same wire
  mirrors. `WireSchemaTests.capabilitiesAreWhatTheMethodsName()` names them; no app
  caller is expected (added 2026-11-28).
- `Go/cmd/loops/apppair.go` `methodNotFound` ("an Agent Loops from before #6875") and
  `WorkTimeline.swift` `schedule` / `scopes` ("nil … from an older host"): peers of
  different versions, live in v0.x (added 2026-11-28).
- S3-compatible wording in `blobstore.go` and `s3.go`, and
  `MeetingStream.swift` `bestAvailableAudioFormat(compatibleWith:)`: an outside product
  and an Apple API, not old-build shims (added 2026-11-28).
- `Go/internal/controlplane/mesh.go` "copies that hold hosts": the narrow grep matches
  `old host` inside "hold hosts". It is not a compatibility reader (added 2026-11-28).
- `Go/internal/agentsd/sessionrefs.go` (`legacyRefEvidence`, `compatibleRefLabel`,
  `setRefLabels`, `syncRefLabels`), `sessionreflineage.go` `hasLegacyRefCoordinates`,
  `wire.Agent.LegacyRefScope`, `SessionWorkRef.legacyLabel` and the other "legacy label"
  readers of #8005: "legacy" is the session-label API, which agents (`set_session_labels`)
  and clients still call beside typed refs. Live (added 2026-12-01).
- `admissionstarts.go` `compatibilityRow`, `sessionadmission.go` `legacyPendingStart`,
  `sessionadmission/admission.go` legacy admission, `controlplane/setupscript.go`
  `legacyUnknown`, `teamevents.go` ("older hosts … without calling claimRun") and
  `usersettings/auto.go` (a legacy client's write): peers of another version, live in
  v0.x (added 2026-12-01).
- `DaemonAPI.swift` `agentsSetRefs`: a mirror of `agents/setRefs`, as the other wire
  mirrors (added 2026-12-01).
- First-start cleanups `removeOldSignInFiles` (#7774), `retiredReadyMade` and
  `sweepOldCheckSuggestions` (#7876) and `takeNewName` (#7953): each has a caller; whether
  to keep them is D6, for Alex. Not dead (added 2026-12-01).
- `hostsetup/reportqueue.go` (an entry with no time), `artifacts/integrity.go`
  `legacyDigest`, `browser.go` `endLeftover`'s retired profile and `lineageplanning.go`'s
  legacy planning path: readers of older records, in D5 (#6023). Not dead
  (added 2026-12-01).

Added 2026-12-03:

- `AppModel.swift`, `RemoteModel+Machines.swift` and
  `Web/src/model/store/hostLifecycle.ts` offline machine lookups: all three
  use `machines/lastHeard` when the control plane does not offer the new
  bulk method. The capability check can select either path.
- `Go/internal/agentsd/admissionplaces.go` `admissionSnapshot` and
  `projectPlaces`: `helpers.go` uses helper limits until project admission
  governs the folder. This includes new projects that have not enabled it.
  `legacyPendingStart` filters placeholder records from the current count.
- `Shared/UI/Work/WorkAutopilotView.swift` `WorkAutopilotHeld.withLog` and
  `Web/src/views/WorkNext.tsx` `withLog`: retain Autopilot status when a
  daemon cannot serve the separate activity log. Both have page callers.
- `Go/internal/controlplane/capabilities.go` `updateTo`: called from the
  machines list to set the update target when the host runs an older build.
- `Go/internal/agentsd/workflowfile.go` `workflowFileReads`:
  `workflowstatusreads_test.go` reads the counter to check the bound on
  file reads. The counter records live reads in `readWorkflowFile`.

Added 2026-12-05:

- `Go/internal/agentsd/leadmigrate.go` `legacyLeadTarget`, `legacyLeadOf`,
  `legacyLeads`, `importLegacyLeads`, `importLegacyLead`, `fencedLeadStart`
  (#8108/#7946): reads lead records from the daemon's older file layout and
  writes them to the settings record on the next start. Current records do not
  carry the fields it moves. Live migration, the D6 class.
- `Host/Sources/HostSettings.swift` `legacyFile`, `read(_:aside:legacy:)` and
  `load(_:legacy:)`: reads the old `host.json` when the current file is absent
  and moves it aside after a successful write. Live while a host can hold the
  old location.
- Deprecation and bypass wording is product copy, not a compatibility reader:
  `Go/cmd/loops/main.go:136`, `MachinePage.tsx:179`, `WorkDocsSection.swift:105`,
  `WorkNext.swift:345-346`, `WorkAutopilotView.swift:40`, `leadTargets.ts:109`,
  `epicPlan.ts:19` and `WorkLaneBoard.tsx:56`.

Added 2026-12-08:

- `Go/internal/agentsd/autopilotroom.go` `autopilotRoomOf` still supplies
  `MostWorking` to current Swift and web Work Next readers.
  `Go/internal/agentsd/folders.go` `helperLimitsProblem` and
  `setHelperLimits` still apply the total from the folder RPC.
- `DaemonAPI.FolderSummary.sessionLimit` and
  `Web/src/model/projectSettings.ts` `sessionLimit` keep the total
  unavailable when a connected host supplies a cap marker without
  the effective number. Current settings pages call both.
- `Go/internal/connections/store.go` `Keychain.Put` and
  `Keychain.read` still use the single-item format for values that fit
  and the split format for larger values.
- `Go/internal/leadtargets/request.go` `MaxMigrationBatch` bounds
  the live lead import and enrollment on both sides of the ledger
  request. The December 5 lead-migration entry still applies.
- `App/Sources/Folders/FolderWindow.swift`
  `AgentsAppDelegate.applicationShouldHandleReopen` is an AppKit
  delegate callback. `AgentsApp` installs the delegate.
- `Packages/AgentsKit/Sources/AgentsKitCore/Model/Reports.swift`
  `ReportPolicy.outputBaselines` and `ChargeWork.adjustment` are
  Codable fields with entries in the reports wire schema.
- `Shared/UI/Paper.swift` `Paper.Space.xxl`, `xxxl`,
  `sidebarWidthMin` and `sidebarWidthMax` are named in
  `design/tokens.json` for the design-token contract. The rail
  tokens went in #10528.
- `Go/internal/controlplane/fanall.go` `forge/boardsAll` ("took no params
  before #8954"). The current Mac sends `Empty` and the web sends `{}`. Both
  decode as no project. The path is live (added 2026-12-10).
- `DaemonAPI.swift` `ShellAttach.ordered` and `ShellAttach.program` ("An older
  host leaves it out"). These are optional fields for a host on another
  version. They are live in v0.x (added 2026-12-10).
- `git log -S olderHost` also matches `folderHost`. Use
  `-G '[^f]olderHost'` when tracing the AgentsKit `olderHost` words
  (added 2026-12-10).

Added 2026-12-15 (`2026-12-15.md`).

### The reverse scan (Swift declarations whose last caller went in the range)

- Protocol requirements, reached by the framework through conformance and never by name:
  `makeBody` (SwiftUI's `ViewModifier`), `makeNSView` and `updateNSView`
  (`NSViewRepresentable`), and in `Packages/AgentsKit/Sources/ControlDial` `InboundIn`,
  `OutboundOut`, `channelActive`, `channelRead` and `errorCaught` (SwiftNIO's
  `ChannelInboundHandler`). A grep cannot see their caller; the framework calls them
  (added 2026-12-15).
- Test hooks, read only by the test target: `BoundedLines.bytesWaiting`
  (`BackpressureTests`), `HelperLimit.effectiveQueued` (`HelperLimitTests`),
  `AgentsModel.eventsLoaded` and `moreEventsAnywhere` (`EventsPageModelTests`),
  `ControlCodeUse.holdsUnsaved` (`ControlEndpointTests`), `WorkOutcome.isTooLong`
  (`WorkOutcomeTests`) and `SidebarFolds.openArchivedFolds` (`SidebarModelTests`). They are
  reached, so not dead; a product reader that went away is a parity question
  (added 2026-12-15).
- `Packages/AgentsKit/Sources/ControlDial` (`ControlDial`, `WebSocketLines`, `Unproven`): a
  package target that `Packages/AgentsKit/Package.swift:26` keeps "for the tests", and the
  tests import it. Not dead (added 2026-12-15).

### Compatibility search

- `Go/internal/artifacts/integrity.go` `legacyDigest`: makes the digest chain of the
  versions a record kept before `ChainStart` signed the chain, so a record an older build
  wrote still checks. Live while such a record exists (added 2026-12-15).
- `Go/internal/agentsd/admissionplaces.go` `legacyPendingStart` and
  `admissionstarts.go:355` `compatibilityRow`: a start kept before project admission
  decides; a client on `agents/list` still reads it. Live with such a start
  (added 2026-12-15).
- `Go/internal/agentsd/leadmigrate.go` `importLegacyLeads` / `legacyLeadTarget`,
  `sessionrefs.go:157` `legacyRefEvidence`, `LegacyLabel`, and
  `Shared/UI/Work/WorkPlanSection.swift:511` `loadLegacyLineage`: leads, lineage edges and
  labels an older build wrote, brought in or drawn once. Live while a machine can still
  have them (added 2026-12-15).
- `Go/internal/controlplane/setupscript.go:319` `legacyUnknown`, `reports_budgets.go:183`
  `withOldOrgBudget`, `usersettings/auto.go:10` `editAutoPart`, the web's
  `console.ts:149`, `forgeNextOrder.ts:55` (`legacy` choices), `epicPlan.ts:19` and
  `projectSettings.ts:69`, and `App/Sources/Folders/ProjectArtifacts.swift:255`: a client
  or host of another version, live in v0.x; the narrower statements are in the D5 class of
  #6023 (added 2026-12-15).
- `Host/Sources/HostSettings.swift:52` `legacyFile`: reads the old shared `host.json` at a
  host's first start, which is a move, not migration code (added 2026-12-15).
- `Go/internal/agentsd/legacysignin.go` `removeOldSignInFiles`, `readymade.go`
  `retireReadyMadeSkill`, `retention.go` `sweepOldCheckSuggestions`,
  `CommandLineTool.swift` `upgradeLegacyInstall` and `FolderWindow.swift:1252`'s call: they
  delete or replace files an older copy left on a machine, as `Leftovers.swift` does. Live
  clean-ups (added 2026-12-15).
- `App/Sources/Commands/AgentsCommands.swift:365` "Find session keeps ⌥⌘F for one release":
  a shortcut kept for one release by decision, not dead code. Remove it in the release
  after the one that carries it (added 2026-12-15).

- `Go/internal/agentsd/autopilotlogstore.go` `carryOver` runs from
  `openAutopilotLog` through `sweep`. It moves records from the single
  activity log into per-folder files and can retry after an interrupted
  move. Keep it while a host can still have the single-file log.
- `Go/internal/agentsd/leadmigrate.go` `legacyLeadLabel`, `isLegacyLeadLabel`,
  `leadStartTarget`, and the label in `autopilotlead.go` and `leadtargets.go`: the `lead`
  label that named a lead before the Lead persona did (#9857). An older client still tells
  a lead by it, and #9848 removes it. Live in v0.x (added 2026-12-19).
- `Go/internal/leadtargets/request.go` `applyMigration`: the move of old leads and
  Autopilot into the ledger (#8108). It is an operation that hosts call, not a
  reader of an old file format (added 2026-12-19).
- `Web/src/model/store/sessionSearch.ts` "Older hosts treat label: as a filter" and
  `Web/src/model/labels.ts` "legacy label policy": a host of another version, and the
  label limits that start requests still have. Live in v0.x (added 2026-12-19).
- `Go/internal/controlplane/machinesetup.go` `InstallFirst` and `readable` ("a record from
  before it"): a field with no value in an older set-up record. It is not a
  reader that only an old build needs (added 2026-12-19).
- Coder's "compatibility option" (`App/Sources/Control/CoderConnect.swift`,
  `Go/internal/coderconnect/discover.go`), Coder's `Deprecated` templates
  (`coderconnect/workspaces.go`), and `incompatible` and `retired` images
  (`controlplane/machineimages.go`, `providers/images.go`): these are words from outside
  APIs and the product, not code for old builds (added 2026-12-19).
- `Packages/AgentsKit/Sources/AgentsKitCore/Control/KeptWire.swift` (the `machines/keep`
  method words, `KeptRequest`, `KeepRequest`, `KeptList`, `MachineStatus`, `KeptDelivered`)
  and `Control/MachineLastHeard.swift` (`MachineLastHeard`, `MachineLastHeardAll`,
  `hostsLastHeard*`): wire types that the Mac, the Remote and the web method catalogue
  (`DaemonAPI+Web.swift`) still use. #10524 removed the Swift control plane around them,
  and kept them (added 2026-12-25).

Added 2026-12-25 (#10527, the Mac batch of the housekeeping Swift audit):

- `App/Sources/Hosts/BringBackSheet.swift` (`BringBackSheet`, `BringingBackRow`,
  `View.bringBackSheet`, `AppModel.bringBackSources`), `WindowRequests.bringBackFromHost` and
  `MachinePickerWords.bringBackMenu`: no opener since #10240, but this is a lost feature, not
  dead code. Kept until #10545 restores or deletes Bring Back.
- `App/Sources/PageBackForward.swift` (`View.pageBackForward`, `PageBackForward`) and
  `View.swipeBackForward` in `App/Sources/Chat/SwipeToShowPane.swift`: no caller since
  #10240; a lost feature (mouse and swipe Back and Forward, #5784). Kept until #10546.
- `App/Sources/WindowToast.swift`: no caller since #10240; #10523 restores it.
- `AppModel.permissionsForSelection` and `elicitationForSelection` (#9915) were removed:
  the Needs you count reads `work.permissions` and `work.elicitations` itself
  (`needsYouAsks` in `App/Sources/Folders/MainWindowNeedsYouPage.swift`).

Added 2026-12-25 (#10529, Remote orphans):

- `RemoteFolderState` (`Remote/Sources/Sidebar/RemoteFolderScene.swift`) and `RemoteModel.phoneFolder`: `OpenFolderButton`,
  their last menu entry, went in #10529, but the scene is restored by iPadOS and
  `TakeOverView` still reads `phoneFolder`. Live; check before you remove them.

Added 2026-12-25 (#10528, Shared/UI orphans).

- `Shared/UI/Paper.swift` `Paper.forgeWaitingWash` has no Swift reader, but its token
  `--forge-waiting-wash` is live on the web (`Web/src/styles/work-item.css`). Keep it.
- Kept for the other lanes of the 2026-12-25 audit, not proven dead by #10528:
  `Maturity.swift` `EarlyFeatures` (AgentsKitCore batch; MaturityTests still read it),
  `AppModel+Achievements.swift` `achievementCard`, `dismissAchievement` and
  `restoreAchievement` (Mac batch), and the words only the removed Work views read
  (`WorkWords.onHoldWords`, `onHoldHelp`, `WorkLook.fromDevice`), which
  the core-words batch checks.

Added 2026-12-25 (#10526, AgentsKitCore types that only tests use; `MachineBulkActions` and
`EarlyFeatures` went with it once #10527 and #10528 removed their callers):

- `Packages/AgentsKit/Sources/AgentsKitCore/Model/EventCatalogue.swift` `EventList`: only
  `EventCatalogueTests` names it, but those tests read the Go hosts' sources through it to
  hold the Swift catalogue and the Go list in step. Uncertain, so kept until a run shows
  the Go list is checked some other way.
- `Packages/AgentsKit/Sources/AgentsKitCore/Model/Maturity.swift` `EarlyFeature` and
  `MaturityClient`: no Swift reader since `EarlyFeatures` went (once #10528 removed
  `MaturityBadge`), but `Go/cmd/wiregen` writes `EarlyFeature.all` into
  `Maturity.generated.swift`. Generated code; keep them while wiregen makes it.
- `WorkWords.onHoldWords` and `WorkLook.fromDevice` (named by #10528): live, read by
  `Shared/UI/Work/WorkItemRow.swift` and `WorkLook.FooterState`. `WorkWords.onHoldHelp` was
  removed.
