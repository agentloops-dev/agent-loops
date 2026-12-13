import Foundation

/// Work ▸ Next on the approved design (#8763, #8584 pages spec): the Autopilot card on top, one
/// row per epic with at most one fix, and a link to another project's item, which opens that
/// project's window (one Mac window per project, #8556).
public extension WorkNext {
    /// The Autopilot card's four states: On; On, high priority and above; Paused (warning edge); Off.
    struct Card: Equatable, Sendable {
        public enum Kind: Equatable, Sendable { case on, high, paused, off }
        public var kind: Kind
        /// "Autopilot: On", "Autopilot: Paused for 2 h".
        public var head: String
        /// What it does now, in one sentence or two.
        public var line: String
        /// The card's one button: **Resume** when paused, **Turn Autopilot on…** when off.
        public var action: Fix?
        /// A link under the line: the pause's fix (Open Fix main), when there is one.
        public var link: Fix?
    }

    static let cardActivity = "Autopilot activity"
    static let cardOffLine = "Nothing starts on its own. The order is still shown."
    static let cardHighLine = "Starts epics at high priority or above."
    static let cardModeHelp = "What Autopilot starts in this project. It changes at once."
    static let cardSetFailed = "Could not change Autopilot"

    /// The segmented control's words: On · High and above · Off.
    static func cardModeTitle(_ mode: DaemonAPI.AutopilotMode) -> String {
        switch mode {
        case .lowest: "On"
        case .high: "High and above"
        case .off: "Off"
        default: AutopilotWords.title(of: mode)
        }
    }

    /// The card, or nil when Autopilot was not read: Next does not depend on it.
    static func card(_ status: DaemonAPI.AutopilotStatus?, starts: DaemonAPI.ForgeNextRow?,
                     log: DaemonAPI.AutopilotLog?, now: Date = Date()) -> Card? {
        guard let status else { return nil }
        if status.mode == .off {
            return Card(kind: .off, head: "Autopilot: Off", line: cardOffLine, action: .turnOn)
        }
        if let paused = folderPause(status) {
            let why = pausedReason(paused.reason)
            let red = why.hasPrefix("main has been red") || why == mainRed
            let line = red ? "Main is broken. Autopilot starts nothing until Fix main is done."
                : "Autopilot starts nothing while it waits: \(why)."
            return Card(kind: .paused, head: "Autopilot: Paused for \(span(paused.since, now: now))", line: line,
                        action: .resume(ref: paused.ref),
                        link: fixes(red ? mainRed : why, ref: nil, main: autopilotRow(status, "main")).first)
        }
        var parts: [String] = []
        if let entry = log?.entries.first {
            parts.append(latestDecision(entry, lastRun: status.lastRunAt, now: now))
        } else {
            parts.append(status.lastRunAt.map { "Last run \(LastUpdate.age(since: $0, now: now))" } ?? "Not run yet")
        }
        if let starts {
            parts.append("starts \(number(starts.item.node.ref)) \(starts.item.title) next, when a place is free")
        }
        if let room = status.room { parts.append(roomWords(room)) }
        let line = parts.joined(separator: " · ") + "."
        if status.mode == .high {
            return Card(kind: .high, head: "Autopilot: On, high priority and above", line: "\(cardHighLine) \(line)")
        }
        return Card(kind: .on, head: "Autopilot: On", line: line)
    }

    /// The pause of the whole folder (main red), the oldest first; an epic's own pause is on its row.
    static func folderPause(_ status: DaemonAPI.AutopilotStatus) -> DaemonAPI.AutopilotRow? {
        status.rows.filter { $0.state == .paused && !epicPause($0.reason) }.min { $0.since < $1.since }
    }

    /// A row's one fix (#8584: at most one). A blocker in another project has none: its link
    /// in the detail line opens that project's window.
    static func fix(_ state: State?, _ row: DaemonAPI.ForgeNextRow, status: DaemonAPI.AutopilotStatus?,
                    blockerElsewhere: Bool = false) -> Fix? {
        fixes(state, row, status: status).first { fix in
            if blockerElsewhere, case .goTo = fix { return false }
            return true
        }
    }

    /// The line under an epic's title: the reasons for its place and its children closed, as
    /// "priority high · L · 7 of 12 children closed". The number is beside the title.
    static func detailLine(_ row: DaemonAPI.ForgeNextRow) -> String {
        var parts: [String] = []
        let why = reasons(row)
        if !why.isEmpty { parts.append(why) }
        if let p = row.item.progress, p.total > 0 { parts.append("\(p.done) of \(p.total) children closed") }
        return parts.joined(separator: " · ")
    }

    /// The project of another window whose folder reads an item's repo (#8763).
    struct OtherProject: Equatable, Sendable {
        public var name: String
        /// One of its folders that reads the repo: its window opens at the item.
        public var host: MachineRef
        public var path: String

        public init(name: String, host: MachineRef, path: String) {
            self.name = name
            self.host = host
            self.path = path
        }

        /// "ops#88": the project's name and the item's number.
        public func words(_ ref: String) -> String { name + WorkNext.number(ref) }

        /// The help tag names the project, and says where a press goes.
        public func help(_ ref: String, title: String) -> String {
            let head = title.isEmpty ? words(ref) : "\(words(ref)) · \(title)"
            return "\(head)\nIn the project \(name), not in this window. Opens it in the \(name) window."
        }
    }

    /// A row blocked by another project's item: "Waits: blocker", and "ops#88 is open" under it.
    /// Nil when the row does not wait for a blocker.
    static func elsewhere(_ state: State?, _ other: OtherProject, ref: String) -> (words: String, detail: String)? {
        guard case let .waits(why, _) = state, why.hasPrefix("blocked") else { return nil }
        return ("Waits: blocker", "\(other.words(ref)) is open")
    }

    /// The project another than `mine` that reads `ref`'s repo, from each machine's `forge/sources`.
    /// Nil when one of `mine`'s folders reads it, when no project's folder does, or with no `mine`
    /// (a window with every project): then the item is this window's to open.
    static func otherProject(_ ref: String, mine: WorkList.Project?, projects: [WorkList.Project],
                             sources: [(host: MachineRef, sources: [DaemonAPI.ForgeSource])]) -> OtherProject? {
        guard let mine else { return nil }
        let repo = WorkList.repo(of: ref).lowercased()
        var found: OtherProject?
        for (host, list) in sources {
            for source in list where source.source.lowercased() == repo {
                guard let path = source.folder, !path.isEmpty else { continue }
                let key = WorkList.folderKey(host: host, path: path)
                if mine.folders.contains(key) { return nil }
                if found == nil, let owner = projects.first(where: { $0.folders.contains(key) && $0.folders != mine.folders }) {
                    found = OtherProject(name: owner.name, host: host, path: path)
                }
            }
        }
        return found
    }
}
