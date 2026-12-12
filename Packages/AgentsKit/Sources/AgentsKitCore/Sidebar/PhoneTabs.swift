import Foundation

/// The iPhone's tabs (#9239, design gate #9124): four tabs, **Sessions, Work, Machines, More**,
/// and the iOS 26 search tab, each with its own navigation stack. The Mac's rail has eight
/// sections (`SectionRail`); a phone has room for four, so the other five are rows of More,
/// in the rail's order (#8909), then Settings and All Projects. What the tabs decide, apart
/// from how they are drawn (`docs/reference/design-system.md`, "iPhone and iPad").
public enum PhoneTabs {
    public typealias Section = ProjectWindowTitle.Section

    /// One tab of the tab bar, in its order.
    public enum Tab: String, CaseIterable, Hashable, Sendable {
        case sessions = "Sessions"
        case work = "Work"
        case machines = "Machines"
        case more = "More"
        case search = "Search"

        /// The tab's title, under its icon.
        public var title: String { rawValue }

        /// The tab's icon: the rail's for a section, the system's for More and Search.
        public var icon: String {
            switch self {
            case .sessions: PhoneTabs.icon(of: .sessions)
            case .work: PhoneTabs.icon(of: .work)
            case .machines: PhoneTabs.icon(of: .machines)
            case .more: "ellipsis"
            case .search: "magnifyingglass"
            }
        }
    }

    /// A section's icon, as the Mac's rail draws it (#8558): Lucide, by meaning.
    public static func icon(of section: Section) -> String {
        switch section {
        case .sessions: "bubble.left"
        case .work: "checklist"
        case .workflows: "flowchart"
        case .artifacts: "shippingbox"
        case .connectors: "bolt.horizontal.circle"
        case .machines: "desktopcomputer"
        case .reports: "chart.bar"
        case .status: "antenna.radiowaves.left.and.right"
        }
    }

    /// The tab a phone opens on.
    public static let first: Tab = .sessions

    /// The sections that are rows of More, in the rail's order (#8909).
    public static let moreSections: [Section] = [.workflows, .artifacts, .connectors, .reports, .status]

    /// The rows of More: the sections the Remote has a page for, in the rail's order.
    /// Artifacts and Connectors come with their pages (#9269, #9270).
    public static func moreSections(has: (Section) -> Bool) -> [Section] {
        moreSections.filter(has)
    }

    /// The tab that holds `section`.
    public static func tab(of section: Section) -> Tab {
        switch section {
        case .sessions: .sessions
        case .work: .work
        case .machines: .machines
        case .workflows, .artifacts, .connectors, .reports, .status: .more
        }
    }

    /// The tab to show when something picks `pick` from outside the tab (a notification, a
    /// widget, a link): the tab of its section, as the Mac's rail goes to it (`SectionRail.home`).
    public static func tab(of pick: SidebarItem?) -> Tab {
        tab(of: ProjectWindowTitle.section(of: pick))
    }

    /// A page in a tab's own stack: one of More's sections, a page the Remote opens (a Work
    /// list, a machine, a Status or Reports page, a workflow), or the projects to pick from (#9241).
    public enum Place: Hashable, Sendable {
        case section(Section)
        case page(SidebarItem)
        case allProjects
    }

    public static let projectStatusPages: [SidebarItem] = [.autopilotStatus, .projectConnectorsStatus, .events]
    public static let appStatusPages: [SidebarItem] = [
        .runtimes, .secretsStatus, .accountsStatus, .environmentStatus, .personalConnectorsStatus,
    ]

    /// Reports' pages on the Remote (#5454): Achievements first, then Cost, Velocity and Cycle
    /// time. Tokens and Time are Mac + web.
    public static let reportPages: [SidebarItem] = [.achievements, .spending, .velocity, .cycletime]

    /// Where a pick from outside a tab opens (a notification, a widget, a link in a chat): its
    /// tab, and the stack to show there, from the tab's root. Nil for what the Sessions tab
    /// shows (a session, a folder's pages, its archive), and for a page the Remote does not
    /// have (Tokens, Time, Docs, Messages, connectors, artifacts: #2798, #9269, #9270).
    public static func open(_ pick: SidebarItem) -> (tab: Tab, path: [Place])? {
        switch pick {
        case .work(let kind):
            return remoteLeavesOut.contains(kind) ? nil : (.work, [.page(pick)])
        case .machine:
            return (.machines, [.page(pick)])
        // Resources are a section of This Mac's page (#4027).
        case .resources:
            return (.machines, [.page(.machine(.mac))])
        case .workflow:
            return (.more, [.section(.workflows), .page(pick)])
        case _ where projectStatusPages.contains(pick) || appStatusPages.contains(pick):
            return (.more, [.section(.status), .page(pick)])
        case _ where reportPages.contains(pick):
            return (.more, [.section(.reports), .page(pick)])
        default:
            return nil
        }
    }

    /// The one dot on More (#9124): the most severe dot of its sections, or nil when none of them
    /// needs the person. Only Status has a dot today (`SectionRail.badge`); the words of every
    /// dot are kept, most severe first, for VoiceOver.
    public static func moreDot(_ dots: [SectionRail.Badge.Dot?]) -> SectionRail.Badge.Dot? {
        let all = dots.compactMap { $0 }
        guard !all.isEmpty else { return nil }
        let failures = all.filter { $0.tone == .failure }
        let ordered = failures + all.filter { $0.tone != .failure }
        return SectionRail.Badge.Dot(tone: failures.isEmpty ? .warning : .failure,
                                     words: ordered.map(\.words).joined(separator: "; "))
    }

    /// What VoiceOver says for a tab: "More, no runtime works", or its name alone.
    public static func label(of tab: Tab, dot: SectionRail.Badge.Dot?) -> String {
        dot.map { "\(tab.title), \($0.words)" } ?? tab.title
    }

    /// The Remote's rows of Work's root (#9124): Plan, then Forge, each a group of the Mac's
    /// rows (`WorkSectionList`), without what is Mac + web (Deploys, Messages, Docs) or on hold
    /// for the Remote (Next, #8214; Autopilot). Team has none left, so it is not drawn.
    public static func workGroups() -> [(group: WorkSectionList.Group, kinds: [WorkList.Kind])] {
        WorkSectionList.Group.allCases.compactMap { group in
            let kinds = WorkSectionList.rows(group).compactMap { row -> WorkList.Kind? in
                guard case .list(let kind) = row, !remoteLeavesOut.contains(kind) else { return nil }
                return kind
            }
            return kinds.isEmpty ? nil : (group, kinds)
        }
    }

    /// Work's lists the Remote does not draw: Deploys is Mac + web, Next is on hold (#8214),
    /// and Autopilot is the Mac's.
    public static let remoteLeavesOut: Set<WorkList.Kind> = [.deploy, .next, .autopilot]
}
