import Foundation

/// The section rail of a project's window (#8564, epic #8559): eight sections at the left, and
/// the sidebar lists one of them (#8557). What the rail and
/// its lists decide, apart from how they are drawn (`docs/reference/design-system.md`, Layout).
public enum SectionRail {
    public typealias Section = ProjectWindowTitle.Section

    /// Under this width the list hides on its own and the rail stays: 56 + 290 + a 500 pt chat
    /// is the smallest width where the chat can still be read (#8558).
    public static let narrowWidth: Double = 860

    /// Whether a window of `width` is narrow: the list shows over the page, from the rail.
    public static func isNarrow(_ width: Double) -> Bool { width > 0 && width < narrowWidth }

    /// The section a window opens to when it keeps none.
    public static let first: Section = .sessions

    /// The Mac's sections (#10025): every one but Status, whose pages moved to Settings and
    /// whose Events page left the Mac. The Remote keeps Status until its port.
    public static let macSections: [Section] = Section.allCases.filter { $0 != .status }

    /// The section a window keeps (#8557): its stored words, or Sessions, among `sections`.
    public static func section(stored: String, in sections: [Section] = Section.allCases) -> Section {
        Section(rawValue: stored).flatMap { sections.contains($0) ? $0 : nil } ?? first
    }

    /// What VoiceOver says after an item's name: the rail is a tab group (#8558).
    public static func position(of section: Section, in sections: [Section] = Section.allCases) -> String {
        let all = sections
        let index = (all.firstIndex(of: section) ?? 0) + 1
        return "tab \(index) of \(all.count)"
    }

    /// The number of a section's key (#8740): ⌘1 is Sessions, ⌘8 is Status, in the rail's order.
    public static func keyNumber(of section: Section, in sections: [Section] = Section.allCases) -> Int {
        (sections.firstIndex(of: section) ?? 0) + 1
    }

    /// The section `offset` places from `section`, round the ends (#8740): ⌃Tab is +1 and
    /// ⌃⇧Tab is −1 while the list has the keyboard.
    public static func section(from section: Section, by offset: Int,
                               in sections: [Section] = Section.allCases) -> Section {
        let all = sections
        let at = all.firstIndex(of: section) ?? 0
        return all[((at + offset) % all.count + all.count) % all.count]
    }

    /// The section to show when something picks `pick` from outside the list (a notification,
    /// a menu, a link), or nil to stay where the rail is. Workflows, artifacts and connectors
    /// have sections of their own (#8909), not rows of a folder in Sessions.
    /// A section not among `sections` (Status on the Mac, #10025) is nil.
    public static func home(of pick: SidebarItem?, in sections: [Section] = Section.allCases) -> Section? {
        pick.map { ProjectWindowTitle.section(of: $0) }.flatMap { sections.contains($0) ? $0 : nil }
    }

    /// A rail item's badge (#8565): a number on Sessions and Machines, a dot on Status. Each
    /// counts only the window's project; Work and Reports have none.
    public enum Badge: Hashable, Sendable {
        /// How many are in the badge: a ring in `tint.attention`.
        case count(Int)
        /// A dot in the failure or warning tint, with its reason in words.
        case dot(Dot)

        public struct Dot: Hashable, Sendable {
            public enum Tone: Hashable, Sendable { case warning, failure }
            public let tone: Tone
            /// The reason, for the help tag and VoiceOver. A row in Status says it too.
            public let words: String

            public init(tone: Tone, words: String) {
                self.tone = tone
                self.words = words
            }
        }

        /// The ring's words: the count, "99+" over 99.
        public static func ring(_ count: Int) -> String { count > 99 ? "99+" : "\(count)" }

        /// What the help tag and VoiceOver say after the name: "2 need you", or the dot's reason.
        public var words: String {
            switch self {
            case .count(let count): count == 1 ? "1 needs you" : "\(count) need you"
            case .dot(let dot): dot.words
            }
        }
    }

    /// The badge of `section`, or nil for none. `sessions`: the project's Needs you rows and
    /// its Ask cards, with the machine and account cards that every window counts (#8731).
    /// `machines`: this project's machines whose row says "Waiting for you" (#9498). `status`: the Status dot.
    public static func badge(of section: Section, sessions: Int, machines: Int, status: Badge.Dot?) -> Badge? {
        switch section {
        case .sessions: sessions > 0 ? .count(sessions) : nil
        case .machines: machines > 0 ? .count(machines) : nil
        case .status: status.map(Badge.dot)
        // Reports has no dot: the daily limit is app-wide, so its warning is the Status dot (#8774).
        // Workflows, Artifacts and Connectors (#8909): what waits there shows in Needs you and on its row.
        case .work, .workflows, .artifacts, .connectors, .reports: nil
        }
    }

    /// What the + at the top of a section's list adds (#9329): that section's own thing. ⌘N
    /// stays New session in every section (the File menu has it).
    public enum Add: Hashable, Sendable, CaseIterable {
        case session, workflow, connector, machine

        /// The + button's help tag and VoiceOver label.
        public var title: String {
            switch self {
            case .session: "New session"
            case .workflow: "New Workflow\u{2026}"
            case .connector: "Add Connector\u{2026}"
            case .machine: "Add a machine"
            }
        }
    }

    /// Counts from the folders and machines of the project in view. Terminal requests and
    /// runtime status belong to Welcome. A machine counts once, even if it has several folders.
    @MainActor
    public static func projectBadges(work: AgentsModel, folders: [FolderKey], machines: [MachineRef],
                                     smartRows: Set<SidebarSmartRow>,
                                     machinesAvailable: Bool = true) -> [Section: Badge] {
        guard !folders.isEmpty else { return [:] }
        let sessions = SidebarSmartRow.needsYou.count(in: work, folders: folders, on: smartRows,
                                                      includesTerminalRequests: false)
        let count = machinesAvailable ? MachinesSectionList.split(machines, projectHosts: Set(folders.map(\.host))).project.count : 0
        return [.sessions, .machines].reduce(into: [:]) { badges, section in
            badges[section] = badge(of: section, sessions: sessions, machines: count, status: nil)
        }
    }

    /// The + of `section`, or nil where there is nothing to add: Work, Artifacts, Reports and
    /// Status (#9329). `canAddConnector` is false when the project's connectors are read on
    /// another machine: the catalogue writes this Mac's files only (#1336).
    public static func add(in section: Section, canAddConnector: Bool = true) -> Add? {
        switch section {
        case .sessions: .session
        case .workflows: .workflow
        case .connectors: canAddConnector ? .connector : nil
        case .machines: .machine
        case .work, .artifacts, .reports, .status: nil
        }
    }

    /// What VoiceOver says for an item: "Sessions, 2 need you", or its name alone.
    public static func label(of section: Section, badge: Badge?, countsAllMachines: Bool = false) -> String {
        if countsAllMachines, section == .machines, case .count(let count) = badge {
            return count == 1 ? "Machines, 1 machine" : "Machines, \(count) machines"
        }
        return badge.map { "\(section.rawValue), \($0.words)" } ?? section.rawValue
    }

    /// Red when a runtime list confirms that none can start. A low runtime allowance can still
    /// show an orange warning. Daily cost limits are shown on the Runtimes detail page.
    public static func statusDot(_ tally: RuntimeTally?, updateFailed: Bool = false) -> Badge.Dot? {
        guard !updateFailed, let tally else { return nil }
        if tally.noneWorking { return Badge.Dot(tone: .failure, words: tally.noneWords) }
        return tally.lowWords.map { Badge.Dot(tone: .warning, words: $0) }
    }

    /// The foot line of the list: "shop · 2 folders · 40 sessions".
    public static func foot(project: String, folders: Int, sessions: Int) -> String {
        [project,
         folders == 1 ? "1 folder" : "\(folders) folders",
         sessions == 1 ? "1 session" : "\(sessions) sessions"].joined(separator: " · ")
    }

    /// The foot's sessions (#9330): the folders' own counts, archived left out, so a search that
    /// holds more archived sessions does not change it. O(folders).
    public static func sessionCount(_ folders: [DaemonAPI.FolderSummary]) -> Int {
        folders.reduce(0) { total, folder in
            total + folder.counts.reduce(0) { $0 + ($1.key == .archived ? 0 : $1.value) }
        }
    }
}

/// Work's list in the rail (#8558): three groups, each a row per page.
public enum WorkSectionList {
    public enum Group: String, CaseIterable, Sendable {
        case plan = "Plan"
        case forge = "Forge"
        case team = "Team"
    }

    /// One row: a Work list, or Messages or Docs.
    public enum Row: Hashable, Sendable {
        case list(WorkList.Kind)
        case messages
        case docs

        public var item: SidebarItem {
            switch self {
            case .list(let kind): .work(kind)
            case .messages: .messages
            case .docs: .docs
            }
        }
    }

    /// Counts one copy of each open item. A single forge may also know the total past this page.
    public static func openCount(_ answers: [DaemonAPI.ForgeList]) -> String {
        let count = Set(answers.flatMap(\.items).map(\.node.ref)).count
        let total = answers.count == 1 ? answers.first?.total : nil
        let more = total == nil && answers.contains { $0.cursor != nil }
        return "\(total ?? count)\(more ? "+" : "") open"
    }

    /// The rows of each group, in order. The Dashboard is not in Team: it is being removed (#8894).
    public static func rows(_ group: Group) -> [Row] {
        switch group {
        case .plan:
            [.list(.next), .list(.autopilot)]
        case .forge:
            [.list(.issue), .list(.pr), .list(.release), .list(.deploy)]
        case .team:
            [.messages, .docs]
        }
    }
}

/// Workflows' list in the rail (#8909): the project's live workflows, a group for each
/// folder's own (by the folder's name when the project has several), then a row for each
/// folder's archived workflows. The person's own workflows are not the project's: they are
/// in Welcome's Workflows section (#9548).
public enum WorkflowsSectionList {
    /// One group of rows: its heading, the folder its rows open in, and the workflows.
    public struct Group: Equatable, Sendable {
        public let title: String
        public let folder: FolderKey
        public let rows: [WorkflowSummary]

        public init(title: String, folder: FolderKey, rows: [WorkflowSummary]) {
            self.title = title
            self.folder = folder
            self.rows = rows
        }
    }

    /// The heading of the person's own workflows, in Welcome's Workflows section (#9548).
    public static let userTitle = "Your workflows"
    /// The heading of a folder's own workflows when the project has one folder.
    public static let folderTitle = "Folder workflows"

    /// The groups of `folders` (each with its name), in order, with their own live
    /// `workflows`. The person's own workflows are left out (#9218), as is an empty group.
    public static func groups(_ folders: [(key: FolderKey, label: String)],
                              workflows: (FolderKey) -> [WorkflowSummary]) -> [Group] {
        folders.compactMap { folder in
            let mine = workflows(folder.key).filter { $0.isListedLive && $0.scope != "user" }
            guard !mine.isEmpty else { return nil }
            return Group(title: folders.count == 1 ? folderTitle : folder.label, folder: folder.key, rows: mine)
        }
    }

    /// The person's own live workflows, for Welcome (#9218): each machine lists them in every
    /// folder, so each is listed once, in the first of `folders` that has it. Nil with none.
    public static func user(_ folders: [FolderKey], workflows: (FolderKey) -> [WorkflowSummary]) -> Group? {
        var rows: [WorkflowSummary] = []
        var first: FolderKey?
        var seen = Set<String>()
        for key in folders {
            for flow in workflows(key) where !flow.isArchived && flow.scope == "user"
                && seen.insert("\(key.host.rawValue)|\(flow.workflowID)").inserted {
                rows.append(flow)
                first = first ?? key
            }
        }
        guard let first else { return nil }
        return Group(title: userTitle, folder: first, rows: rows)
    }

    /// A folder's Archived Workflows row: the folder, and how many it has.
    public struct Archived: Hashable, Sendable {
        public let folder: FolderKey
        public let count: Int
    }

    /// How many archived workflows each folder has, for its Archived Workflows row; folders
    /// with none are left out.
    public static func archived(_ folders: [FolderKey], workflows: (FolderKey) -> [WorkflowSummary]) -> [Archived] {
        folders.compactMap { key in
            let count = workflows(key).count(where: \.isArchived)
            return count > 0 ? Archived(folder: key, count: count) : nil
        }
    }
}

/// Machines' list in the rail (#8558): the machines with this project's folders. The others
/// are on Welcome's Machines (#9218).
public enum MachinesSectionList {
    /// `machines` split into this project's (those that hold one of `projectHosts`) and the
    /// others, each in the order given.
    public static func split(_ machines: [MachineRef], projectHosts: Set<MachineRef>)
        -> (project: [MachineRef], others: [MachineRef]) {
        (machines.filter(projectHosts.contains), machines.filter { !projectHosts.contains($0) })
    }

    /// A folded group's contents on one line: "build-01, devbox and 3 more".
    public static func folded(_ names: [String], shown: Int = 2) -> String {
        guard names.count > shown else { return names.joined(separator: ", ") }
        return names.prefix(shown).joined(separator: ", ") + " and \(names.count - shown) more"
    }
}

/// The keys of a chat question's options (#8740). ⌘1 to ⌘8 are the rail's sections, so the
/// options take ⌥1 to ⌥9, as on the web, and only on a question of 3 or more options: with
/// fewer, ⌥1 types in the prompt.
public enum AskOptionKeys {
    /// The least options for ⌥1…⌥9.
    public static let least = 3

    /// Whether the option at `index` (from 0) of `count` has a key.
    public static func hasKey(index: Int, of count: Int) -> Bool {
        guard (0..<9).contains(index) else { return false }
        return count >= least
    }
}
