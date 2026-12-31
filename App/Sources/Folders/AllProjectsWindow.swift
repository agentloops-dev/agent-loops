import AgentsKitCore
import AppKit
import SwiftUI

/// The scene of a project window (#10010): the main window's layout, the filter locked to one project.
enum AllProjectsWindowScene {
    /// The scene id of a project window: one per project, by its key. Renaming it renames the
    /// saved windows.
    static let projectID = "project-main"
}

/// What the menu bar and the model ask of a main window or a project window (#10007, #10019):
/// its pick, File ▸ New session (⌘N) and its sheets.
@MainActor
@Observable
final class AllProjectsWindowState {
    /// The project of a project window; nil in the main window.
    let locked: ProjectWindowKey?
    /// What its sidebar has picked: a session or a page.
    var pick: SidebarItem?
    /// A machine's page asked for from elsewhere (a notification, Show Machine in Settings).
    var machineAsked: MachineRef?
    /// A Work list or item asked for from elsewhere (⌘K, another project's link), until Work shows it.
    var workAsked: WorkPlace?
    /// Counted when ⌘N asks for the start form while the window is in front.
    var newSessionAsked = 0
    /// The Work page shown now, whose own history the mouse's Back and Forward step (#10546).
    @ObservationIgnored weak var work: MainWindowWorkModel?
    /// Its sheets, Find session and the chat's find bar: the main window has the app's.
    let requests: WindowRequests

    init(locked: ProjectWindowKey?, requests: WindowRequests) {
        self.locked = locked
        self.requests = requests
    }

    func askNewSession() { newSessionAsked += 1 }

    /// Work at `place`: its tab, and the item when it names one.
    func showWork(_ place: WorkPlace) {
        workAsked = place
        pick = .work(place.kind)
    }

    /// A page asked for from outside the window. A machine is Machines at that machine; a
    /// folder's page is not in this window, so the window only comes forward.
    func show(_ item: SidebarItem) {
        switch item {
        case .machine(let host):
            machineAsked = host
            pick = .allMachines
        case .session, .messages, .work, .allMachines, .projectConnectorsStatus, .allWorkflows, .spending, .allArtifacts, .needsYouPage:
            pick = item
        default:
            break
        }
    }
}

extension FocusedValues {
    /// The key window's state, while it is a main window or a project window (#10007).
    @Entry var allProjectsWindow: AllProjectsWindowState?
}

/// One sidebar for every project (#10006): + New session, Search, Pinned and Recent. Recent
/// has the sessions of all projects, newest first; a row is a dot and the title (#9832), and its
/// project is in the help tag. A picked session's chat shows in the detail, as in a session's
/// own window (#826). The Messages row opens today's Messages under the project filter (#10011); the
/// Work row opens Issues and Pull requests under it (#10012, #10013); the Connectors
/// row opens every project's connectors (#10014), the Workflows row every project's workflows (#10015); the
/// Machines row opens the list of machines across projects; the Reports row opens Cost, Velocity,
/// Cycle time and Follow-on commits under the filter, with the daily limit at the top of Cost (#10016).
///
/// With `locked`, it is that project's window (#10010): the same layout, the filter locked to the
/// project, and Pinned and Recent of the project only.
struct AllProjectsWindow: View {
    /// The project of a project window; nil in the main window.
    let locked: ProjectWindowKey?
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.appearsActive) private var appearsActive
    @Environment(\.openSettings) private var openSettings
    /// The session picked in the sidebar, kept with the window.
    @SceneStorage("allProjectsWindow.pick") private var storedPick = ""
    /// The project filter, kept with the window.
    @SceneStorage("allProjectsWindow.filter") private var storedFilter = ""
    /// The toolbar's project filter (#10009): the project it named, always one (#10223). Shared by
    /// every page and kept when the page changes; a chat hides it. Nil until a project is known.
    @State private var projectFilter: ProjectWindowKey?
    @State private var artifactFind = ""
    /// Some artifact has competing versions, as the Artifacts page last read (#10404).
    @State private var artifactsCompeting = false
    @State private var machineFind = ""
    @State private var machine: MachineRef?
    @State private var connectorFind = ""
    /// A project's Connectors page, opened from a row of Connectors (#10014).
    @State private var connectorFolder: FolderKey?
    @State private var workflowFind = ""
    /// A workflow's page, opened from a row of Workflows (#10015).
    @State private var workflow: MainWindowWorkflowsPage.Opened?
    /// Work's tab (#10012), kept with the window and across filters.
    @SceneStorage("allProjectsWindow.workTab") private var workTab = WorkList.Kind.issue
    /// Reports' tab (#10016), kept with the window and across filters.
    @SceneStorage("allProjectsWindow.reportsTab") private var reportsTab = MainWindowReports.Tab.cost
    /// The picked session's own page of its transcript, as a session's own window has.
    @State private var chat: PoppedChat?
    @State private var frame = SidebarFrame(defaults: nil, initiallyOpen: false)
    @State private var webHolders = WebHolders()
    @State private var states = SidebarStates()
    @State private var windowState: AllProjectsWindowState
    /// The pages the sidebar went to, for the toolbar's Back and Forward on a Mail page (#10457).
    @State private var pageHistory = LineageHistory<SidebarItem>()
    @State private var refreshes = 0

    /// The main window takes the app's requests, which the menu bar sets; a project window has its own.
    init(locked: ProjectWindowKey? = nil, requests: WindowRequests? = nil) {
        self.locked = locked
        _windowState = State(initialValue: AllProjectsWindowState(locked: locked, requests: requests ?? WindowRequests()))
    }

    private var pick: SidebarItem? {
        get { windowState.pick }
        nonmutating set { windowState.pick = newValue }
    }

    private var requests: WindowRequests { windowState.requests }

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
        asked(following(framed))
            // The filter keeps the project it names once the projects are read, so a newer session
            // elsewhere does not move it (#10223).
            .onChange(of: model.allProjectGroups.map(\.id)) { settleFilter() }
            .onChange(of: model.firstListDrawn) { settleFilter() }
    }

    private var sidebar: some View {
        AllProjectsSidebarList(pick: $windowState.pick, groups: groups, artifactsCompeting: artifactsCompeting,
                               newSession: newSession,
                               messages: activeFilter.map { model.messagesList(for: model.workProject(of: $0)) })
    }

    /// The columns, the toolbar and the window's environment.
    private var framed: some View {
        NavigationSplitView {
            sidebar
                .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 380)
        } detail: {
            detail
                .columnFloor()
                // Two fingers sideways go back and forward over a page; over a chat they show
                // its pane instead (#5784, #10546).
                .swipeBackForward(enabled: stepsBackForward, back: { step(back: true) }, forward: { step(back: false) })
                // The window's toasts (#10523): errors and Undo after Archive, at the foot of the
                // detail column. The main window only: the model holds one toast, and a project
                // window drawing it too would show it twice.
                .modifier(WindowToasts(isShown: locked == nil))
        }
        .paperGround()
        // Go ▸ Open File… (⌘P, #415) and the command menu (⌘K, #4787), over the window.
        .overlay { fileSearch }
        .overlay { commandMenu }
        // Its content cannot make it taller than the screen (#5739).
        .windowFloor(width: 640, height: 420)
        .toolbar { toolbar }
        // The mouse's back and forward buttons and a three-finger swipe (#9314, #10546), as the toolbar's ‹ ›.
        .pageBackForward(back: { step(back: true) }, forward: { step(back: false) })
        .modifier(RenameSheet(agent: agent))
        .navigationTitle(AppCheckout.windowTitle(windowTitle))
        .navigationSubtitle(agent.flatMap { projectName(of: $0) } ?? "")
        .focusedSceneValue(\.poppedChat, chat)
        .focusedSceneValue(\.poppedFrame, frame)
        .focusedSceneValue(\.allProjectsWindow, windowState)
        .environment(webHolders)
        .environment(frame)
        .environment(states)
        .environment(requests)
        .environment(\.mailRefreshes, refreshes)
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
    }

    /// What the window does as its pick, filter and asks change.
    private func following(_ content: some View) -> some View {
        content
        .onAppear(perform: restored)
        .onChange(of: pick, initial: true) { _, pick in
            if let pick, pageHistory.current != pick { pageHistory.go(pick) }
        }
        .onChange(of: pick) { _, pick in
            if case .session(let id)? = pick { storedPick = id.uuidString } else { storedPick = "" }
        }
        .onChange(of: projectFilter) { _, filter in storedFilter = filter?.stored ?? "" }
        .onChange(of: activeFilter) {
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
            model.closeWindowState(windowState)
        }
        // In front, its session is the one being watched, and is read there (#70).
        .onChange(of: appearsActive) {
            if let pickedID { model.popout(pickedID, isInFront: appearsActive) }
        }
    }

    /// What is asked of the window from elsewhere, and its sheets.
    private func asked(_ content: some View) -> some View {
        content
        // A machine's page asked for from elsewhere: a notification, or Show Machine at the end of
        // a Coder set-up in Settings (#7801).
        .onChange(of: windowState.machineAsked) { _, host in
            guard let host else { return }
            windowState.machineAsked = nil
            machine = host
        }
        .onChange(of: model.machinePage) { _, host in
            guard locked == nil, let host else { return }
            windowState.show(.machine(host))
        }
        // File ▸ Add Folder…, Clone Folder from Git URL… and Add a Machine… (#10019).
        .modifier(MainWindowFolderSheets(state: windowState))
    }

    private func restored() {
        if pick == nil, let id = UUID(uuidString: storedPick) { pick = .session(id) }
        if locked == nil, projectFilter == nil, let filter = ProjectWindowKey(stored: storedFilter) {
            projectFilter = filter
        }
        model.openWindowState(windowState)
        model.keepWindowOpeners(openWindow)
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

    private var windowTitle: String {
        if pick == .needsYouPage { return MainWindowNeedsYou.title }
        if pick == .messages { return MessagesList.title }
        if case .work = pick { return MainWindowWork.title }
        if pick == .allMachines { return "Machines" }
        if pick == .projectConnectorsStatus { return MainWindowConnectors.title }
        if pick == .allWorkflows { return MainWindowWorkflows.title }
        if pick == .spending { return MainWindowReports.title }
        if pick == .allArtifacts { return MainWindowArtifactsPage.title }
        return agent?.title ?? filterName
    }

    /// Back and Forward are the window's on a Mail page; Work's page has its own history.
    private var pageHasHistory: Bool {
        switch pick {
        case .messages, .projectConnectorsStatus, .allWorkflows, .allMachines, .spending, .allArtifacts: true
        default: false
        }
    }

    /// Whether the page has the toolbar's Back and Forward: a Mail page, or Work with its own.
    private var stepsBackForward: Bool {
        if case .work = pick { return true }
        return pageHasHistory
    }

    /// Back or Forward from the mouse or the trackpad (#10546), as the toolbar's ‹ › on this page:
    /// Work's own history on Work, the window's on a Mail page, nothing over a chat.
    private func step(back: Bool) {
        if case .work = pick {
            guard let work = windowState.work else { return }
            back ? work.workHistory.back() : work.workHistory.forward()
        } else if pageHasHistory {
            back ? pageHistory.back() : pageHistory.forward()
            pick = pageHistory.current
        }
    }

    private var pageRefreshes: Bool {
        switch pick {
        case .projectConnectorsStatus, .allWorkflows, .allMachines, .allArtifacts, .spending: true
        default: false
        }
    }

    /// Whether the pick is a page that the project filter serves, not a session.
    private var isPage: Bool {
        switch pick {
        case .needsYouPage, .messages, .work, .projectConnectorsStatus, .allWorkflows, .allMachines, .spending, .allArtifacts: true
        default: false
        }
    }

    @ViewBuilder
    private var detail: some View {
        if isPage, activeFilter == nil, model.firstListDrawn {
            // With no project at all, a page has nothing to filter (#10223).
            ContentUnavailableView(ProjectTitleMenu.noProjects, icon: "folder.badge.plus",
                                   description: Text(ProjectTitleMenu.noProjectsLine)) {
                Button(ProjectMenus.newProject) { Task { await model.newProject() } }
                    .buttonStyle(.paperProminent)
            }
        } else if pick == .needsYouPage {
            MainWindowNeedsYouPage(filter: activeFilter, groups: model.allProjectGroups) { pick = .session($0) }
        } else if pick == .messages {
            AllProjectsMessagesPage(filter: activeFilter).id(activeFilter)
        } else if case .work = pick {
            MainWindowWorkPage(filter: activeFilter, tab: $workTab, asked: $windowState.workAsked,
                               shown: { windowState.work = $0 }).id(activeFilter)
                .onChange(of: pick, initial: true) { _, picked in
                    if case .work(let kind) = picked, kind != workTab { workTab = kind }
                }
        } else if pick == .projectConnectorsStatus {
            MainWindowConnectorsPage(filter: activeFilter, find: $connectorFind, opened: $connectorFolder)
        } else if pick == .allWorkflows {
            MainWindowWorkflowsPage(filter: activeFilter, find: $workflowFind, opened: $workflow) { pick = .session($0) }
        } else if pick == .allMachines {
            MainWindowMachines(find: $machineFind, machine: $machine)
        } else if pick == .spending {
            MainWindowReportsPage(filter: activeFilter, tab: reportsTab)
        } else if pick == .allArtifacts {
            MainWindowArtifactsPage(filter: activeFilter, find: $artifactFind, hasCompeting: $artifactsCompeting).id(activeFilter)
        } else if let chat, agent != nil {
            GeometryReader { pane in
                ChatWithInspector(chat: chat, width: pane.size.width,
                                  overChat: InspectorPlace.isOver(columnWidth: pane.size.width))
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

    /// Open File… (⌘P): the picked session's files by name; the file opens in the inspector's Files.
    @ViewBuilder
    private var fileSearch: some View {
        if requests.showsFileSearch, let agent {
            FileSearch(place: agent.cwd.lastPathComponent,
                       search: { await model.findFiles($0, for: agent.id) },
                       choose: { file in
                           requests.showsFileSearch = false
                           let state = states.state(for: agent.id)
                           state.folder = file.url.deletingLastPathComponent()
                           state.openFile = file.url
                           state.openLine = nil
                           frame.pane = .files
                           if !frame.isOpen { frame.open() }
                       },
                       dismiss: { requests.showsFileSearch = false })
            .id(agent.id)
        }
    }

    /// The command menu (⌘K): the menu bar's actions, sessions, folders and Work items.
    @ViewBuilder
    private var commandMenu: some View {
        if let actions = requests.commandMenu {
            CommandMenuView(items: CommandMenuItems.items(model, actions: actions,
                                                          here: agent.map { FolderKey(host: $0.host, folder: $0.folderPath) }),
                            repos: CommandMenuItems.repos(model),
                            choose: { item in
                                requests.commandMenu = nil
                                if let action = actions.first(where: { $0.item.id == item.id }) {
                                    action.perform()
                                } else {
                                    CommandMenuItems.open(item, model, window: windowState, openSettings: { openSettings() })
                                }
                            },
                            dismiss: { requests.commandMenu = nil })
                .task { await model.userScope.readMenuFiles(model) }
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
                        // The project's branches back from a server into its folder on this Mac (#1473, #10545).
                        if let target = model.bringBackTarget(model.projectGroup(project)?.folders ?? []) {
                            Button(MachinePickerAsk.bringBackMenu) {
                                requests.askBringBack(into: target, from: model.bringBackSources)
                            }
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
        if pageHasHistory, pageHistory.canGoBack || pageHistory.canGoForward {
            ToolbarItemGroup(placement: .navigation) {
                Button { pageHistory.back(); pick = pageHistory.current } label: { Image(toolbarIcon: "chevron.left") }
                    .disabled(!pageHistory.canGoBack)
                    .help("Back")
                    .accessibilityLabel("Back")
                    .paperToolbarButton()
                Button { pageHistory.forward(); pick = pageHistory.current } label: { Image(toolbarIcon: "chevron.right") }
                    .disabled(!pageHistory.canGoForward)
                    .help("Forward")
                    .accessibilityLabel("Forward")
                    .paperToolbarButton()
            }
            .paperToolbarBackground()
        }
        // Refresh (⌘R) for the Mail pages whose own toolbar has none: Messages and Work have theirs.
        if pageRefreshes {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton { refreshes += 1; Task { await model.refreshWorkflows() } }
            }
            .paperToolbarBackground()
        }
        if agent != nil, chat != nil {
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

/// File ▸ Add Folder…, Clone Folder from Git URL… and Add a Machine… in a main window or a project
/// window (#10019), as Welcome had them (#8733). In a project window, Add Folder… adds to its project
/// with no picker (#8736); in the main window it is New Project…'s panel with its Project picker (#2671).
private struct MainWindowFolderSheets: ViewModifier {
    @Environment(AppModel.self) private var model
    let state: AllProjectsWindowState
    @State private var isCloning = false
    @State private var isChoosingServerFolder = false
    @State private var targetHost: MachineRef = .mac
    @State private var addingMachine: ControlSettingsModel?

    func body(content: Content) -> some View {
        content
            .onChange(of: state.requests.folderSheet, initial: true) { _, sheet in
                guard let sheet else { return }
                switch sheet {
                case .chooseFolder(let host):
                    // A project window's own Add Folder… takes this Mac's folder (`AddsFolderToProject`).
                    if state.locked != nil, model.isOnThisMac(host) { return }
                    state.requests.folderSheet = nil
                    targetHost = host
                    if model.isOnThisMac(host) {
                        Task { _ = await model.newProject() }
                    } else {
                        isChoosingServerFolder = true
                    }
                case .clone(let host):
                    state.requests.folderSheet = nil
                    targetHost = host
                    isCloning = true
                case .addMachine:
                    state.requests.folderSheet = nil
                    addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
                }
            }
            .modifier(AddsFolderToBackgroundProject(project: state.locked, requests: state.requests,
                                                    name: state.locked.flatMap { model.projectWindowName($0) } ?? "") { _ in })
            .sheet(isPresented: $isCloning) { CloneSheet(host: targetHost).paperSheet() }
            .sheet(isPresented: $isChoosingServerFolder) { RemoteFolderSheet(host: targetHost).paperSheet() }
            .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
                if let control = addingMachine {
                    AddMachineSheet(control: control, start: .newMachine)
                        .task { await control.start() }
                        .onDisappear { control.stop() }
                        .paperSheet()
                }
            }
            // The project's settings or one folder's, over the window (066, #3280).
            .settingsSheets(state.requests)
            // The machine picker of Add Folder On…, Clone Folder On… and Bring Back from a
            // Machine… (#5621), and the Bring back sheet a pick opens (#1473, #10545).
            .machinePickerSheet(state.requests)
            .bringBackSheet(state.requests)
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
    let artifactsCompeting: Bool
    let newSession: () -> Void
    /// The project's Messages, for the unread dot on the Messages row (#10398).
    let messages: MessagesListState?
    @State private var folds = SidebarFolds(defaults: WindowDefaults.store, scope: ".allProjectsWindow")
    /// The page rows whose sub-entries show (#10397), per window.
    @SceneStorage("sidebar.openPages") private var openPagesRaw = ""
    /// Reports' tab (#10403), the window's own key: a sub-entry sets it.
    @SceneStorage("allProjectsWindow.reportsTab") private var reportsTab = MainWindowReports.Tab.cost
    private var openPages: Set<String> {
        get { Set(openPagesRaw.split(separator: "\n").map(String.init)) }
        nonmutating set { openPagesRaw = newValue.sorted().joined(separator: "\n") }
    }
    /// Group by (#10374): kept by this client, not by one window.
    @State private var grouping = SessionGroupingStore.window
    /// Recent shows its rows (#10479), per window; ungrouped only.
    @SceneStorage("sidebar.recentOpen") private var recentOpen = true
    /// Places shows its page rows (#10501), per window.
    @SceneStorage("sidebar.placesOpen") private var placesOpen = true

    private var connectorsFolders: [DaemonAPI.FolderSummary] {
        groups.map { SidebarProjects.connectorsFolder($0) { !model.hostUnreachable($0) } }
    }

    /// A page that needs you (#10501): the dot a folded Places shows.
    private var placesNeedYou: Bool {
        MainWindowNeedsYou.badge(model.needsYouRows(groups: groups)) != nil
            || model.connectorRows(filter: nil).contains(where: \.needsYou)
            || workflowRows.contains(where: \.failed)
            || (model.controlPlaneHosts ?? []).contains { MainWindowMachines.needsYou(model, $0.id) }
            || artifactsCompeting
    }

    var body: some View {
        let labels = AllProjectsSidebar.labels(groups) { model.projectWindowName(ProjectWindowKey($0.main)) }
        let list = SessionsRailList(AllProjectsSidebar.folders(groups), labels: labels, in: model.work)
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
            // Search (#10463): opens the command menu, as ⌘K does, in place of a search field.
            // No key text on the row (#10496).
            Button(action: openCommandMenu) {
                PaperRow(AllProjectsSidebar.search) {
                    PaperRowIcon(icon: "magnifyingglass")
                } trailing: {
                    EmptyView()
                }
            }
            .paperRowButton()
            .listRowInsets(EdgeInsets())
            .selectionDisabled()
            // The page rows sit in Places, as the iPad's sidebar has it (#10501); it folds, and a folded
            // Places shows an orange dot when a page needs you.
            PaperGroupHeader("Places", kind: .smart, isExpanded: $placesOpen)
                .chevronAfterTitle()
                .needsYouDot(placesNeedYou)
                .listRowInsets(EdgeInsets())
                .listRowSeparator(.hidden)
                .selectionDisabled()
            if placesOpen {
            // Every ask that waits on the person, with its count, only while there is one (#10430).
            // The machine and account cards that were here are on this page now.
            if let waiting = MainWindowNeedsYou.badge(model.needsYouRows(groups: groups)) {
                NeedsYouSidebarRow(count: waiting)
                    .listRowInsets(EdgeInsets())
                    .tag(SidebarItem.needsYouPage)
            }
            // The page rows, Messages first (#10011, epic #10005).
            pageRow(MessagesList.title, icon: "bubble.left.and.bubble.right", tag: .messages, subEntries: [],
                    unread: messages?.rows.contains(where: \.isUnread) == true)
            // Work's lists are its sub-entries (#10012, #10399); a click on Work folds it (#10521).
            pageRow(MainWindowWork.title, icon: "list.number", tag: nil,
                    subEntries: MainWindowWork.tabs.map { SidebarSubEntry(id: $0.rawValue, title: MainWindowWork.tabTitle($0)) },
                    shown: { pick == .work(WorkList.Kind(rawValue: $0.id) ?? .issue) }) { entry in
                if let kind = WorkList.Kind(rawValue: entry.id) { pick = .work(kind) }
            }
            // Every project's connectors on the list page pattern (#10014); no sub-entries (#10400).
            pageRow(MainWindowConnectors.title, icon: "bolt.horizontal.circle", tag: .projectConnectorsStatus,
                    subEntries: [], needsYou: model.connectorRows(filter: nil).contains(where: \.needsYou))
            // Every project's workflows on the list page pattern (#10015).
            pageRow(MainWindowWorkflows.title, icon: "flowchart", tag: .allWorkflows, subEntries: [],
                    needsYou: workflowRows.contains(where: \.failed), isRunning: workflowRows.contains(where: \.isRunning))
            // Machines has no sub-entries (#10402): an orange dot when a machine needs you.
            pageRow("Machines", icon: "server.rack", tag: .allMachines, subEntries: [],
                    needsYou: (model.controlPlaneHosts ?? []).contains { MainWindowMachines.needsYou(model, $0.id) })
            // Reports folds into its four reports (#10403); a sub-entry opens that report, a click on Reports folds it (#10521).
            pageRow(MainWindowReports.title, icon: "chart.bar", tag: nil,
                    subEntries: MainWindowReports.Tab.allCases.map { SidebarSubEntry(id: $0.rawValue, title: $0.title) },
                    shown: { pick == .spending && reportsTab.rawValue == $0.id }) { entry in
                reportsTab = MainWindowReports.Tab(rawValue: entry.id) ?? .cost
                pick = .spending
            }
            pageRow(MainWindowArtifactsPage.title, icon: "archivebox", tag: .allArtifacts, subEntries: [],
                    needsYou: artifactsCompeting)
            }
            // Branches on their way back from another machine, and what came (#4640, #10545):
            // only while there is one, on every page, as the old sidebar had them.
            ForEach(model.bringBacks) { bringBack in
                BringingBackRow(bringBack: bringBack)
                    .appText(.supporting)
                    .padding(.horizontal, Paper.Space.s)
                    .listRowInsets(EdgeInsets())
                    .selectionDisabled()
            }
            if !model.firstListDrawn {
                PaperRowSkeleton(share: 0.7)
                    .selectionDisabled()
            }
            if !list.pinned.isEmpty {
                header(SessionsRailList.pinnedTitle)
            }
            if grouping.grouping == .none {
                ForEach(list.pinned, id: \.folder) { pins in
                    rows(list.pinnedRows[pins.folder] ?? [], in: .smart(.pinned), labels: labels)
                }
            } else {
                grouped(list.pinned.flatMap { list.pinnedRows[$0.folder] ?? [] }, in: .smart(.pinned),
                        labels: labels, section: SessionsRailList.pinnedTitle)
            }
            // Grouped, the group headers stand alone; the first holds the Group by menu (#10479).
            if model.firstListDrawn, grouping.grouping == .none {
                recentHeader
            }
            if model.firstListDrawn, list.pinned.isEmpty, list.recentRows.isEmpty {
                Text(list.isSearching ? "No sessions match." : SessionsRailList.emptyWords)
                    .appText(.supporting)
                    .foregroundStyle(Paper.tertiary)
                    .padding(.horizontal, Paper.Space.s)
                    .selectionDisabled()
            }
            if grouping.grouping == .none {
                if recentOpen { rows(list.recentRows, in: .sessions, labels: labels) }
            } else {
                grouped(list.recentRows, in: .sessions, labels: labels, section: SessionsRailList.recentTitle, groupMenu: true)
            }
        }
        .listStyle(.sidebar)
        // → and ← unfold and fold Work or Reports while one of its pages shows (#10521): its row takes no
        // pick, so the list's keys reach it this way.
        .onKeyPress(.rightArrow) { foldShownPageRow(open: true) }
        .onKeyPress(.leftArrow) { foldShownPageRow(open: false) }
        // The names of shared projects, which the old windows' sidebar loaded (#10019).
        .task(id: SidebarProjects.sharedProjects(groups)) {
            await model.projectNames.load(SidebarProjects.sharedProjects(groups), from: model.controlRequests)
        }
        // The connections that ended (#3407): the host tells no client, so read them on
        // connecting, when the projects' Connectors folders change, and every five minutes.
        .task(id: EndedConnectionsRead(connected: model.isConnected, folders: connectorsFolders.map(\.key))) {
            while !Task.isCancelled {
                await model.refreshEndedConnections(folders: connectorsFolders)
                try? await Task.sleep(for: .seconds(300))
            }
        }
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
        .environment(\.paperSessionList, true)
        .environment(\.sidebarPicks, SidebarPicks(items: Set([pick].compactMap { $0 })))
        .paperRowDots()
        .background { SidebarHighlightOff() }
    }

    /// Go ▸ Command Menu… (⌘K, #4787): its menu item pressed, so it opens with the same actions.
    private func openCommandMenu() {
        guard let go = NSApp.mainMenu?.items.compactMap(\.submenu).first(where: { menu in
            menu.items.contains { $0.title == CommandMenuWords.menuItem }
        }), let item = go.items.first(where: { $0.title == CommandMenuWords.menuItem }) else { return }
        // As opening the menu does: SwiftUI brings a menu's items up to date only then, so a Go menu
        // never opened would still be off.
        go.delegate?.menuNeedsUpdate?(go)
        go.update()
        guard item.isEnabled else { return }
        go.performActionForItem(at: go.index(of: item))
    }

    /// Every project's workflows (#10401): a failed one marks the Workflows row orange, a running one accent.
    private var workflowRows: [MainWindowWorkflows.Row] {
        MainWindowWorkflows.rows(groups.map { group in
            let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
            return MainWindowWorkflows.Project(key: ProjectWindowKey(group.main), name: group.main.name,
                                               folder: folder, workflows: model.work.workflows(in: folder.folder))
        }, filter: nil)
    }

    /// A page row that folds (#10397): the row, then its sub-entries while it is unfolded. A page
    /// with none has no chevron and opens on its tag. A page with sub-entries has no tag: a click on
    /// it folds or unfolds it (#10521), and a sub-entry opens the page with its filter on; the one
    /// `shown` is drawn picked.
    @ViewBuilder
    private func pageRow(_ title: String, icon: String, tag: SidebarItem?, subEntries: [SidebarSubEntry], needsYou: Bool = false, isRunning: Bool = false, unread: Bool = false,
                         shown: @escaping (SidebarSubEntry) -> Bool = { _ in false },
                         open: @escaping (SidebarSubEntry) -> Void = { _ in }) -> some View {
        let isOpen = pageOpen(title)
        if let tag {
            SidebarPageRow(title: title, icon: icon, hasSubEntries: false, isOpen: isOpen, needsYou: needsYou,
                           isRunning: isRunning, unread: unread)
                .listRowInsets(EdgeInsets())
                .tag(tag)
        } else {
            SidebarPageRow(title: title, icon: icon, hasSubEntries: true, isOpen: isOpen, needsYou: needsYou,
                           isRunning: isRunning, unread: unread)
                .listRowInsets(EdgeInsets())
                // Folded, the row is drawn picked while one of its pages shows, as the web's and the iPad's are.
                .paperRowSelected(!isOpen.wrappedValue && subEntries.contains(where: shown))
                .selectionDisabled()
        }
        if tag == nil, isOpen.wrappedValue {
            ForEach(subEntries) { entry in
                Button { open(entry) } label: { PaperRow(entry.title, level: 1) { EmptyView() } trailing: { EmptyView() } }
                    .paperRowButton()
                    .paperRowSelected(shown(entry))
                    .listRowInsets(EdgeInsets())
                    .selectionDisabled()
            }
        }
    }

    /// Whether a page row's sub-entries show (#10397), kept per window.
    private func pageOpen(_ title: String) -> Binding<Bool> {
        Binding(get: { openPages.contains(title) },
                set: { if $0 { openPages.insert(title) } else { openPages.remove(title) } })
    }

    private func foldShownPageRow(open: Bool) -> KeyPress.Result {
        guard let title = shownPageRow, pageOpen(title).wrappedValue != open else { return .ignored }
        withAnimation(Paper.Motion.standard) { pageOpen(title).wrappedValue = open }
        return .handled
    }

    /// The page row that folds over the page shown (#10521), for → and ←: Work or Reports.
    private var shownPageRow: String? {
        if case .work = pick { return MainWindowWork.title }
        return pick == .spending ? MainWindowReports.title : nil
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

    /// A section's rows in groups of the chosen grouping (#10374), each with a header that folds.
    /// Worked out in one pass over the rows; a folded group is given no rows.
    @ViewBuilder
    private func grouped(_ all: [SidebarTree.Row], in place: SidebarFolds.Fold, labels: [FolderKey: String],
                         section: String, groupMenu: Bool = false) -> some View {
        let made = SessionGrouping.groups(all, by: grouping.grouping, agent: { model.work.agent($0) },
                                          project: { agent in
                                              labels[FolderKey(host: agent.host, folder: agent.folderPath)]
                                                  ?? agent.folderPath.lastPathComponent
                                          },
                                          machine: { model.hosts.label($0.host) })
        ForEach(made) { group in
            let key = section + "/" + group.id
            let open = Binding(get: { grouping.isOpen(key) }, set: { grouping.set(key, open: $0) })
            Group {
                if groupMenu, group.id == made.first?.id {
                    PaperGroupHeader(group.title, kind: .folder, isExpanded: open, count: group.count) { groupByPicker }
                        .chevronAfterTitle()
                        .menuAlwaysShown()
                } else {
                    PaperGroupHeader(group.title, kind: .folder, isExpanded: open, count: group.count)
                        .chevronAfterTitle()
                }
            }
                .listRowInsets(EdgeInsets())
                .listRowSeparator(.hidden)
                .selectionDisabled()
            if open.wrappedValue {
                rows(group.rows, in: place, labels: labels)
            }
        }
    }

    /// The Group by menu (#10374): the same pick as View ▸ Group By.
    private var groupByPicker: some View {
        Picker(SessionGrouping.menuTitle, selection: $grouping.grouping) {
            ForEach(SessionGrouping.allCases) { Text($0.title).tag($0) }
        }
        .pickerStyle(.inline)
    }

    /// Recent, ungrouped (#10479): folds, with the Group by menu always drawn at its right.
    private var recentHeader: some View {
        PaperGroupHeader(SessionsRailList.recentTitle, kind: .smart, isExpanded: $recentOpen) { groupByPicker }
            .chevronAfterTitle()
            .menuAlwaysShown()
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }

    /// Pinned: a group that does not fold (#9968).
    private func header(_ title: String) -> some View {
        plainHeader(title)
    }

    private func plainHeader(_ title: String) -> some View {
        PaperGroupHeader(title, kind: .smart)
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }
}

/// What starts the read of ended connections again (#3407).
private struct EndedConnectionsRead: Equatable {
    var connected: Bool
    var folders: [FolderKey]
}
