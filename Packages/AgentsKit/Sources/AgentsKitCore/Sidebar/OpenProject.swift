import Foundation
import Observation

/// One project opened on this Mac (#8732): what File ▸ Open Recent and the Open Project
/// window's Recent group list. The name is kept so a project that is gone still has one.
public struct RecentProject: Codable, Hashable, Sendable {
    public let key: ProjectWindowKey
    public var name: String
    public var openedAt: Date

    public init(key: ProjectWindowKey, name: String, openedAt: Date) {
        self.key = key
        self.name = name
        self.openedAt = openedAt
    }
}

/// The projects opened last on this Mac, the newest first (#8732): at most `limit`, kept in
/// the window's defaults. A project window notes its project when it opens; Clear Menu
/// empties the list; a project that was removed leaves it (#8730).
@MainActor
@Observable
public final class RecentProjects {
    /// File ▸ Open Recent lists the last 10 projects (the design system, Menu bar).
    public nonisolated static let limit = 10
    public nonisolated static let defaultsKey = "recentProjects"

    public private(set) var entries: [RecentProject]
    @ObservationIgnored private let defaults: UserDefaults?

    public init(defaults: UserDefaults?) {
        self.defaults = defaults
        if let data = defaults?.data(forKey: Self.defaultsKey),
           let kept = try? JSONDecoder().decode([RecentProject].self, from: data) {
            entries = Array(kept.prefix(Self.limit))
        } else {
            entries = []
        }
    }

    /// `key` was opened now: it goes first, with its name.
    public func note(_ key: ProjectWindowKey, name: String, at date: Date = Date()) {
        var next = entries.filter { $0.key != key }
        next.insert(RecentProject(key: key, name: name, openedAt: date), at: 0)
        set(Array(next.prefix(Self.limit)))
    }

    /// The project's name changed: it keeps its place.
    public func rename(_ key: ProjectWindowKey, to name: String) {
        guard let at = entries.firstIndex(where: { $0.key == key }), entries[at].name != name, !name.isEmpty else { return }
        var next = entries
        next[at].name = name
        set(next)
    }

    /// The project was removed (#8730): it leaves the list.
    public func forget(_ key: ProjectWindowKey) {
        guard entries.contains(where: { $0.key == key }) else { return }
        set(entries.filter { $0.key != key })
    }

    /// Open Recent ▸ Clear Menu.
    public func clear() { set([]) }

    private func set(_ next: [RecentProject]) {
        entries = next
        if let data = try? JSONEncoder().encode(next) {
            // store-bounds: kind=key-value; count=10; age=until-deleted; action=refuse; record=1KiB; applied=on write, the oldest dropped past `limit`
            defaults?.set(data, forKey: Self.defaultsKey)
        }
    }
}

/// The Open Project window's list and File ▸ Open Recent (#8732, `docs/reference/design-system.md`,
/// "Open Project… (⌘O)"): the projects with a window first (**Open**), then the others
/// (**Recent**), the last opened first.
public enum OpenProjectList {
    /// Whether a project can be opened.
    public enum Availability: Hashable, Sendable {
        case available
        /// Every machine of it is offline, or none of its folders is known yet: it still opens,
        /// with the offline banner and its last rows (#8730).
        case offline
        /// It was removed: it shows, and cannot be chosen.
        case gone
    }

    public struct Row: Identifiable, Hashable, Sendable {
        public let key: ProjectWindowKey
        public let name: String
        /// "3 folders · This Mac, build-01".
        public let detail: String
        /// It has a window now: the chip Open, and the primary is Show Window.
        public let isOpen: Bool
        public let availability: Availability
        public let openedAt: Date?

        public var id: ProjectWindowKey { key }
        public var canOpen: Bool { availability != .gone }

        public init(key: ProjectWindowKey, name: String, detail: String, isOpen: Bool,
                    availability: Availability, openedAt: Date?) {
            self.key = key
            self.name = name
            self.detail = detail
            self.isOpen = isOpen
            self.availability = availability
            self.openedAt = openedAt
        }
    }

    /// The two groups of the window.
    public struct Lists: Equatable, Sendable {
        public var open: [Row]
        public var recent: [Row]
        public var all: [Row] { open + recent }

        public init(open: [Row], recent: [Row]) {
            self.open = open
            self.recent = recent
        }
    }

    /// Every project this Mac knows (`groups`, one per project) and every recent one.
    /// - Parameters:
    ///   - name: a group's project name, as the sidebar says it.
    ///   - machine: a machine's label ("This Mac", "build-01").
    ///   - open: the projects with a window now.
    ///   - projectIDs: every project's id from the control plane's last read; nil before one.
    ///   - foldersLoaded: whether this Mac's folder list has been read.
    ///   - offline: whether a machine is offline.
    public static func lists(groups: [SidebarProjects.Group], name: (SidebarProjects.Group) -> String,
                             machine: (MachineRef) -> String, open: Set<ProjectWindowKey>,
                             recents: [RecentProject], projectIDs: Set<String>?, foldersLoaded: Bool,
                             offline: (MachineRef) -> Bool) -> Lists {
        let opened = Dictionary(recents.map { ($0.key, $0.openedAt) }, uniquingKeysWith: { first, _ in first })
        var rows: [Row] = groups.map { group in
            let key = ProjectWindowKey(group.main)
            let hosts = machines(group.folders.map(\.host))
            let allOffline = !hosts.isEmpty && hosts.allSatisfy(offline)
            return Row(key: key, name: name(group), detail: detail(folders: group.folders.count, machines: hosts.map(machine)),
                       isOpen: open.contains(key), availability: allOffline ? .offline : .available,
                       openedAt: opened[key])
        }
        let known = Set(rows.map(\.key))
        for recent in recents where !known.contains(recent.key) {
            let availability = availability(of: recent.key, projectIDs: projectIDs, foldersLoaded: foldersLoaded)
            rows.append(Row(key: recent.key, name: recent.name, detail: Words.detail(availability),
                            isOpen: open.contains(recent.key) && availability != .gone,
                            availability: availability, openedAt: recent.openedAt))
        }
        let byName: (Row, Row) -> Bool = { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
        let openRows = rows.filter(\.isOpen).sorted(by: byName)
        let others = rows.filter { !$0.isOpen }
        let lastOpened = others.filter { $0.openedAt != nil }.sorted { ($0.openedAt ?? .distantPast) > ($1.openedAt ?? .distantPast) }
        let never = others.filter { $0.openedAt == nil }.sorted(by: byName)
        return Lists(open: openRows, recent: lastOpened + never)
    }

    /// A recent project that no folder here is in: removed when the control plane no longer
    /// has it (or, for a folder alone, when this Mac's folders are read and it is not one),
    /// else offline.
    static func availability(of key: ProjectWindowKey, projectIDs: Set<String>?, foldersLoaded: Bool) -> Availability {
        switch key {
        case .project(let id):
            guard let projectIDs else { return .offline }
            return projectIDs.contains(id) ? .offline : .gone
        case .folder(let folder):
            return foldersLoaded && folder.host == .mac ? .gone : .offline
        }
    }

    /// The rows whose name or machines hold every word of `query`, in their order. A folder
    /// name is not searched. The Welcome window searches the same way (#8889).
    public static func filter(_ rows: [Row], _ query: String) -> [Row] {
        rows.filter { matches(name: $0.name, detail: $0.detail, query: query) }
    }

    /// Whether a project's name, or its row's second line (its machines), holds every word of
    /// `query`, case and accents aside. An empty query matches.
    public static func matches(name: String, detail: String, query: String) -> Bool {
        let text = "\(name) \(detail)"
        return query.split(whereSeparator: \.isWhitespace).allSatisfy {
            text.range(of: String($0), options: [.caseInsensitive, .diacriticInsensitive]) != nil
        }
    }

    /// File ▸ Open Recent: the projects opened last, at most `RecentProjects.limit`, by name.
    public static func recentMenu(_ lists: Lists) -> [Row] {
        Array(lists.all.filter { $0.openedAt != nil }
            .sorted { ($0.openedAt ?? .distantPast) > ($1.openedAt ?? .distantPast) }
            .prefix(RecentProjects.limit))
            .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    /// The row's second line: "1 folder · This Mac", "3 folders · This Mac, build-01, build-02".
    public static func detail(folders: Int, machines: [String]) -> String {
        let count = folders == 1 ? "1 folder" : "\(folders) folders"
        return machines.isEmpty ? count : "\(count) · \(machines.joined(separator: ", "))"
    }

    /// Each machine once, in the order its first folder is.
    private static func machines(_ hosts: [MachineRef]) -> [MachineRef] {
        var seen = Set<MachineRef>()
        return hosts.filter { seen.insert($0).inserted }
    }

    /// The words of the Open Project window and Open Recent, as the design system has them.
    public enum Words {
        public static let title = "Open Project"
        public static let menuItem = "Open Project…"
        public static let openRecent = "Open Recent"
        public static let clearMenu = "Clear Menu"
        public static let openGroup = "Open"
        public static let recentGroup = "Recent"
        /// The chip of a project that has a window.
        public static let openChip = "Open"
        public static let showWindow = "Show Window"
        public static let open = "Open"
        public static let cancel = "Cancel"
        public static let search = "Search Projects"
        public static let newProject = ProjectWords.newProject
        public static let emptyTitle = "No Projects Yet"
        public static let emptyDetail = "A project is one or more folders on your machines."
        public static let noMatchDetail = "Projects are named by you. A folder name is not searched."
        public static let failedLine = "Could not read your projects"
        public static let failedDetail = "The control plane did not answer. These are the projects this Mac knows."
        public static let tryAgain = "Try Again"
        public static let goneHelp = "This project was removed, so it cannot be opened."
        public static let offlineHelp = "Its machines are offline. It opens with the sessions it had when it was last open."

        public static func noMatch(_ query: String) -> String {
            "No project matches “\(query.trimmingCharacters(in: .whitespacesAndNewlines))”"
        }

        /// Under a search: "1 of 5 projects".
        public static func matches(_ shown: Int, of total: Int) -> String {
            "\(shown) of \(total) \(total == 1 ? "project" : "projects")"
        }

        /// The second line of a recent project that no folder here is in.
        static func detail(_ availability: Availability) -> String {
            switch availability {
            case .available: ""
            case .offline: "Offline"
            case .gone: "Removed"
            }
        }

        /// What VoiceOver says: "docs, project, 1 folder · This Mac, open".
        public static func spoken(_ row: Row) -> String {
            var parts = [row.name, "project", row.detail]
            if row.isOpen { parts.append("open") }
            return parts.filter { !$0.isEmpty }.joined(separator: ", ")
        }
    }
}
