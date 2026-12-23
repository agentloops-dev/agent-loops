import AgentsKitCore
import AppKit
import SwiftUI

/// The scene of Window ▸ New Main Window (#10006, epic #10005): the main window of every
/// project, beside today's windows, which stay until the epic's last slice.
enum AllProjectsWindowScene {
    /// The scene id (`AgentsApp`). Renaming it renames the saved windows.
    static let id = "all-projects"
    /// The scene id of a project window of the new layout (#10010): one per project, by its key.
    /// Not prefixed with `id`, so `isMain` never takes one for the main window.
    static let projectID = "project-main"

    /// The main window, by its scene id alone: `canBecomeMain` is false for a minimised window.
    static func isMain(_ window: NSWindow) -> Bool {
        window.identifier?.rawValue.hasPrefix("\(id)-AppWindow") == true
    }

    /// Window ▸ Main Window (#10010): the main window in front, opened when none is.
    @MainActor
    static func bringForward(opening openWindow: OpenWindowAction) {
        guard let window = NSApp.windows.first(where: isMain) else { return openWindow(id: id) }
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
    }
}

/// What the menu bar asks of the all-projects window (#10007): File ▸ New session (⌘N).
@MainActor
@Observable
final class AllProjectsWindowState {
    /// Counted when ⌘N asks for the start form while the window is in front.
    var newSessionAsked = 0

    func askNewSession() { newSessionAsked += 1 }
}

extension FocusedValues {
    /// All Projects' window state, while it is the key window (#10007).
    @Entry var allProjectsWindow: AllProjectsWindowState?
}

/// One sidebar for every project (#10006): + New session, Search, Pinned and Recent. Recent
/// has the sessions of all projects, newest first; a row is a dot and the title (#9832), and its
/// project is in the help tag. A picked session's chat shows in the detail, as in a session's
/// own window (#826). The Messages row opens today's Messages under the project filter (#10011); the
/// Work row opens Next, Issues, Pull requests, Releases and Deploys under it (#10012, #10013); the Connectors
/// row opens every project's connectors (#10014), the Workflows row every project's workflows (#10015); the
/// Machines row opens the list of machines across projects; the Reports row opens Cost, Velocity,
/// Cycle time and Achievements under the filter, with the daily limit at the top of Cost (#10016).
///
/// With `locked`, it is that project's window (#10010): the same layout, the filter locked to the
/// project, and Pinned and Recent of the project only.
struct AllProjectsWindow: View {
    /// The project of a project window; nil in the main window.
    var locked: ProjectWindowKey?
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.appearsActive) private var appearsActive
    /// The session picked in the sidebar, kept with the window.
    @SceneStorage("allProjectsWindow.pick") private var storedPick = ""
    /// The project filter, kept with the window.
    @SceneStorage("allProjectsWindow.filter") private var storedFilter = ""
    @State private var pick: SidebarItem?
    @State private var query = ""
    /// The toolbar's project filter (#10009): the project it named, always one (#10223). Shared by
    /// every page and kept when the page changes; a chat hides it. Nil until a project is known.
    @State private var projectFilter: ProjectWindowKey?
    @State private var artifactFind = ""
    @State private var machineFind = ""
    @State private var machine: MachineRef?
    @State private var connectorFind = ""
    /// A project's Connectors page, opened from a row of Connectors (#10014).
    @State private var connectorFolder: FolderKey?
    @State private var workflowFind = ""
    /// A workflow's page, opened from a row of Workflows (#10015).
    @State private var workflow: MainWindowWorkflowsPage.Opened?
    /// Work's tab (#10012), kept with the window and across filters.
    @SceneStorage("allProjectsWindow.workTab") private var workTab = WorkList.Kind.next
    /// Reports' tab (#10016), kept with the window and across filters.
    @SceneStorage("allProjectsWindow.reportsTab") private var reportsTab = MainWindowReports.Tab.cost
    /// The picked session's own page of its transcript, as a session's own window has.
    @State private var chat: PoppedChat?
    @State private var frame = SidebarFrame(defaults: nil, initiallyOpen: false)
    @State private var webHolders = WebHolders()
    @State private var states = SidebarStates()
    @State private var requests = WindowRequests()
    @State private var windowState = AllProjectsWindowState()

    private var pickedID: UUID? {
        if case .session(let id) = pick { return id }
        return nil
    }

    private var agent: Agent? { pickedID.flatMap { model.work.agent($0) } }

    /// The projects this window shows: all of them, or the locked project's alone.
    private var groups: [SidebarProjects.Group] {
        AllProjectsFilter.groups(model.allProjectGroups, locked: locked)
    }

    /// The filter's project (#10223): the picked one, else the newest session's project, else the
    /// first by name, also when its project has gone. Nil only with no project.
    private var activeFilter: ProjectWindowKey? {
        if let locked { return locked }
        let all = model.allProjectGroups
        return AllProjectsFilter.active(projectFilter, in: all, newest: newestFolder(in: all)) {
            model.projectWindowName(ProjectWindowKey($0.main))
        }
    }

    /// The folder of the newest session of `groups`.
    private func newestFolder(in groups: [SidebarProjects.Group]) -> FolderKey? {
        SessionsRailList(AllProjectsSidebar.folders(groups), in: model.work).recent.first
            .flatMap { model.work.agent($0) }
            .map { FolderKey(host: $0.host, folder: $0.folderPath) }
    }

    /// The filter's choice now, by name.
    private var filterName: String {
        projectChoices.first { $0.key == activeFilter }?.name ?? ""
    }

    private var projectChoices: [AllProjectsFilter.Choice] {
        AllProjectsFilter.choices(model.allProjectGroups) { model.projectWindowName(ProjectWindowKey($0.main)) }
    }

    private var filterSelection: Binding<ProjectWindowKey?> {
        Binding(get: { activeFilter }, set: { if let key = $0 { projectFilter = key } })
    }

    var body: some View {
        window
            // The filter keeps the project it names once the projects are read, so a newer session
            // elsewhere does not move it (#10223).
            .onChange(of: model.allProjectGroups.map(\.id)) { settleFilter() }
            .onChange(of: model.firstListDrawn) { settleFilter() }
    }

    private var window: some View {
        NavigationSplitView {
            AllProjectsSidebarList(pick: $pick, groups: groups, query: query, newSession: newSession)
                .searchable(text: $query, placement: .sidebar, prompt: Text("Search"))
                .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 380)
        } detail: {
            detail
                .columnFloor()
        }
        .paperGround()
        // Its content cannot make it taller than the screen (#5739).
        .windowFloor(width: 640, height: 420)
        .toolbar { toolbar }
        .navigationTitle(AppCheckout.windowTitle(windowTitle))
        .navigationSubtitle(agent.flatMap { projectName(of: $0) } ?? "")
        .focusedSceneValue(\.poppedChat, chat)
        .focusedSceneValue(\.poppedFrame, frame)
        .focusedSceneValue(\.allProjectsWindow, windowState)
        .environment(webHolders)
        .environment(frame)
        .environment(states)
        .environment(requests)
        .tint(Paper.accent)
        // A file a chat links to is on its host. A session's link picks it here.
        .environment(\.openURL, OpenURLAction { url in
            if case .agent(let id) = AttentionLink.parse(url) {
                pick = .session(id)
                return .handled
            }
            guard let fileURL = ChatLinkURL.fileURL(from: url) else { return .systemAction }
            model.open(fileURL, on: agent?.host ?? .mac)
            return .handled
        })
        .onAppear(perform: restored)
        .onChange(of: pick) { _, pick in
            if case .session(let id)? = pick { storedPick = id.uuidString } else { storedPick = "" }
        }
        .onChange(of: projectFilter) { _, filter in storedFilter = filter?.stored ?? "" }
        .onChange(of: activeFilter) {
            restoreMachineIfFilteredOut()
            connectorFolder = nil
            workflow = nil
        }
        // File ▸ New session (⌘N) while this window is in front (#10007).
        .onChange(of: windowState.newSessionAsked) { newSession() }
        .task(id: pickedID) {
            guard chat?.id != pickedID else { return }
            if let chat { model.closePopout(chat) }
            chat = pickedID.map { model.openPopout($0) }
            if let pickedID { model.popout(pickedID, isInFront: appearsActive) }
        }
        .onDisappear {
            if let chat { model.closePopout(chat) }
            chat = nil
        }
        // In front, its session is the one being watched, and is read there (#70).
        .onChange(of: appearsActive) {
            if let pickedID { model.popout(pickedID, isInFront: appearsActive) }
        }
    }

    private func restored() {
        if pick == nil, let id = UUID(uuidString: storedPick) { pick = .session(id) }
        if locked == nil, projectFilter == nil, let filter = ProjectWindowKey(stored: storedFilter) {
            projectFilter = filter
        }
        settleFilter()
        // Opened with no other window, it is what connects (#8733).
        model.keepConnected()
    }

    /// Keeps the project the filter names (#10223), once the first list is drawn: the last one, or
    /// else the newest session's project, or the first by name.
    private func settleFilter() {
        guard locked == nil, model.firstListDrawn, let active = activeFilter, projectFilter != active else { return }
        projectFilter = active
    }

    /// A machine that the new filter leaves out goes back to the list.
    private func restoreMachineIfFilteredOut() {
        if let machine, !AllProjectsFilter.includes(machine, filter: activeFilter, in: model.allProjectGroups) {
            self.machine = nil
        }
    }

    private var windowTitle: String {
        if pick == .messages { return MessagesList.title }
        if case .work = pick { return MainWindowWork.title }
        if pick == .allMachines { return machine.map(model.hosts.label) ?? "Machines" }
        if pick == .projectConnectorsStatus { return MainWindowConnectors.title }
        if pick == .allWorkflows { return MainWindowWorkflows.title }
        if pick == .spending { return MainWindowReports.title }
        if pick == .allArtifacts { return MainWindowArtifactsPage.title }
        return agent?.title ?? (locked == nil ? AllProjectsSidebar.title : filterName)
    }

    /// Whether the pick is a page that the project filter serves, not a session.
    private var isPage: Bool {
        switch pick {
        case .messages, .work, .projectConnectorsStatus, .allWorkflows, .allMachines, .spending, .allArtifacts: true
        default: false
        }
    }

    @ViewBuilder
    private var detail: some View {
        if isPage, activeFilter == nil, model.firstListDrawn {
            // With no project at all, a page has nothing to filter (#10223).
            ContentUnavailableView(ProjectTitleMenu.noProjects, icon: "folder.badge.plus",
                                   description: Text(ProjectTitleMenu.noProjectsLine)) {
                Button(WelcomeWindow.newProject) { Task { await model.newProject() } }
                    .buttonStyle(.paperProminent)
            }
        } else if pick == .messages {
            AllProjectsMessagesPage(filter: activeFilter).id(activeFilter)
        } else if case .work = pick {
            MainWindowWorkPage(filter: activeFilter, tab: $workTab).id(activeFilter)
        } else if pick == .projectConnectorsStatus {
            MainWindowConnectorsPage(filter: activeFilter, find: $connectorFind, opened: $connectorFolder)
        } else if pick == .allWorkflows {
            MainWindowWorkflowsPage(filter: activeFilter, find: $workflowFind, opened: $workflow) { pick = .session($0) }
        } else if pick == .allMachines {
            MainWindowMachines(filter: activeFilter, find: $machineFind, machine: $machine)
        } else if pick == .spending {
            MainWindowReportsPage(filter: activeFilter, tab: $reportsTab)
        } else if pick == .allArtifacts {
            MainWindowArtifactsPage(filter: activeFilter, find: $artifactFind).id(activeFilter)
        } else if let chat, agent != nil {
            GeometryReader { pane in
                ChatWithInspector(chat: chat, width: pane.size.width,
                                  overChat: InspectorPlace.isOver(windowWidth: pane.size.width))
            }
            .onGeometryChange(for: Double.self) { $0.size.width } action: { frame.windowWidth = $0 }
        } else if pickedID == nil {
            ContentUnavailableView(AllProjectsSidebar.pickSession, icon: "bubble.left.and.bubble.right",
                                   description: Text(AllProjectsSidebar.pickSessionNote))
        } else if chat?.looked == true {
            SessionDeletedPage(next: .closeWindow)
        } else if let chat, let failure = chat.work.transcriptLoadFailure {
            // Not looked for: its host did not answer, so it is not called deleted (#2743).
            SessionNotLoadedPage(failure: failure) { await model.loadTranscript(of: chat) }
        } else {
            ProgressView()
                .controlSize(.small)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    /// The project filter shared by every page, and Pin, Rename and Archive on a chat.
    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        if pickedID == nil {
            ToolbarItem(placement: .navigation) {
                Menu {
                    Picker("Project", selection: filterSelection) {
                        ForEach(projectChoices) { choice in
                            Text(choice.name).tag(choice.key)
                        }
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                    // One project window per project (#10010): opening it again brings it forward.
                    if let project = activeFilter {
                        Divider()
                        Button(AllProjectsFilter.openProjectWindow(filterName)) {
                            openWindow(id: AllProjectsWindowScene.projectID, value: project)
                        }
                    }
                } label: {
                    Text(filterName)
                }
                .fixedSize()
                // A project window's filter is locked to its project.
                .disabled(locked != nil)
                .help(locked == nil ? "Filter pages by project" : "This window shows \(filterName) only")
            }
        }
        if let agent, chat != nil {
            ToolbarItemGroup {
                PinButton(agent: agent)
                RenameButton(agent: agent, place: .ownWindow)
                ArchiveButton(agent: agent)
            }
            .paperToolbarBackground()
            ToolbarItem { SidebarToggle() }
                .visibilityPriority(.high)
                .paperToolbarBackground()
        }
    }

    /// A session's project, by name.
    private func projectName(of agent: Agent) -> String? {
        model.work.folder(FolderKey(host: agent.host, folder: agent.folderPath))
            .flatMap { model.projectWindowName(ProjectWindowKey($0)) }
    }

    /// + New session: today's form (#5798), in the picked session's project, else the
    /// project filter's, else the newest's.
    private func newSession() {
        let groups = self.groups
        let newest = newestFolder(in: groups)
        let picked = agent.map { FolderKey(host: $0.host, folder: $0.folderPath) }
        guard let project = AllProjectsSidebar.newSessionProject(
            picked: picked, filter: activeFilter, newest: newest, groups: groups) else { return }
        model.backgroundStartProject = project
        openWindow(id: BackgroundStartScene.id)
    }
}

/// Messages in the main window (#10011): today's page under the project filter. The project has its
/// own list, as its project window has.
private struct AllProjectsMessagesPage: View {
    @Environment(AppModel.self) private var model
    let filter: ProjectWindowKey?

    var body: some View {
        if let filter {
            let project = model.workProject(of: filter)
            let list = model.messagesList(for: project)
            MessagesView(list: list)
                // The project's folders come and go: its list follows them.
                .onChange(of: project, initial: true) { _, project in
                    if list.project != project { list.project = project }
                }
        }
    }
}

/// The sidebar’s actions and the Pinned and Recent sessions of every project.
private struct AllProjectsSidebarList: View {
    @Environment(AppModel.self) private var model
    @Binding var pick: SidebarItem?
    /// Every project in the main window, one in a project window (#10010).
    let groups: [SidebarProjects.Group]
    let query: String
    let newSession: () -> Void
    @State private var folds = SidebarFolds(defaults: WindowDefaults.store, scope: ".allProjectsWindow")

    var body: some View {
        let labels = AllProjectsSidebar.labels(groups) { model.projectWindowName(ProjectWindowKey($0.main)) }
        let list = SessionsRailList(AllProjectsSidebar.folders(groups), labels: labels, in: model.work,
                                    query: query.trimmingCharacters(in: .whitespacesAndNewlines))
        List(selection: $pick) {
            Button(action: newSession) {
                PaperRow(AllProjectsSidebar.newSession) {
                    PaperRowIcon(icon: "square.and.pencil")
                } trailing: {
                    EmptyView()
                }
            }
            .paperRowButton()
            .listRowInsets(EdgeInsets())
            .selectionDisabled()
            // The page rows, Messages first (#10011, epic #10005).
            PaperRow(MessagesList.title) {
                PaperRowIcon(icon: "bubble.left.and.bubble.right")
            } trailing: {
                EmptyView()
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.messages)
            // One row for Work (#10012): its tabs are on its page, so the tag names no list.
            PaperRow(MainWindowWork.title) {
                PaperRowIcon(icon: "list.number")
            } trailing: {
                EmptyView()
            }
            .help(MainWindowWork.help)
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.work(.next))
            // Every project's connectors on the list page pattern (#10014).
            PaperRow(MainWindowConnectors.title) {
                PaperRowIcon(icon: "bolt.horizontal.circle")
            } trailing: {
                EmptyView()
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.projectConnectorsStatus)
            // Every project's workflows on the list page pattern (#10015).
            PaperRow(MainWindowWorkflows.title) {
                PaperRowIcon(icon: "flowchart")
            } trailing: {
                EmptyView()
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.allWorkflows)
            PaperRow("Machines") {
                PaperRowIcon(icon: "server.rack")
            } trailing: {
                EmptyView()
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.allMachines)
            // One row for Reports (#10016): its tabs are on its page, so the tag names Cost, the first.
            PaperRow(MainWindowReports.title) {
                PaperRowIcon(icon: "chart.bar")
            } trailing: {
                EmptyView()
            }
            .help(MainWindowReports.help)
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.spending)
            PaperRow(MainWindowArtifactsPage.title) {
                PaperRowIcon(icon: "archivebox")
            } trailing: {
                EmptyView()
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.allArtifacts)
            if !model.firstListDrawn {
                PaperRowSkeleton(share: 0.7)
                    .selectionDisabled()
            }
            if !list.pinned.isEmpty {
                header(SessionsRailList.pinnedTitle)
            }
            ForEach(list.pinned, id: \.folder) { pins in
                rows(list.pinnedRows[pins.folder] ?? [], in: .smart(.pinned), labels: labels)
            }
            if model.firstListDrawn {
                header(SessionsRailList.recentTitle)
            }
            if model.firstListDrawn, list.pinned.isEmpty, list.recentRows.isEmpty {
                Text(list.isSearching ? "No sessions match." : SessionsRailList.emptyWords)
                    .appText(.supporting)
                    .foregroundStyle(Paper.tertiary)
                    .padding(.horizontal, Paper.Space.s)
                    .selectionDisabled()
            }
            rows(list.recentRows, in: .sessions, labels: labels)
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
        .environment(\.paperSessionList, true)
        .environment(\.sidebarPicks, SidebarPicks(items: Set([pick].compactMap { $0 })))
        .paperRowMatch(query)
        .paperRowDots()
        .background { SidebarHighlightOff() }
    }

    /// One tagged row per session, so List need not walk each row's conditions on a pick (#10079).
    private func rows(_ rows: [SidebarTree.Row], in place: SidebarFolds.Fold, labels: [FolderKey: String]) -> some View {
        ForEach(FoldedRow.rows(rows, in: place)) { row in
            VStack {
                TreeSessionRow(tree: row.item, folds: folds, places: labels, showsSwipeActions: false)
            }
            .listRowInsets(EdgeInsets())
            .tag(SidebarItem.session(row.item.id))
            .sessionSwipes(model: model) { model.work.agent(row.item.id) }
        }
    }

    /// Pinned or Recent: a group that does not fold (#9968).
    private func header(_ title: String) -> some View {
        PaperGroupHeader(title, kind: .smart)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }
}
