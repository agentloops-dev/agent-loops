import AgentsKitCore
import AppKit
import SwiftUI

/// One row of a sidebar tree (#8922): it reads its own session by id, so a change to that
/// session draws this row and no other, and the list above it is not drawn again.
struct TreeSessionRow: View {
    @Environment(AppModel.self) private var model
    /// In a window that is not in front, its session's changes at most once every 3 s (#8946).
    @Environment(\.sessionPace) private var pace
    let tree: SidebarTree.Row
    /// The project's folders are on more than one machine: the row says which its session
    /// is on, when not this Mac (#3278).
    var marksMachine = false
    var folds: SidebarFolds? = nil
    var isNested = false
    /// Under a smart row (#495): each folder's name, said after the title. A folder not
    /// in it goes by its own label.
    var places: [FolderKey: String]? = nil
    var showsTopRule = false
    /// False when the enclosing list row supplies the swipe actions.
    var showsSwipeActions = true

    var body: some View {
        if let agent = model.work.agent(tree.id, pace: pace) {
            SessionSidebarRow(agent: agent, place: mark(agent), tree: tree, folds: folds, isNested: isNested,
                              showsTopRule: showsTopRule, showsSwipeActions: showsSwipeActions)
        }
    }

    private func mark(_ agent: Agent) -> String? {
        if let places {
            let key = FolderKey(host: agent.host, folder: agent.folderPath)
            if let place = places[key] { return place }
            guard let summary = model.work.folder(key) else { return nil }
            return SidebarOrder.label(summary) { model.hosts.label($0) }
        }
        guard marksMachine, agent.host != .mac else { return nil }
        return model.hosts.label(agent.host)
    }
}

/// One session under its folder: the sessions column's row, tagged into the sidebar's
/// one selection.
struct SessionSidebarRow: View {
    @Environment(AppModel.self) private var model
    /// In a folder's own window, how it opens what is picked (#1090).
    @Environment(\.windowOpen) private var windowOpen
    let agent: Agent
    /// Its folder's name, after the title, under a smart row (#495).
    var place: String? = nil
    /// Where it sits in its list's tree (#835), and the folds that keep a parent's.
    var tree: SidebarTree.Row? = nil
    var folds: SidebarFolds? = nil
    /// In its folder's Sessions fold: one level in, under the word Sessions (#2312).
    var isNested = false
    /// On the Archived Sessions page (#4448): its time is when it was archived.
    var showsArchivedTime = false
    var showsTopRule = false
    var showsSwipeActions = true
    /// The row's own id: a session a smart group lists has another in its folder (#5917).
    @State private var rowID = UUID()
    @Environment(\.paperSessionList) private var paperList

    /// Its lead and its starter, when the lead is not the session that started it (#7539).
    private var parentHelp: String? {
        guard let lead = model.lead(of: agent), lead.id != agent.startedByAgent else { return nil }
        return SessionParents.help(lead: SessionParents.title(lead),
                                   starter: agent.startedByAgent.flatMap { model.work.agent($0) }.map(SessionParents.title))
    }

    var body: some View {
        AgentRow(agent: agent, isCompact: true, place: place, tree: tree, showsArchivedTime: showsArchivedTime,
                 rowID: rowID) {
            guard let tree else { return }
            folds?.set(session: agent.id, open: !tree.isUnfolded)
        }
            // The rail's `PaperRow` has its own padding, indent and selection (#8738).
            .padding(.leading, paperList || !isNested ? 0 : 22)
            .padding(.vertical, paperList ? 0 : 2)
            // Draw the boundary on the session row so it has no list item of its own.
            .overlay(alignment: .top) {
                if showsTopRule {
                    Rectangle()
                        .fill(Paper.rule)
                        .frame(height: 1)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
            // Onto the top of the rail's list, to pin it (#8583).
            .sessionRowDrag(agent)
            .sidebarRowGround(.session(agent.id))
            .tag(SidebarItem.session(agent.id))
            // Its chat fetched while the pointer rests on it, so a click draws it at once (#4795).
            .prefetchesOnHover { [model, id = agent.id] in model.prefetch(id) }
            // A click on the session already open goes to its latest message, as opening it
            // does (#1349): the list hears no change of selection for it.
            .simultaneousGesture(TapGesture().onEnded {
                if windowOpen == nil, model.selection == agent.id { model.scrollToEnd() }
            })
            // A double-click edits its title in the row, as Return does (#1518).
            .simultaneousGesture(TapGesture(count: 2).onEnded {
                guard agent.state != .archived else { return }
                model.renaming = Renaming(id: agent.id, place: .row(rowID))
            })
            // Asked with a key, which names no row: the first in sight takes the field.
            .onChange(of: model.renaming) { _, asked in
                guard asked == Renaming(id: agent.id), model.renaming == asked else { return }
                model.renaming?.place = .row(rowID)
            }
            // Into its folder's drop box, never its worktree (#231).
            .dropsIntoDropbox(of: FolderKey(host: agent.host, folder: agent.folderPath))
            .help(ifAny: parentHelp)
            .sessionSwipes(model: model) { showsSwipeActions ? agent : nil }
    }
}

extension View {
    /// Swipe actions belong on the list item. Look up its session only when needed.
    func sessionSwipes(model: AppModel, lookup: @escaping @MainActor () -> Agent?) -> some View {
        self
            // Pin or Unpin (#180), from the other edge.
            .swipeActions(edge: .leading) {
                if let agent = lookup(), agent.state != .archived {
                    let pinned = model.isPinned(agent)
                    SwipeAction(pinned ? "Unpin" : "Pin", systemImage: pinned ? "pin.slash" : "pin") {
                        await model.setPinned(agent, !pinned)
                    }
                    .tint(Paper.accent)
                }
            }
            // The list's own swipe, in place of the cards' hand-built one.
            .swipeActions(edge: .trailing) {
                if let agent = lookup() {
                    if agent.state == .archived {
                        SwipeAction("Unarchive") { await model.unarchive(agent.id) }
                    } else {
                        SwipeAction("Archive", systemImage: "archivebox") {
                            await model.archive(agent.id, andLeave: true)
                        }
                        .tint(Paper.edge)
                    }
                }
            }
    }
}

/// Add Folder On… and Clone Folder On… a server (037), in the File menu only (#7903; was also
/// the toolbar's +, #5447): each opens the one machine picker (#5621); nothing with no server.
struct FolderOnMenus: View {
    let model: AppModel
    let requests: WindowRequests

    var body: some View {
        if !model.hosts.servers.isEmpty {
            Button("Add Folder On…") { ask("Add a Folder On", then: { .chooseFolder($0) }) }
            Button("Clone Folder On…") { ask("Clone a Folder On", then: { .clone($0) }) }
        }
    }

    private func ask(_ title: String, then sheet: @escaping (MachineRef) -> WindowRequests.FolderSheet) {
        let servers = Set(model.hosts.servers.filter { !model.hostUnreachable($0) })
        requests.machinePicker = MachinePickerAsk(title: title, keep: { servers.contains($0.id) }) {
            requests.folderSheet = sheet($0)
        }
    }
}

/// Where a Reports rail row reads its figures (#9496): the app's, or, in a project's window, the
/// words the project's own answers give (nil until they are read), the same answers its pages use.
enum RailFigures: Equatable {
    case app
    case project(String?)
}

/// What the sidebar has picked, and whether it has the keyboard, for `SidebarInk`.
struct SidebarPicks {
    var items: Set<SidebarItem> = []
    var listFocused = false
}

extension EnvironmentValues {
    @Entry var sidebarPicks = SidebarPicks()
}

/// A picked row is the selection grey with a 3px bar in the accent at its leading edge
/// (Paper v2, #4977), drawn by the row itself: the system's accent fill under white text
/// was 2.2:1 on the dark cobalt, and `SidebarHighlightOff` turns that fill off. The text
/// stays ink, 13:1 or more on the selection in both appearances. The grey is the same
/// whether or not the list has the keyboard, so a picked row reads alike in every window.
private struct SidebarInk: ViewModifier {
    let item: SidebarItem
    @Environment(\.sidebarPicks) private var picks

    func body(content: Content) -> some View {
        content.listRowBackground(Group {
            if picks.items.contains(item) { PaperSelectionRow() }
        })
    }
}

extension View {
    /// On a sidebar row, outside its own foreground, with the tag the row carries.
    func sidebarInk(_ item: SidebarItem) -> some View {
        modifier(SidebarInk(item: item))
    }
}

extension EnvironmentValues {
    /// Set by the main window and a project window on their session list: its rows are
    /// `PaperRow`s (#8738, #10006).
    @Entry var paperSessionList = false
}

extension View {
    /// A session row's place in the list: a `PaperRow` runs to the list's edges and draws its
    /// own selection; another row has the list's grey.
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

/// A folder's or a session's row taking files dragged from Finder (#231): each file
/// goes into the top of the folder's drop box, where a workflow can pick it up; the
/// folder's *Put Files in Drop Box…* names a folder inside it. A folder dropped here is
/// added as a folder, as one dropped on the list around the rows is. Once the files are
/// in, a note under the row says where for a moment (#934): a session's row sends them
/// to its folder, not to the chat.
private struct DropboxDrop: ViewModifier {
    @Environment(AppModel.self) private var model
    let folder: FolderKey
    @Environment(\.paperSessionList) private var paperList
    @State private var isTargeted = false
    /// "Put 2 files in work’s drop box", while it shows.
    @State private var note: String?
    @State private var clearing: Task<Void, Never>?

    func body(content: Content) -> some View {
        content
            // Room under the row for the note, by padding and not a stack: a stack would
            // hide the row's tag from the List.
            .padding(.bottom, note == nil ? 0 : 16)
            .overlay(alignment: .bottomLeading) {
                if let note {
                    Text(note)
                        .appText(.fine)
                        .foregroundStyle(Paper.accent)
                        .lineLimit(1)
                        .padding(.leading, 4)
                        .transition(.opacity)
                }
            }
            // The rail's rows draw a 2 pt accent line, no fill (#8583).
            .background(!paperList && (isTargeted || note != nil) ? Paper.selection : .clear,
                        in: .rect(cornerRadius: Paper.Radius.code))
            .paperRowDropTarget(paperList && isTargeted)
            .dropDestination(for: URL.self) { urls, _ in
                let isFolder: (URL) -> Bool = {
                    $0.hasDirectoryPath || (try? $0.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true
                }
                let folders = urls.filter(isFolder)
                let files = urls.filter { !isFolder($0) }
                guard !urls.isEmpty else { return false }
                // In the rail's list a folder joins this folder's project (#8738).
                let project = paperList ? model.work.folder(folder)?.project : nil
                Task {
                    for added in folders { await model.addFolder(added, project: project) }
                    // One that could not go is the window's alert, said already.
                    if !files.isEmpty, await model.putInDropbox(files, folder: folder) { show(files.count) }
                }
                return true
            } isTargeted: { isTargeted = $0 }
    }

    private func show(_ count: Int) {
        let said = "Put \(count == 1 ? "1 file" : "\(count) files") in \(folder.folder.lastPathComponent)\u{2019}s drop box"
        withAnimation(ResponseMotion.response) { note = said }
        AccessibilityNotification.Announcement(said).post()
        clearing?.cancel()
        clearing = Task {
            try? await Task.sleep(for: .seconds(4))
            guard !Task.isCancelled else { return }
            withAnimation(ResponseMotion.response) { note = nil }
        }
    }
}

private extension View {
    func dropsIntoDropbox(of folder: FolderKey) -> some View {
        modifier(DropboxDrop(folder: folder))
    }
}
