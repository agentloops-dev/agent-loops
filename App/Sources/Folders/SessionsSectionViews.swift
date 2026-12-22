import AgentsKitCore
import SwiftUI
import UniformTypeIdentifiers

// The Sessions list of the section rail (#8738, #9131, epic #8559): one flat
// list drawn with `PaperRow` (#8583). No smart groups, no folder groups, no page rows.

extension EnvironmentValues {
    /// Set by a project's window on its Sessions list while the rail is on: its rows are
    /// `PaperRow`s.
    @Entry var paperSessionList = false
}

/// Pinned keeps the drag order. Recent starts with requests, then lists the other sessions
/// newest first. Each lead shows its children. Archived search results come last.
struct RailSessionRows: View {
    @Environment(AppModel.self) private var model
    /// In a window that is not in front, the list at most once every 3 s (#8946, #8991).
    @Environment(\.sessionPace) private var pace
    let folders: [DaemonAPI.FolderSummary]
    /// The search's words, already trimmed; empty when there is no search.
    let query: String
    /// The window's search (#9213), for More matches… (#9212).
    let searchID: UUID
    /// The folder a new session is drafted in (#8736): its row is at the top, once its prompt has words,
    /// until it is sent (#9331).
    var draft: DaemonAPI.FolderSummary?
    /// The window's folds: which leads show the sessions under them.
    let folds: SidebarFolds
    /// The folds the window's search made for `query` (#9327): the list takes them, not
    /// making each folder's again.
    var made: [SidebarFolderFold] = []
    /// With quiet rows (#9968): Needs you's cards and request rows, drawn at the top of Recent.
    let waits: SmartFold
    @State private var pinTargeted = false
    @State private var showsAllMatches = false
    /// The loading rows' bar widths, so they do not look like one block.
    private static let loadingShares: [CGFloat] = [0.8, 0.55, 0.7, 0.45, 0.75, 0.6, 0.5, 0.65]

    private var keys: [FolderKey] { folders.map(\.key) }

    /// Each folder's name, said on its rows' second line when the project has more than one.
    private var labels: [FolderKey: String] {
        Dictionary(folders.map { ($0.key, SidebarOrder.label($0) { model.hosts.label($0) }) }) { first, _ in first }
    }

    private var list: SessionsRailList {
        let make: @MainActor () -> SessionsRailList = { [model, keys, labels, query, made] in
            SessionsRailList(keys, labels: labels, in: model.work, query: query, made: made)
        }
        guard let pace, !pace.isLive else { return make() }
        return pace.value(PacedRailList(folders: keys, query: query), read: make)
    }

    var body: some View {
        let list = list
        let places = folders.count > 1 ? labels : [:]
        // Quiet rows (#9835): bars while the first list loads, and a line when there is no session.
        let loading = !model.firstListDrawn
        let empty = !loading && draft == nil && !list.isSearching && list.pinned.isEmpty
            && list.recentRows.isEmpty
        if loading {
            ForEach(Self.loadingShares.indices, id: \.self) { index in
                PaperRowSkeleton(share: Self.loadingShares[index])
                    .selectionDisabled()
            }
        }
        if model.sessionDrag != nil, !list.isSearching {
            pinLine
        }
        if !list.pinned.isEmpty {
            groupHeader(SessionsSectionWords.pinned)
        }
        ForEach(list.pinned, id: \.folder) { pins in
            let rows = list.pinnedRows[pins.folder] ?? []
            ForEach(FoldedRow.rows(rows, in: .smart(.pinned))) { row in
                TreeSessionRow(tree: row.item, folds: folds, places: places.isEmpty ? nil : places)
            }
            // The whole order, which a search shows only some of. A pin at the top moves.
            .onMove { from, to in
                guard !list.isSearching else { return }
                let ids = SessionsRailList.movedPins(pins.ids, rows: rows, from: from, to: to)
                let shown = Set(ids)
                let rest = model.pinnedSessions(in: pins.folder.folder).filter { !shown.contains($0) }
                Task { await model.arrangeSessionPins(ids + rest, in: pins.folder) }
            }
        }
        if !loading { groupHeader(SessionsSectionWords.recent) }
        waits
        if let draft {
            DraftSessionRow(folder: draft, place: places[draft.key])
        }
        if empty {
            Text(SessionsRailList.emptyWords)
                .appText(.supporting)
                .foregroundStyle(Paper.tertiary)
                .padding(.horizontal, Paper.Space.s)
                .selectionDisabled()
        }
        ForEach(FoldedRow.rows(list.recentRows, in: .sessions)) { row in
            // TreeSessionRow can disappear while its agent is being removed. Give List one
            // tagged row per ID so it need not walk every conditional row on each pick (#10079).
            VStack {
                TreeSessionRow(tree: row.item, folds: folds, places: places.isEmpty ? nil : places,
                               showsSwipeActions: false)
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.session(row.item.id))
            .sessionSwipes(model: model) { model.work.agent(row.item.id, pace: pace) }
        }
        let archived = showsAllMatches ? list.archived[...] : list.archived.prefix(SidebarFolderFold.matchesShown)
        ForEach(FoldedRow.rows(archived.map(RailRowID.init), in: .archivedSessions)) { row in
            RailSessionRow(id: row.item.id, places: places)
        }
        if list.archived.count > archived.count {
            Button("Show all \(list.archived.count)") { showsAllMatches = true }
                .paperLink()
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
        } else if list.isSearching, model.searchHasMore(in: searchID) {
            // A host had more of the project's matches than its page (#9212): the next page.
            Button("More matches…") { Task { await model.searchMore(in: searchID) } }
                .paperLink()
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
        }
    }

    /// The header of Pinned or Recent (#9968): a group that does not fold.
    private func groupHeader(_ title: String) -> some View {
        PaperGroupHeader(title, kind: .smart)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }

    /// "Drop here to pin", at the top while a session that is not pinned is dragged (#9131).
    private var pinLine: some View {
        Text(SessionsSectionWords.pinHere)
            .appText(.fine)
            .foregroundStyle(pinTargeted ? Paper.accent : Paper.secondary)
            .frame(maxWidth: .infinity, minHeight: Paper.Size.rowHeight)
            .paperRowDropTarget(pinTargeted)
            .modifier(PinDrop(isTargeted: $pinTargeted))
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }
}

/// A row's id in the rail's list: a session's.
private struct RailRowID: Identifiable {
    let id: UUID
}

/// What the rail's list is paced by in a window at the back (#8991).
private struct PacedRailList: Hashable {
    let folders: [FolderKey]
    let query: String
}

/// One session of the rail's list: it reads its own session by id (#8922), so a line a session
/// writes draws its row and not the list.
private struct RailSessionRow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.sessionPace) private var pace
    let id: UUID
    var place: String? = nil
    /// Each folder's name by its key, when the project has more than one.
    var places: [FolderKey: String] = [:]

    var body: some View {
        if let agent = model.work.agent(id, pace: pace) {
            SessionSidebarRow(agent: agent, place: place ?? places[FolderKey(host: agent.host, folder: agent.folderPath)])
        }
    }
}

extension View {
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

/// The top of the rail's list taking a dragged session (#8583, #9131): the drop pins it. The
/// note at the list's foot says so while the session is over it (`SessionDropTipView`).
private struct PinDrop: ViewModifier {
    @Environment(AppModel.self) private var model
    @Binding var isTargeted: Bool

    func body(content: Content) -> some View {
        // A dragged session row carries its id as text (`sessionRowDrag`).
        content.onDrop(of: [UTType.utf8PlainText], delegate: PinDropDelegate(model: model, isTargeted: $isTargeted))
    }
}

private struct PinDropDelegate: DropDelegate {
    let model: AppModel
    @Binding var isTargeted: Bool

    /// The dragged session, when it is not pinned already.
    private var agent: Agent? {
        guard let agent = model.sessionDrag.flatMap({ model.work.agent($0.id) }), agent.state != .archived,
              !model.isPinned(agent) else { return nil }
        return agent
    }

    func validateDrop(info: DropInfo) -> Bool { model.sessionDrag != nil }

    func dropEntered(info: DropInfo) {
        guard let agent else { return }
        isTargeted = true
        model.dropTip = SessionsSectionWords.pin(SessionParents.title(agent))
    }

    func dropUpdated(info: DropInfo) -> DropProposal? { DropProposal(operation: agent != nil ? .copy : .forbidden) }

    func dropExited(info: DropInfo) {
        guard isTargeted else { return }
        isTargeted = false
        model.dropTip = nil
    }

    func performDrop(info: DropInfo) -> Bool {
        defer {
            isTargeted = false
            model.dropTip = nil
            model.sessionDrag = nil
        }
        guard let agent else { return false }
        Task { await model.setPinned(agent, true) }
        return true
    }
}

/// The words of the rail's Sessions list.
enum SessionsSectionWords {
    /// The line at the top of the list while a session is dragged (#9131).
    static let pinHere = "Drop here to pin"

    /// The two groups of quiet rows (#9968).
    static let pinned = "Pinned"
    static let recent = "Recent"

    /// The note while a session is over that line.
    static func pin(_ title: String) -> String { "Pin \u{201C}\(title)\u{201D}" }
}

/// The reason a Sessions write failed, after the list has restored the record.
struct SessionWriteFailure: Identifiable {
    let id = UUID()
    let text: String

    init(_ write: AgentWrite, agent: Agent, reason: String, restored: Bool = false) {
        let action = "Could not \(write.verb) “\(SessionParents.title(agent))”."
        let why = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        let punctuation = why.last.map { ".!?".contains($0) } == true ? "" : "."
        let detail = why.isEmpty ? "" : " \(why)\(punctuation)"
        text = action + detail + (restored ? " It is back in the list." : "")
    }
}
