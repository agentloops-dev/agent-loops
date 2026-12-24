import Foundation
import Testing
@testable import AgentsKitCore

/// Workflows in the new main window (#10015): one row per workflow, Kind is the trigger, State is
/// On or Off, and the person's own are listed once, in no project.
struct MainWindowWorkflowsTests {
    private let harborFolder = FolderKey(folder: URL(filePath: "/Users/someone/harbor"))
    private let lightFolder = FolderKey(host: MachineRef(rawValue: "devbox"), folder: URL(filePath: "/srv/lighthouse"))

    private func flow(_ id: String, in folder: FolderKey, triggers: [WorkflowTrigger] = [], enabled: Bool = true,
                      archived: Bool = false, scope: String = "folder") -> WorkflowSummary {
        WorkflowSummary(workflow: Workflow(workflowID: id, folder: folder.folder, triggers: triggers),
                        scope: scope, isArchived: archived, isEnabled: enabled)
    }

    private var projects: [MainWindowWorkflows.Project] {
        [MainWindowWorkflows.Project(key: .project("p-harbor"), name: "Harbor", folder: harborFolder, workflows: [
            flow("nightly-review", in: harborFolder, triggers: [.event(EventPattern("pr.merged"))]),
            flow("old", in: harborFolder, archived: true),
         ]),
         MainWindowWorkflows.Project(key: .project("p-light"), name: "Lighthouse", folder: lightFolder, workflows: [
            flow("fix-main", in: lightFolder, triggers: [.event(EventPattern("checks.failed")),
                                                         .event(EventPattern("checks.failed")),
                                                         .event(EventPattern("pr.closed"))], enabled: false),
            flow("tidy", in: lightFolder),
         ])]
    }

    @Test func allProjectsListsEveryLiveWorkflowWithItsProject() {
        let rows = MainWindowWorkflows.rows(projects, filter: nil)
        #expect(rows.map(\.name) == ["Fix main", "Nightly review", "Tidy"])
        #expect(rows.map(\.project) == ["Lighthouse", "Harbor", "Lighthouse"])
        #expect(rows.first?.folder == lightFolder)
    }

    @Test func kindIsTheTriggerAndStateIsOnOrOff() {
        let rows = MainWindowWorkflows.rows(projects, filter: nil)
        #expect(rows.map(\.kind) == ["checks.failed, pr.closed", "pr.merged", MainWindowWorkflows.byHand])
        #expect(rows.map(\.state) == [MainWindowWorkflows.off, MainWindowWorkflows.on, MainWindowWorkflows.on])
    }

    @Test func aProjectFilterKeepsThatProjectsWorkflowsAndLeavesYoursOut() {
        let yours = WorkflowsSectionList.Group(title: WorkflowsSectionList.userTitle, folder: harborFolder,
                                               rows: [flow("standup", in: harborFolder, scope: "user")])
        let filtered = MainWindowWorkflows.rows(projects, yours: yours, filter: .project("p-harbor"))
        #expect(filtered.map(\.name) == ["Nightly review"])
        let all = MainWindowWorkflows.rows(projects, yours: yours, filter: nil)
        #expect(all.first { $0.name == "Standup" }?.project == nil)
        #expect(all.first { $0.name == "Standup" }?.state == MainWindowWorkflows.retired)
        #expect(all.count == 4)
    }

    @Test func rowsOfTheSameWorkflowInTwoFoldersAreTwoRows() {
        let rows = MainWindowWorkflows.rows([
            MainWindowWorkflows.Project(key: .project("a"), name: "A", folder: harborFolder,
                                        workflows: [flow("tidy", in: harborFolder)]),
            MainWindowWorkflows.Project(key: .project("b"), name: "B", folder: lightFolder,
                                        workflows: [flow("tidy", in: lightFolder)]),
        ], filter: nil)
        #expect(Set(rows.map(\.id)).count == 2)
        #expect(rows.map(\.project) == ["A", "B"])
    }

    /// The Mail layout's sub-entries (#10401): Failed, Running, Turned off and Yours.
    @Test func subEntriesPickFailedRunningOffAndYours() {
        var failed = flow("broken", in: harborFolder)
        failed.lastOutcome = .refused(.agentUnavailable, at: Date(), repeats: 1)
        var held = flow("held", in: harborFolder)
        held.lastOutcome = .refused(.queued, at: Date(), repeats: 1)
        var running = flow("busy", in: harborFolder)
        running.isRunning = true
        let off = flow("sleeping", in: harborFolder, enabled: false)
        let yours = WorkflowsSectionList.Group(title: WorkflowsSectionList.userTitle, folder: harborFolder,
                                               rows: [flow("standup", in: harborFolder, scope: "user")])
        let rows = MainWindowWorkflows.rows([MainWindowWorkflows.Project(
            key: .project("p"), name: "P", folder: harborFolder, workflows: [failed, held, running, off])],
            yours: yours, filter: nil)
        func names(_ entry: String) -> [String] { rows.filter { MainWindowWorkflows.matches($0, entry) }.map(\.name) }
        #expect(names("failed") == ["Broken"])
        #expect(names("running") == ["Busy"])
        #expect(names("off") == ["Sleeping"])
        #expect(names("yours") == ["Standup"])
        #expect(names("").count == 5)
    }
}
