import Foundation
import Testing
@testable import AgentsKitCore

/// The section rail of a project's window (#8564): the section it keeps, where a pick from
/// outside takes it, and each section's groups.
@Suite("Section rail")
struct SectionRailTests {
    @Test func aWindowKeepsItsSectionAndOpensToSessions() {
        #expect(SectionRail.section(stored: "") == .sessions)
        #expect(SectionRail.section(stored: "Nonsense") == .sessions)
        #expect(SectionRail.section(stored: SectionRail.Section.machines.rawValue) == .machines)
    }

    @Test func theRailIsEightTabsInOrder() {
        #expect(SectionRail.Section.allCases.map(\.rawValue)
            == ["Sessions", "Work", "Workflows", "Artifacts", "Connectors", "Machines", "Reports", "Status"])
        #expect(SectionRail.position(of: .machines) == "tab 6 of 8")
        #expect(SectionRail.position(of: .sessions) == "tab 1 of 8")
    }

    @Test func theSectionKeysAreOneToEightInTheRailsOrder() {
        #expect(SectionRail.Section.allCases.map { SectionRail.keyNumber(of: $0) } == Array(1...8))
        #expect(SectionRail.keyNumber(of: .machines) == 6)
    }

    @Test func controlTabGoesRoundTheSections() {
        #expect(SectionRail.section(from: .sessions, by: 1) == .work)
        #expect(SectionRail.section(from: .status, by: 1) == .sessions)
        #expect(SectionRail.section(from: .sessions, by: -1) == .status)
        #expect(SectionRail.section(from: .machines, by: -1) == .connectors)
    }

    /// The Mac's rail has no Status (#10025): seven tabs, ⌘1–⌘7, a kept Status opens Sessions,
    /// ⌃Tab skips it, and a pick that is Status's moves no section.
    @Test func theMacRailHasNoStatus() {
        let mac = SectionRail.macSections
        #expect(mac.map(\.rawValue) == ["Sessions", "Work", "Workflows", "Artifacts", "Connectors", "Machines", "Reports"])
        #expect(SectionRail.position(of: .reports, in: mac) == "tab 7 of 7")
        #expect(mac.map { SectionRail.keyNumber(of: $0, in: mac) } == Array(1...7))
        #expect(SectionRail.section(stored: "Status", in: mac) == .sessions)
        #expect(SectionRail.section(stored: "Reports", in: mac) == .reports)
        #expect(SectionRail.section(from: .reports, by: 1, in: mac) == .sessions)
        #expect(SectionRail.section(from: .sessions, by: -1, in: mac) == .reports)
        #expect(SectionRail.home(of: .events, in: mac) == nil)
        #expect(SectionRail.home(of: .runtimes, in: mac) == nil)
        #expect(SectionRail.home(of: .velocity, in: mac) == .reports)
    }

    // Each section's + adds its own thing, and says what it adds (#9329).

    @Test func sessionsPlusIsNewSession() {
        #expect(SectionRail.add(in: .sessions) == .session)
        #expect(SectionRail.Add.session.title == "New session")
    }

    @Test func workflowsPlusIsNewWorkflow() {
        #expect(SectionRail.add(in: .workflows) == .workflow)
        #expect(SectionRail.Add.workflow.title == "New Workflow\u{2026}")
    }

    @Test func connectorsPlusIsAddConnectorOnlyWhenThisMacHasTheFile() {
        #expect(SectionRail.add(in: .connectors) == .connector)
        #expect(SectionRail.Add.connector.title == "Add Connector\u{2026}")
        #expect(SectionRail.add(in: .connectors, canAddConnector: false) == nil)
    }

    @Test func machinesPlusIsAddAMachine() {
        #expect(SectionRail.add(in: .machines) == .machine)
        #expect(SectionRail.Add.machine.title == "Add a machine")
    }

    @Test func workArtifactsReportsAndStatusHaveNoPlus() {
        for section in [SectionRail.Section.work, .artifacts, .reports, .status] {
            #expect(SectionRail.add(in: section) == nil)
        }
    }

    @Test func noSectionButSessionsHasNewSession() {
        let others = SectionRail.Section.allCases.filter { $0 != .sessions }
        #expect(!others.contains { SectionRail.add(in: $0) == .session })
    }

    @Test func questionOptionsTakeOptionKeysFromThree() {
        // ⌥1…⌥9 only from 3 options, so ⌥1 types in the prompt otherwise.
        #expect(!AskOptionKeys.hasKey(index: 0, of: 2))
        #expect(AskOptionKeys.hasKey(index: 2, of: 3))
        #expect(AskOptionKeys.hasKey(index: 8, of: 12))
        #expect(!AskOptionKeys.hasKey(index: 9, of: 12))
    }

    @Test func aWindowUnder860IsNarrow() {
        #expect(SectionRail.isNarrow(859))
        #expect(!SectionRail.isNarrow(860))
        // Not measured yet: not narrow, so the list does not hide while the window opens.
        #expect(!SectionRail.isNarrow(0))
    }

    @Test func aPickFromOutsideShowsItsSection() {
        let key = FolderKey(host: .mac, folder: URL(filePath: "/tmp/work/api"))
        #expect(SectionRail.home(of: .session(UUID())) == .sessions)
        #expect(SectionRail.home(of: .folder(key)) == .sessions)
        #expect(SectionRail.home(of: .machine(.mac)) == .machines)
        #expect(SectionRail.home(of: .work(.issue)) == .work)
        #expect(SectionRail.home(of: .velocity) == .reports)
        #expect(SectionRail.home(of: .events) == .status)
        // Workflows, artifacts and connectors have sections of their own (#8909).
        #expect(SectionRail.home(of: .workflow("w", in: key)) == .workflows)
        #expect(SectionRail.home(of: .archivedWorkflows(key)) == .workflows)
        #expect(SectionRail.home(of: .projectArtifacts(key)) == .artifacts)
        #expect(SectionRail.home(of: .folderMCPServers(key)) == .connectors)
        #expect(SectionRail.home(of: nil) == nil)
    }

    @Test func theFootSaysTheProjectItsFoldersAndSessions() {
        #expect(SectionRail.foot(project: "shop", folders: 2, sessions: 40) == "shop · 2 folders · 40 sessions")
        #expect(SectionRail.foot(project: "shop", folders: 1, sessions: 1) == "shop · 1 folder · 1 session")
    }

    /// #9330: the foot counts the folders' own counts, archived left out, so the archived
    /// sessions a search holds do not make it grow.
    @Test func theFootCountsTheFoldersLiveSessions() {
        func folder(_ path: String, _ counts: [AgentGroup: Int]) -> DaemonAPI.FolderSummary {
            DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: path)), name: path, exists: true,
                                    lastActivityAt: Date(timeIntervalSince1970: 0), counts: counts)
        }
        let folders = [folder("/a", [.running: 2, .finished: 30, .archived: 400]),
                       folder("/b", [.needsAttention: 1, .stopped: 7, .archived: 19])]
        #expect(SectionRail.sessionCount(folders) == 40)
        #expect(SectionRail.sessionCount([]) == 0)
    }

    @Test func workIsPlanForgeAndTeam() {
        #expect(WorkSectionList.Group.allCases == [.plan, .forge, .team])
        #expect(WorkSectionList.rows(.plan)
            == [.list(.next)])
        #expect(WorkSectionList.rows(.forge)
            == [.list(.issue), .list(.pr), .list(.release), .list(.deploy)])
        #expect(WorkSectionList.rows(.team) == [.messages, .docs])
    }


    @Test func machinesAreThisProjectsThenTheOthers() {
        let build = MachineRef(rawValue: "build-01")
        let devbox = MachineRef(rawValue: "devbox")
        let split = MachinesSectionList.split([.mac, build, devbox], projectHosts: [.mac, devbox])
        #expect(split.project == [.mac, devbox])
        #expect(split.others == [build])
        #expect(MachinesSectionList.folded(["a", "b"]) == "a, b")
        #expect(MachinesSectionList.folded(["a", "b", "c", "d"]) == "a, b and 2 more")
    }

    /// #10619: the Remote's Machines lists every machine; one with no folder in the shown project,
    /// or no folder at all, is under Other machines, not left out.
    @Test func machinesLeaveNoMachineOut() {
        let bare = MachineRef(rawValue: "bare")
        let devbox = MachineRef(rawValue: "devbox")
        let split = MachinesSectionList.split([.mac, bare, devbox], projectHosts: [devbox])
        #expect(Set(split.project + split.others) == [.mac, bare, devbox])
        #expect(split.others == [.mac, bare])
    }

    // MARK: Badges (#8565)

    @Test func sessionsAndMachinesCountWorkAndReportsHaveNone() {
        let low = SectionRail.Badge.Dot(tone: .warning, words: "Claude: 8% left")
        #expect(SectionRail.badge(of: .sessions, sessions: 2, machines: 1, status: low) == .count(2))
        #expect(SectionRail.badge(of: .machines, sessions: 2, machines: 1, status: low) == .count(1))
        #expect(SectionRail.badge(of: .status, sessions: 2, machines: 1, status: low) == .dot(low))
        #expect(SectionRail.badge(of: .work, sessions: 2, machines: 1, status: low) == nil)
        #expect(SectionRail.badge(of: .reports, sessions: 2, machines: 1, status: low) == nil)
        #expect(SectionRail.badge(of: .connectors, sessions: 2, machines: 1, status: low) == nil)
        // Nothing waits: no badge, not a 0.
        #expect(SectionRail.badge(of: .sessions, sessions: 0, machines: 0, status: nil) == nil)
        #expect(SectionRail.badge(of: .machines, sessions: 0, machines: 0, status: nil) == nil)
        #expect(SectionRail.badge(of: .status, sessions: 0, machines: 0, status: nil) == nil)
    }

    @Test func aRingSays99PlusOver99() {
        #expect(SectionRail.Badge.ring(1) == "1")
        #expect(SectionRail.Badge.ring(99) == "99")
        #expect(SectionRail.Badge.ring(100) == "99+")
    }

    @Test func voiceOverSaysTheNameAndCount() {
        #expect(SectionRail.label(of: .sessions, badge: .count(2)) == "Sessions, 2 need you")
        #expect(SectionRail.label(of: .machines, badge: .count(1)) == "Machines, 1 needs you")
        #expect(SectionRail.label(of: .machines, badge: .count(1), countsAllMachines: true) == "Machines, 1 machine")
        #expect(SectionRail.label(of: .machines, badge: .count(2), countsAllMachines: true) == "Machines, 2 machines")
        #expect(SectionRail.label(of: .status, badge: .dot(.init(tone: .failure, words: "None of 3 runtimes working")))
            == "Status, None of 3 runtimes working")
        #expect(SectionRail.label(of: .work, badge: nil) == "Work")
    }

    @Test func theStatusDotIsRedWhenNoneWorkAndOrangeWhenLow() {
        #expect(SectionRail.statusDot(RuntimeTally(working: 0, total: 3), updateFailed: true) == nil)
        #expect(SectionRail.statusDot(nil) == nil)
        #expect(SectionRail.statusDot(RuntimeTally(working: 2, total: 2)) == nil)
        #expect(SectionRail.statusDot(RuntimeTally(working: 1, total: 2)) == nil)
        #expect(SectionRail.statusDot(RuntimeTally(working: 0, total: 3))
            == .init(tone: .failure, words: "None of 3 runtimes working"))
        let low = RuntimeTally(working: 1, total: 2, low: [.init(runtimeID: "claude", left: 0.08)])
        #expect(SectionRail.statusDot(low)?.tone == .warning)
        #expect(SectionRail.statusDot(low)?.words == low.lowWords)
        // The row says it in words too.
        #expect(RuntimeTally(working: 0, total: 3).rowWords == "None of 3 runtimes working")
        #expect(RuntimeTally(working: 0, total: 0).rowWords == "No runtime installed")
        #expect(low.rowWords == low.lowWords)
    }

    @Test func workflowsAreEachFoldersOwnThenThePersonsOnce() {
        let api = FolderKey(host: .mac, folder: URL(filePath: "/tmp/work/api"))
        let web = FolderKey(host: .mac, folder: URL(filePath: "/tmp/work/web"))
        func flow(_ id: String, _ key: FolderKey, user: Bool = false, archived: Bool = false) -> WorkflowSummary {
            WorkflowSummary(workflow: Workflow(workflowID: id, folder: key.folder), scope: user ? "user" : "folder",
                            isArchived: archived)
        }
        let held: [FolderKey: [WorkflowSummary]] = [
            api: [flow("nightly", api), flow("triage", api, user: true), flow("old", api, archived: true)],
            web: [flow("deploy", web), flow("triage", web, user: true)],
        ]
        let groups = WorkflowsSectionList.groups([(api, "api"), (web, "web")]) { held[$0] ?? [] }
        // Only the project's own (#9218): the person's are on Welcome.
        #expect(groups.map(\.title) == ["api", "web"])
        #expect(groups.map { $0.rows.map(\.workflowID) } == [["nightly"], ["deploy"]])
        // One folder: its own are "Folder workflows".
        let one = WorkflowsSectionList.groups([(web, "web")]) { held[$0] ?? [] }
        #expect(one.map(\.title) == ["Folder workflows"])
        // The person's own, once, in the first folder that lists them.
        let user = WorkflowsSectionList.user([api, web]) { held[$0] ?? [] }
        #expect(user?.title == "Your workflows")
        #expect(user?.rows.map(\.workflowID) == ["triage"])
        #expect(user?.folder == api)
        #expect(WorkflowsSectionList.user([]) { held[$0] ?? [] } == nil)
        // Archived: a row for each folder with some.
        let archived = WorkflowsSectionList.archived([api, web]) { held[$0] ?? [] }
        #expect(archived.map(\.folder) == [api])
        #expect(archived.map(\.count) == [1])
    }

    /// A one-time alarm that archived itself as missed stays among the live workflows, and
    /// under Archived Workflows too (#10034); one the person archived does not.
    @Test func aMissedAlarmStaysListed() {
        let api = FolderKey(host: .mac, folder: URL(filePath: "/tmp/work/api"))
        let missed = WorkflowSummary(workflow: Workflow(workflowID: "alarm", folder: api.folder), isArchived: true,
                                     lastOutcome: .refused(.missedWhileClosed, at: Date(), repeats: 1))
        let put = WorkflowSummary(workflow: Workflow(workflowID: "old", folder: api.folder), isArchived: true)
        let groups = WorkflowsSectionList.groups([(api, "api")]) { _ in [missed, put] }
        #expect(groups.map { $0.rows.map(\.workflowID) } == [["alarm"]])
        #expect(WorkflowsSectionList.archived([api]) { _ in [missed, put] }.map(\.count) == [2])
    }
}
