import Foundation

/// The rail of Welcome to Dragon Rider (#9092, epic #8559): the same 56 pt
/// rail as a project's window (#8564), with four sections for the whole app. Projects lists projects and their health,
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

    /// The section the window keeps: its stored words, or Projects.
    public static func section(stored: String) -> Section { Section(rawValue: stored) ?? first }

    /// What VoiceOver says after an item's name: the rail is a tab group.
    public static func position(of section: Section) -> String {
        let all = Section.allCases
        return "tab \((all.firstIndex(of: section) ?? 0) + 1) of \(all.count)"
    }

    /// The number of a section's key: ⌘1 is Projects, ⌘4 is Status.
    public static func keyNumber(of section: Section) -> Int {
        (Section.allCases.firstIndex(of: section) ?? 0) + 1
    }

    /// A section's badge (#8565's rules, across all projects): on Projects, every project's
    /// Needs you and the machine and account cards that ask; on Machines, the machines that
    /// need something; on Status, the runtimes' dot. It counts only what Welcome's Needs you
    /// lists (#9328).
    public static func badge(of section: Section, needs: Needs,
                             status: SectionRail.Badge.Dot?) -> SectionRail.Badge? {
        switch section {
        case .projects: needs.projectsBadge > 0 ? .count(needs.projectsBadge) : nil
        case .workflows: nil
        case .machines: needs.machines.isEmpty ? nil : .count(needs.machines.count)
        case .status: status.map(SectionRail.Badge.dot)
        }
    }

    // MARK: Needs you (#9328)

    /// One project's Needs you, as Welcome lists it: a link that opens its window there.
    public struct ProjectNeed: Hashable, Sendable {
        public let key: ProjectWindowKey
        public let name: String
        /// What its window's Needs you counts: sessions, requests and approvals.
        public let count: Int

        public init(key: ProjectWindowKey, name: String, count: Int) {
            self.key = key
            self.name = name
            self.count = count
        }
    }

    /// What Welcome's Needs you lists, and so what the rail's badges count: each project
    /// whose Needs you has something, each machine that needs something (a card), and the
    /// machine and account cards that ask.
    public struct Needs: Equatable, Sendable {
        /// The projects with something in Needs you, most first; a project with none is not here.
        public let projects: [ProjectNeed]
        /// The machines that need something, each a card.
        public let machines: [MachineRef]
        /// The machine and account cards that ask (a Notice does not count).
        public let askingCards: Int

        public init(projects: [ProjectNeed], machines: [MachineRef], askingCards: Int) {
            self.projects = projects.filter { $0.count > 0 }
                .sorted { $0.count != $1.count ? $0.count > $1.count : $0.name < $1.name }
            self.machines = machines
            self.askingCards = askingCards
        }

        /// Every project's Needs you together.
        public var sessions: Int { projects.reduce(0) { $0 + $1.count } }
        /// The Projects badge: the projects' Needs you and the cards that ask.
        public var projectsBadge: Int { sessions + askingCards }
    }

    /// The line over the projects' links: "104 sessions need you in 6 projects"; nil with none.
    public static func needsYouLine(sessions: Int, projects: Int) -> String? {
        guard sessions > 0 else { return nil }
        let what = sessions == 1 ? "1 session needs" : "\(sessions) sessions need"
        return "\(what) you in \(projects) project\(projects == 1 ? "" : "s")"
    }

    /// A project link's second line: "12 need you".
    public static func projectNeedDetail(_ count: Int) -> String {
        "\(count) need\(count == 1 ? "s" : "") you"
    }

    /// A project link's help tag: where a click goes.
    public static func projectNeedHelp(_ name: String) -> String { "Open \(name) at Needs you" }

    /// A machine card's button: it shows the machine's page, which has the fix.
    public static func showMachine(_ name: String) -> String { "Show \(name)" }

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

    /// A project's health row: its Autopilot and its connectors' health, "Autopilot: On, all work ·
    /// 3 connectors, 1 not answering". Nil parts were not read yet.
    public static func projectHealth(autopilot: DaemonAPI.AutopilotMode?, connectors: String?) -> String {
        let pilot: String? = autopilot.map {
            switch $0 {
            case .off: "Autopilot off"
            default: "Autopilot: \(AutopilotWords.title(of: $0))"
            }
        }
        let parts = [pilot, connectors].compactMap(\.self)
        return parts.isEmpty ? "Not read yet" : parts.joined(separator: " · ")
    }

    /// The help tag of a project's health row: where a click goes.
    public static func projectHelp(_ name: String) -> String { "Open \(name)’s connectors in its window" }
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
