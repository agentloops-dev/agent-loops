import AgentsKitCore
import SwiftUI
import UniformTypeIdentifiers

// The Sessions list of the section rail (#8738, epic #8559), behind `section-rail`: the same
// smart groups and folders as the sidebar, drawn with `PaperRow` and `PaperGroupHeader` (#8583).

extension EnvironmentValues {
    /// Set by a project's window on its Sessions list while the rail is on: its rows are
    /// `PaperRow`s and its headers `PaperGroupHeader`s.
    @Entry var paperSessionList = false
    /// New Session from a group header's + (#8738): in the folder given, or in the project's
    /// usual folder with none.
    @Entry var paperNewSession: PaperNewSession? = nil
}

/// New Session from a group header's + (#8738). Equal to every other: a window sets one and
/// keeps it, so a new closure on each update changes nothing a view draws.
struct PaperNewSession: Equatable {
    let start: (FolderKey?) -> Void

    static func == (lhs: PaperNewSession, rhs: PaperNewSession) -> Bool { true }
}

extension View {
    /// A group header drawn as a row of the list (#8738): to its edges, the gap above it.
    func paperGroupRow() -> some View {
        padding(.top, PaperGroupHeader<EmptyView>.gap)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
    }

    /// A session row's place in the list: the rail's `PaperRow` runs to the list's edges and
    /// draws its own selection; the sidebar's row has the list's grey.
    func sidebarRowGround(_ item: SidebarItem) -> some View {
        modifier(SidebarRowGround(item: item))
    }
}

private struct SidebarRowGround: ViewModifier {
    let item: SidebarItem
    @Environment(\.paperSessionList) private var paper

    func body(content: Content) -> some View {
        if paper {
            content.listRowInsets(EdgeInsets())
        } else {
            content.listRowInsets(.vertical, 2).sidebarInk(item)
        }
    }
}

/// A smart group header's menu (#8583): Fold All Groups, Hide, Sidebar Settings….
struct SmartGroupMenu: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    let row: SidebarSmartRow
    /// Every folder in the list, whose groups fold too.
    let folders: [FolderKey]
    let folds: SidebarFolds

    var body: some View {
        Button(SessionsSectionWords.foldAll) {
            withAnimation(Paper.Motion.standard) {
                for row in SidebarSmartRow.allCases { folds.set(row, open: false) }
                for folder in folders { folds.set(folder, open: false) }
            }
        }
        // Needs You and For Review are always on (#6835): nothing hides them.
        if row.canTurnOff {
            Button(SessionsSectionWords.hide) { smartOff = SessionsSectionList.hiding(row, off: smartOff) }
                .help(SessionsSectionWords.hideHelp)
        }
        Divider()
        Button(SessionsSectionWords.sidebarSettings) {
            model.settingsPaneAsked = .sidebar
            openSettings()
        }
    }
}

/// Pinned's header taking a dragged session (#8583): the drop pins it. The note at the list's
/// foot says so while the session is over it (`ParentDropTipView`).
struct PinDrop: ViewModifier {
    @Environment(AppModel.self) private var model
    let isOn: Bool
    @Binding var isTargeted: Bool

    func body(content: Content) -> some View {
        if isOn {
            // A dragged session row carries its id as text (`sessionParentDrag`).
            content.onDrop(of: [UTType.utf8PlainText], delegate: PinDropDelegate(model: model, isTargeted: $isTargeted))
        } else {
            content
        }
    }
}

private struct PinDropDelegate: DropDelegate {
    let model: AppModel
    @Binding var isTargeted: Bool

    /// The dragged session, when it is not pinned already.
    private var agent: Agent? {
        guard let agent = model.parentDrag.flatMap({ model.work.agent($0.id) }), agent.state != .archived,
              !model.isPinned(agent) else { return nil }
        return agent
    }

    func validateDrop(info: DropInfo) -> Bool { model.parentDrag != nil }

    func dropEntered(info: DropInfo) {
        guard let agent else { return }
        isTargeted = true
        model.parentDropTip = ParentDropTip(words: SessionsSectionWords.pin(SessionParents.title(agent)), refused: false)
    }

    func dropUpdated(info: DropInfo) -> DropProposal? { DropProposal(operation: agent != nil ? .copy : .forbidden) }

    func dropExited(info: DropInfo) {
        guard isTargeted else { return }
        isTargeted = false
        model.parentDropTip = nil
    }

    func performDrop(info: DropInfo) -> Bool {
        defer {
            isTargeted = false
            model.parentDropTip = nil
            model.parentDrag = nil
        }
        guard let agent else { return false }
        Task { await model.setPinned(agent, true) }
        return true
    }
}

/// The words of the rail's Sessions list.
enum SessionsSectionWords {
    static let foldAll = "Fold All Groups"
    static let hide = "Hide"
    static let hideHelp = "Turn this group off; Settings ▸ Sidebar turns it on again"
    static let sidebarSettings = "Sidebar Settings…"
    static let exportSessions = "Export Sessions…"
    static let importSessions = "Import Sessions…"
    static let archiveFolder = "Archive Folder…"

    /// The note while a session is over Pinned.
    static func pin(_ title: String) -> String { "Pin \u{201C}\(title)\u{201D}" }

    static func archiveTitle(_ folder: String) -> String { "Archive \(folder)?" }
    static let archiveMessage = "It leaves the list with its sessions. Its files stay where they are."
}
