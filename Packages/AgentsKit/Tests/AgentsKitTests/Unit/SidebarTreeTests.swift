import Foundation
import Testing
@testable import AgentsKitCore

/// Sessions under the session that started them (#835), as the window and the Remote draw
/// them; the web's `treeRows` keeps the same rules.
@MainActor
@Suite("The sidebar's tree")
struct SidebarTreeTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    private func session(_ state: AgentState, _ title: String, at offset: Double, by starter: Agent? = nil,
                         unread: Bool = false) -> Agent {
        var made = Agent(runtimeID: "claude", cwd: api, title: title, state: state,
                         createdAt: t0.addingTimeInterval(offset), lastActivityAt: t0.addingTimeInterval(offset),
                         isUnread: unread)
        if state == .finished { made.endedReason = .endTurn }
        made.startedByAgent = starter?.id
        return made
    }

    /// Each session under the session that started it, at every depth (#3553): a lane's
    /// helper under its lane, not under a later lane; the list's own order holds at the top.
    @Test func eachSessionSitsUnderItsOwnStarter() {
        let lead = session(.finished, "lead", at: 1)
        let lane = session(.finished, "lane", at: 2, by: lead)
        let later = session(.finished, "later", at: 3, by: lead)
        let helper = session(.finished, "helper", at: 4, by: lane)
        let other = session(.finished, "other", at: 5)
        let list = [other, helper, later, lane, lead]
        let nested = SidebarTree.nest(list) { _ in nil }
        #expect(nested.tops.map(\.id) == [other.id, lead.id])
        #expect(nested.children[lead.id]?.map(\.id) == [lane.id, later.id])
        #expect(nested.children[lane.id]?.map(\.id) == [helper.id])

        let rows = SidebarTree.rows(list, starter: { _ in nil }, isOpen: { _ in true })
        #expect(rows.map(\.id) == [other.id, lead.id, lane.id, helper.id, later.id])
        #expect(rows.map(\.depth) == [0, 0, 1, 2, 1])
        #expect(rows.map(\.children) == [0, 2, 1, 0, 0])
    }

    /// Each parent keeps its own fold, and a deep row is drawn no further in than the cap.
    @Test func eachParentFoldsAndTheIndentIsCapped() {
        var chain = [session(.finished, "s0", at: 0)]
        for level in 1...5 { chain.append(session(.finished, "s\(level)", at: Double(level), by: chain[level - 1])) }
        let open = SidebarTree.rows(chain, starter: { _ in nil }, isOpen: { _ in true })
        #expect(open.map(\.indent) == [0, 1, 2, 3, 3, 3])
        let folded = SidebarTree.rows(chain, starter: { _ in nil }, isOpen: { $0 != chain[2].id })  // index-ok: six made above
        #expect(folded.map(\.id) == chain.prefix(3).map(\.id))
        #expect(folded.last?.isUnfolded == false && folded.last?.children == 1)
    }

    /// A lead's fold says "started" only for the rows it started (#7980): a session moved
    /// under it from another starter makes the fold say "under it".
    @Test func aFoldWithAMovedChildDoesNotSayStarted() {
        let director = session(.finished, "director", at: 1)
        let other = session(.finished, "other", at: 2)
        let own = session(.finished, "own", at: 3, by: director)
        var moved = session(.finished, "moved", at: 4, by: other)
        moved.parent = SessionParent(id: director.id, setAt: t0)
        let rows = SidebarTree.rows([director, other, own, moved], starter: { _ in nil },
                                    isOpen: { $0 != director.id }, followsParent: true)
        let fold = rows.first { $0.id == director.id }
        #expect(fold?.children == 2 && fold?.started == 1)
        #expect(fold?.foldLabel == "Show 2 sessions under it")
        #expect(fold?.foldHelp == "Show the 2 sessions under it")

        let started = SidebarTree.rows([director, own], starter: { _ in nil }, isOpen: { _ in true }).first
        #expect(started?.foldLabel == "Hide 1 started session")
        #expect(started?.foldHelp == "Hide the sessions it started")
    }

    /// VoiceOver hears a child's real level (#7980), also past the indent's cap.
    @Test func aDeepChildSaysItsRealLevel() {
        var chain = [session(.finished, "s0", at: 0)]
        for level in 1...5 { chain.append(session(.finished, "s\(level)", at: Double(level), by: chain[level - 1])) }
        let rows = SidebarTree.rows(chain, starter: { _ in nil }, isOpen: { _ in true })
        #expect(rows.map(\.indent) == [0, 1, 2, 3, 3, 3])
        #expect(rows.map { $0.spokenPlace(lead: nil) } == [nil, "level 2", "level 3", "level 4", "level 5", "level 6"])
        // Each child knows the row it sits under (#8091).
        #expect(rows.map(\.parent) == [nil] + chain.dropLast().map(\.id))
    }

    /// VoiceOver names a nested row's lead and its level (#8091): "under Billing page, level 3".
    @Test func aChildSaysItsLeadAndLevel() throws {
        let lead = session(.finished, "Billing page", at: 0)
        let lane = session(.running, "lane", at: 1, by: lead)
        let helper = session(.running, "helper", at: 2, by: lane)
        let rows = SidebarTree.rows([lead, lane, helper], starter: { _ in nil }, isOpen: { _ in true })
        try #require(rows.count == 3)
        #expect(rows[0].spokenPlace(lead: "nobody") == nil)
        #expect(rows[1].spokenPlace(lead: "Billing page") == "under Billing page, level 2")
        #expect(rows[2].parent == lane.id)
        #expect(rows[2].spokenPlace(lead: "lane") == "under lane, level 3")
        #expect(SessionParents.accessibilityPlace(lead: "Billing page", level: 3) == "under Billing page, level 3")
    }

    /// A tree in each list (#587): a child stands on its own where its parent is not
    /// listed, and is found under a listed grandparent through a starter listed elsewhere.
    @Test func aChildWithoutItsParentInTheListStandsAlone() {
        let lead = session(.finished, "lead", at: 1)
        let lane = session(.running, "lane", at: 2, by: lead)
        let helper = session(.finished, "helper", at: 3, by: lane)
        let alone = SidebarTree.nest([helper]) { _ in nil }
        #expect(alone.tops.map(\.id) == [helper.id])
        #expect(alone.children.isEmpty)
        let starters = [lane.id: lead.id]
        let through = SidebarTree.nest([helper, lead]) { starters[$0] }
        #expect(through.tops.map(\.id) == [lead.id])
        #expect(through.children[lead.id]?.map(\.id) == [helper.id])
    }

    /// A child a session starts on another machine sits under that session when both are
    /// in the same list (#8965): the project group lists every machine's sessions, and the
    /// child names its starter and has no parent. The Mac follows a parent when one is set,
    /// so a parent with no id would leave the child at the top. The Remote and the web nest
    /// by the starter, which is the same place when the parent is absent.
    @Test func aChildStartedOnAnotherMachineSitsUnderItsStarter() {
        let parent = session(.running, "parent", at: 1)
        let child = session(.running, "child", at: 2, by: parent)
        let list = [child, parent]

        let mac = SidebarTree.rows(list, starter: { _ in nil }, isOpen: { _ in true }, followsParent: true)
        #expect(mac.map(\.id) == [parent.id, child.id])
        #expect(mac.map(\.depth) == [0, 1])

        let remoteAndWeb = SidebarTree.rows(list, starter: { _ in nil }, isOpen: { _ in true })
        #expect(remoteAndWeb.map(\.id) == [parent.id, child.id])
        #expect(remoteAndWeb.map(\.depth) == [0, 1])

        var topped = child
        topped.parent = SessionParent(id: nil, setAt: t0)
        let atTop = SidebarTree.rows([topped, parent], starter: { _ in nil }, isOpen: { _ in true }, followsParent: true)
        #expect(atTop.map(\.id) == [topped.id, parent.id])
        #expect(atTop.map(\.depth) == [0, 0])
    }

    /// A chain that loops is followed once and ends.
    @Test func aLoopEnds() {
        var first = session(.finished, "first", at: 1)
        let second = session(.finished, "second", at: 2, by: first)
        first.startedByAgent = second.id
        let rows = SidebarTree.rows([first, second], starter: { _ in nil }, isOpen: { _ in true })
        #expect(rows.count == 2)
    }

    /// Folded by default, the fold kept per row and across launches.
    @Test func aParentStartsFoldedAndKeepsItsFold() throws {
        let defaults = MemoryDefaults()
        let folds = SidebarFolds(defaults: defaults, scope: "")
        let model = AgentsModel()
        let lead = session(.finished, "lead", at: 1)
        let lane = session(.finished, "lane", at: 2, by: lead)
        model.replaceAgents([lead, lane])

        let folded = SidebarTree.rows([lane, lead], in: model, folds: folds)
        try #require(folded.map(\.id) == [lead.id])
        #expect(folded[0].children == 1 && !folded[0].isUnfolded)

        folds.set(session: lead.id, open: true)
        let open = SidebarTree.rows([lane, lead], in: model, folds: SidebarFolds(defaults: defaults, scope: ""))
        #expect(open.map(\.id) == [lead.id, lane.id])
        #expect(open.map(\.isChild) == [false, true])
    }

    /// Only the last opened are kept, so the defaults stay small.
    @Test func openSessionsAreBounded() throws {
        let defaults = MemoryDefaults()
        let folds = SidebarFolds(defaults: defaults, scope: "")
        let ids = (0...SidebarFolds.sessionsKept).map { _ in UUID() }  // index-ok: one more than is kept, never none
        for id in ids { folds.set(session: id, open: true) }
        #expect(folds.openSessions.count == SidebarFolds.sessionsKept)
        #expect(!folds.isOpen(session: ids[0]))
        #expect(folds.isOpen(session: ids.last!))
    }

    /// A folded parent's mark is the most urgent of its own and its live descendants',
    /// the parent's on a tie, and none from an archived one.
    @Test func aFoldedParentShowsTheMostUrgentMark() {
        let model = AgentsModel()
        let lead = session(.finished, "lead", at: 1)
        let lane = session(.running, "lane", at: 2, by: lead)
        let helper = session(.waitingOnUser, "helper", at: 3, by: lane)
        let gone = session(.archived, "gone", at: 4, by: lead)
        model.replaceAgents([lead, lane, helper, gone])

        #expect(Set(model.liveDescendants(of: lead.id).map(\.id)) == [lane.id, helper.id])
        #expect(SidebarTree.markAgent(of: lead, in: model).id == helper.id)

        model.upsert(session(.finished, "helper", at: 3, by: lane).with(id: helper.id))
        #expect(SidebarTree.markAgent(of: lead, in: model).id == lane.id)

        let idle = session(.finished, "idle", at: 5)
        model.upsert(idle)
        #expect(SidebarTree.markAgent(of: idle, in: model).id == idle.id)
    }

    /// The index follows sessions as they go.
    @Test func descendantsLeaveWhenTheyAreForgotten() {
        let model = AgentsModel()
        let lead = session(.finished, "lead", at: 1)
        let lane = session(.finished, "lane", at: 2, by: lead)
        model.replaceAgents([lead, lane])
        #expect(model.starter(of: lane.id) == lead.id)
        model.forget([lane.id])
        #expect(model.liveDescendants(of: lead.id).isEmpty)
        #expect(model.starter(of: lane.id) == nil)
    }

    /// Whether reading `read` is told of the next change.
    private final class Told: @unchecked Sendable { var told = false }

    private func watch(_ read: @escaping () -> Void) -> Told {
        let told = Told()
        withObservationTracking(read) { told.told = true }
        return told
    }

    /// A session that writes a line, changes its title or its state leaves its fold's rows
    /// as they were, and a fold that reads members is not told (#8922): only the row draws
    /// again, in each window that shows the project.
    @Test func aSessionsChangeLeavesItsFoldsRowsAlone() {
        let model = AgentsModel()
        let folds = SidebarFolds(defaults: MemoryDefaults(), scope: "")
        let lead = session(.running, "lead", at: 1)
        let lane = session(.running, "lane", at: 2, by: lead)
        model.replaceAgents([lead, lane])
        let key = FolderKey(folder: api)
        func rows() -> [SidebarTree.Row] {
            let fold = SidebarFolderFold(key, label: "api", in: model, isOpen: true, readsAgents: false)
            return SidebarTree.rows(fold.members, in: model, folds: folds)
        }
        let before = rows()
        #expect(before.map(\.id) == [lead.id])
        #expect(before.first?.children == 1)

        let told = watch { _ = rows() }
        var busy = lead
        busy.title = "lead, renamed"
        busy.lastActivityAt = t0.addingTimeInterval(60)
        model.upsert(busy)
        var done = lane
        done.state = .finished
        done.endedReason = .endTurn
        model.upsert(done)
        #expect(!told.told)
        #expect(rows() == before)
        #expect(model.agent(lead.id)?.title == "lead, renamed")

        // A new session is a new member: the fold is told, and draws its row.
        let new = session(.running, "new", at: 3)
        model.upsert(new)
        #expect(told.told)
        #expect(rows().map(\.id) == [new.id, lead.id])
    }

    /// A project's window has Pinned and Needs You only (#8922): Needs You lists what it
    /// lists with every group on, and a working session that writes a line does not draw
    /// it again.
    @Test func needsYouInAProjectWindowIsNotToldOfAWorkingLine() {
        let model = AgentsModel()
        let worker = session(.running, "worker", at: 1)
        let asking = session(.waitingOnUser, "asking", at: 2)
        model.replaceAgents([worker, asking])
        let key = FolderKey(folder: api)
        let on: Set<SidebarSmartRow> = [.pinned, .needsYou]
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: [key], on: on).map(\.id) == [asking.id])
        #expect(SidebarSmartRow.needsYou.count(in: model, folders: [key], on: on)
            == SidebarSmartRow.needsYou.count(in: model, folders: [key]))

        let told = watch {
            _ = SidebarSmartRow.needsYou.isShown(in: model, folders: [key], on: on)
            _ = SidebarSmartRow.needsYou.agents(in: model, folders: [key], on: on)
        }
        var busy = worker
        busy.lastActivityAt = t0.addingTimeInterval(60)
        busy.title = "worker, renamed"
        model.upsert(busy)
        #expect(!told.told)

        // One that comes to need the person is told.
        var waits = busy
        waits.state = .waitingOnUser
        model.upsert(waits)
        #expect(told.told)
        #expect(SidebarSmartRow.needsYou.agents(in: model, folders: [key], on: on).map(\.id) == [asking.id, worker.id])
    }
}

private extension Agent {
    func with(id: UUID) -> Agent {
        var copy = self
        copy.id = id
        return copy
    }
}
