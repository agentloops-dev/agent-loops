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

    @Test func theRailIsFiveTabsInOrder() {
        #expect(SectionRail.Section.allCases.map(\.rawValue) == ["Sessions", "Work", "Machines", "Reports", "Status"])
        #expect(SectionRail.position(of: .machines) == "tab 3 of 5")
        #expect(SectionRail.position(of: .sessions) == "tab 1 of 5")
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
        // A folder's own rows in Sessions keep the rail where it is.
        #expect(SectionRail.home(of: .workflow("w", in: key)) == nil)
        #expect(SectionRail.home(of: .folderMCPServers(key)) == nil)
        #expect(SectionRail.home(of: nil) == nil)
    }

    @Test func theFootSaysTheProjectItsFoldersAndSessions() {
        #expect(SectionRail.foot(project: "shop", folders: 2, sessions: 40) == "shop · 2 folders · 40 sessions")
        #expect(SectionRail.foot(project: "shop", folders: 1, sessions: 1) == "shop · 1 folder · 1 session")
    }

    @Test func workIsPlanForgeAndTeamWithoutTheDashboard() {
        #expect(WorkSectionList.groups(work: true, docs: true) == [.plan, .forge, .team])
        #expect(WorkSectionList.rows(.plan, work: true, docs: true)
            == [.list(.goals), .list(.next), .list(.lanes), .list(.timeline), .list(.autopilot)])
        #expect(WorkSectionList.rows(.forge, work: true, docs: true)
            == [.list(.issue), .list(.pr), .list(.release), .list(.deploy)])
        #expect(WorkSectionList.rows(.team, work: true, docs: true) == [.messages, .docs])
        #expect(!WorkSectionList.rows(.team, work: true, docs: true).map(\.item).contains(.dashboard))
    }

    @Test func pagesAFlagTurnsOffAreNotListed() {
        #expect(WorkSectionList.groups(work: false, docs: false) == [.team])
        #expect(WorkSectionList.rows(.team, work: false, docs: false) == [.messages])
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
}
