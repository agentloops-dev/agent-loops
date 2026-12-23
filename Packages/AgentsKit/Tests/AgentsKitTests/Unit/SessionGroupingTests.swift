import Foundation
import Testing
@testable import AgentsKitCore

/// Group by None, Project, Machine or State (#10374).
@MainActor
@Suite("Session grouping")
struct SessionGroupingTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let web = URL(filePath: "/tmp/work/web")
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func agent(_ folder: URL, _ state: AgentState, started: Double, host: MachineRef = .mac,
                       ended: EndedReason? = nil) -> Agent {
        var made = Agent(runtimeID: "claude", cwd: folder, title: "s\(started)", state: state,
                         createdAt: t0.addingTimeInterval(started), lastActivityAt: t0)
        made.host = host
        made.endedReason = ended ?? (state == .finished ? .endTurn : nil)
        return made
    }

    private func rows(_ agents: [Agent]) -> [SidebarTree.Row] {
        agents.map { SidebarTree.Row(id: $0.id, depth: 0, children: 0, isUnfolded: false) }
    }

    private func groups(_ agents: [Agent], by grouping: SessionGrouping) -> [SessionGrouping.Group] {
        let byID = Dictionary(uniqueKeysWithValues: agents.map { ($0.id, $0) })
        return SessionGrouping.groups(rows(agents), by: grouping, agent: { byID[$0] },
                                      project: { $0.cwd == api ? "Beta" : "Alpha" },
                                      machine: { $0.host == .mac ? "This Mac" : "Box" })
    }

    @Test func noneMakesNoGroup() {
        #expect(groups([agent(api, .running, started: 1)], by: .none).isEmpty)
    }

    @Test func stateGroupsAreInTheirOrderAndRowsKeepTheirs() throws {
        let done = agent(api, .finished, started: 1)
        let failed = agent(api, .stopped, started: 2, ended: .processDied)
        let working = agent(api, .running, started: 3)
        let asking = agent(web, .waitingOnUser, started: 4)
        let queued = agent(web, .queued, started: 5)
        let working2 = agent(web, .starting, started: 6)
        let made = groups([done, failed, working, asking, queued, working2], by: .state)
        #expect(made.map(\.title) == ["Needs you", "Working", "Waiting", "Done", "Failed"])
        let busy = try #require(made.dropFirst().first)
        #expect(busy.rows.map(\.id) == [working.id, working2.id])
        #expect(busy.count == 2)
    }

    @Test func projectAndMachineGroupsAreSortedByName() {
        let a = agent(api, .running, started: 1)
        let b = agent(web, .running, started: 2, host: MachineRef(rawValue: "x"))
        #expect(groups([a, b], by: .project).map(\.title) == ["Alpha", "Beta"])
        #expect(groups([a, b], by: .machine).map(\.title) == ["Box", "This Mac"])
    }

    @Test func aTreeStaysWithItsTop() throws {
        let top = agent(api, .running, started: 1)
        let child = agent(web, .finished, started: 2)
        let other = agent(web, .running, started: 3)
        let list = [
            SidebarTree.Row(id: top.id, depth: 0, children: 1, isUnfolded: true),
            SidebarTree.Row(id: child.id, depth: 1, children: 0, isUnfolded: false, parent: top.id),
            SidebarTree.Row(id: other.id, depth: 0, children: 0, isUnfolded: false),
        ]
        let byID = Dictionary(uniqueKeysWithValues: [top, child, other].map { ($0.id, $0) })
        let made = SessionGrouping.groups(list, by: .state, agent: { byID[$0] }, project: { _ in "" }, machine: { _ in "" })
        #expect(made.map(\.title) == ["Working"])
        let only = try #require(made.first)
        #expect(only.rows.map(\.id) == [top.id, child.id, other.id])
    }

    @Test func theChoiceAndFoldsAreKept() {
        let defaults = UserDefaults(suiteName: "grouping-\(UUID())")!
        let store = SessionGroupingStore(defaults: defaults)
        #expect(store.grouping == .none)
        store.grouping = .project
        store.set("Alpha", open: false)
        let again = SessionGroupingStore(defaults: defaults)
        #expect(again.grouping == .project)
        #expect(!again.isOpen("Alpha"))
        again.grouping = .machine
        #expect(again.isOpen("Alpha"))
    }
}
