import Foundation

/// **Start in** (⌃⌘P, #8746): where a new session in a project's
/// window starts. The project's folders are headers and the machines that have each one are
/// its rows, so one choice sets the folder and the machine (#8586, "Decided"). An offline
/// machine stays in the list, off. A project with one folder on one machine has no menu.
public enum StartIn {
    /// File ▸ Start In… (⌃⌘P).
    public static let menuItem = "Start In…"
    /// The pill's name and the list's heading.
    public static let heading = "Start in"

    /// One machine that has a folder: a row of the picker.
    public struct Row: Equatable, Sendable, Identifiable {
        public let key: FolderKey
        /// "This Mac", "build-01".
        public let machine: String
        /// Where the folder is on that machine: `~/code/shop/web` on this Mac.
        public let path: String
        public let isOffline: Bool
        public var id: String { key.stored }
        /// This Mac's laptop, else a server.
        public var icon: String { key.host == .mac ? "laptopcomputer" : "server.rack" }

        public init(key: FolderKey, machine: String, path: String, isOffline: Bool) {
            self.key = key
            self.machine = machine
            self.path = path
            self.isOffline = isOffline
        }
    }

    /// One folder of the project, by name, with the machines that have it.
    public struct Folder: Equatable, Sendable, Identifiable {
        public let name: String
        public let rows: [Row]
        public var id: String { name }

        public init(name: String, rows: [Row]) {
            self.name = name
            self.rows = rows
        }
    }

    /// The project's `folders` (in the sidebar's order: the main one first) as the picker
    /// lists them: grouped by name in the order each name first comes, archived ones left out.
    public static func folders(_ folders: [DaemonAPI.FolderSummary], machine: (MachineRef) -> String,
                               isOffline: (MachineRef) -> Bool,
                               home: String = NSHomeDirectory()) -> [Folder] {
        var names: [String] = []
        var rows: [String: [Row]] = [:]
        for summary in folders where !summary.folder.isArchived {
            if rows[summary.name] == nil { names.append(summary.name) }
            let row = Row(key: summary.key, machine: machine(summary.host),
                          path: path(summary.folder.folder, on: summary.host, home: home),
                          isOffline: isOffline(summary.host))
            if rows[summary.name]?.contains(where: { $0.key == row.key }) != true {
                rows[summary.name, default: []].append(row)
            }
        }
        return names.map { Folder(name: $0, rows: rows[$0] ?? []) }
    }

    /// Whether the pill opens a menu: only when there is more than one place to start.
    public static func hasMenu(_ folders: [Folder]) -> Bool {
        folders.reduce(0) { $0 + $1.rows.count } > 1
    }

    /// A machine holds more than one of the folders: only then is a folder pill needed
    /// beside the Machine pill, in New session in background (#10394).
    public static func hasSeveralOnOneMachine(_ folders: [FolderKey]) -> Bool {
        Set(folders.map(\.host)).count < folders.count
    }

    /// The row of `key`, if it is one of the picker's.
    public static func row(_ key: FolderKey?, in folders: [Folder]) -> (folder: Folder, row: Row)? {
        guard let key else { return nil }
        for folder in folders {
            if let row = folder.rows.first(where: { $0.key == key }) { return (folder, row) }
        }
        return nil
    }

    /// The pill's words: "web · This Mac"; in a window under 860 pt, "web" (#8586).
    public static func title(folder: String, machine: String, isNarrow: Bool) -> String {
        isNarrow ? folder : "\(folder) · \(machine)"
    }

    /// The pill's help tag: all of it, also when the pill is cut.
    public static func help(folder: String, row: Row, hasMenu: Bool) -> String {
        let place = "Starts in \(folder) on \(row.machine), \(row.path)"
        return hasMenu ? "\(place). Start in… (⌃⌘P)" : place
    }

    /// What VoiceOver says for a row: "web, This Mac, selected"; an off one "build-02 offline, dimmed".
    public static func spoken(folder: String, row: Row, isChosen: Bool) -> String {
        if row.isOffline { return "\(folder), \(row.machine) offline, dimmed" }
        return isChosen ? "\(folder), \(row.machine), selected" : "\(folder), \(row.machine)"
    }

    /// The foot of the list: "Only folders of shop".
    public static func foot(project: String) -> String { "Only folders of \(project)" }

    /// A path on this Mac starts at `~` when it is under the home folder; a server's is as it is.
    static func path(_ url: URL, on host: MachineRef, home: String) -> String {
        let path = url.path(percentEncoded: false)
        guard host == .mac, !home.isEmpty else { return path }
        let trimmedHome = home.hasSuffix("/") ? String(home.dropLast()) : home
        if path == trimmedHome { return "~" }
        if path.hasPrefix(trimmedHome + "/") { return "~" + path.dropFirst(trimmedHome.count) }
        return path
    }
}
