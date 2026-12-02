import Foundation
import Testing
@testable import AgentsKitCore

/// Work ▸ Next (#8211): the same words as `Web/src/model/workNext.ts`.
@Suite("Work ▸ Next")
struct WorkNextTests {
    private let projects = [
        WorkList.Project(id: "alexec/agents", name: "Agents", folders: ["mac|/Users/a/Agents", "box|/home/a/Agents"]),
        WorkList.Project(id: "folder:mac|/Users/a/Notes", name: "Notes", folders: ["mac|/Users/a/Notes"]),
    ]

    private func row(_ number: Int, _ place: Int, onHold: Bool = false, reasons: [String] = ["priority high"],
                     title: String = "", labels: [DaemonAPI.ForgeLabel] = []) -> DaemonAPI.ForgeNextRow {
        var item = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:issue:alexec/agents#\(number)"),
                                       title: title.isEmpty ? "Item \(number)" : title, state: "open", labels: labels,
                                       updatedAt: .distantPast)
        item.onHold = onHold
        return .init(item: item, place: place, reasons: reasons, onHold: onHold)
    }

    @Test func theAddressSaysTheProjectTheEpicAndTheLevel() {
        #expect(WorkNext.choice(nil) == WorkNext.Choice())
        #expect(WorkNext.choice("") == WorkNext.Choice())
        let choice = WorkNext.Choice(project: "alexec/agents", epic: "github:issue:alexec/agents#5687", level: .issue)
        #expect(WorkNext.choice(WorkNext.query(choice)) == choice)
        // The epics in order take no epic.
        #expect(WorkNext.query(WorkNext.Choice(project: "", epic: "github:issue:alexec/agents#5687", level: .epic)) == "level=epic")
        #expect(WorkNext.choice("level=epic&epic=x") == WorkNext.Choice(level: .epic))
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

    @Test func onHoldRowsGoUnderTheirOwnHeading() throws {
        let blocked = DaemonAPI.ForgeNextRow(item: row(4, 4).item, place: 4, reasons: ["waits for #3"],
                                             onHold: false, ready: false)
        let next = DaemonAPI.ForgeNext(rows: [row(1, 1), row(2, 2), row(3, 3, onHold: true, reasons: ["on hold", "no priority"]), blocked],
                                       readAt: .distantPast)
        let split = WorkNext.split(next)
        try #require(split.onHold.count == 1)
        #expect(split.ready.map(\.place) == [1, 2])
        #expect(split.onHold.map(\.item.title) == ["Item 3"])
        #expect(split.blocked.map(\.item.title) == ["Item 4"])
        #expect(WorkNext.reasons(split.onHold[0]) == "on hold · no priority")
        let none = WorkNext.split(nil)
        #expect(none.ready.isEmpty)
        #expect(none.onHold.isEmpty)
        #expect(none.blocked.isEmpty)
    }

    @Test func theEpicFilterListsTheEpicsInOrder() {
        let next = DaemonAPI.ForgeNext(rows: [row(5687, 1, title: "Priority")], readAt: .distantPast)
        #expect(WorkNext.epicChoices(next).map(\.value) == ["github:issue:alexec/agents#5687"])
        #expect(WorkNext.epicChoices(next).map(\.words) == ["#5687 Priority"])
    }

    @Test func aRowDropsThePriorityLabelAndOnHold() {
        let item = row(1, 1, onHold: true, labels: [
            .init(name: "priority:high"), .init(name: "bug"), .init(name: "on hold"),
        ]).item
        #expect(WorkNext.rowLabels(item).map(\.name) == ["bug"])
    }

    @Test func anEmptyPageAndAnOlderMachineSayWhy() {
        #expect(WorkNext.emptyTitle(.init()) == "Nothing is ready")
        #expect(WorkNext.emptyTitle(.init(epic: "x")) == "Nothing in this epic is ready")
        #expect(WorkNext.emptyTitle(.init(level: .epic)) == "No open epics")
        #expect(WorkNext.problem("Method not found: forge/next").contains("older"))
        #expect(WorkNext.problem("GitHub refused the token") == "GitHub refused the token")
    }

    @Test func autopilotTheStripTheCellAndTheItemThatStartsNext() throws {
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

        let rows = [row(1, 1), row(2, 2), row(3, 3), row(9, 4), row(4, 0, onHold: true)]
        try #require(rows.count == 5)
        let waiting = [
            DaemonAPI.AutopilotRow(ref: "#1", kind: .lane, state: .started, since: now),
            DaemonAPI.AutopilotRow(ref: "#2", kind: .lane, state: .waiting, reason: "limit open-prs", since: now),
            paused,
        ]
        let st = status(.on, waiting)
        #expect(WorkNext.startsNext(st, rows.filter { !$0.onHold }) == "github:issue:alexec/agents#3")
        #expect(WorkNext.cell(st, rows[0], starts: false) == .init(words: "Started"))
        #expect(WorkNext.cell(st, rows[1], starts: false) == .init(words: "limit open-prs"))
        #expect(WorkNext.cell(st, rows[2], starts: true) == .init(words: "Starts next"))
        #expect(WorkNext.cell(st, rows[3], starts: false) == .init(words: "paused: main red", resume: "#9"))
        #expect(WorkNext.cell(st, rows[4], starts: false) == .init(words: "on hold"))
        #expect(WorkNext.cell(status(.off), rows[0], starts: true) == nil)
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
}
