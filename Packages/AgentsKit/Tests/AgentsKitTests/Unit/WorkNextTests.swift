import Foundation
import Testing
@testable import AgentsKitCore

/// Work ▸ Next (#8211, #8276): the same words as `Web/src/model/workNext.ts`.
@Suite("Work ▸ Next")
struct WorkNextTests {
    private let projects = [
        WorkList.Project(id: "alexec/agents", name: "Agents", folders: ["mac|/Users/a/Agents", "box|/home/a/Agents"]),
        WorkList.Project(id: "folder:mac|/Users/a/Notes", name: "Notes", folders: ["mac|/Users/a/Notes"]),
    ]

    private func row(_ number: Int, _ place: Int, onHold: Bool = false, reasons: [String] = ["priority high"],
                     title: String = "", labels: [DaemonAPI.ForgeLabel] = [], ready: Bool? = nil,
                     waitsFor: [DaemonAPI.ForgeNextWait]? = nil) -> DaemonAPI.ForgeNextRow {
        var item = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:issue:alexec/agents#\(number)"),
                                       title: title.isEmpty ? "Item \(number)" : title, state: "open", labels: labels,
                                       updatedAt: .distantPast)
        item.onHold = onHold
        return .init(item: item, place: place, reasons: reasons, onHold: onHold, ready: ready, waitsFor: waitsFor)
    }

    @Test func theAddressSaysTheProjectOnly() {
        #expect(WorkNext.choice(nil) == WorkNext.Choice())
        #expect(WorkNext.choice("") == WorkNext.Choice())
        let choice = WorkNext.Choice(project: "alexec/agents")
        #expect(WorkNext.choice(WorkNext.query(choice)) == choice)
        // An older page's epic and level are not read (#8276).
        #expect(WorkNext.choice("level=epic&epic=x") == WorkNext.Choice())
        // A project id keeps a plus, as Work's other remembered filters do.
        let plus = WorkNext.Choice(project: "a+b")
        #expect(WorkNext.query(plus) == "project=a%2Bb")
        #expect(WorkNext.choice(WorkNext.query(plus)) == plus)
    }

    @Test func forgeNextIsAskedOnTheProjectsFoldersTheMachinesOrderFirst() throws {
        try #require(projects.count == 2)
        #expect(WorkNext.folders(projects[0], hosts: [MachineRef(rawValue: "box"), MachineRef(rawValue: "mac")])
            == [WorkNext.Folder(host: MachineRef(rawValue: "box"), path: "/home/a/Agents"),
                WorkNext.Folder(host: MachineRef(rawValue: "mac"), path: "/Users/a/Agents")])
        #expect(WorkNext.folders(projects[0], hosts: [MachineRef(rawValue: "mac")])
            == [WorkNext.Folder(host: MachineRef(rawValue: "mac"), path: "/Users/a/Agents")])
        #expect(WorkNext.folders(nil, hosts: [MachineRef(rawValue: "mac")]).isEmpty)
    }

    @Test func anEpicsRefIsTheNodeForgeNextTakes() {
        #expect(WorkNext.epicNode("github:issue:alexec/agents#5687")
            == DaemonAPI.LineageNode(kind: "issue", ref: "github:issue:alexec/agents#5687"))
        #expect(WorkNext.epicNode("") == nil)
        #expect(WorkNext.number("linear:issue:ENG-4") == "ENG-4")
        #expect(WorkNext.number("plain") == "plain")
    }

    @Test func theReasonsForAPlace() {
        #expect(WorkNext.reasons(row(3, 3, reasons: ["on hold", "no priority"])) == "on hold · no priority")
    }

    @Test func aRowDropsThePriorityLabelAndOnHold() {
        let item = row(1, 1, onHold: true, labels: [
            .init(name: "priority:high"), .init(name: "bug"), .init(name: "on hold"),
        ]).item
        #expect(WorkNext.rowLabels(item).map(\.name) == ["bug"])
    }

    @Test func anEmptyPageAndAnOlderMachineSayWhy() {
        #expect(WorkNext.emptyTitle == "No open epics")
        #expect(WorkNext.problem("Method not found: forge/next").contains("older"))
        #expect(WorkNext.problem("GitHub refused the token") == "GitHub refused the token")
    }

    @Test func autopilotTheStripEachEpicsStateAndTheEpicThatStartsNext() throws {
        let now = Date(timeIntervalSince1970: 1_764_158_400)
        func status(_ mode: DaemonAPI.AutopilotMode, _ rows: [DaemonAPI.AutopilotRow] = [], ran: Date? = nil) -> DaemonAPI.AutopilotStatus {
            .init(mode: mode, lastRunAt: ran, rows: rows)
        }
        #expect(WorkNext.strip(nil, now: now) == nil)
        #expect(WorkNext.strip(status(.off), now: now)?.text.hasPrefix("Autopilot: Off") == true)
        #expect(WorkNext.strip(status(.on, ran: now.addingTimeInterval(-120)), now: now)?.text == "Autopilot: On · last run 2 min ago")
        #expect(WorkNext.strip(status(.high, ran: now.addingTimeInterval(-120)), now: now)?.text
            == "Autopilot: On, high priority only · last run 2 min ago")
        let paused = DaemonAPI.AutopilotRow(ref: "#9", kind: .lead, state: .paused, reason: "paused: main red",
                                            since: now.addingTimeInterval(-72 * 60))
        #expect(WorkNext.strip(status(.on, [paused], ran: now), now: now) == .init(text: "Paused: main red for 1 h", paused: true))
        #expect(WorkNext.statusLines(status(.off), now: now).isEmpty)
        #expect(WorkNext.statusLines(status(.on, [paused], ran: now), now: now) == ["Paused: main red for 1 h"])

        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:alexec/agents#7", title: "Seven", why: "open", workedOn: [])
        let rows = [row(1, 1), row(2, 2), row(3, 3), row(9, 4), row(5, 5, ready: false, waitsFor: [blocker]), row(4, 6, onHold: true)]
        try #require(rows.count == 6)
        let lead = UUID()
        let waiting = [
            DaemonAPI.AutopilotRow(ref: "#1", kind: .lead, state: .started, since: now),
            DaemonAPI.AutopilotRow(ref: "#2", kind: .lead, state: .waiting, reason: "limit open-prs", since: now),
            paused,
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#8", kind: .lead, state: .started, session: lead, since: now),
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#8", kind: .lead, state: .started, session: lead, since: now),
            DaemonAPI.AutopilotRow(ref: "#6", kind: .lane, state: .started, session: lead, since: now),
        ]
        let st = status(.on, waiting)
        // The first epic that is ready and that Autopilot has no row for; a blocked one is never next.
        #expect(WorkNext.startsNext(st, rows) == "github:issue:alexec/agents#3")
        #expect(WorkNext.startsNext(st, [rows[4], rows[2]]) == "github:issue:alexec/agents#3")
        // A started row for an epic in the list is a lead that ended: it waits its turn.
        #expect(WorkNext.state(st, rows[0], starts: false)?.words == "Waits: its turn")
        #expect(WorkNext.state(st, rows[1], starts: false)?.words == "Waits: limit open-prs")
        #expect(WorkNext.state(st, rows[2], starts: true) == .startsNext)
        #expect(WorkNext.state(st, rows[2], starts: true)?.words == "Starts next")
        #expect(WorkNext.state(st, rows[3], starts: false) == .waits("main red", resume: "#9"))
        #expect(WorkNext.state(st, rows[4], starts: false)?.words == "Waits: blocked by #7")
        #expect(WorkNext.state(st, rows[5], starts: false)?.words == "Waits: on hold")
        // Autopilot off: only what the forge says.
        #expect(WorkNext.state(status(.off), rows[2], starts: true) == nil)
        #expect(WorkNext.state(nil, rows[4], starts: false)?.words == "Waits: blocked by #7")
        #expect(WorkNext.blockedWords(row(5, 5, ready: false)) == "blocked")
        // Running: the epics whose lead Autopilot started, that forge/next leaves out; once each; no lane.
        #expect(WorkNext.running(st, rows).map(\.ref) == ["github:issue:alexec/agents#8"])
        #expect(WorkNext.running(st, rows + [row(8, 7)]).isEmpty)
        #expect(WorkNext.State.running(lead: lead).words == "Running")
        // An opened epic's children.
        #expect(WorkNext.childWords(row(10, 1)) == "Ready")
        #expect(WorkNext.childWords(row(10, 1), first: true) == "Ready: next for the lead")
        #expect(WorkNext.firstReady([row(11, 1, ready: false), row(10, 2)]) == "github:issue:alexec/agents#10")
        #expect(WorkNext.childWords(row(11, 2, ready: false, waitsFor: [blocker])) == "Waits: blocked by #7")
        #expect(WorkNext.childWords(row(12, 3, onHold: true)) == "Waits: on hold")
        let queued = (1 ... 4).map {
            DaemonAPI.AutopilotRow(ref: "#\($0)", kind: .lane, state: .waiting, reason: "queued", since: now)
        }
        #expect(WorkNext.statusLines(status(.on, queued), now: now) == ["#1 · queued", "#2 · queued", "#3 · queued", "1 more waiting"])
    }

    @Test func theActivityLineSaysWhatARunDecided() {
        let now = Date(timeIntervalSince1970: 1_764_144_000) // 2025-11-26 12:00 UTC, plus the zone
        func entry(_ kind: DaemonAPI.AutopilotLogKind, ref: String? = nil, role: DaemonAPI.AutopilotRow.Kind? = nil,
                   reason: String = "", place: Int? = nil, machine: String? = nil) -> DaemonAPI.AutopilotLogEntry {
            .init(at: now, kind: kind, reason: reason, run: now, ref: ref, role: role, place: place, machine: machine)
        }
        let lead = entry(.startedLead, ref: "github:issue:alexec/agents#123", role: .lead, reason: "top of forge/next", place: 1)
        #expect(WorkNext.phrase(lead) == "started a lead for epic #123 (top of forge/next)")
        let later = entry(.startedLead, ref: "github:issue:alexec/agents#4", role: .lead, reason: "place 4 in forge/next", place: 4)
        #expect(WorkNext.phrase(later) == "started a lead for epic #4 (place 4 in forge/next)")
        let lane = entry(.startedLane, ref: "github:issue:alexec/agents#789", role: .lane, reason: "top of forge/next", place: 1, machine: "box")
        #expect(WorkNext.phrase(lane) == "started a lane for #789 on box (top of forge/next)")
        #expect(WorkNext.phrase(entry(.skipped, reason: "limit open-prs (7/7)")) == "started nothing: limit open-prs (7/7)")
        #expect(WorkNext.phrase(entry(.paused, ref: "main", role: .lead, reason: "main red")) == "paused main: main red")
        #expect(WorkNext.phrase(entry(.paused, ref: "github:issue:alexec/agents#456", role: .lead, reason: "main red")) == "paused epic #456: main red")
        #expect(WorkNext.phrase(entry(.resumed, ref: "github:issue:alexec/agents#456", role: .lead)) == "resumed epic #456")
        #expect(WorkNext.phrase(entry(.resumed, ref: "github:issue:alexec/agents#456", role: .lead, reason: "main is green"))
            == "resumed epic #456: main is green")
        #expect(WorkNext.latestDecision(entry(.skipped, reason: "capacity near"), lastRun: now.addingTimeInterval(-180), now: now)
            == "Last run 3 min ago: started nothing: capacity near")
        #expect(WorkNext.activity(nil, nil) == nil)
        #expect(WorkNext.activity(.init(mode: .off), .init()) == nil)
        #expect(WorkNext.activity(.init(mode: .on), .init())?.empty == AutopilotWords.never)
        let kept = DaemonAPI.AutopilotLog(entries: [lead])
        #expect(WorkNext.activity(.init(mode: .off), kept)?.entries == [lead])
        #expect(WorkNext.clock(now, now: now).count == 5)
        let yesterday = now.addingTimeInterval(-86_400)
        #expect(WorkNext.clock(yesterday, now: now).contains(":"))
    }

    @Test func nextIsAWorkListAfterTimeline() {
        #expect(WorkList.Kind.allCases.prefix(5) == [.goals, .issue, .lanes, .timeline, .next])
        #expect(WorkList.kind(of: DaemonAPI.LineageNode(kind: "next", ref: "x")) == nil)
        #expect(LocalCopy.WorkGroup.next.kept == 20)
    }

    @Test func theSummaryTheDetailLineAndTheRowLine() {
        let now = Date(timeIntervalSince1970: 1_764_158_400)
        let r = row(812, 3, title: "Calendar import")
        let log = DaemonAPI.AutopilotLog(entries: [.init(at: now.addingTimeInterval(-120), kind: .skipped, reason: "limit running",
                                                         run: now.addingTimeInterval(-120))])
        let on = DaemonAPI.AutopilotStatus(mode: .on, lastRunAt: now.addingTimeInterval(-120), rows: [])
        #expect(WorkNext.summary(on, starts: r, log: log, now: now)
            == .init(head: "Autopilot: On", paused: false, starts: "Starts next: #812 Calendar import",
                     lastRun: "Last run 2 min ago: started nothing: limit running"))
        #expect(WorkNext.summary(.init(mode: .on, rows: []), starts: nil, log: nil, now: now)?.lastRun == "Not run yet")
        #expect(WorkNext.summary(.init(mode: .off, rows: []), starts: nil, log: nil, now: now)
            == .init(head: "Autopilot: Off · nothing starts on its own", paused: false))
        #expect(WorkNext.summary(nil, starts: r, log: log, now: now) == nil)
        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [])
        let blocked = row(701, 2, ready: false, waitsFor: [blocker])
        let rows = [row(790, 1), blocked]
        #expect(WorkNext.stateDetail(WorkNext.state(nil, blocked, starts: false), blocked, in: rows, running: 1) == "Offline sync, row 2")
        #expect(WorkNext.stateDetail(.startsNext, r, in: rows) == "when a place is free")
        #expect(WorkNext.stateDetail(.waits("on hold"), r, in: rows) == nil)
        var withProgress = row(790, 1)
        withProgress.item.progress = .init(done: 3, total: 7)
        #expect(WorkNext.rowLine(withProgress) == "#790 · priority high · 3 of 7 children closed")
    }

    @Test func autopilotActivityFiltersByKindAndByEpic() {
        let at = Date(timeIntervalSince1970: 1_764_158_400)
        func e(_ kind: DaemonAPI.AutopilotLogKind, ref: String? = nil, role: DaemonAPI.AutopilotRow.Kind? = nil,
               reason: String = "", machine: String? = nil) -> DaemonAPI.AutopilotLogEntry {
            .init(at: at, kind: kind, reason: reason, run: at, ref: ref, role: role, machine: machine)
        }
        let epic = "github:issue:alexec/agents#790"
        let entries = [
            e(.skipped, reason: "limit running (5 of 5)"),
            e(.startedLead, ref: epic, role: .lead, reason: "top of forge/next"),
            e(.resumed, ref: epic, role: .lead, reason: "its blocker #702 closed"),
            e(.paused, ref: "main", role: .lead, reason: "main red"),
            e(.startedLane, ref: "github:issue:alexec/agents#8102", role: .lane, reason: "top ready bug", machine: "box"),
            e(.skipped, ref: "github:issue:alexec/agents#733", role: .lead, reason: "on hold"),
        ]
        #expect(WorkNext.filtered(entries, kind: .all, epic: "").count == 6)
        #expect(WorkNext.filtered(entries, kind: .started, epic: "").map(\.kind) == [.startedLead, .startedLane])
        #expect(WorkNext.filtered(entries, kind: .skipped, epic: "").count == 2)
        #expect(WorkNext.filtered(entries, kind: .all, epic: epic).count == 2)
        #expect(WorkNext.activityEpics(entries) == [epic, "github:issue:alexec/agents#733"])
        #expect(entries.map(WorkNext.activityWhat) == ["Started nothing", "Started lead", "Resumed", "Paused", "Started lane", "Skipped"])
        #expect(entries.map(WorkNext.activityItem) == ["", "#790", "#790", "main", "#8102", "#733"])
        #expect(entries.map(WorkNext.activityWhy)
            == ["limit running (5 of 5)", "top of forge/next", "its blocker #702 closed", "main red", "top ready bug · on box", "on hold"])
    }
}
