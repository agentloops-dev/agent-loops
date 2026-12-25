import AgentsKitCore
import SwiftUI
import UIKit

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
    /// Places and Work fold, kept on this device (#10502), as the Mac's folds are.
    @AppStorage("remote.sidebar.placesOpen") private var placesOpen = true
    @AppStorage("remote.sidebar.workOpen") private var workOpen = true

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
            if isPhone {
                // The first screen's one large title, in the content so it never shrinks (#10358, problem 2).
                RemoteLargeTitle("Dragon Rider")
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .listRowBackground(Color.clear)
                    .selectionDisabled()
            }
            // Search (#10502), as the Mac's (#10463): opens the command finder, in place of a field.
            Button { model.commandMenu = "" } label: {
                RemotePlaceRow(AllProjectsSidebar.search, icon: "magnifyingglass", showsChevron: false)
            }
            .paperRowButton()
            .listRowInsets(rowInsets)
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
            .accessibilityHint(CommandMenuWords.label)
            // Needs you first, then Places, then Recent (#10368, option A of #10358).
            RemoteSessionRows(folders: every, query: "", folds: folds, showsDeviceCards: false, part: .needsYou)
            placesGroup
            RemoteSessionRows(folders: every, query: "", folds: folds, showsDeviceCards: false, part: .recent)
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
        .remotePageTitle(isPhone ? "" : "Dragon Rider")
        .toolbar {
            if !model.needsPairing {
                ToolbarItem(placement: .topBarLeading) {
                    Button { settings = true } label: { Image(icon: "gearshape") }
                        .accessibilityLabel("Settings")
                }
                ToolbarItem(placement: .primaryAction) { NewFolderMenu(showsMachineActions: false, composes: true) }
            }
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

    private var isPhone: Bool { UIDevice.current.userInterfaceIdiom == .phone }

    /// Places, with a count where a count means something (#10358, problem 4). It folds (#10502); folded,
    /// a page that needs you shows on the header.
    @ViewBuilder private var placesGroup: some View {
        PaperGroupHeader("Places", kind: .smart, isExpanded: $placesOpen, needsYouCount: placesNeedYou)
            .chevronAfterTitle()
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
            .selectionDisabled()
        if placesOpen {
            ForEach(PadSidebar.Page.allCases, id: \.self) { page in
                placeRow(page)
                if page == .work, workOpen {
                    ForEach(MainWindowWork.tabs) { kind in
                        Button { openWork(kind) } label: {
                            RemotePlaceRow(MainWindowWork.tabTitle(kind), icon: nil, showsChevron: false, isIndented: true)
                        }
                        .paperRowButton()
                        .listRowInsets(rowInsets)
                        .listRowSeparator(.hidden)
                        .accessibilityAddTraits(isWorkTab(kind) ? .isSelected : [])
                        .listRowBackground(isWorkTab(kind) ? AnyView(PaperSelectionRow()) : AnyView(Color.clear))
                    }
                }
            }
        }
    }

    @ViewBuilder private func placeRow(_ page: PadSidebar.Page) -> some View {
        let lit = page == chosenPage && !(page == .work && workOpen)
        HStack(spacing: 0) {
            Button { openPadPage(page, in: model) } label: {
                RemotePlaceRow(page.title, icon: page.icon, count: count(of: page), words: words(of: page),
                               isSelected: false, showsChevron: page != .work)
            }
            .paperRowButton()
            if page == .work {
                // Work folds (#10502): its own button, so the row still opens the page.
                Button { withAnimation(Paper.Motion.standard) { workOpen.toggle() } } label: {
                    Image(icon: "chevron.right")
                        .glyph(size: 12)
                        .foregroundStyle(Paper.tertiary)
                        .rotationEffect(.degrees(workOpen ? 90 : 0))
                        .frame(width: Paper.Size.rowHeightTouch, height: Paper.Size.rowHeightTouch)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain) // design-token-ignore button-style: a bare chevron with no chrome, as a disclosure draws it
                .accessibilityLabel(workOpen ? "Fold Work" : "Unfold Work")
            }
        }
        .listRowInsets(rowInsets)
        .listRowSeparator(.hidden)
        .accessibilityAddTraits(lit ? .isSelected : [])
        .listRowBackground(lit ? AnyView(PaperSelectionRow()) : AnyView(Color.clear))
    }

    /// Work's lists are its sub-entries (#10502), as the Mac's (#10399): one opens that list.
    private func openWork(_ kind: WorkList.Kind) {
        openPadPage(.work, in: model)
        model.showWorkTab(kind)
    }

    private func isWorkTab(_ kind: WorkList.Kind) -> Bool {
        chosenPage == .work && MainWindowWork.tab(of: model.workPlace) == kind
    }

    /// How many pages need you, for the folded header: a failed workflow or a dot badge.
    private var placesNeedYou: Int {
        let badges = model.projectBadges()
        return PadSidebar.Page.allCases.filter { page in
            guard let section = section(of: page), case .dot? = badges[section] else { return false }
            return true
        }.count
    }

    private func section(of page: PadSidebar.Page) -> SectionRail.Section? {
        switch page {
        case .work: .work
        case .workflows: .workflows
        default: nil
        }
    }

    /// A count where it means something: the machines that answer say "2 online"; the rest show a count when
    /// the badge has one.
    private func words(of page: PadSidebar.Page) -> String? {
        guard page == .machines else { return nil }
        let online = model.hostSections.filter { !$0.offline }.count
        return online > 0 ? "\(online) online" : nil
    }

    private func count(of page: PadSidebar.Page) -> Int? {
        guard page != .machines else { return nil }
        guard let section = section(of: page), case .count(let count)? = model.projectBadges()[section] else { return nil }
        return count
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
            RemoteWorkRoot()
        case .workflows: RemoteWorkflowsList().id(model.shownProject)
        case .machines: RemoteMachinesRoot()
        case .artifacts: RemoteArtifactsRoot()
        case .connectors: RemoteStatusConnectors(personal: false).id(model.shownProject)
        case .messages: EmptyView()
        }
    }
}
