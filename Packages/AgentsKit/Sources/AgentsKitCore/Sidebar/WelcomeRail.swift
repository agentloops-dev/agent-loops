import Foundation

/// The rail of Welcome to Dragon Rider (#9092, epic #8559), behind `section-rail`: the same 56 pt
/// rail as a project's window (#8564), with three sections for the whole app. Projects lists
/// every project, Machines every machine of every project, and Status the App-wide pages and
/// each project's Autopilot and connector health. Its badges count across all projects, by
/// #8565's rules, and ⌘1–⌘3 show its sections (#8740).
public enum WelcomeRail {
    public enum Section: String, CaseIterable, Hashable, Sendable {
        case projects = "Projects"
        case machines = "Machines"
        case status = "Status"

        /// The rail's icon: Lucide, by meaning, as the project rail's Machines and Status.
        public var icon: String {
            switch self {
            case .projects: "folder"
            case .machines: "desktopcomputer"
            case .status: "antenna.radiowaves.left.and.right"
            }
        }
    }

    /// The section the window opens to when it keeps none.
    public static let first: Section = .projects

    /// The section the window keeps: its stored words, or Projects.
    public static func section(stored: String) -> Section { Section(rawValue: stored) ?? first }

    /// What VoiceOver says after an item's name: the rail is a tab group.
    public static func position(of section: Section) -> String {
        let all = Section.allCases
        return "tab \((all.firstIndex(of: section) ?? 0) + 1) of \(all.count)"
    }

    /// The number of a section's key: ⌘1 is Projects, ⌘3 is Status.
    public static func keyNumber(of section: Section) -> Int {
        (Section.allCases.firstIndex(of: section) ?? 0) + 1
    }

    /// A section's badge (#8565's rules, across all projects): on Projects, every project's
    /// Needs you and the machine and account cards that ask; on Machines, the machines that
    /// need something; on Status, the runtimes' dot.
    public static func badge(of section: Section, needsYou: Int, machines: Int,
                             status: SectionRail.Badge.Dot?) -> SectionRail.Badge? {
        switch section {
        case .projects: needsYou > 0 ? .count(needsYou) : nil
        case .machines: machines > 0 ? .count(machines) : nil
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
    /// The heading of the machine and account cards under it.
    public static let cards = "Your machines and account"

    // MARK: Status

    /// The heading of the App-wide pages: the same in every window.
    public static let appWide = "App-wide"
    /// The row that opens Settings ▸ Connectors: the person's own connectors.
    public static let yourConnectors = "Your connectors"
    /// The heading of each project's Autopilot and connector health.
    public static let projects = "Projects"

    /// A project's row in Status: its Autopilot and its connectors' health, "Autopilot on ·
    /// 3 connectors, 1 not answering". Nil parts were not read yet.
    public static func projectHealth(autopilot: DaemonAPI.AutopilotMode?, connectors: String?) -> String {
        let pilot: String? = autopilot.map {
            switch $0 {
            case .off: "Autopilot off"
            case .on: "Autopilot on"
            case .high: "Autopilot: only high priority"
            }
        }
        let parts = [pilot, connectors].compactMap(\.self)
        return parts.isEmpty ? "Not read yet" : parts.joined(separator: " · ")
    }

    /// The help tag of a project's row in Status: where a click goes.
    public static func projectHelp(_ name: String) -> String { "Open \(name)’s connectors in its window" }
}
