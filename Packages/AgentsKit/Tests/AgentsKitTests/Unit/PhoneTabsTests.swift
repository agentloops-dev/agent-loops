import Foundation
import Testing
@testable import AgentsKitCore

/// The iPhone's tabs (#9239, gate #9124): four tabs and the search tab, More in the rail's order,
/// one dot on More, and where a pick from outside a tab opens.
struct PhoneTabsTests {
    private let harbor = FolderKey(host: .mac, folder: URL(fileURLWithPath: "/Users/someone/harbor-web"))

    @Test func fourTabsThenSearch() {
        #expect(PhoneTabs.Tab.allCases.map(\.title) == ["Sessions", "Work", "Machines", "More", "Search"])
        #expect(PhoneTabs.first == .sessions)
    }

    @Test func moreListsTheOtherSectionsInTheRailsOrder() {
        #expect(PhoneTabs.moreSections == [.workflows, .artifacts, .connectors, .reports, .status])
        let rail = ProjectWindowTitle.Section.allCases
        let order = PhoneTabs.moreSections.compactMap { rail.firstIndex(of: $0) }
        #expect(order == order.sorted())
        // Each section of the rail is a tab or a row of More, once.
        for section in rail {
            let inMore = PhoneTabs.moreSections.contains(section)
            #expect(inMore == (PhoneTabs.tab(of: section) == .more))
        }
    }

    @Test func moreListsEveryRemoteSection() {
        let shown = PhoneTabs.moreSections(has: PadColumns.remoteHas)
        #expect(shown == [.workflows, .artifacts, .connectors, .reports, .status])
    }

    @Test func aPickOpensInItsTabsStack() {
        #expect(PhoneTabs.open(.work(.issue))?.tab == .work)
        #expect(PhoneTabs.open(.work(.issue))?.path == [.page(.work(.issue))])
        #expect(PhoneTabs.open(.machine(.mac))?.path == [.page(.machine(.mac))])
        // Resources are This Mac's page (#4027).
        #expect(PhoneTabs.open(.resources)?.path == [.page(.machine(.mac))])
        #expect(PhoneTabs.open(.events)?.tab == .more)
        #expect(PhoneTabs.open(.events)?.path == [.section(.status), .page(.events)])
        #expect(PhoneTabs.open(.velocity)?.path == [.section(.reports), .page(.velocity)])
        let flow = SidebarItem.workflow("nightly", in: harbor)
        #expect(PhoneTabs.open(flow)?.path == [.section(.workflows), .page(flow)])
    }

    @Test func aStoredArtifactOpensInMoreAndBesideTheRail() {
        let artifact = SidebarItem.projectArtifact(project: "harbor", ref: "agents:artifact:harbor#tide", name: "Tide")
        #expect(PhoneTabs.open(artifact)?.tab == .more)
        #expect(PhoneTabs.open(artifact)?.path == [.section(.artifacts), .page(artifact)])
        #expect(PadColumns.section(of: artifact) == .artifacts)
    }

    @Test func artifactRequestsCarryTheProject() throws {
        let list = try JSONValue.encoding(DaemonAPI.ArtifactListRequest(topic: "harbor", cursor: "next", project: "harbor"))
        #expect(list["topic"] == "harbor")
        #expect(list["project"] == "harbor")
        #expect(list["cursor"] == "next")
        let ref = "agents:artifact:harbor#tide"
        let detail = try JSONValue.encoding(DaemonAPI.ArtifactReadRequest(ref: ref, content: true, project: "harbor"))
        #expect(detail["project"] == "harbor")
        #expect(detail["ref"] == .string(ref))
        #expect(detail["content"] == .bool(true))
        #expect(detail["projectScoped"] == .bool(true))
    }

    @Test func statusSeparatesProjectPagesFromAppWidePages() {
        #expect(PhoneTabs.projectStatusPages == [.autopilotStatus, .projectConnectorsStatus, .events])
        #expect(PhoneTabs.appStatusPages == [
            .runtimes, .secretsStatus, .accountsStatus, .environmentStatus, .personalConnectorsStatus,
        ])
        for page in PhoneTabs.projectStatusPages + PhoneTabs.appStatusPages {
            #expect(ProjectWindowTitle.section(of: page) == .status)
            #expect(PhoneTabs.open(page)?.path == [.section(.status), .page(page)])
        }
    }

    @Test func theSessionsTabKeepsItsOwnPicks() {
        #expect(PhoneTabs.open(.session(UUID())) == nil)
        #expect(PhoneTabs.open(.folder(harbor)) == nil)
        #expect(PhoneTabs.open(.archivedSessions(harbor)) == nil)
        #expect(PhoneTabs.tab(of: .session(UUID())) == .sessions)
        #expect(PhoneTabs.tab(of: nil) == .sessions)
    }

    @Test func pagesTheRemoteDoesNotHaveOpenNothing() {
        #expect(PhoneTabs.open(.tokens) == nil)
        #expect(PhoneTabs.open(.projectArtifacts(harbor)) == nil)
        #expect(PhoneTabs.open(.folderMCPServers(harbor)) == nil)
    }

    @Test func workOpensEveryPlanForgeAndTeamPage() {
        #expect(PhoneTabs.workRows == [
            .list(.goals), .list(.next), .list(.lanes), .list(.timeline), .list(.autopilot),
            .list(.issue), .list(.pr), .list(.release), .list(.deploy), .messages, .docs,
        ])
        for row in PhoneTabs.workRows {
            #expect(PhoneTabs.open(row.item)?.tab == .work)
            #expect(PhoneTabs.open(row.item)?.path == [.page(row.item)])
            #expect(PadColumns.section(of: row.item) == .work)
        }
    }

    @Test func workCountDeduplicatesCopiesAndMarksPartialReads() {
        let item = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:issue:sample/harbor#1"),
                                       title: "Set up Harbor", state: "open", updatedAt: .now)
        #expect(WorkSectionList.openCount([.init()]) == "0 open")
        #expect(WorkSectionList.openCount([.init(items: [item], cursor: "next", total: 38)]) == "38 open")
        #expect(WorkSectionList.openCount([.init(items: [item]), .init(items: [item])]) == "1 open")
        #expect(WorkSectionList.openCount([.init(items: [item], cursor: "next")]) == "1+ open")
    }

    @Test func moreHasOneDotTheMostSevere() {
        #expect(PhoneTabs.moreDot([nil, nil]) == nil)
        let low = SectionRail.Badge.Dot(tone: .warning, words: "Claude is nearly used up")
        let none = SectionRail.Badge.Dot(tone: .failure, words: "No runtime works")
        #expect(PhoneTabs.moreDot([low]) == low)
        let both = PhoneTabs.moreDot([low, none])
        #expect(both?.tone == .failure)
        #expect(both?.words == "No runtime works; Claude is nearly used up")
        #expect(PhoneTabs.label(of: .more, dot: none) == "More, No runtime works")
        #expect(PhoneTabs.label(of: .work, dot: nil) == "Work")
    }
}
