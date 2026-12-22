import Foundation
import Testing
@testable import AgentsKitCore

/// Work ▸ Autopilot (#8211, #8276, #10154): the same words as `Web/src/model/workNext.ts`.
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

    @Test func anItemsRefIsItsNode() {
        #expect(WorkNext.itemNode("github:issue:alexec/agents#5687")
            == DaemonAPI.LineageNode(kind: "issue", ref: "github:issue:alexec/agents#5687"))
        #expect(WorkNext.itemNode("") == nil)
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
        #expect(WorkNext.emptyTitle == "No ready issues")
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
        #expect(WorkNext.strip(status(.lowest, ran: now.addingTimeInterval(-120)), now: now)?.text == "Autopilot: On, all work · last run 2 min ago")
        #expect(WorkNext.strip(status(.high, ran: now.addingTimeInterval(-120)), now: now)?.text
            == "Autopilot: On, High and above · last run 2 min ago")
        let paused = DaemonAPI.AutopilotRow(ref: "#9", kind: .lead, state: .paused, reason: "paused: main red",
                                            since: now.addingTimeInterval(-72 * 60))
        #expect(WorkNext.strip(status(.lowest, [paused], ran: now), now: now) == .init(text: "Paused: main red for 1 h", paused: true))
        #expect(WorkNext.statusLines(status(.off), now: now).isEmpty)
        #expect(WorkNext.statusLines(status(.lowest, [paused], ran: now), now: now) == ["Paused: main red for 1 h"])

        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:alexec/agents#7", title: "Seven", why: "open", workedOn: [])
        let rows = [row(1, 1), row(2, 2), row(3, 3), row(9, 4), row(5, 5, ready: false, waitsFor: [blocker]), row(4, 6, onHold: true)]
        try #require(rows.count == 6)
        let lane = UUID()
        let waiting = [
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#1", kind: .lane, state: .waiting, reason: "one lane a run", since: now),
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#2", kind: .lane, state: .waiting, reason: "limit open-prs", since: now),
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#3", kind: .lane, state: .waiting, reason: "mode high", since: now),
            paused,
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#8", kind: .lane, state: .started, session: lane, since: now),
            DaemonAPI.AutopilotRow(ref: "github:issue:alexec/agents#8", kind: .lane, state: .started, session: lane, since: now),
            // An older machine's lead row is not drawn (#10154).
            DaemonAPI.AutopilotRow(ref: "#6", kind: .lead, state: .started, session: lane, since: now),
        ]
        let st = status(.lowest, waiting)
        // The first ready issue Autopilot did not pause and that is at or above the minimum; one lane a run is its turn.
        #expect(WorkNext.startsNext(st, rows) == "github:issue:alexec/agents#1")
        #expect(WorkNext.state(st, rows[0], starts: true) == .startsNext)
        #expect(WorkNext.state(st, rows[0], starts: false)?.words == "Waits: its turn")
        #expect(WorkNext.startsNext(st, [rows[4], rows[2], rows[1]]) == "github:issue:alexec/agents#2")
        #expect(WorkNext.startsNext(st, [rows[4], rows[2], rows[3]]) == nil)
        #expect(WorkNext.state(st, rows[1], starts: true)?.words == "Waits: limit open-prs")
        #expect(WorkNext.state(st, rows[2], starts: false)?.words == "Waits: mode high")
        #expect(WorkNext.state(st, rows[3], starts: false) == .waits("main red", resume: "#9"))
        #expect(WorkNext.state(st, rows[4], starts: false)?.words == "Waits: blocked by #7")
        #expect(WorkNext.state(st, rows[5], starts: false)?.words == "Waits: on hold")
        // An issue with no row of Autopilot's yet starts next when it is the first.
        #expect(WorkNext.startsNext(status(.lowest), [rows[4], rows[2]]) == "github:issue:alexec/agents#3")
        // Autopilot off: only what the forge says.
        #expect(WorkNext.state(status(.off), rows[2], starts: true) == nil)
        #expect(WorkNext.state(nil, rows[4], starts: false)?.words == "Waits: blocked by #7")
        #expect(WorkNext.blockedWords(row(5, 5, ready: false)) == "blocked")
        // Running: the issues whose lane Autopilot started, that forge/next leaves out; once each; no lead.
        #expect(WorkNext.running(st, rows).map(\.ref) == ["github:issue:alexec/agents#8"])
        #expect(WorkNext.running(st, rows + [row(8, 7)]).isEmpty)
        #expect(WorkNext.State.running(session: lane).words == "Running")
        let queued = (1 ... 4).map {
            DaemonAPI.AutopilotRow(ref: "#\($0)", kind: .lane, state: .waiting, reason: "queued", since: now)
        }
        #expect(WorkNext.statusLines(status(.lowest, queued), now: now) == ["#1 · queued", "#2 · queued", "#3 · queued", "1 more waiting"])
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
        #expect(WorkNext.activity(.init(mode: .lowest), .init())?.empty == AutopilotWords.never)
        let kept = DaemonAPI.AutopilotLog(entries: [lead])
        #expect(WorkNext.activity(.init(mode: .off), kept)?.entries == [lead])
        #expect(WorkNext.clock(now, now: now).count == 5)
        let yesterday = now.addingTimeInterval(-86_400)
        #expect(WorkNext.clock(yesterday, now: now).contains(":"))
    }

    /// The label filter (#10152, #10154): any one of the labels, whatever its case; empty is every issue.
    @Test func theLabelFilterKeepsAnIssueWithAnyOneOfItsLabels() {
        let rows = [row(1, 1, labels: [.init(name: "bug")]), row(2, 2, labels: [.init(name: "Polish"), .init(name: "ui")]), row(3, 3)]
        #expect(WorkNext.labelled(rows, []).count == 3)
        #expect(WorkNext.labelled(rows, ["polish"]).map(\.place) == [2])
        #expect(WorkNext.labelled(rows, ["BUG", "ui"]).map(\.place) == [1, 2])
        #expect(WorkNext.labelled(rows, ["docs"]).isEmpty)
        #expect(AutopilotWords.labels(from: " bug, Polish ,, bug ,polish") == ["bug", "Polish"])
        #expect(AutopilotWords.labels(from: "  ").isEmpty)
        #expect(AutopilotWords.labels(from: (1 ... 30).map { "l\($0)" }.joined(separator: ",")).count == AutopilotWords.mostLabels)
        #expect(AutopilotWords.labelsWords(["bug", "polish"]) == "bug, polish")
        #expect(AutopilotWords.startsLine(.high, labels: []) == "Starts High and Urgent work")
        #expect(AutopilotWords.startsLine(.high, labels: ["bug"]) == "Starts High and Urgent work with the label bug")
        #expect(AutopilotWords.startsLine(.lowest, labels: ["bug", "polish"]) == "Starts all work with any of the labels bug, polish")
        #expect(AutopilotWords.startsLine(.off, labels: ["bug"]) == "Starts nothing")
    }

    @Test func nextIsAWorkListAfterLanes() {
        #expect(WorkList.Kind.allCases.prefix(2) == [.issue, .next])
        #expect(WorkList.kind(of: DaemonAPI.LineageNode(kind: "next", ref: "x")) == nil)
        #expect(LocalCopy.WorkGroup.next.kept == 20)
    }

    /// #8274: a failed activity read keeps the last log and its own time, with why; an older machine is not a failure.
    @Test func aFailedActivityReadKeepsTheLastLog() {
        let then = Date(timeIntervalSince1970: 1_764_158_400)
        let later = then.addingTimeInterval(60)
        let log = DaemonAPI.AutopilotLog(entries: [.init(at: then, kind: .skipped, reason: "capacity near", run: then)])
        let read = WorkNext.activityLog(.log(log), last: nil, now: then)
        #expect(read == .init(log: log, read: then))
        #expect(WorkNext.activityLog(.failed("bad JSON"), last: read, now: later) == .init(log: log, read: then, problem: "bad JSON"))
        #expect(WorkNext.activityLog(.failed("bad JSON"), last: nil, now: later) == .init(problem: "bad JSON"))
        #expect(WorkNext.activityLog(.missing, last: read, now: later) == .init(missing: true))
        #expect(WorkNext.activityLog(.log(log), last: .init(log: log, read: then, problem: "bad JSON"), now: later) == .init(log: log, read: later))
    }

    @Test func theSummaryTheDetailLineAndTheRowLine() {
        let now = Date(timeIntervalSince1970: 1_764_158_400)
        let r = row(812, 3, title: "Calendar import")
        let log = DaemonAPI.AutopilotLog(entries: [.init(at: now.addingTimeInterval(-120), kind: .skipped, reason: "limit running",
                                                         run: now.addingTimeInterval(-120))])
        let on = DaemonAPI.AutopilotStatus(mode: .lowest, lastRunAt: now.addingTimeInterval(-120), rows: [])
        #expect(WorkNext.summary(on, starts: r, log: log, now: now)
            == .init(head: "Autopilot: On, all work", paused: false, starts: "Starts next: #812 Calendar import",
                     lastRun: "Last run 2 min ago: started nothing: limit running"))
        #expect(WorkNext.summary(.init(mode: .lowest, rows: []), starts: nil, log: nil, now: now)?.lastRun == "Not run yet")
        #expect(WorkNext.summary(.init(mode: .off, rows: []), starts: nil, log: nil, now: now)
            == .init(head: "Autopilot: Off · nothing starts on its own", paused: false, off: true))
        #expect(WorkNext.summary(nil, starts: r, log: log, now: now) == nil)
        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [])
        let blocked = row(701, 2, ready: false, waitsFor: [blocker])
        let rows = [row(790, 1), blocked]
        #expect(WorkNext.stateDetail(WorkNext.state(nil, blocked, starts: false), blocked, in: rows, running: 1) == "Offline sync, row 2")
        #expect(WorkNext.stateDetail(.startsNext, r, in: rows) == "when a place is free")
        #expect(WorkNext.stateDetail(.waits("on hold"), r, in: rows) == nil)
        // Sub-issues are only grouping in the forge (#10151): the line does not count them.
        var withProgress = row(790, 1)
        withProgress.item.progress = .init(done: 3, total: 7)
        #expect(WorkNext.rowLine(withProgress) == "#790 · priority high")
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

    // MARK: The Fix column (#8278)

    @Test func eachReasonOffersItsFix() throws {
        let now = Date(timeIntervalSince1970: 1_764_158_400)
        let fixMain = UUID(), last = UUID()
        let budget = DaemonAPI.AutopilotBudget(spent: 48.1, estimate: 20, spentSeconds: 22_800, estimateSeconds: 10_800)
        let epic = "github:issue:alexec/agents#655"
        let rows = [
            DaemonAPI.AutopilotRow(ref: "#655", kind: .lead, state: .paused,
                                   reason: "over budget: $48.10 spent, 2.4× its estimate of $20.00. Raise the estimate to resume.",
                                   since: now, budget: budget),
            DaemonAPI.AutopilotRow(ref: "#4208", kind: .lead, state: .waiting, reason: "limit running", since: now),
            DaemonAPI.AutopilotRow(ref: "#11", kind: .lead, state: .waiting, reason: "limit open-prs", since: now),
            DaemonAPI.AutopilotRow(ref: "#12", kind: .lead, state: .waiting, reason: "capacity near", since: now),
            DaemonAPI.AutopilotRow(ref: "#13", kind: .lead, state: .waiting, reason: "mode high", since: now),
            DaemonAPI.AutopilotRow(ref: "#14", kind: .lead, state: .paused, reason: "lead keeps stopping", session: last, since: now),
            DaemonAPI.AutopilotRow(ref: "#15", kind: .lead, state: .waiting, reason: "main red", since: now),
            DaemonAPI.AutopilotRow(ref: "main", kind: .lead, state: .paused, reason: "main has been red since 10:42.",
                                   session: fixMain, since: now, url: "https://github.com/o/r/actions/runs/1"),
        ]
        let room = DaemonAPI.AutopilotRoom(working: 5, mostWorking: 5, places: [UUID()], openPRs: 3, mostOpenPRs: 7, capacity: .ok, total: 12, mostTotal: 50)
        let st = DaemonAPI.AutopilotStatus(mode: .lowest, lastRunAt: now, rows: rows, room: room)
        func fixes(_ number: Int, ready: Bool? = nil, onHold: Bool = false, waitsFor: [DaemonAPI.ForgeNextWait]? = nil) -> [WorkNext.Fix] {
            let r = row(number, 1, onHold: onHold, ready: ready, waitsFor: waitsFor)
            return WorkNext.fixes(WorkNext.state(st, r, starts: false), r, status: st)
        }
        // Over budget: short words, the spend in the detail, Raise estimate and no Resume.
        let over = row(655, 1)
        let overState = WorkNext.state(st, over, starts: false)
        #expect(overState == .waits("over budget"))
        #expect(WorkNext.stateDetail(overState, over, in: [over], status: st) == "spent 2.4× its estimate")
        #expect(fixes(655) == [.raiseEstimate(ref: epic)])
        let blocker = DaemonAPI.ForgeNextWait(ref: "github:issue:alexec/agents#790", title: "Offline sync", why: "open", workedOn: [])
        #expect(fixes(701, ready: false, waitsFor: [blocker]) == [.goTo(ref: blocker.ref)])
        #expect(fixes(733, onHold: true) == [.takeOffHold(ref: "github:issue:alexec/agents#733")])
        #expect(fixes(4208) == [.showPlaces, .limits])
        #expect(WorkNext.stateDetail(.waits("limit running"), row(4208, 1), in: [], status: st) == "12 of 50 sessions · 38 places available")
        #expect(fixes(11) == [])
        #expect(WorkNext.stateDetail(.waits("limit open-prs"), row(11, 1), in: [], status: st) == nil)
        #expect(fixes(12) == [.machineUse])
        #expect(fixes(13) == [.turnOn])
        #expect(fixes(14) == [.resume(ref: "#14"), .lastLead(last)])
        #expect(fixes(15) == [.openFixMain(fixMain)])
        // Main red with no Fix main session: its failed run.
        var noSession = st
        let main = try #require(noSession.rows.firstIndex { $0.ref == "main" })
        noSession.rows[main].session = nil
        let r15 = row(15, 1)
        #expect(WorkNext.fixes(WorkNext.state(noSession, r15, starts: false), r15, status: noSession)
            == [.openRun(URL(string: "https://github.com/o/r/actions/runs/1")!)])
        // Its turn has no fix.
        #expect(fixes(3).isEmpty)
        #expect(WorkNext.Fix.goTo(ref: blocker.ref).title == "Go to #790")
        #expect(WorkNext.fixFailed(.takeOffHold(ref: "x#733"), ref: "x#733", "no permission to edit labels")
            == "Take off hold failed for #733: no permission to edit labels. The row is back as it was.")
    }

    @Test func activityLinesOfferTheSameFix() {
        let at = Date(timeIntervalSince1970: 1_764_158_400)
        let lead = UUID()
        let budget = DaemonAPI.AutopilotBudget(spent: 41, estimate: 20)
        let st = DaemonAPI.AutopilotStatus(mode: .lowest, rows: [
            .init(ref: "#655", kind: .lead, state: .paused, reason: "paused: over budget", since: at, budget: budget),
        ])
        func e(_ kind: DaemonAPI.AutopilotLogKind, ref: String? = nil, reason: String = "", session: UUID? = nil) -> DaemonAPI.AutopilotLogEntry {
            .init(at: at, kind: kind, reason: reason, run: at, ref: ref, role: .lead, session: session)
        }
        #expect(WorkNext.activityFix(e(.skipped, reason: "limit running (5 of 5)"), status: st) == .showPlaces)
        #expect(WorkNext.activityFix(e(.startedLead, ref: "#790", session: lead), status: st) == .openLead(lead))
        #expect(WorkNext.activityFix(e(.paused, ref: "#655", reason: "over budget: $41 spent"), status: st) == .raiseEstimate(ref: "#655"))
        // No longer paused: no Raise estimate.
        #expect(WorkNext.activityFix(e(.paused, ref: "#656", reason: "over budget: $41 spent"), status: st) == nil)
        #expect(WorkNext.activityFix(e(.skipped, reason: "capacity near"), status: st) == .machineUse)
        #expect(WorkNext.activityFix(e(.resumed, ref: "#790"), status: st) == nil)
        #expect(WorkNext.activityFix(e(.skipped, ref: "#733", reason: "on hold"), status: st) == nil)
    }

    @Test func theSummarySaysTheRoom() {
        let now = Date(timeIntervalSince1970: 1_764_158_400)
        let room = DaemonAPI.AutopilotRoom(working: 5, mostWorking: 5, openPRs: 3, mostOpenPRs: 7, capacity: .ok, total: 12, mostTotal: 50)
        let on = DaemonAPI.AutopilotStatus(mode: .lowest, lastRunAt: now, room: room)
        #expect(WorkNext.summary(on, starts: nil, log: nil, now: now)?.room == "12 of 50 sessions · 38 places available · capacity OK")
        var unread = room
        unread.openPRs = nil
        unread.capacity = .full
        #expect(WorkNext.roomWords(unread) == "12 of 50 sessions · 38 places available · capacity full")
        let off = WorkNext.summary(.init(mode: .off), starts: nil, log: nil, now: now)
        #expect(off?.off == true && off?.room == nil)
        // An older machine sends no room.
        #expect(WorkNext.summary(.init(mode: .lowest, lastRunAt: now), starts: nil, log: nil, now: now)?.room == nil)
        #expect(WorkNext.placesHead(room) == "12 of 50 sessions · 38 places available")
        // An epic's own pause is on its row, not the strip.
        let over = DaemonAPI.AutopilotRow(ref: "#655", kind: .lead, state: .paused, reason: "over budget: $48 spent", since: now)
        #expect(WorkNext.strip(.init(mode: .lowest, lastRunAt: now, rows: [over]), now: now)?.paused == false)
    }

    @Test func raiseEstimateSaysIfTheNewValueResumes() {
        let b = DaemonAPI.AutopilotBudget(spent: 48.1, estimate: 20, spentSeconds: 22_800, estimateSeconds: 10_800)
        #expect(WorkNext.Raise.title("x#655", "Team billing") == "Raise the estimate of #655 Team billing")
        #expect(WorkNext.Raise.spent(b, progress: .init(done: 5, total: 9))
            == "Spent so far: $48.10, 6 h 20 min · 5 of 9 children closed")
        #expect(WorkNext.Raise.now(b) == "Estimate now: $20.00, 3 h")
        #expect(WorkNext.Raise.line(b).hasPrefix("Autopilot paused it at 2× its estimate."))
        #expect(WorkNext.Raise.resumes(b, dollars: 40))
        #expect(WorkNext.Raise.verdict(b, dollars: 40) == "At $40 the epic resumes (spend is 1.2×).")
        #expect(!WorkNext.Raise.resumes(b, dollars: 22))
        #expect(WorkNext.Raise.verdict(b, dollars: 22) == "At $22 the epic stays paused (spend is 2.2×). It resumes above $24.05.")
        #expect(WorkNext.Raise.verdict(b, dollars: 0) == "Give an amount over $0.")
        let s = WorkNext.Raise.suggested(b)
        #expect(s.dollars == 49 && s.hours == 7)
        #expect(WorkNext.workTime(2700) == "45 min")
    }

    /// Next and Autopilot activity read on an issue, pull request or Autopilot event (#9468), not on a tick.
    @Test func issuePullRequestAndAutopilotEventsMoveWork() {
        for name in ["issue.closed", "issue.labelled", "issue.parented", "pr.merged", "pr.opened", "autopilot.started"] {
            #expect(WorkNext.movesWork(name), "\(name)")
        }
        for name in ["checks.passed", "pr.commented", "pr.reviewed", "agent.finished", "issuer.x", ""] {
            #expect(!WorkNext.movesWork(name), "\(name)")
        }
        #expect(WorkNext.refreshEvery == .seconds(300))
    }

    /// The read after an event waits until the daemon's minute-long forge answer has aged out (#9468).
    @Test func theReadAfterAnEventMissesTheForgeAnswerKept() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        #expect(WorkNext.afterChange(readAt: nil, now: now) == .seconds(2))
        #expect(WorkNext.afterChange(readAt: now, now: now) == .seconds(61))
        #expect(WorkNext.afterChange(readAt: now.addingTimeInterval(-40), now: now) == .seconds(21))
        #expect(WorkNext.afterChange(readAt: now.addingTimeInterval(-600), now: now) == .seconds(2))
        #expect(WorkNext.afterChange(readAt: now.addingTimeInterval(60), now: now) == .seconds(61))
    }
}
