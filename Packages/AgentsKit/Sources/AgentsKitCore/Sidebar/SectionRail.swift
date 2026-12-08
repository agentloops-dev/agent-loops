import Foundation

/// The section rail of a project's window (#8564, epic #8559): five sections at the left, and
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

    /// The section to show when something picks `pick` from outside the list (a notification,
    /// a menu, a link), or nil to stay where the rail is. A workflow, a folder's artifacts and
    /// its connectors are rows of a folder in Sessions too, so they keep the section on show.
    public static func home(of pick: SidebarItem?) -> Section? {
        switch pick {
        case nil, .workflow, .archivedWorkflows, .projectArtifacts, .folderMCPServers:
            nil
        default:
            ProjectWindowTitle.section(of: pick)
        }
    }

    /// The foot line of the list: "shop · 2 folders · 40 sessions".
    public static func foot(project: String, folders: Int, sessions: Int) -> String {
        [project,
         folders == 1 ? "1 folder" : "\(folders) folders",
         sessions == 1 ? "1 session" : "\(sessions) sessions"].joined(separator: " · ")
    }
}

/// Work's list in the rail (#8558): three groups, each a row per page. The pages that a flag
/// turns off are not in it.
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

    /// The rows of each group, in order. `work`: the Work flag; `docs`: the Docs flag. The
    /// Dashboard is not in Team: it is being removed (#8894).
    public static func rows(_ group: Group, work: Bool, docs: Bool) -> [Row] {
        switch group {
        case .plan:
            work ? [.list(.goals), .list(.next), .list(.lanes), .list(.timeline), .list(.autopilot)] : []
        case .forge:
            work ? [.list(.issue), .list(.pr), .list(.release), .list(.deploy)] : []
        case .team:
            [.messages] + (docs ? [.docs] : [])
        }
    }

    /// The groups that have a row, in order.
    public static func groups(work: Bool, docs: Bool) -> [Group] {
        Group.allCases.filter { !rows($0, work: work, docs: docs).isEmpty }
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
