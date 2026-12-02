import Foundation

/// Work ▸ Next (#8211, #5691): the rows of `forge/next` for one project's folder, and what Autopilot
/// does with each, as the web page's `Web/src/model/workNext.ts`. The view is in `Shared/UI`.
public enum WorkNext {
    /// What the page shows: the ready issues, or the open epics in the same order.
    public enum Level: String, Sendable, CaseIterable, Codable {
        case issue, epic

        public var title: String { self == .issue ? "Issues" : "Epics" }
    }

    /// The page's own state, in the same words as the web page's address.
    public struct Choice: Equatable, Sendable {
        public var project: String
        public var epic: String
        public var level: Level

        public init(project: String = "", epic: String = "", level: Level = .issue) {
            self.project = project
            self.epic = epic
            self.level = level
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

    /// The Autopilot cell on a row: words, and the ref **Resume** sends when the row is paused.
    public struct Cell: Equatable, Sendable {
        public var words: String
        public var resume: String?

        public init(words: String, resume: String? = nil) {
            self.words = words
            self.resume = resume
        }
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

    public static let allEpics = "All epics"
    public static let onHoldTitle = "On hold"
    public static let onHoldLine = "Not picked up next. Take the on hold label off to give one a place."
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
        if choice.level == .epic { items.append(URLQueryItem(name: "level", value: "epic")) }
        else if !choice.epic.isEmpty { items.append(URLQueryItem(name: "epic", value: choice.epic)) }
        var c = URLComponents()
        c.queryItems = items
        return (c.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
    }

    /// A choice from the words kept when the page was last left. What they leave out is the default.
    public static func choice(_ words: String?) -> Choice {
        let q = fields(words)
        let level: Level = q["level"] == "epic" ? .epic : .issue
        return Choice(project: q["project"] ?? "", epic: level == .epic ? "" : q["epic"] ?? "", level: level)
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

    /// The rows that are ready, then those on hold under their own heading.
    public static func split(_ next: DaemonAPI.ForgeNext?) -> (ready: [DaemonAPI.ForgeNextRow], onHold: [DaemonAPI.ForgeNextRow], blocked: [DaemonAPI.ForgeNextRow]) {
        let rows = next?.rows ?? []
        return (rows.filter { !$0.onHold && $0.ready != false },
                rows.filter(\.onHold),
                rows.filter { !$0.onHold && $0.ready == false })
    }

    /// The reasons for a row's place, as one line.
    public static func reasons(_ row: DaemonAPI.ForgeNextRow) -> String { row.reasons.joined(separator: " · ") }

    /// The item's short number: #5691, or a Linear or Jira key as it is.
    public static func number(_ ref: String) -> String {
        if let hash = ref.lastIndex(of: "#") { return "#" + ref[ref.index(after: hash)...] }
        guard let colon = ref.lastIndex(of: ":") else { return ref }
        return String(ref[ref.index(after: colon)...])
    }

    /// The Epic filter's choices: the open epics, in `forge/next`'s order.
    public static func epicChoices(_ epics: DaemonAPI.ForgeNext?) -> [(value: String, words: String)] {
        (epics?.rows ?? []).map { ($0.item.node.ref, "\(number($0.item.node.ref)) \($0.item.title)") }
    }

    /// The label chips of a row: not `priority:` (that is the chip) and not `on hold` (that is the section).
    public static func rowLabels(_ item: DaemonAPI.ForgeItem) -> [DaemonAPI.ForgeLabel] {
        WorkPlan.labels(item.labels, onHold: item.onHold == true).filter { !$0.name.lowercased().hasPrefix("priority:") }
    }

    public static func emptyTitle(_ choice: Choice) -> String {
        if choice.level == .epic { return "No open epics" }
        return choice.epic.isEmpty ? "Nothing is ready" : "Nothing in this epic is ready"
    }

    public static func emptyLine(_ choice: Choice) -> String {
        if choice.level == .epic { return "An open issue with the epic label shows here, in the order a lead is given one." }
        return "An open issue shows here when nothing blocks it and no session, pull request or person has it."
    }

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
        if status.mode == .off { return Strip(text: "Autopilot: Off · turn it on in Project Settings", paused: false) }
        let paused = status.rows.filter { $0.state == .paused }.min { $0.since < $1.since }
        if let paused {
            let reason = paused.reason.replacingOccurrences(of: "^paused: ", with: "", options: .regularExpression)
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

    /// The cell on a row. Nil when Autopilot is off, or when it has nothing to say on the row.
    public static func cell(_ status: DaemonAPI.AutopilotStatus?, _ row: DaemonAPI.ForgeNextRow, starts: Bool) -> Cell? {
        guard let status, status.mode != .off else { return nil }
        if let found = autopilotRow(status, row.item.node.ref) {
            if found.state == .started { return Cell(words: "Started") }
            let resume = found.state == .paused ? found.ref : nil
            // An empty cell is the same as none: the web page still draws the span.
            if found.reason.isEmpty, resume == nil { return nil }
            return Cell(words: found.reason, resume: resume)
        }
        if row.onHold { return Cell(words: "on hold") }
        return starts ? Cell(words: "Starts next") : nil
    }

    /// The ref of the first ready row Autopilot has no row for: the item it starts next.
    public static func startsNext(_ status: DaemonAPI.AutopilotStatus?, _ ready: [DaemonAPI.ForgeNextRow]) -> String? {
        guard let status, status.mode != .off else { return nil }
        return ready.first { autopilotRow(status, $0.item.node.ref) == nil }?.item.node.ref
    }

    public static let activityTitle = "Autopilot activity"
    public static let sessionTitle = "Session"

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
}
