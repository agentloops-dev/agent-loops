import Foundation

/// The iPad's one sidebar for all projects (#10256, epic #10005), in place of the rail and its
/// columns: + New session, Search, the page rows, a rule, then Pinned and Recent of every project.
/// The rows are the Mac main window's (`AllProjectsSidebar`), less Reports, which stays off the
/// Remote (its tier). The Needs You cards and Status are gone.
public enum PadSidebar {
    /// The first row: it starts a session.
    public static let newSession = AllProjectsSidebar.newSession

    /// A page row of the sidebar, in the Mac's order.
    public enum Page: CaseIterable, Hashable, Sendable {
        case messages
        case work
        case connectors
        case workflows
        case machines
        case artifacts

        public var title: String {
            switch self {
            case .messages: MessagesList.title
            case .work: MainWindowWork.title
            case .connectors: MainWindowConnectors.title
            case .workflows: MainWindowWorkflows.title
            case .machines: "Machines"
            case .artifacts: "Artifacts"
            }
        }

        /// The Mac's icon for the row.
        public var icon: String {
            switch self {
            case .messages: "bubble.left.and.bubble.right"
            case .work: "list.number"
            case .connectors: "bolt.horizontal.circle"
            case .workflows: "flowchart"
            case .machines: "server.rack"
            case .artifacts: "archivebox"
            }
        }

        /// Messages is a page in itself (`SidebarItem.messages`); the others are lists that push
        /// their pages on a stack of their own in the detail.
        public var item: SidebarItem? { self == .messages ? .messages : nil }

        /// The ⌘ number that opens the row.
        public var keyNumber: Int { (Self.allCases.firstIndex(of: self) ?? 0) + 1 }
    }

    /// The row a pick belongs to, so a pick from outside (a notification, a link) lights it.
    public static func page(of item: SidebarItem?) -> Page? {
        switch item {
        case .messages: .messages
        case .work, .docs: .work
        case .projectConnectorsStatus: .connectors
        case .workflow, .allWorkflows: .workflows
        case .machine, .allMachines: .machines
        case .projectArtifact, .allArtifacts, .projectArtifacts: .artifacts
        default: nil
        }
    }
}
