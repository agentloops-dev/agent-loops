import Foundation
import Testing
@testable import AgentsKitCore

/// The rail's Sessions list (#9131): pinned first, then newest activity, no groups.
@MainActor
@Suite("The rail's Sessions list")
struct SessionsRailListTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let web = URL(filePath: "/tmp/work/web")
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func agent(_ folder: URL, _ state: AgentState, _ title: String, started: Double,
                       active: Double) -> Agent {
        var made = Agent(runtimeID: "claude", cwd: folder, title: title, state: state,
                         createdAt: t0.addingTimeInterval(started), lastActivityAt: t0.addingTimeInterval(active))
        made.host = .mac
        if state == .finished { made.endedReason = .endTurn }
        return made
    }

    private var keys: [FolderKey] { [FolderKey(host: .mac, folder: api), FolderKey(host: .mac, folder: web)] }

    @Test func pinnedComeFirstThenEveryOtherSessionByLastActivity() {
        let model = AgentsModel()
        // Started first, but busiest: last activity orders the list, not the start.
        let busy = agent(api, .running, "busy", started: 1, active: 50)
        let asking = agent(web, .waitingOnUser, "asking", started: 2, active: 40)
        let done = agent(api, .finished, "done", started: 3, active: 30)
        let pinA = agent(api, .finished, "pin a", started: 4, active: 10)
        let pinB = agent(api, .running, "pin b", started: 5, active: 60)
        let pinWeb = agent(web, .finished, "pin web", started: 6, active: 5)
        let gone = agent(api, .archived, "gone", started: 7, active: 70)
        model.replaceAgents([busy, asking, done, pinA, pinB, pinWeb, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinB.id, pinA.id]),
                           FolderPins(folder: web, pins: [], sessions: [pinWeb.id])])

        let list = SessionsRailList(keys, in: model)
        // Each folder's pins in their own order, the project's folders in theirs.
        #expect(list.pinned == [.init(folder: keys[0], ids: [pinB.id, pinA.id]), .init(folder: keys[1], ids: [pinWeb.id])])
        // Across folders, no groups, no pinned session twice, never an archived one.
        #expect(list.recent == [busy.id, asking.id, done.id])
        #expect(list.archived.isEmpty)
        #expect(list.count == 6)
    }

    @Test func aSearchKeepsWhatMatchesAndAddsTheArchivedMatchesLast() {
        let model = AgentsModel()
        let login = agent(api, .finished, "fix login", started: 1, active: 10)
        let other = agent(api, .finished, "other", started: 2, active: 20)
        let pinned = agent(web, .finished, "login page", started: 3, active: 5)
        let old = agent(api, .archived, "old login", started: 4, active: 1)
        let older = agent(api, .archived, "older login", started: 5, active: 0)
        model.replaceAgents([login, other, pinned, old, older])
        model.replacePins([FolderPins(folder: web, pins: [], sessions: [pinned.id])])

        let list = SessionsRailList(keys, in: model, query: " login ")
        #expect(list.isSearching)
        #expect(list.pinned.flatMap(\.ids) == [pinned.id])
        #expect(list.recent == [login.id])
        #expect(list.archived == [old.id, older.id])

        let none = SessionsRailList(keys, in: model, query: "nothing like it")
        #expect(none.isEmpty)
    }
}
