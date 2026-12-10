import Foundation
import Testing
@testable import AgentsKitCore

/// The rail's Sessions list (#9131): the sessions that need you (#9214), then pinned, then newest
/// created (#9217), no groups.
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

    @Test func pinnedComeFirstThenEveryOtherSessionNewestCreatedFirst() {
        let model = AgentsModel()
        // Started first, but busiest: the start orders the list, not the last activity (#9217).
        let busy = agent(api, .running, "busy", started: 1, active: 50)
        let quiet = agent(web, .finished, "quiet", started: 2, active: 40)
        let done = agent(api, .finished, "done", started: 3, active: 30)
        let pinA = agent(api, .finished, "pin a", started: 4, active: 10)
        let pinB = agent(api, .running, "pin b", started: 5, active: 60)
        let pinWeb = agent(web, .finished, "pin web", started: 6, active: 5)
        let gone = agent(api, .archived, "gone", started: 7, active: 70)
        model.replaceAgents([busy, quiet, done, pinA, pinB, pinWeb, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinB.id, pinA.id]),
                           FolderPins(folder: web, pins: [], sessions: [pinWeb.id])])

        let list = SessionsRailList(keys, in: model)
        // Each folder's pins in their own order, the project's folders in theirs.
        #expect(list.pinned == [.init(folder: keys[0], ids: [pinB.id, pinA.id]), .init(folder: keys[1], ids: [pinWeb.id])])
        // Across folders, no groups, no pinned session twice, never an archived one.
        #expect(list.waiting.isEmpty)
        #expect(list.recent == [done.id, quiet.id, busy.id])
        #expect(list.archived.isEmpty)
        #expect(list.count == 6)
    }

    @Test func aRowDoesNotMoveWhenItsSessionWritesALine() {
        let model = AgentsModel()
        let old = agent(api, .running, "old", started: 1, active: 10)
        let new = agent(web, .finished, "new", started: 2, active: 20)
        model.replaceAgents([old, new])
        #expect(SessionsRailList(keys, in: model).recent == [new.id, old.id])

        // The old session writes a line: its last activity is now the newest, its place the same.
        var wrote = old
        wrote.lastActivityAt = t0.addingTimeInterval(99)
        model.replaceAgents([wrote, new])
        #expect(SessionsRailList(keys, in: model).recent == [new.id, old.id])
    }

    @Test func theSessionsThatNeedYouComeFirstNewestFirstPinnedOrNot() {
        let model = AgentsModel()
        let busy = agent(api, .running, "busy", started: 1, active: 90)
        let askedLong = agent(api, .waitingOnUser, "asked long ago", started: 2, active: 10)
        let askedNow = agent(web, .waitingOnUser, "asked now", started: 3, active: 50)
        let pinnedAsking = agent(api, .waitingOnUser, "pinned asking", started: 4, active: 30)
        let pin = agent(api, .finished, "pin", started: 5, active: 5)
        let gone = agent(api, .archived, "gone", started: 6, active: 99)
        model.replaceAgents([busy, askedLong, askedNow, pinnedAsking, pin, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinnedAsking.id, pin.id])])

        let list = SessionsRailList(keys, in: model)
        // Across folders, newest first; a pinned one that asks is here, not in Pinned.
        #expect(list.waiting == [askedNow.id, pinnedAsking.id, askedLong.id])
        #expect(list.pinned == [.init(folder: FolderKey(host: .mac, folder: api), ids: [pin.id])])
        #expect(list.recent == [busy.id])
        #expect(list.count == 5)

        // A search keeps the order and what matches.
        let searched = SessionsRailList(keys, in: model, query: "asked")
        #expect(searched.waiting == [askedNow.id, askedLong.id])
        #expect(searched.pinned.isEmpty)
        #expect(searched.recent.isEmpty)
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
