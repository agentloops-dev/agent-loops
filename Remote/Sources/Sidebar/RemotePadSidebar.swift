import AgentsKitCore
import SwiftUI

/// The iPad's one sidebar for all projects (#10256, epic #10005), as the Mac main window's: **+ New
/// session**, **Search**, **Messages**, **Work**, **Connectors**, **Workflows**, **Machines**,
/// **Artifacts**, a rule, then **Pinned** and **Recent** across every project, a row a dot and the
/// title. It takes the place of the rail, its columns, the Needs You cards and Status. Reports stay
/// off the Remote (their tier). Work and the lists open as a page of the detail, with their pages
/// pushed on its stack (`RemotePadPage`); the project they show is the title menu's.
struct RemotePadSidebar: View {
    @Environment(RemoteModel.self) private var model
    @Binding var settings: Bool
    @State private var folds = SidebarFolds(scope: "")
    /// The search field's words once typing pauses, so a keystroke costs the field and not a
    /// pass over every folder (#176).
    @State private var searched = ""

    private var query: String { model.sidebarSearch }

    private var selection: Binding<SidebarItem?> {
        Binding(get: { model.sidebarItem },
                set: { item in
                    // A list clears its selection by itself while rows come and go: that must not
                    // empty the detail.
                    guard let item else { return }
                    // The session already open, picked again: to its latest message (#1349).
                    if item == model.sidebarItem, case .session = item { model.scrollToEnd() }
                    model.sidebarItem = item
                })
    }

    /// Every folder of every project, in the sidebar's order: nothing filters the sidebar.
    private var folders: [DaemonAPI.FolderSummary] {
        SidebarOrder.folders(model.folders, servers: model.hostSections.map(\.id).filter { $0 != .mac })
    }

    var body: some View {
        let every = folders
        List(selection: selection) {
            Group {
                newSessionRow
                if !query.trimmingCharacters(in: .whitespaces).isEmpty {
                    Button { model.commandMenu = query } label: {
                        Label(CommandMenuWords.searchRow(query), icon: CommandFinder.Kind.action.symbol)
                            .lineLimit(1)
                    }
                    .accessibilityHint(CommandMenuWords.label)
                }
                ForEach(PadSidebar.Page.allCases, id: \.self) { page in pageRow(page) }
                Rectangle().fill(Paper.rule).frame(height: 1)
                    .listRowInsets(EdgeInsets(top: Paper.Space.xs, leading: 0, bottom: Paper.Space.xs, trailing: 0))
                    .listRowSeparator(.hidden)
                    .listRowBackground(Color.clear)
                    .accessibilityHidden(true)
            }
            .selectionDisabled()
            RemoteSessionRows(folders: every, query: searched, folds: folds, showsDeviceCards: false,
                              showsNeedsYou: false)
            if !searched.isEmpty, model.searchHasMore {
                Button("More matches…") { Task { await model.searchMore() } }
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
            if !model.work.storeNotes.isEmpty {
                Section {
                    ForEach(model.work.storeNotes, id: \.self) { note in
                        Label(note, icon: "exclamationmark.triangle")
                            .appText(.fine)
                            .foregroundStyle(Paper.secondary)
                            .accessibilityElement(children: .combine)
                    }
                }
            }
        }
        .modifier(RemoteListKeys())
        .remoteQuietRows()
        .environment(\.sidebarPick, model.sidebarItem)
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
        .toolbarBackground(Paper.sidebar, for: .navigationBar)
        .modifier(SidebarSearchField(isOn: true))
        .navigationTitle("Dragon Rider")
        .toolbar {
            if !model.needsPairing {
                ToolbarItem(placement: .topBarLeading) {
                    Button { settings = true } label: { Image(icon: "gearshape") }
                        .accessibilityLabel("Settings")
                }
                ToolbarItem(placement: .primaryAction) { NewFolderMenu(showsMachineActions: false) }
            }
        }
        .task(id: query) {
            let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            if words != searched { searched = words }
            await model.searchSessions(words)
        }
        // Every folder's workflows and pinned pages, and the rows' lease marks (#175).
        .shows([.workflows, .pins, .leases])
        .safeAreaInset(edge: .top, spacing: 0) {
            RemoteSessionsUpdateBanner()
        }
        .overlay {
            if model.folders.isEmpty, model.needsPairing || model.isStale || model.sessionsSnapshot == .ready {
                Waiting()
            }
        }
        .refreshable { await model.catchUp() }
    }

    private var newSessionRow: some View {
        Button {
            if let folder = model.newSessionFolder { model.sidebarItem = .folder(folder) }
        } label: {
            PaperRow(PadSidebar.newSession, icon: "square.and.pencil", time: nil)
                .paperRowSelected(isNewSession)
        }
        .paperRowButton()
        .disabled(model.isStale || model.newSessionFolder == nil)
        .listRowInsets(rowInsets)
    }

    private var isNewSession: Bool {
        if case .folder = model.sidebarItem { return true }
        return false
    }

    private func pageRow(_ page: PadSidebar.Page) -> some View {
        let chosen = page == chosenPage
        return Button { openPadPage(page, in: model) } label: {
            PaperRow(page.title, icon: page.icon, time: badge(of: page))
                .paperRowSelected(chosen)
        }
        .paperRowButton()
        .listRowInsets(rowInsets)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }

    /// The count the tab bar's badge had (#10257): the machines of the project in view, on the
    /// Machines row. The other tabs' badges are the session rows' own marks.
    private func badge(of page: PadSidebar.Page) -> String? {
        guard page == .machines, case .count(let count)? = model.projectBadges()[.machines] else { return nil }
        return SectionRail.Badge.ring(count)
    }

    /// The page row that is lit: the open list, or the page a pick from outside belongs to.
    private var chosenPage: PadSidebar.Page? {
        model.padPage ?? (model.sidebarItem == .messages ? .messages : nil)
    }

    private var rowInsets: EdgeInsets {
        EdgeInsets(top: 0, leading: Paper.Space.s, bottom: 0, trailing: Paper.Space.s)
    }
}

/// Opens the page of a sidebar row in the detail (#10256): Messages is a page of its own; the other
/// rows are lists, drawn by `RemotePadPage`.
@MainActor
func openPadPage(_ page: PadSidebar.Page, in model: RemoteModel) {
    if let item = page.item {
        model.sidebarItem = item
    } else {
        model.sidebarItem = nil
        model.padPage = page
    }
}

/// A page row's list in the iPad's detail, with the pages it opens pushed on a stack of its own, as
/// an iPhone's tab does (#9239).
struct RemotePadPage: View {
    @Environment(RemoteModel.self) private var model
    let page: PadSidebar.Page
    @State private var path: [PhoneTabs.Place] = []

    var body: some View {
        NavigationStack(path: $path) {
            root
                .environment(\.inPadPage, true)
                .phonePages()
        }
        .environment(\.inPadPage, true)
    }

    @ViewBuilder
    private var root: some View {
        switch page {
        case .work:
            RemoteWorkRoot { item in
                if case .work(let kind) = item { model.openWorkList(kind) }
                path = [.page(item)]
            }
        case .workflows: RemoteWorkflowsList().id(model.shownProject)
        case .machines: RemoteMachinesRoot()
        case .artifacts: RemoteArtifactsRoot()
        case .connectors: RemoteStatusConnectors(personal: false).id(model.shownProject)
        case .messages: EmptyView()
        }
    }
}
