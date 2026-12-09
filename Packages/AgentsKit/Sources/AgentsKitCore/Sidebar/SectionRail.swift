import Foundation

/// The section rail of a project's window (#8564, epic #8559): eight sections at the left, and
/// the sidebar lists one of them. Behind the `section-rail` flag (#8557). What the rail and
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

    /// The section a window keeps (#8557): its stored words, or Sessions.
    public static func section(stored: String) -> Section { Section(rawValue: stored) ?? first }

    /// What VoiceOver says after an item's name: the rail is a tab group (#8558).
    public static func position(of section: Section) -> String {
        let all = Section.allCases
        let index = (all.firstIndex(of: section) ?? 0) + 1
        return "tab \(index) of \(all.count)"
    }

    /// The number of a section's key (#8740): ⌘1 is Sessions, ⌘8 is Status, in the rail's order.
    public static func keyNumber(of section: Section) -> Int {
        (Section.allCases.firstIndex(of: section) ?? 0) + 1
    }

    /// The section `offset` places from `section`, round the ends (#8740): ⌃Tab is +1 and
    /// ⌃⇧Tab is −1 while the list has the keyboard.
    public static func section(from section: Section, by offset: Int) -> Section {
        let all = Section.allCases
        let at = all.firstIndex(of: section) ?? 0
        return all[((at + offset) % all.count + all.count) % all.count]
    }

    /// The section to show when something picks `pick` from outside the list (a notification,
    /// a menu, a link), or nil to stay where the rail is. Workflows, artifacts and connectors
    /// have sections of their own (#8909), not rows of a folder in Sessions.
    public static func home(of pick: SidebarItem?) -> Section? {
        pick.map { ProjectWindowTitle.section(of: $0) }
    }

    /// A rail item's badge (#8565): a number on Sessions and Machines, a dot on Status. Each
    /// counts only the window's project; Work and Reports have none.
    public enum Badge: Hashable, Sendable {
        /// How many wait on the person: a ring in `tint.attention`.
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
    /// `machines`: this project's machines that need something. `status`: the Status dot.
    public static func badge(of section: Section, sessions: Int, machines: Int, status: Badge.Dot?) -> Badge? {
        switch section {
        case .sessions: sessions > 0 ? .count(sessions) : nil
        case .machines: machines > 0 ? .count(machines) : nil
        case .status: status.map(Badge.dot)
        // Reports keeps today's dot on its Cost row until the daily limit moves to Status (#8774).
        // Workflows, Artifacts and Connectors (#8909): what waits there shows in Needs you and on its row.
        case .work, .workflows, .artifacts, .connectors, .reports: nil
        }
    }

    /// What VoiceOver says for an item: "Sessions, 2 need you", or its name alone.
    public static func label(of section: Section, badge: Badge?) -> String {
        badge.map { "\(section.rawValue), \($0.words)" } ?? section.rawValue
    }

    /// The Status dot (#8565): red when no runtime works, orange when an allowance is low, as
    /// Status ▸ Runtimes' row says. Nil until the runtimes have been read: not known is not a warning.
    public static func statusDot(_ tally: RuntimeTally?) -> Badge.Dot? {
        guard let tally else { return nil }
        if tally.noneWorking { return Badge.Dot(tone: .failure, words: tally.noneWords) }
        return tally.lowWords.map { Badge.Dot(tone: .warning, words: $0) }
    }

    /// The foot line of the list: "shop · 2 folders · 40 sessions".
    public static func foot(project: String, folders: Int, sessions: Int) -> String {
        [project,
         folders == 1 ? "1 folder" : "\(folders) folders",
         sessions == 1 ? "1 session" : "\(sessions) sessions"].joined(separator: " · ")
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

    /// The rows of each group, in order. The Dashboard is not in Team: it is being removed (#8894).
    public static func rows(_ group: Group) -> [Row] {
        switch group {
        case .plan:
            [.list(.goals), .list(.next), .list(.lanes), .list(.timeline), .list(.autopilot)]
        case .forge:
            [.list(.issue), .list(.pr), .list(.release), .list(.deploy)]
        case .team:
            [.messages, .docs]
        }
    }
}

/// Workflows' list in the rail (#8909): the project's live workflows, a group for each
/// folder's own (by the folder's name when the project has several), then the person's own
/// once, then a row for each folder's archived workflows.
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

    /// The heading of the person's own workflows.
    public static let userTitle = "User workflows"
    /// The heading of a folder's own workflows when the project has one folder.
    public static let folderTitle = "Folder workflows"

    /// The groups of `folders` (each with its name), in order, with `workflows` of each.
    /// A workflow of the person's, listed by every folder on its machine, is listed once,
    /// in the first folder that has it. An empty group is left out.
    public static func groups(_ folders: [(key: FolderKey, label: String)],
                              workflows: (FolderKey) -> [WorkflowSummary]) -> [Group] {
        var own: [Group] = []
        var user: [WorkflowSummary] = []
        var userFolder: FolderKey?
        var seen = Set<String>()
        for folder in folders {
            let live = workflows(folder.key).filter { !$0.isArchived }
            let mine = live.filter { $0.scope != "user" }
            if !mine.isEmpty {
                own.append(Group(title: folders.count == 1 ? folderTitle : folder.label, folder: folder.key, rows: mine))
            }
            for flow in live where flow.scope == "user" && seen.insert("\(folder.key.host.rawValue)|\(flow.workflowID)").inserted {
                user.append(flow)
                userFolder = userFolder ?? folder.key
            }
        }
        if let userFolder, !user.isEmpty { own.append(Group(title: userTitle, folder: userFolder, rows: user)) }
        return own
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

/// Machines' list in the rail (#8558): the machines with this project's folders, then the
/// others, folded.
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

/// Sessions' list in the rail (#8738): the smart groups, then a group for each folder, each
/// drawn with `PaperGroupHeader` (#8583).
public enum SessionsSectionList {
    /// A folder's header names its machine: "web · This Mac".
    public static func folderTitle(folder: String, machine: String) -> String {
        "\(folder) · \(machine)"
    }

    /// A folded group's contents on one line: "1 working · 1 unread", or nil with neither.
    /// What needs you is the header's hand and number, not these words.
    public static func foldedLine(working: Int, unread: Int) -> String? {
        let parts = [working > 0 ? "\(working) working" : nil, unread > 0 ? "\(unread) unread" : nil].compactMap(\.self)
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// What the defaults keep under `SidebarSmartRow.offDefaultsKey` once a smart group's
    /// menu hides `row`; the same when the group is one that is always on.
    public static func hiding(_ row: SidebarSmartRow, off raw: String) -> String {
        guard row.canTurnOff else { return raw }
        return SidebarSmartRow.off(on: SidebarSmartRow.on(off: raw).subtracting([row]))
    }
}

/// The keys of a chat question's options (#8740). Without the rail they are ⌘1 to ⌘9. With
/// `section-rail` on, ⌘1 to ⌘8 are the rail's sections, so the options take ⌥1 to ⌥9, as on
/// the web, and only on a question of 3 or more options: with fewer, ⌥1 types in the prompt.
public enum AskOptionKeys {
    /// The least options for ⌥1…⌥9 with the rail.
    public static let least = 3

    /// Whether the option at `index` (from 0) of `count` has a key.
    public static func hasKey(index: Int, of count: Int, rail: Bool) -> Bool {
        guard (0..<9).contains(index) else { return false }
        return !rail || count >= least
    }
}
