import AgentsKitCore
import SwiftUI

/// Work's places in the new main window (#10012, epic #10005): its own Back and Forward, so a page
/// opened here leaves the other windows' Work where it was. The lists are the app's with All
/// projects, else the filtered project's, which its project window shares (#8762).
@MainActor @Observable
final class MainWindowWorkModel: WorkModelForwarding {
    @ObservationIgnored private let base: AppModel
    let workLists: WorkLists
    /// The toolbar's project filter: its forge calls go to the project's forge (#10164).
    private let filter: ProjectWindowKey?
    var workHistory = LineageHistory<WorkPlace>()

    init(base: AppModel, lists: WorkLists, filter: ProjectWindowKey?, tab: WorkList.Kind) {
        self.base = base
        workLists = lists
        self.filter = filter
        workHistory.go(WorkPlace(kind: tab))
    }

    /// A list or an item's page, after the place shown now: Back goes to it.
    func showWork(_ place: WorkPlace) {
        if place != workHistory.current { workHistory.go(place) }
    }

    /// A tab: its list, with no Back. The tabs are the way between lists; Back is for an item's page.
    func show(tab: WorkList.Kind) {
        guard workPlace != WorkPlace(kind: tab) else { return }
        var history = LineageHistory<WorkPlace>()
        history.go(WorkPlace(kind: tab))
        workHistory = history
    }

    /// With the filter on a project, its words say "this project", as its window's do (#9472).
    var isProjectWindow: Bool { workLists.project != nil }

    /// A project's forge item, from the project's forge on the control plane (#10164).
    func forgeProjectItem(_ node: DaemonAPI.LineageNode, cursor: String?) async throws -> DaemonAPI.ForgeItemDetail? {
        guard filter != nil else { return nil }
        let method = node.kind == "pr" ? DaemonAPI.Method.forgePull : DaemonAPI.Method.forgeIssue
        let request = DaemonAPI.ForgeItemRequest(node: node, cursor: cursor)
        return try await base.controlRequests?.projectForge(method, request,
            project: ProjectPick.wireProject(filter), returning: DaemonAPI.ForgeItemDetail.self)
    }

    func forge<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable, returning: R.Type,
                                        on host: MachineRef) async throws -> R {
        if filter != nil, let result = try await base.controlRequests?.projectForge(method, params,
                project: ProjectPick.wireProject(filter), returning: R.self) {
            return result
        }
        return try await base.forge(method, params, returning: R.self, on: host)
    }

    func controlAll<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable,
                                             returning: R.Type) async throws -> R? {
        if filter != nil, ["forge/projectList", DaemonAPI.Method.forgeDiff, DaemonAPI.Method.forgeReady,
            DaemonAPI.Method.forgeCancelAutoMerge].contains(method) {
            return try await base.controlRequests?.projectForge(method, params,
                project: ProjectPick.wireProject(filter), returning: R.self)
        }
        return try await base.controlAll(method, params, returning: R.self)
    }

    var workBase: any WorkModel { base }
}

/// The Work page of the new main window (#10012): the tab bar Next, Issues, Pull requests, Releases and
/// Deploys (#10013) at its top, as the Cost page's tabs, under the toolbar's project filter. Next has the
/// Autopilot card at its top; the other tabs have Find in the toolbar. The window gives it an id per filter, so a new filter
/// starts a new model on the tab that was picked.
struct MainWindowWorkPage: View {
    @Environment(AppModel.self) private var model
    /// The toolbar's project filter: nil is All projects.
    let filter: ProjectWindowKey?
    /// The tab picked, kept by the window across filters.
    @Binding var tab: WorkList.Kind
    /// A list or an item asked for from elsewhere (⌘K, another project's link): shown, then cleared.
    @Binding var asked: WorkPlace?
    @State private var work: MainWindowWorkModel?

    var body: some View {
        Group {
            if let work {
                VStack(spacing: 0) {
                    tabs(work)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)
                    WorkView(model: work)
                        .webPlaceLinks()
                        .environment(\.workFindInToolbar, true)
                        .environment(\.workPageTitle, MainWindowWork.title)
                }
                .toolbar { toolbar(work) }
                    .onChange(of: work.workPlace) { _, place in
                        if let shown = MainWindowWork.tab(of: place), shown != tab { tab = shown }
                    }
            } else {
                Color.clear
            }
        }
        .onAppear {
            guard work == nil else { return }
            work = MainWindowWorkModel(base: model, lists: lists, filter: filter, tab: asked?.kind ?? tab)
            showAsked()
        }
        .onChange(of: asked) { showAsked() }
        // The project's folders come and go: its lists follow them, as its window's do.
        .onChange(of: filter.map(model.workProject(of:)), initial: true) { _, project in
            guard let project, let work, work.workLists.project != project else { return }
            work.workLists.project = project
        }
    }

    private func showAsked() {
        guard let place = asked, let work else { return }
        asked = nil
        work.showWork(place)
    }

    private var lists: WorkLists {
        guard let filter else { return model.workLists }
        return model.workLists(for: model.workProject(of: filter))
    }

    @ToolbarContentBuilder
    private func toolbar(_ work: MainWindowWorkModel) -> some ToolbarContent {
        if work.workHistory.canGoBack || work.workHistory.canGoForward {
            ToolbarItemGroup(placement: .navigation) {
                Button { work.workHistory.back() } label: { Image(toolbarIcon: "chevron.left") }
                    .disabled(!work.workHistory.canGoBack)
                    .help("Back")
                    .accessibilityLabel("Back")
                    .paperToolbarButton()
                Button { work.workHistory.forward() } label: { Image(toolbarIcon: "chevron.right") }
                    .disabled(!work.workHistory.canGoForward)
                    .help("Forward")
                    .accessibilityLabel("Forward")
                    .paperToolbarButton()
            }
            .paperToolbarBackground()
        }
    }

    /// The tab bar: a tab opens its list.
    private func tabs(_ work: MainWindowWorkModel) -> some View {
        HStack(spacing: Paper.Space.m) {
            Picker(MainWindowWork.title, selection: Binding(
                get: { MainWindowWork.tab(of: work.workPlace) },
                set: { picked in if let picked { work.show(tab: picked) } })) {
                ForEach(MainWindowWork.tabs) { kind in
                    Text(MainWindowWork.tabTitle(kind)).tag(Optional(kind))
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            Spacer(minLength: 0)
        }
    }
}
