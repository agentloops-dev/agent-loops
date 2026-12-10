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
        #expect(SectionRail.Section.allCases.map(SectionRail.keyNumber(of:)) == Array(1...8))
        #expect(SectionRail.keyNumber(of: .machines) == 6)
    }

    @Test func controlTabGoesRoundTheSections() {
        #expect(SectionRail.section(from: .sessions, by: 1) == .work)
        #expect(SectionRail.section(from: .status, by: 1) == .sessions)
        #expect(SectionRail.section(from: .sessions, by: -1) == .status)
        #expect(SectionRail.section(from: .machines, by: -1) == .connectors)
    }

    @Test func questionOptionsTakeOptionKeysWithTheRailFromThree() {
        // Without the rail: ⌘1…⌘9 for the first nine, however many.
        #expect(AskOptionKeys.hasKey(index: 0, of: 2, rail: false))
        #expect(AskOptionKeys.hasKey(index: 8, of: 12, rail: false))
        #expect(!AskOptionKeys.hasKey(index: 9, of: 12, rail: false))
        // With it: ⌥1…⌥9 only from 3 options, so ⌥1 types in the prompt otherwise.
        #expect(!AskOptionKeys.hasKey(index: 0, of: 2, rail: true))
        #expect(AskOptionKeys.hasKey(index: 2, of: 3, rail: true))
        #expect(!AskOptionKeys.hasKey(index: 9, of: 12, rail: true))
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

    @Test func workIsPlanForgeAndTeam() {
        #expect(WorkSectionList.Group.allCases == [.plan, .forge, .team])
        #expect(WorkSectionList.rows(.plan)
            == [.list(.goals), .list(.next), .list(.lanes), .list(.timeline), .list(.autopilot)])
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
        #expect(SectionRail.label(of: .status, badge: .dot(.init(tone: .failure, words: "None of 3 runtimes working")))
            == "Status, None of 3 runtimes working")
        #expect(SectionRail.label(of: .work, badge: nil) == "Work")
    }

    @Test func theStatusDotIsRedWhenNoneWorkAndOrangeWhenLow() {
        #expect(SectionRail.statusDot(nil) == nil)
        #expect(SectionRail.statusDot(RuntimeTally(working: 2, total: 2)) == nil)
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
        #expect(groups.map(\.title) == ["api", "web", "User workflows"])
        #expect(groups.map { $0.rows.map(\.workflowID) } == [["nightly"], ["deploy"], ["triage"]])
        #expect(groups.last?.folder == api)
        // One folder: its own are "Folder workflows".
        let one = WorkflowsSectionList.groups([(web, "web")]) { held[$0] ?? [] }
        #expect(one.map(\.title) == ["Folder workflows", "User workflows"])
        // Archived: a row for each folder with some.
        let archived = WorkflowsSectionList.archived([api, web]) { held[$0] ?? [] }
        #expect(archived.map(\.folder) == [api])
        #expect(archived.map(\.count) == [1])
    }

    // MARK: Sessions (#8738)

    @Test func aFolderHeaderNamesItsMachine() {
        #expect(SessionsSectionList.folderTitle(folder: "web", machine: "This Mac") == "web · This Mac")
    }

    @Test func aFoldedGroupSaysWhatItHoldsOnOneLine() {
        #expect(SessionsSectionList.foldedLine(working: 1, unread: 1) == "1 working · 1 unread")
        #expect(SessionsSectionList.foldedLine(working: 2, unread: 0) == "2 working")
        #expect(SessionsSectionList.foldedLine(working: 0, unread: 3) == "3 unread")
        #expect(SessionsSectionList.foldedLine(working: 0, unread: 0) == nil)
    }

    @Test func hideTurnsASmartGroupOffAndLeavesTheAlwaysOnOnes() {
        #expect(SessionsSectionList.hiding(.pinned, off: "") == "pinned")
        #expect(SessionsSectionList.hiding(.pinned, off: "working,unread") == "pinned,working,unread")
        #expect(SessionsSectionList.hiding(.working, off: "working") == "working")
        #expect(SessionsSectionList.hiding(.needsYou, off: "unread") == "unread")
        #expect(SessionsSectionList.hiding(.forReview, off: "") == "")
    }
}
