import Foundation

/// Work ▸ Next (#8211, #5691, #8276): the open epics of one project's folder in the order of
/// `forge/next` with `level: epic`, the order Autopilot starts their leads in, and what each
/// waits for, as the web page's `Web/src/model/workNext.ts`. The view is in `Shared/UI`.
public enum WorkNext {
    /// The page's own state, in the same words as the web page's address: the project only, as
    /// every issue is in an epic (#7033) and the epic is the unit that starts or waits (#8276).
    public struct Choice: Equatable, Sendable {
        public var project: String

        public init(project: String = "") {
            self.project = project
        }
    }

    /// A row's state in words (#8276): **Starts next**, **Running** with its lead, or
    /// **Waits: <reason>**, with the ref **Resume** sends when Autopilot paused it.
    public enum State: Equatable, Sendable {
        case startsNext
        case running(lead: UUID?)
        case waits(String, resume: String? = nil)

        public var words: String {
            switch self {
            case .startsNext: "Starts next"
            case .running: "Running"
            case let .waits(why, _): "Waits: \(why)"
            }
        }

        public var resume: String? {
            if case let .waits(_, resume) = self { return resume }
            return nil
        }
    }

    /// One folder `forge/next` can be asked on: the machine, then the path.
    public struct Folder: Equatable, Sendable {
        public var host: MachineRef
        public var path: String

        public init(host: MachineRef, path: String) {
            self.host = host
            self.path = path
        }

        public var url: URL { URL(fileURLWithPath: path) }
    }

    /// The strip at the top.
    public struct Strip: Equatable, Sendable {
        public var text: String
        public var paused: Bool

        public init(text: String, paused: Bool) {
            self.text = text
            self.paused = paused
        }
    }

    public static let onHoldTitle = "On hold"
    public static let openLead = "Open lead"
    public static let leadHelp = "Open the epic's lead session"
    public static let childrenTitle = "Ready children, in the order its lead takes them"
    public static let noChildren = "Nothing in this epic is ready or waiting."
    public static let readingChildren = "Reading its children…"
    public static let noMachine = "No machine reads a forge"
    public static let noProjectTitle = "No project reads a forge"
    public static let noProject = "Add a folder whose repo is on a forge, and its ready work shows here."
    public static let placeHelp = "Its place in the order: on hold last, then priority, the milestone's due date and the oldest"
    public static let resumeTitle = "Resume"
    public static let resumeHelp = "Autopilot may start this epic's work again"
    public static let couldNotRead = "Could not read the order"

    /// The address's words for a choice. A default is left out. The encoding is `WorkRemembered`'s,
    /// so a project id keeps its own characters.
    public static func query(_ choice: Choice) -> String {
        var items: [URLQueryItem] = []
        if !choice.project.isEmpty { items.append(URLQueryItem(name: "project", value: choice.project)) }
        var c = URLComponents()
        c.queryItems = items
        return (c.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
    }

    /// A choice from the words kept when the page was last left. What they leave out is the
    /// default. The `epic` and `level` of an older page are not read.
    public static func choice(_ words: String?) -> Choice {
        Choice(project: fields(words)["project"] ?? "")
    }

    /// As `URLSearchParams`: "+" is a space. Words that are not a query give nothing.
    private static func fields(_ words: String?) -> [String: String] {
        guard let words, let c = URLComponents(string: "?" + words.replacingOccurrences(of: "+", with: "%20")) else { return [:] }
        var got: [String: String] = [:]
        for item in c.queryItems ?? [] where got[item.name] == nil { got[item.name] = item.value ?? "" }
        return got
    }

    /// The project's folders that a machine in `hosts` reads. `hosts` is in the order the window
    /// asks them, the home machine first, so that machine is asked first.
    public static func folders(_ project: WorkList.Project?, hosts: [MachineRef]) -> [Folder] {
        guard let project else { return [] }
        var out: [Folder] = []
        for host in hosts {
            let prefix = host.rawValue + "|"
            for key in project.folders.sorted() where key.hasPrefix(prefix) {
                let path = String(key.dropFirst(prefix.count))
                if !path.isEmpty { out.append(Folder(host: host, path: path)) }
            }
        }
        return out
    }

    /// The epic as `forge/next` takes it, from its lineage ref (`github:issue:owner/repo#12`).
    public static func epicNode(_ ref: String) -> DaemonAPI.LineageNode? {
        let parts = ref.split(separator: ":", omittingEmptySubsequences: false)
        guard parts.count >= 2, !parts[1].isEmpty else { return nil }
        return DaemonAPI.LineageNode(kind: String(parts[1]), ref: ref)
    }

    /// The reasons for a row's place, as one line.
    public static func reasons(_ row: DaemonAPI.ForgeNextRow) -> String { row.reasons.joined(separator: " · ") }

    /// The item's short number: #5691, or a Linear or Jira key as it is.
    /// The words of a row's fold button (#8287), as the web's `Fold`: VoiceOver reads it, and the
    /// row's other buttons stay buttons of their own beside it.
    public static func foldLabel(open: Bool, ref: String) -> String {
        "\(open ? "Hide" : "Show") the children of \(number(ref))"
    }

    public static func number(_ ref: String) -> String {
        if let hash = ref.lastIndex(of: "#") { return "#" + ref[ref.index(after: hash)...] }
        guard let colon = ref.lastIndex(of: ":") else { return ref }
        return String(ref[ref.index(after: colon)...])
    }

    /// The label chips of a row: not `priority:` (that is the chip) and not `on hold` (that is the section).
    public static func rowLabels(_ item: DaemonAPI.ForgeItem) -> [DaemonAPI.ForgeLabel] {
        WorkPlan.labels(item.labels, onHold: item.onHold == true).filter { !$0.name.lowercased().hasPrefix("priority:") }
    }

    /// The fallback read of Next and Autopilot activity while open (#9468): they read again on an event
    /// that moves them (`movesWork`), so the tick only catches what no event said, such as another machine's.
    public static let refreshEvery: Duration = .seconds(300)

    /// The issue and pull request changes a forge server publishes, and Autopilot's runs (#9468). A
    /// check or a comment does not move the order of the epics.
    public static func movesWork(_ name: String) -> Bool {
        let subject = name.split(separator: ".", maxSplits: 1).first.map(String.init) ?? ""
        switch subject {
        case "issue", "autopilot": return true
        case "pr": return ["pr.opened", "pr.merged", "pr.closed", "pr.reopened"].contains(name)
        default: return false
        }
    }

    /// How long Next waits after an event before it reads again (#9468): a moment, so that a burst of events
    /// is one read, and at least until the daemon's forge answer of the last read has aged out (it keeps
    /// one for a minute), so that the read sees the change.
    public static func afterChange(readAt: Date?, now: Date = Date()) -> Duration {
        let settle: TimeInterval = 2
        guard let readAt else { return .seconds(settle) }
        let left = 61 - now.timeIntervalSince(readAt)
        return .seconds(min(61, max(settle, left)))
    }

    public static let pageLine = "The epics Autopilot works on, in the order it starts them, and why each one waits."
    public static let childrenRead = "read when opened"
    public static let emptyTitle = "No open epics"
    public static let emptyLine = "An open issue with the epic label shows here, in the order Autopilot starts their leads."

    /// What a machine said when its Dragon Rider has no `forge/next`.
    public static func problem(_ words: String) -> String {
        let lower = words.lowercased()
        if lower.contains("method not found") || lower.contains("unknown method") || lower.contains("no such method") {
            return "This machine's Dragon Rider is older than Work ▸ Next. Update it."
        }
        return words
    }

    /// The strip at the top. Nil when Autopilot was not read: Next does not depend on it.
    public static func strip(_ status: DaemonAPI.AutopilotStatus?, now: Date = Date()) -> Strip? {
        guard let status else { return nil }
        if status.mode == .off { return Strip(text: "Autopilot: Off · nothing starts on its own", paused: false) }
        // An epic's own pause (over budget, a lead that keeps stopping) is on its row, with its fix (#8278); the strip
        // says only a pause of the whole folder, as main red.
        let paused = status.rows.filter { $0.state == .paused && !epicPause($0.reason) }.min { $0.since < $1.since }
        if let paused {
            let reason = pausedReason(paused.reason)
            return Strip(text: "Paused: \(reason) for \(span(paused.since, now: now))", paused: true)
        }
        let mode = status.mode == .high ? "On, high priority only" : "On"
        let ran = status.lastRunAt.map { "last run \(span($0, now: now)) ago" } ?? "not run yet"
        return Strip(text: "Autopilot: \(mode) · \(ran)", paused: false)
    }

    /// What Project Settings shows in place of **See what waits**: the pause, or what is waiting.
    public static func statusLines(_ status: DaemonAPI.AutopilotStatus, now: Date = Date()) -> [String] {
        guard status.mode != .off, let strip = strip(status, now: now) else { return [] }
        if strip.paused { return [strip.text] }
        let waiting = status.rows.filter { $0.state == .waiting }
        var lines = waiting.prefix(3).map { row in row.reason.isEmpty ? row.ref : "\(row.ref) · \(row.reason)" }
        if waiting.count > 3 { lines.append("\(waiting.count - 3) more waiting") }
        return lines
    }

    /// Autopilot's row for an item. Its rows name an item as the forge does.
    public static func autopilotRow(_ status: DaemonAPI.AutopilotStatus?, _ ref: String) -> DaemonAPI.AutopilotRow? {
        let short = number(ref)
        return status?.rows.first { $0.ref == short || $0.ref == ref }
    }

    /// Whether nothing blocks the row: `ready` is said in the blocked view, and absent from an
    /// older machine's rows, which are all ready.
    public static func isReady(_ row: DaemonAPI.ForgeNextRow) -> Bool { row.ready != false && !row.onHold }

    /// "blocked by #12, #14": the row's open blockers, by number.
    public static func blockedWords(_ row: DaemonAPI.ForgeNextRow) -> String {
        let refs = (row.waitsFor ?? []).map { number($0.ref) }
        return refs.isEmpty ? "blocked" : "blocked by " + refs.joined(separator: ", ")
    }

    /// A row's state (#8276). A pause comes first, as **Resume** is on it; then a blocker and
    /// on hold, which the forge says; then Autopilot's reason. The first epic that is ready and
    /// that Autopilot has no row for **Starts next**. Nil when Autopilot is off and nothing
    /// blocks the row: the strip says it is off.
    public static func state(_ status: DaemonAPI.AutopilotStatus?, _ row: DaemonAPI.ForgeNextRow, starts: Bool) -> State? {
        let on = status.map { $0.mode != .off } ?? false
        let found = on ? autopilotRow(status, row.item.node.ref) : nil
        if let found, found.state == .paused {
            let why = pausedReason(found.reason)
            // Over budget's fix is Raise estimate… (#8278): a Resume would be paused again on the next run.
            if why.hasPrefix(overBudget) { return .waits(overBudget) }
            return .waits(why, resume: found.ref)
        }
        if row.ready == false { return .waits(blockedWords(row)) }
        if row.onHold { return .waits("on hold") }
        guard on else { return nil }
        // A started row for an epic that is in the list again is a lead that ended: it waits.
        if let found, found.state == .waiting, !found.reason.isEmpty { return .waits(found.reason) }
        return starts ? .startsNext : .waits("its turn")
    }

    /// Whether a pause is one epic's own, which its row says: over budget, or a lead that keeps stopping.
    static func epicPause(_ reason: String) -> Bool {
        let why = pausedReason(reason)
        return why.hasPrefix(overBudget) || why.hasPrefix(leadStopping)
    }

    /// "main red" for "paused: main red".
    static func pausedReason(_ reason: String) -> String {
        reason.replacingOccurrences(of: "^paused: ", with: "", options: .regularExpression)
    }

    /// The ref of the first ready row Autopilot has no row for: the epic it starts next.
    public static func startsNext(_ status: DaemonAPI.AutopilotStatus?, _ rows: [DaemonAPI.ForgeNextRow]) -> String? {
        guard let status, status.mode != .off else { return nil }
        return rows.first { isReady($0) && autopilotRow(status, $0.item.node.ref) == nil }?.item.node.ref
    }

    /// The epics whose lead Autopilot started and that are not in the list (#8276): a lead takes
    /// its epic, so `forge/next` leaves it out. The newest first, as the status has them, once each.
    public static func running(_ status: DaemonAPI.AutopilotStatus?, _ rows: [DaemonAPI.ForgeNextRow]) -> [DaemonAPI.AutopilotRow] {
        guard let status else { return [] }
        let listed = Set(rows.flatMap { [$0.item.node.ref, number($0.item.node.ref)] })
        var seen = Set<String>()
        return status.rows.filter { r in
            r.kind == .lead && r.state == .started && r.session != nil && !listed.contains(r.ref) && seen.insert(r.ref).inserted
        }
    }

    /// A child's words in an opened epic: "Ready: next for the lead" for the first that is
    /// ready, "Ready", or what it waits for.
    public static func childWords(_ row: DaemonAPI.ForgeNextRow, first: Bool = false) -> String {
        if row.ready == false { return "Waits: " + blockedWords(row) }
        if row.onHold { return "Waits: on hold" }
        return first ? "Ready: next for the lead" : "Ready"
    }

    /// The ref of an opened epic's first ready child: the one its lead takes next.
    public static func firstReady(_ rows: [DaemonAPI.ForgeNextRow]) -> String? {
        rows.first(where: isReady)?.item.node.ref
    }

    /// The line under a state, where there is one more thing to say (wireframes v2, #8276):
    /// when a place is free, or the first blocker's title and its row in the list.
    public static func stateDetail(_ state: State?, _ row: DaemonAPI.ForgeNextRow, in rows: [DaemonAPI.ForgeNextRow],
                                   running: Int = 0, status: DaemonAPI.AutopilotStatus? = nil) -> String? {
        switch state {
        case .startsNext:
            return "when a place is free"
        case .waits(overBudget, _):
            guard let b = autopilotRow(status, row.item.node.ref)?.budget, b.estimate > 0 else { return nil }
            return "spent \(times(b.spent / b.estimate)) its estimate"
        case .waits(limitRunning, _):
            return status?.room.flatMap(sessionPlaces)
        case let .waits(why, _) where why.hasPrefix("blocked by"):
            guard let first = row.waitsFor?.first else { return nil }
            let title = first.title.isEmpty ? number(first.ref) : first.title
            if let i = rows.firstIndex(where: { $0.item.node.ref == first.ref }) { return "\(title), row \(running + i + 1)" }
            return title
        default:
            return nil
        }
    }

    /// The line under a row's title: its number, the reasons for its place, and its children
    /// closed: "#790 · priority high · no size · 3 of 7 children closed".
    public static func rowLine(_ row: DaemonAPI.ForgeNextRow) -> String {
        var parts = [number(row.item.node.ref)]
        let why = reasons(row)
        if !why.isEmpty { parts.append(why) }
        if let p = row.item.progress, p.total > 0 { parts.append("\(p.done) of \(p.total) children closed") }
        return parts.joined(separator: " · ")
    }

    /// Next's summary (wireframes v2): Autopilot's mode or its pause, the epic it starts next,
    /// and the latest decision, which opens Work ▸ Autopilot activity.
    public struct Summary: Equatable, Sendable {
        public var head: String
        public var paused: Bool
        public var starts: String?
        public var lastRun: String?
        /// The project session totals and machine capacity.
        public var room: String?
        /// Autopilot is off: the summary offers **Turn on…** (wireframes v2).
        public var off: Bool = false
    }

    public static func summary(_ status: DaemonAPI.AutopilotStatus?, starts: DaemonAPI.ForgeNextRow?,
                               log: DaemonAPI.AutopilotLog?, now: Date = Date()) -> Summary? {
        guard let status, let strip = strip(status, now: now) else { return nil }
        var head = strip.text
        if !strip.paused, status.mode != .off { head = status.mode == .high ? "Autopilot: On, high priority only" : "Autopilot: On" }
        let next = starts.map { "Starts next: \(number($0.item.node.ref)) \($0.item.title)" }
        var last: String?
        if let entry = log?.entries.first {
            last = latestDecision(entry, lastRun: status.lastRunAt, now: now)
        } else if status.mode != .off {
            last = status.lastRunAt.map { "Last run \(LastUpdate.age(since: $0, now: now))" } ?? "Not run yet"
        }
        return Summary(head: head, paused: strip.paused, starts: next, lastRun: last,
                       room: status.mode == .off ? nil : status.room.map(roomWords), off: status.mode == .off)
    }

    public static func roomWords(_ room: DaemonAPI.AutopilotRoom) -> String {
        "\(placesHead(room)) · \(capacityWords(room.capacity))"
    }

    private static func sessionPlaces(_ room: DaemonAPI.AutopilotRoom) -> String? {
        guard let total = room.total, let limit = room.mostTotal else { return nil }
        let available = max(0, limit - total)
        return "\(total) of \(limit) sessions · \(available) \(available == 1 ? "place" : "places") available"
    }

    public static func capacityWords(_ level: DaemonAPI.CapacityLevel) -> String {
        switch level {
        case .ok: "capacity OK"
        case .near: "capacity near"
        case .full: "capacity full"
        }
    }


    public static let activityTitle = "Autopilot activity"
    public static let sessionTitle = "Session"
    /// An activity line's session that this app no longer has (#8273): Work stays open and says so.
    public static let sessionGone = "That session is no longer available. It was removed, or its machine is not connected."

    /// The activity section. Nil when the log was not read, or Autopilot is off and has no history.
    /// `empty` is the line when it is on and has not run.
    public struct Activity: Equatable, Sendable {
        public var entries: [DaemonAPI.AutopilotLogEntry]
        public var empty: String?

        public init(entries: [DaemonAPI.AutopilotLogEntry], empty: String? = nil) {
            self.entries = entries
            self.empty = empty
        }
    }

    public static func activity(_ status: DaemonAPI.AutopilotStatus?, _ log: DaemonAPI.AutopilotLog?) -> Activity? {
        guard let log else { return nil }
        if log.entries.isEmpty {
            guard let status, status.mode != .off else { return nil }
            return Activity(entries: [], empty: AutopilotWords.never)
        }
        return Activity(entries: log.entries)
    }

    /// "10:42 started a lead for epic #123 (top of forge/next)". The clock is 24-hour, and a day
    /// other than today leads with the day.
    public static func activityLine(_ entry: DaemonAPI.AutopilotLogEntry, now: Date = Date()) -> String {
        "\(clock(entry.at, now: now)) \(phrase(entry))"
    }

    /// "Last run 3 min ago: started nothing: capacity near". `lastRun` is when Autopilot last
    /// looked, so a repeated skip still says the last run was recent. With none, the entry's time.
    public static func latestDecision(_ entry: DaemonAPI.AutopilotLogEntry, lastRun: Date?, now: Date = Date()) -> String {
        "Last run \(LastUpdate.age(since: lastRun ?? entry.at, now: now)): \(phrase(entry))"
    }

    public static func phrase(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        switch entry.kind {
        case .skipped:
            return "started nothing: \(entry.reason)"
        case .startedLead:
            return "started a lead for \(subject(entry)) (\(rank(entry)))"
        case .startedLane:
            var line = "started a lane for \(subject(entry))"
            if let machine = entry.machine, !machine.isEmpty { line += " on \(machine)" }
            if entry.place != nil { line += " (\(rank(entry)))" }
            return line
        case .paused:
            return "paused \(subject(entry)): \(entry.reason)"
        case .resumed:
            return entry.reason.isEmpty ? "resumed \(subject(entry))" : "resumed \(subject(entry)): \(entry.reason)"
        }
    }

    /// 24-hour. The same day is `HH:mm`; any other day leads with `d MMM`.
    public static func clock(_ at: Date, now: Date = Date()) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .current
        let format = DateFormatter()
        format.locale = Locale(identifier: "en_US_POSIX")
        format.timeZone = .current
        format.dateFormat = calendar.isDate(at, inSameDayAs: now) ? "HH:mm" : "d MMM HH:mm"
        return format.string(from: at)
    }

    private static func subject(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        guard let ref = entry.ref, !ref.isEmpty else { return "the item" }
        if ref == "main" { return "main" }
        let number = number(ref)
        return entry.role == .lead ? "epic \(number)" : number
    }

    private static func rank(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        if entry.place == 1 || entry.reason == "top of forge/next" { return "top of forge/next" }
        if let place = entry.place { return "place \(place) in forge/next" }
        return entry.reason
    }

    /// "2 min", "3 h": how long ago, without "ago". "a moment" under a minute.
    static func span(_ since: Date, now: Date) -> String {
        let seconds = max(0, now.timeIntervalSince(since))
        if seconds < 60 { return "a moment" }
        if seconds < 3600 { return "\(Int(seconds / 60)) min" }
        if seconds < 86_400 { return "\(Int(seconds / 3600)) h" }
        return "\(Int(seconds / 86_400)) d"
    }

    // MARK: Work ▸ Autopilot activity (#8276): its own page, with filters by kind and by epic.

    public static let activityPageLine = "What Autopilot started, paused, resumed or skipped on each run, and why. Newest first. The last 200 runs."
    /// The words at the trailing end of Autopilot activity's filter bar (#8764): which runs, in what order.
    public static let activityBarWords = "The last 200 runs · newest first"
    /// The Epic cell of a run that names no epic (#8764), and what VoiceOver says for it.
    public static let activityNoEpic = "—"
    public static let activityNoEpicSpoken = "No epic"
    public static let activityEmpty = "Nothing matches these filters."
    public static let activityNotRead = "Could not read what Autopilot did"
    /// Next's summary line when the last read of the activity failed (#8274); the last log read stays.
    public static let activityNotUpdated = "Could not update Autopilot activity"
    /// A machine older than `autopilot/log` (#8185): no activity, and not a failed read (#8274).
    public static let activityMissing = "This machine does not keep Autopilot activity. Update it to see what Autopilot did."

    /// The activity log as drawn (#8274): the last log read and when, why the last read failed, and
    /// whether the machine keeps no log.
    public struct ActivityLog: Equatable, Sendable {
        public var log: DaemonAPI.AutopilotLog?
        public var read: Date?
        public var problem: String?
        public var missing: Bool

        public init(log: DaemonAPI.AutopilotLog? = nil, read: Date? = nil, problem: String? = nil, missing: Bool = false) {
            self.log = log
            self.read = read
            self.problem = problem
            self.missing = missing
        }
    }

    /// What one read of `autopilot/log` gave.
    public enum ActivityAnswer: Sendable {
        case log(DaemonAPI.AutopilotLog)
        /// The machine does not have the method.
        case missing
        case failed(String)
    }

    /// The activity after a read (#8274). A failed read keeps the last log and its own read time, with
    /// why; a machine that keeps no log has none, which is not a failure.
    public static func activityLog(_ answer: ActivityAnswer, last: ActivityLog?, now: Date = Date()) -> ActivityLog {
        switch answer {
        case let .log(log): ActivityLog(log: log, read: now)
        case .missing: ActivityLog(missing: true)
        case let .failed(why): ActivityLog(log: last?.log, read: last?.log == nil ? nil : last?.read, problem: why)
        }
    }

    /// The kind filter: All, Started (a lead or a lane), Paused, Resumed, Skipped.
    public enum ActivityKind: String, CaseIterable, Sendable {
        case all, started, paused, resumed, skipped

        public var title: String { rawValue.capitalized }

        public func holds(_ kind: DaemonAPI.AutopilotLogKind) -> Bool {
            switch self {
            case .all: true
            case .started: kind == .startedLead || kind == .startedLane
            case .paused: kind == .paused
            case .resumed: kind == .resumed
            case .skipped: kind == .skipped
            }
        }
    }

    /// The entries the filters keep, newest first. An empty epic is any.
    public static func filtered(_ entries: [DaemonAPI.AutopilotLogEntry], kind: ActivityKind, epic: String) -> [DaemonAPI.AutopilotLogEntry] {
        entries.filter { kind.holds($0.kind) && (epic.isEmpty || $0.ref == epic) }
    }

    /// The Epic filter's choices: the epics the log names, by number, each once, in the log's order.
    public static func activityEpics(_ entries: [DaemonAPI.AutopilotLogEntry]) -> [String] {
        var seen = Set<String>()
        return entries.compactMap { e in
            guard e.role == .lead, let ref = e.ref, !ref.isEmpty, ref != "main", seen.insert(ref).inserted else { return nil }
            return ref
        }
    }

    /// The What cell: Started lead, Started lane, Paused, Resumed, Skipped, or Started nothing.
    public static func activityWhat(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        switch entry.kind {
        case .startedLead: "Started lead"
        case .startedLane: "Started lane"
        case .paused: "Paused"
        case .resumed: "Resumed"
        case .skipped: entry.ref.map { $0.isEmpty ? "Started nothing" : "Skipped" } ?? "Started nothing"
        }
    }

    /// The Epic cell: the item's number, "main", or nothing.
    public static func activityItem(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        guard let ref = entry.ref, !ref.isEmpty else { return "" }
        return ref == "main" ? "main" : number(ref)
    }

    /// The Why cell: the reason, with where it started a lane.
    public static func activityWhy(_ entry: DaemonAPI.AutopilotLogEntry) -> String {
        var why = entry.reason
        if entry.kind == .startedLane, let machine = entry.machine, !machine.isEmpty { why += why.isEmpty ? "on \(machine)" : " · on \(machine)" }
        return why
    }

    // MARK: The fix for a reason (#8278): one action next to each reason a row waits for.

    public static let overBudget = "over budget"
    public static let limitRunning = "limit running"
    public static let onHold = "on hold"
    public static let modeHigh = "mode high"
    public static let mainRed = "main red"
    public static let leadStopping = "lead keeps stopping"

    /// What a row, or a line of Autopilot activity, offers to fix its reason. The first is the
    /// main one, drawn prominent; the activity page shows only that one.
    public enum Fix: Hashable, Sendable {
        /// Over budget: the Raise estimate sheet for the epic.
        case raiseEstimate(ref: String)
        /// Blocked by #n: its row when it is in the list, else its page.
        case goTo(ref: String)
        /// On hold: `forge/hold` off.
        case takeOffHold(ref: String)
        /// Limit running: the sessions that use the places.
        case showPlaces
        /// Limit open-prs: Work ▸ Pull requests.
        /// Limit running or open-prs: Project Settings ▸ Policy, where the limits are (#8907).
        case limits
        /// Capacity near or full: the machine's page, with what uses it.
        case machineUse
        /// Main red: the Fix main session.
        case openFixMain(UUID)
        /// Main red with no Fix main session: main's failed run on the forge.
        case openRun(URL)
        /// Mode high: Project Settings ▸ Autopilot.
        case turnOn
        /// A lead that keeps stopping: Autopilot may start it again.
        case resume(ref: String)
        /// A lead that keeps stopping: its last lead.
        case lastLead(UUID)
        /// A lead Autopilot started (activity only).
        case openLead(UUID)

        public var title: String {
            switch self {
            case .raiseEstimate: "Raise estimate…"
            case let .goTo(ref): "Go to \(WorkNext.number(ref))"
            case .takeOffHold: "Take off hold"
            case .showPlaces: "Show places"
            case .limits: "Limits…"
            case .machineUse: "Show machine use"
            case .openFixMain: "Open Fix main"
            case .openRun: "Open failed run"
            case .turnOn: "Turn Autopilot on…"
            case .resume: WorkNext.resumeTitle
            case .lastLead: "Last lead"
            case .openLead: WorkNext.openLead
            }
        }

        public var help: String {
            switch self {
            case .raiseEstimate: "See what the epic spent against its estimate, and set a new estimate"
            case .goTo: "Show the epic it waits for"
            case .takeOffHold: "Let Autopilot start this epic in its turn"
            case .showPlaces: "The sessions that use the places now"
            case .limits: "Project Settings ▸ Policy: how many sessions may run and stay"
            case .machineUse: "What uses this machine now"
            case .openFixMain: "The Fix main session, which makes main green again"
            case .openRun: "Main's newest failed run"
            case .turnOn: "Set Autopilot to On"
            case .resume: WorkNext.resumeHelp
            case .lastLead: "The last lead Autopilot started for this epic"
            case .openLead: WorkNext.leadHelp
            }
        }
    }

    /// The fixes for a reason, as `State.waits` or a log line says it. `ref` is the epic's,
    /// `blocker` the first epic it waits for, `row` Autopilot's row for it and `main` Autopilot's
    /// row for main.
    public static func fixes(_ why: String, ref: String?, blocker: String? = nil, row: DaemonAPI.AutopilotRow? = nil,
                             main: DaemonAPI.AutopilotRow? = nil) -> [Fix] {
        if why.hasPrefix(overBudget) { return ref.map { [.raiseEstimate(ref: $0)] } ?? [] }
        if why.hasPrefix("blocked by") { return blocker.map { [.goTo(ref: $0)] } ?? [] }
        if why.hasPrefix("main has been red") || why == mainRed {
            if let session = main?.session { return [.openFixMain(session)] }
            if let url = main?.url.flatMap(URL.init(string:)) { return [.openRun(url)] }
            return []
        }
        if why.hasPrefix("capacity") { return [.machineUse] }
        if why.hasPrefix(onHold) { return ref.map { [.takeOffHold(ref: $0)] } ?? [] }
        if why.hasPrefix(limitRunning) { return [.showPlaces, .limits] }
        if why.hasPrefix(modeHigh) { return [.turnOn] }
        if why.hasPrefix(leadStopping) {
            var out: [Fix] = []
            if let r = row, r.state == .paused { out.append(.resume(ref: r.ref)) }
            if let session = row?.session { out.append(.lastLead(session)) }
            return out
        }
        return []
    }

    /// A row's fixes on Next: from its state, with its first blocker and Autopilot's rows.
    public static func fixes(_ state: State?, _ row: DaemonAPI.ForgeNextRow, status: DaemonAPI.AutopilotStatus?) -> [Fix] {
        guard case let .waits(why, resume) = state else { return [] }
        let ref = row.item.node.ref
        var out = fixes(why, ref: ref, blocker: row.waitsFor?.first?.ref, row: autopilotRow(status, ref),
                        main: autopilotRow(status, "main"))
        // A paused row keeps Resume (#5905).
        if let resume, !out.contains(.resume(ref: resume)) { out.append(.resume(ref: resume)) }
        return out
    }

    /// A line of Autopilot activity's fix (wireframes v2): Open lead on a started lead, Raise
    /// estimate… on an epic still paused over budget, and the fix of a skip's or a pause's reason.
    public static func activityFix(_ entry: DaemonAPI.AutopilotLogEntry, status: DaemonAPI.AutopilotStatus?) -> Fix? {
        switch entry.kind {
        case .startedLead:
            return entry.session.map { .openLead($0) }
        case .startedLane:
            return nil
        case .resumed:
            return nil
        case .paused, .skipped:
            let why = pausedReason(entry.reason)
            let row = entry.ref.flatMap { autopilotRow(status, $0) }
            if why.hasPrefix(overBudget) {
                // Only while it is still paused, with what it spent.
                guard let row, row.state == .paused, row.budget != nil else { return nil }
                return .raiseEstimate(ref: row.ref)
            }
            if why.hasPrefix("main has been red") || why == mainRed || entry.ref == "main" {
                return fixes(mainRed, ref: nil, main: autopilotRow(status, "main")).first
            }
            if why == onHold || why.hasPrefix("blocked by") || why == leadStopping { return nil }
            return fixes(why, ref: entry.ref, row: row).first
        }
    }

    /// The words of a fix that failed, with the row put back (wireframes v2).
    public static func fixFailed(_ fix: Fix, ref: String, _ why: String) -> String {
        let name = fix.title.replacingOccurrences(of: "…", with: "")
        return "\(name) failed for \(number(ref)): \(why). The row is back as it was."
    }

    // MARK: Raise estimate… (#8278, #8277)

    /// The sheet's words for an epic's budget, and what a new estimate does.
    public enum Raise {
        public static func title(_ ref: String, _ epicTitle: String) -> String {
            "Raise the estimate of \(number(ref))" + (epicTitle.isEmpty ? "" : " \(epicTitle)")
        }

        public static func line(_ b: DaemonAPI.AutopilotBudget) -> String {
            "Autopilot paused it at \(times(b.pauseAt)) its estimate. It resumes on its next run when what it has spent is under \(times(b.pauseAt)) the new estimate."
        }

        /// "Spent so far: $48.10, 6 h 20 min · 5 of 9 children closed".
        public static func spent(_ b: DaemonAPI.AutopilotBudget, progress: DaemonAPI.ForgeProgress? = nil) -> String {
            var s = "Spent so far: \(money(b.spent, b.currency))"
            if let seconds = b.spentSeconds, seconds > 0 { s += ", \(workTime(seconds))" }
            if let p = progress, p.total > 0 { s += " · \(p.done) of \(p.total) children closed" }
            return s
        }

        /// "Estimate now: $20.00, 3 h".
        public static func now(_ b: DaemonAPI.AutopilotBudget) -> String {
            var s = "Estimate now: \(money(b.estimate, b.currency))"
            if let seconds = b.estimateSeconds, seconds > 0 { s += ", \(workTime(seconds))" }
            return s
        }

        /// Whether a new estimate in dollars resumes the epic: its spend is under pauseAt times it.
        public static func resumes(_ b: DaemonAPI.AutopilotBudget, dollars: Double) -> Bool {
            dollars > 0 && b.spent < b.pauseAt * dollars
        }

        /// "At $40 the epic resumes (spend is 1.2×)." or why it stays paused, and the least that resumes it.
        public static func verdict(_ b: DaemonAPI.AutopilotBudget, dollars: Double) -> String {
            guard dollars > 0 else { return "Give an amount over $0." }
            let at = "At \(money(dollars, b.currency, whole: true))"
            let ratio = "spend is \(times(b.spent / dollars))"
            if resumes(b, dollars: dollars) { return "\(at) the epic resumes (\(ratio))." }
            return "\(at) the epic stays paused (\(ratio)). It resumes above \(money(b.spent / b.pauseAt, b.currency))."
        }

        /// The new estimate the sheet starts with: what it has spent, rounded up to whole dollars,
        /// so the epic can spend as much again before Autopilot pauses it; and the hours of work
        /// at work so far, or the estimate's, whichever is more, rounded up.
        public static func suggested(_ b: DaemonAPI.AutopilotBudget) -> (dollars: Double, hours: Double) {
            let hours = max(b.spentSeconds ?? 0, b.estimateSeconds ?? 0) / 3600
            return (max(1, b.spent.rounded(.up)), hours.rounded(.up))
        }

        public static let cancel = "Cancel"
        public static let raiseAndResume = "Raise and resume"
        public static let raise = "Raise"
        public static let dollarsLabel = "New estimate in US dollars"
        public static let hoursLabel = "Hours of work"
        public static let notPaused = "Autopilot does not pause this epic for its spend now."
    }

    /// "$48.10"; whole dollars as "$40".
    public static func money(_ amount: Double, _ currency: String, whole: Bool = false) -> String {
        let sign = currency == "USD" ? "$" : "\(currency) "
        if whole, amount == amount.rounded() { return sign + String(format: "%.0f", amount) }
        return sign + String(format: "%.2f", amount)
    }

    /// "2.4×".
    public static func times(_ ratio: Double) -> String {
        ratio == ratio.rounded() ? String(format: "%.0f×", ratio) : String(format: "%.1f×", ratio)
    }

    /// "6 h 20 min", "45 min", "3 h".
    public static func workTime(_ seconds: Double) -> String {
        let minutes = Int((seconds / 60).rounded())
        let h = minutes / 60, m = minutes % 60
        if h == 0 { return "\(m) min" }
        return m == 0 ? "\(h) h" : "\(h) h \(m) min"
    }

    // MARK: Show places (#8278)

    public static let placesTitle = "Project session totals unavailable"
    public static let noPlaces = "No sessions are working."
    public static func placesHead(_ room: DaemonAPI.AutopilotRoom) -> String {
        sessionPlaces(room) ?? placesTitle
    }
}
