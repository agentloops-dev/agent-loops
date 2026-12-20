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

    /// Quiet rows (#9968): Pinned and Recent only. A session that needs you, works or is unread
    /// stays in its group, in that group's order, and each session is listed once.
    @Test func quietRowsHaveOnlyPinnedAndRecent() {
        let model = AgentsModel()
        let busy = agent(api, .running, "busy", started: 1, active: 90)
        let askedLong = agent(api, .waitingOnUser, "asked long ago", started: 2, active: 10)
        let askedNow = agent(web, .waitingOnUser, "asked now", started: 3, active: 50)
        let pinnedAsking = agent(api, .waitingOnUser, "pinned asking", started: 4, active: 30)
        var unread = agent(api, .finished, "unread", started: 5, active: 5)
        unread.isUnread = true
        let pinnedBusy = agent(api, .running, "pinned busy", started: 6, active: 60)
        let gone = agent(api, .archived, "gone", started: 7, active: 99)
        model.replaceAgents([busy, askedLong, askedNow, pinnedAsking, unread, pinnedBusy, gone])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinnedBusy.id, pinnedAsking.id])])

        let list = SessionsRailList(keys, in: model, waitsFirst: false)
        #expect(list.waiting.isEmpty)
        #expect(list.waitingRows.isEmpty)
        // The pins in their own order, the one that asks too.
        #expect(list.pinned == [.init(folder: FolderKey(host: .mac, folder: api), ids: [pinnedBusy.id, pinnedAsking.id])])
        // Every other live session by creation, newest first, whatever its state.
        #expect(list.recent == [unread.id, askedNow.id, askedLong.id, busy.id])
        let ids = list.pinned.flatMap(\.ids) + list.recent
        #expect(Set(ids).count == ids.count)
        #expect(list.count == 6)

        // A search keeps the two groups.
        let searched = SessionsRailList(keys, in: model, query: "asked", waitsFirst: false)
        #expect(searched.waiting.isEmpty)
        #expect(searched.pinned.isEmpty)
        #expect(searched.recent == [askedNow.id, askedLong.id])
    }

    @Test func flatListKeepsOnlySessionsInTheProject() {
        let model = AgentsModel()
        let waiting = agent(api, .waitingOnUser, "Ask", started: 1, active: 1)
        let recent = agent(api, .finished, "Recent", started: 2, active: 2)
        let other = agent(web, .waitingOnUser, "Another project", started: 3, active: 3)
        model.replaceAgents([waiting, recent, other])
        model.replacePins([FolderPins(folder: web, pins: [], sessions: [other.id])])

        let list = SessionsRailList([keys[0]], in: model)
        #expect(list.waitingRows.map(\.id) == [waiting.id])
        #expect(list.pinned.isEmpty)
        #expect(list.recentRows.map(\.id) == [recent.id])
        #expect(list.count == 2)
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

        // The folds the search made already (#9327) give the same list; folds for other
        // words are not taken.
        let made = keys.map { SidebarFolderFold($0, label: $0.folder.lastPathComponent, in: model, query: "login", isOpen: true) }
        #expect(SessionsRailList(keys, in: model, query: " login ", made: made) == list)
        let stale = keys.map { SidebarFolderFold($0, label: $0.folder.lastPathComponent, in: model, query: "other", isOpen: true) }
        #expect(SessionsRailList(keys, in: model, query: " login ", made: stale) == list)
        // The model's index finds a held session and makes no cell for one it does not hold.
        #expect(model.held(old.id)?.title == "old login")
        #expect(model.held(UUID()) == nil)
    }

    // MARK: The tree (#9288)

    private func under(_ lead: Agent, _ child: Agent) -> Agent {
        var moved = child
        moved.parent = SessionParent(id: lead.id, setAt: t0)
        return moved
    }

    @Test func aLeadsSessionsAreUnderItFoldedUntilItsFoldIsOpen() {
        let model = AgentsModel()
        let older = agent(api, .finished, "older", started: 1, active: 1)
        let lead = agent(api, .running, "lead", started: 2, active: 2)
        let first = under(lead, agent(api, .running, "first", started: 3, active: 30))
        let second = under(lead, agent(web, .finished, "second", started: 4, active: 4))
        let third = under(lead, agent(api, .running, "third", started: 5, active: 5))
        let newer = agent(web, .finished, "newer", started: 6, active: 6)
        model.replaceAgents([older, lead, first, second, third, newer])

        // Folded: one row for the lead, its three under its fold; the top newest created first.
        let folded = SessionsRailList(keys, in: model)
        #expect(folded.recent == [newer.id, lead.id, older.id])
        #expect(folded.recentRows.map(\.id) == [newer.id, lead.id, older.id])
        let leadRow = folded.recentRows.first { $0.id == lead.id }
        #expect(leadRow?.children == 3 && leadRow?.isUnfolded == false)
        #expect(folded.count == 6)

        // Open: the three indented under it, oldest started first, as the tree draws them.
        let open = SessionsRailList(keys, in: model) { $0 == lead.id }
        #expect(open.recentRows.map(\.id) == [newer.id, lead.id, first.id, second.id, third.id, older.id])
        #expect(open.recentRows.map(\.depth) == [0, 0, 1, 1, 1, 0])
        #expect(open.recentRows.first { $0.id == lead.id }?.isUnfolded == true)
    }

    @Test func aChildThatNeedsYouIsInNeedsYouAndUnderItsLead() {
        let model = AgentsModel()
        let lead = agent(api, .running, "lead", started: 1, active: 1)
        let asking = under(lead, agent(api, .waitingOnUser, "asking", started: 2, active: 20))
        let quiet = under(lead, agent(api, .finished, "quiet", started: 3, active: 3))
        model.replaceAgents([lead, asking, quiet])

        let list = SessionsRailList(keys, in: model) { _ in true }
        #expect(list.waiting == [asking.id])
        // In Needs you alone, with no tree; under its lead too.
        #expect(list.waitingRows == [SidebarTree.Row(id: asking.id, depth: 0, children: 0, isUnfolded: false)])
        #expect(list.recent == [lead.id])
        #expect(list.recentRows.map(\.id) == [lead.id, asking.id, quiet.id])
        #expect(list.count == 3)
    }

    @Test func aLeadThatNeedsYouTakesItsTreeIntoNeedsYou() {
        let model = AgentsModel()
        let lead = agent(api, .waitingOnUser, "lead", started: 1, active: 10)
        let asking = under(lead, agent(api, .waitingOnUser, "asking", started: 2, active: 20))
        let busy = under(lead, agent(api, .running, "busy", started: 3, active: 3))
        model.replaceAgents([lead, asking, busy])

        // The child is under its lead in the band, so it has no second row there.
        let list = SessionsRailList(keys, in: model) { _ in true }
        #expect(list.waiting == [asking.id, lead.id])
        #expect(list.waitingRows.map(\.id) == [lead.id, asking.id, busy.id])
        #expect(list.recent.isEmpty && list.recentRows.isEmpty)
    }

    @Test func aPinnedLeadKeepsItsTreeAndAPinMovesWithIt() {
        let model = AgentsModel()
        let pinA = agent(api, .finished, "pin a", started: 1, active: 1)
        let pinB = agent(api, .finished, "pin b", started: 2, active: 2)
        let child = under(pinA, agent(api, .running, "child", started: 3, active: 3))
        model.replaceAgents([pinA, pinB, child])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinA.id, pinB.id])])

        let list = SessionsRailList(keys, in: model) { _ in true }
        let rows = list.pinnedRows[keys[0]] ?? []
        #expect(rows.map(\.id) == [pinA.id, child.id, pinB.id])
        #expect(list.recent.isEmpty)
        // pin b dragged to the top; the child's row is not a pin and moves with its lead.
        #expect(SessionsRailList.movedPins([pinA.id, pinB.id], rows: rows, from: [2], to: 0) == [pinB.id, pinA.id])
        #expect(SessionsRailList.movedPins([pinA.id, pinB.id], rows: rows, from: [0], to: 3) == [pinB.id, pinA.id])
        #expect(SessionsRailList.movedPins([pinA.id, pinB.id], rows: rows, from: [1], to: 3) == [pinA.id, pinB.id])
    }

    // MARK: Quiet rows always show a lead's sessions (#9980)

    /// No fold: a lead's sessions are under it at every depth, whatever fold was kept before.
    @Test func quietRowsShowEveryLeadsSessionsWhateverTheKeptFold() {
        let model = AgentsModel()
        let lead = agent(api, .running, "lead", started: 1, active: 1)
        let lane = under(lead, agent(api, .running, "lane", started: 2, active: 2))
        let helper = under(lane, agent(api, .running, "helper", started: 3, active: 3))
        let second = under(lead, agent(api, .finished, "second", started: 4, active: 4))
        model.replaceAgents([lead, lane, helper, second])

        // A kept fold says every lead is folded: it is not read.
        let list = SessionsRailList(keys, in: model, waitsFirst: false) { _ in false }
        #expect(list.recentRows.map(\.id) == [lead.id, lane.id, helper.id, second.id])
        #expect(list.recentRows.map(\.depth) == [0, 1, 2, 1])
        #expect(list.recentRows.allSatisfy { $0.children == 0 || $0.isUnfolded })
        #expect(list.count == 4)
    }

    /// A pinned session whose lead is in Recent is in Pinned with its tree, and not under its lead.
    @Test func quietRowsListAPinnedChildOnce() {
        let model = AgentsModel()
        let lead = agent(api, .running, "lead", started: 1, active: 1)
        let pinnedLane = under(lead, agent(api, .running, "pinned lane", started: 2, active: 2))
        let helper = under(pinnedLane, agent(api, .running, "helper", started: 3, active: 3))
        let other = under(lead, agent(api, .finished, "other", started: 4, active: 4))
        let pinnedLead = agent(api, .finished, "pinned lead", started: 5, active: 5)
        let pinnedUnder = under(pinnedLead, agent(api, .finished, "pinned under", started: 6, active: 6))
        model.replaceAgents([lead, pinnedLane, helper, other, pinnedLead, pinnedUnder])
        model.replacePins([FolderPins(folder: api, pins: [], sessions: [pinnedLane.id, pinnedLead.id, pinnedUnder.id])])

        let list = SessionsRailList(keys, in: model, waitsFirst: false)
        let pinnedRows = list.pinnedRows[keys[0]] ?? []
        // A pin under a pinned lead stays under it there.
        #expect(pinnedRows.map(\.id) == [pinnedLane.id, helper.id, pinnedLead.id, pinnedUnder.id])
        #expect(pinnedRows.map(\.depth) == [0, 1, 0, 1])
        #expect(list.recentRows.map(\.id) == [lead.id, other.id])
        let ids = pinnedRows.map(\.id) + list.recentRows.map(\.id)
        #expect(Set(ids).count == ids.count && ids.count == 6)
    }

    /// A search still filters: a lead that matches shows only the sessions under it that match.
    @Test func quietRowsKeepTheSearch() {
        let model = AgentsModel()
        let lead = agent(api, .running, "login lead", started: 1, active: 1)
        let match = under(lead, agent(api, .running, "login lane", started: 2, active: 2))
        let miss = under(lead, agent(api, .running, "other lane", started: 3, active: 3))
        model.replaceAgents([lead, match, miss])

        let list = SessionsRailList(keys, in: model, query: "login", waitsFirst: false)
        #expect(list.recentRows.map(\.id) == [lead.id, match.id])
    }
}
