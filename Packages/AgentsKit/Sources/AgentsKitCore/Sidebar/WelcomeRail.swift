import Foundation

/// The rail of Welcome to Dragon Rider (#9092, epic #8559): the same 56 pt
/// rail as a project's window (#8564), with four sections for the whole app. Projects lists recent projects,
/// Workflows lists personal workflows, Machines lists every machine, and Status shows app-wide pages.
public enum WelcomeRail {
    public enum Section: String, CaseIterable, Hashable, Sendable {
        case projects = "Projects"
        case workflows = "Workflows"
        case machines = "Machines"
        case status = "Status"

        /// The rail's icon: Lucide, by meaning, as the project rail's Machines and Status.
        public var icon: String {
            switch self {
            case .projects: "folder"
            case .workflows: "flowchart"
            case .machines: "desktopcomputer"
            case .status: "antenna.radiowaves.left.and.right"
            }
        }
    }

    /// The section the window opens to when it keeps none.
    public static let first: Section = .projects

    /// The Mac's sections (#10025): every one but Status, whose pages moved to Settings.
    /// The Remote keeps Status until its port.
    public static let macSections: [Section] = Section.allCases.filter { $0 != .status }

    /// The section the window keeps: its stored words, or Projects, among `sections`.
    public static func section(stored: String, in sections: [Section] = Section.allCases) -> Section {
        Section(rawValue: stored).flatMap { sections.contains($0) ? $0 : nil } ?? first
    }

    /// Counts for the Projects and Machines badges.
    public struct Needs: Equatable, Sendable {
        public let projectRequests: Int
        public let machines: Int
        public let askingCards: Int

        public init(projectRequests: Int, machines: Int, askingCards: Int) {
            self.projectRequests = projectRequests
            self.machines = machines
            self.askingCards = askingCards
        }

        public var projectsBadge: Int { projectRequests + askingCards }
    }

    /// What VoiceOver says after an item's name: the rail is a tab group.
    public static func position(of section: Section, in sections: [Section] = Section.allCases) -> String {
        let all = sections
        return "tab \((all.firstIndex(of: section) ?? 0) + 1) of \(all.count)"
    }

    /// The number of a section's key: ⌘1 is Projects, ⌘4 is Status.
    public static func keyNumber(of section: Section, in sections: [Section] = Section.allCases) -> Int {
        (sections.firstIndex(of: section) ?? 0) + 1
    }

    /// A section's badge (#8565's rules, across all projects): on Projects, every project's
    /// Needs you and account requests; on Machines, the machines that need attention;
    /// on Status, the runtimes' dot.
    public static func badge(of section: Section, needs: Needs,
                             status: SectionRail.Badge.Dot?) -> SectionRail.Badge? {
        switch section {
        case .projects: needs.projectsBadge > 0 ? .count(needs.projectsBadge) : nil
        case .workflows: nil
        case .machines: needs.machines > 0 ? .count(needs.machines) : nil
        case .status: status.map(SectionRail.Badge.dot)
        }
    }

    /// What VoiceOver says for an item: "Projects, 2 need you", or its name alone.
    public static func label(of section: Section, badge: SectionRail.Badge?) -> String {
        badge.map { "\(section.rawValue), \($0.words)" } ?? section.rawValue
    }

    // MARK: Projects

    /// A project's row's second line: its folders and machines (as Welcome's Recent says), then
    /// how many of its sessions work and wait: "2 folders · This Mac, build-01 · 2 working · 1 waiting".
    public static func projectDetail(_ detail: String, working: Int, waiting: Int) -> String {
        ([detail] + activity(working: working, waiting: waiting)).joined(separator: " · ")
    }

    /// "2 working", "1 waiting", both, or nothing when no session works or waits.
    public static func activity(working: Int, waiting: Int) -> [String] {
        [working > 0 ? "\(working) working" : nil, waiting > 0 ? "\(waiting) waiting" : nil].compactMap(\.self)
    }

    /// The time at a project's row's end: its newest session's last activity, else when this
    /// Mac last opened its window (Recent's meaning, #8889, is kept for the order).
    public static func lastActivity(sessions: Date?, opened: Date?) -> Date? { sessions ?? opened }

    // MARK: Machines

    /// The heading of Machines' list: every machine of every project.
    public static let allMachines = "All machines"
    // MARK: Status

    /// The heading of the App-wide pages: the same in every window.
    public static let appWide = "App-wide"
    /// The row that opens Settings ▸ Connectors: the person's own connectors.
    public static let yourConnectors = "Your connectors"
}

extension AgentsModel {
    /// How many sessions of `folders` work and wait, and their newest activity: a project's
    /// row in Welcome (#9092) and in the Remote's view with no project (#9241).
    public func projectActivity(in folders: [FolderKey]) -> (working: Int, waiting: Int, last: Date?) {
        var working = 0, waiting = 0
        var last: Date?
        for folder in folders {
            for kind in AgentGroup.allCases where kind != .archived {
                let agents = agents(in: folder, group: kind)
                switch kind {
                case .running: working += agents.count
                case .needsAttention, .blocked, .waiting: waiting += agents.count
                default: break
                }
                if let newest = agents.map(\.lastActivityAt).max(), newest > last ?? .distantPast { last = newest }
            }
        }
        return (working, waiting, last)
    }

    /// A project's dot on Welcome (#9836): its most urgent session. Needs you counts only the
    /// sessions that ask (a question, a permission, a block), not those waiting on a PR.
    public func projectDot(in folders: [FolderKey], isOffline: Bool) -> RowDot {
        var working = 0, needsYou = 0
        for folder in folders {
            working += agents(in: folder, group: .running).count
            needsYou += agents(in: folder, group: .needsAttention).count + agents(in: folder, group: .blocked).count
        }
        return RowDot.project(working: working, needsYou: needsYou, isOffline: isOffline)
    }
}
