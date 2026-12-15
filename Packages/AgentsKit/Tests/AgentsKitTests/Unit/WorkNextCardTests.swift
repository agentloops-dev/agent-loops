import Foundation
import Testing
@testable import AgentsKitCore

/// Work ▸ Next on the approved design (#8763): the Autopilot card, one fix a row, and a link to
/// another project's item.
@Suite("Work ▸ Next card and links")
struct WorkNextCardTests {
    private let now = Date(timeIntervalSince1970: 1_764_158_400)
    private let shop = WorkList.Project(id: "project:shop", name: "shop", folders: ["mac|/Users/a/shop-web", "box|/home/a/shop-api"])
    private let ops = WorkList.Project(id: "project:ops", name: "ops", folders: ["mac|/Users/a/ops"])

    private func row(_ number: Int, title: String = "", reasons: [String] = ["priority high"], ready: Bool? = nil,
                     waitsFor: [DaemonAPI.ForgeNextWait]? = nil, progress: DaemonAPI.ForgeProgress? = nil) -> DaemonAPI.ForgeNextRow {
        var item = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:issue:acme/shop-web#\(number)"),
                                       title: title.isEmpty ? "Item \(number)" : title, state: "open", labels: [],
                                       updatedAt: .distantPast)
        item.progress = progress
        return .init(item: item, place: 1, reasons: reasons, ready: ready, waitsFor: waitsFor)
    }

    private var sources: [(host: MachineRef, sources: [DaemonAPI.ForgeSource])] {
        [(MachineRef(rawValue: "mac"), [
            .init(source: "github:acme/shop-web", forge: "github", kinds: ["issue"], folder: "/Users/a/shop-web"),
            .init(source: "github:acme/ops", forge: "github", kinds: ["issue"], folder: "/Users/a/ops/"),
            .init(source: "github:acme/loose", forge: "github", kinds: ["issue"], folder: "/Users/a/loose"),
        ])]
    }

    @Test func theCardHasFourStates() {
        let ran = now.addingTimeInterval(-300)
        let room = DaemonAPI.AutopilotRoom(working: 3, mostWorking: 4, mostOpenPRs: 7, capacity: .ok, total: 12, mostTotal: 50)
        let on = DaemonAPI.AutopilotStatus(mode: .lowest, lastRunAt: ran, rows: [], room: room)
        let card = WorkNext.card(on, starts: row(840, title: "Saved cards"), log: nil, now: now)
        #expect(card?.kind == .on)
        #expect(card?.head == "Autopilot: On")
        #expect(card?.line == "Last run 5 min ago · starts #840 Saved cards next, when a place is free · 12 of 50 sessions · 38 places available · capacity OK.")
        #expect(card?.action == nil)

        let high = WorkNext.card(.init(mode: .high, rows: []), starts: nil, log: nil, now: now)
        #expect(high?.head == "Autopilot: On, high priority and above")
        #expect(high?.line == "Starts epics at high priority or above. Not run yet.")

        let red = DaemonAPI.AutopilotRow(ref: "main", kind: .lead, state: .paused, reason: "paused: main red",
                                         session: UUID(uuidString: "00000000-0000-0000-0000-000000000001"),
                                         since: now.addingTimeInterval(-2 * 3600))
        let paused = WorkNext.card(.init(mode: .lowest, lastRunAt: ran, rows: [red]), starts: nil, log: nil, now: now)
        #expect(paused?.kind == .paused)
        #expect(paused?.head == "Autopilot: Paused for 2 h")
        #expect(paused?.line == "Main is broken. Autopilot starts nothing until Fix main is done.")
        #expect(paused?.action == .resume(ref: "main"))
        #expect(paused?.link == .openFixMain(UUID(uuidString: "00000000-0000-0000-0000-000000000001")!))

        let off = WorkNext.card(.init(mode: .off, rows: []), starts: nil, log: nil, now: now)
        #expect(off?.kind == .off)
        #expect(off?.line == WorkNext.cardOffLine)
        #expect(off?.action == .turnOn)
        #expect(WorkNext.card(nil, starts: nil, log: nil, now: now) == nil)
        #expect(DaemonAPI.AutopilotMode.allCases.map(WorkNext.cardModeTitle) == [
            "Off", "Minimum priority: urgent", "High and above", "Minimum priority: medium",
            "Minimum priority: none", "Minimum priority: low", "On",
        ])
    }

    /// An epic's own pause (over budget) is on its row, not the card.
    @Test func anEpicsOwnPauseIsNotTheCards() {
        let budget = DaemonAPI.AutopilotRow(ref: "#5", kind: .lead, state: .paused, reason: "paused: over budget", since: now)
        #expect(WorkNext.card(.init(mode: .lowest, rows: [budget]), starts: nil, log: nil, now: now)?.kind == .on)
    }

    @Test func aRowHasAtMostOneFixAndItsDetailLeavesTheNumberToTheTitle() {
        let limit = WorkNext.State.waits("limit running")
        #expect(WorkNext.fixes(limit, row(1), status: nil) == [.showPlaces, .limits])
        #expect(WorkNext.fix(limit, row(1), status: nil) == .showPlaces)
        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:acme/ops#88", title: "Rotate the payment keys", why: "open", workedOn: [])
        let blocked = row(2, ready: false, waitsFor: [blocker])
        let state = WorkNext.state(nil, blocked, starts: false)
        #expect(WorkNext.fix(state, blocked, status: nil) == .goTo(ref: blocker.ref))
        #expect(WorkNext.fix(state, blocked, status: nil, blockerElsewhere: true) == nil)
        #expect(WorkNext.detailLine(row(3, reasons: ["priority high", "L"], progress: .init(done: 7, total: 12)))
            == "priority high · L · 7 of 12 children closed")
    }

    @Test func aBlockerInAnotherProjectIsALinkToItsWindow() throws {
        let ref = "github:issue:acme/ops#88"
        let other = try #require(WorkNext.otherProject(ref, mine: shop, projects: [shop, ops], sources: sources))
        #expect(other == .init(name: "ops", host: MachineRef(rawValue: "mac"), path: "/Users/a/ops/"))
        #expect(other.words(ref) == "ops#88")
        #expect(other.help(ref, title: "Rotate the payment keys").hasPrefix("ops#88 · Rotate the payment keys\nIn the project ops"))
        #expect(WorkNext.elsewhere(.waits("blocked by #88"), other, ref: ref)! == ("Waits: blocker", "ops#88 is open"))
        #expect(WorkNext.elsewhere(.startsNext, other, ref: ref) == nil)
        // This project's own repo, a repo no project reads, and a window with every project: no link.
        #expect(WorkNext.otherProject("github:issue:acme/shop-web#9", mine: shop, projects: [shop, ops], sources: sources) == nil)
        #expect(WorkNext.otherProject("github:issue:acme/loose#1", mine: shop, projects: [shop, ops], sources: sources) == nil)
        #expect(WorkNext.otherProject(ref, mine: nil, projects: [shop, ops], sources: sources) == nil)
        // The ops window's own blocker in ops is its own.
        #expect(WorkNext.otherProject(ref, mine: ops, projects: [shop, ops], sources: sources) == nil)
    }
}
