import AgentsKitCore
import AppKit
import SwiftUI

/// What the menu bar asks of the window, for the things that live in a view's own
/// state rather than on the model: a sheet the folder list opens, and the prompt
/// taking the keyboard.
///
/// There is one window (New Window is gone from File, and tabbing is off), so one of
/// these, made by the app and handed to both the menus and the window.
@MainActor
@Observable
final class WindowRequests {
    enum FolderSheet: Equatable {
        /// A folder, or a clone, on this Mac or on a server (#495: the File menu is the
        /// one way in now the sidebar's New folder menu has gone).
        case chooseFolder(MachineRef = .mac), clone(MachineRef = .mac), addMachine
    }

    /// Set by a menu item, taken (and cleared) by the main window, which owns the sheets.
    var folderSheet: FolderSheet?

    /// Set to put the keyboard in a new session's prompt, and cleared by the prompt that
    /// takes it. A flag rather than an event, because New session from inside a chat
    /// asks before the folder page — and its prompt — exists.
    var wantsPromptFocus = false

    /// Set by File ▸ Start In… (⌃⌘P, #8746), taken (and cleared) by the new session's folder
    /// pill in a project's window, which opens its list.
    var wantsStartIn = false

    /// Set to put the keyboard in the sidebar's search field.
    var wantsSessionSearchFocus = false

    /// Set by Find in transcript (#1532), taken (and cleared) by the main window's chat, which
    /// shows its find bar.
    var wantsChatFind = false

    /// Set by Prompts (#1658), taken (and cleared) by the main window's chat, which shows
    /// its Prompts list.
    var wantsPrompts = false

    /// Set by the Connectors section's + (#9329), taken (and cleared) by the project's
    /// connectors page, which opens Add Connector…'s catalogue.
    var wantsAddConnector = false

    /// Open file… is up over the window (#415), searching the open session's folders.
    var showsFileSearch = false

    /// The ⌘K command menu is up over the window (#4787), with the actions the menu bar
    /// offered when it was asked for; nil while it is shut.
    var commandMenu: [CommandMenuAction]?

    /// Help ▸ Report a problem… is up over the window (#3718).
    var showsReportProblem = false

    /// The Project Settings pane showing, or nil while the sheet is shut (066, #3280). Set
    /// by the folder's context menu, the menu bar and the folder's banner, and taken down by
    /// the sheet's Done. The project is the selected folder's.
    var projectSettings: ProjectSettingsPane?

    /// The folder whose Folder Settings are up (#3280), or nil. Set by the folder's context
    /// menu and Project Settings' Folders, taken down by the sheet's Done.
    var folderSettings: FolderSettingsAsk?

    /// The folder and host of the Bring back from ‹host›… sheet that is up (#1473), or nil.
    var bringBackFromHost: BringBackFromHostRequest?

    /// The machine picker a menu item opened (#5621): Add Folder On…, Bring Back from a Machine…, or nil.
    var machinePicker: MachinePickerAsk?

    func focusPrompt() { wantsPromptFocus = true }
}

/// The menu bar: every action the window offers on a button or a context menu, in
/// the place a Mac user looks for it, with a key.
///
/// Archive is ⌥⌘⌫ rather than ⌘⌫. A menu's key equivalent is seen before the text
/// field's, and ⌘⌫ is "delete to the start of the line" in the prompt, which is where
/// the keyboard nearly always is.
struct AgentsCommands: Commands {
    let model: AppModel
    let requests: WindowRequests
    let frame: SidebarFrame

    /// The session in the key window when that is a window of its own (#826).
    @FocusedValue(\.poppedFrame) private var poppedFrame
    @FocusedValue(\.poppedChat) private var popped
    /// The main window or a project window, while it is in front (#10007, #10019).
    @FocusedValue(\.allProjectsWindow) private var focusedWindow
    /// The Work page in the key window when that is a window of its own (#5475).
    @FocusedValue(\.workWindow) private var workWindow
    /// A Markdown page on screen in the key window (#1419), for View ▸ Zoom.
    @FocusedValue(\.pageZoom) private var pageZoom
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    /// Whether the chat draws the agent's thoughts (#1725), turned on and off here (#2383).
    @AppStorage(ChatThoughts.showsKey, store: WindowDefaults.store) private var showsThoughts = ChatThoughts.showsAtFirst

    private var window: AllProjectsWindowState? {
        if let focusedWindow { return focusedWindow }
        #if DEBUG
        // The walk socket sends menu actions without activating the app. With no key
        // window, a walk uses the main window's command context.
        if ControlConfig.walk != nil, NSApp.keyWindow == nil { return model.mainWindow }
        #endif
        return nil
    }

    /// What the Session menu acts on: the key window's session, a session's own (#826) or the
    /// one picked in a main window or project window.
    private var sessionAgent: Agent? {
        if workWindow != nil { return nil }
        if let popped { return model.work.agent(popped.id) }
        return nil
    }

    /// The key window's inspector, shell and sheets.
    private var keyFrame: SidebarFrame { poppedFrame ?? frame }
    private var keyRequests: WindowRequests { window?.requests ?? requests }
    /// Open file searches the session picked in a main window or project window.
    private var canSearchFiles: Bool { window != nil && sessionAgent != nil }
    /// The chat Find in transcript searches: a main window's or a project window's (#8747).
    private var findChat: Agent? { window != nil ? sessionAgent : nil }
    private var panes: [SidebarPane] { SidebarPane.allCases }
    /// The items that need a project are off while there is none (#8733): the help tag says why.
    private var needsProject: Bool { model.allProjectGroups.isEmpty }
    /// The key window's folder: its session's, else its project's main folder.
    private var keyFolder: DaemonAPI.FolderSummary? {
        if let agent = sessionAgent {
            let key = FolderKey(host: agent.host, folder: agent.folderPath)
            if let summary = model.liveFolders.first(where: { $0.key == key }) { return summary }
        }
        guard let project = window?.locked else { return nil }
        return model.projectGroup(project)?.main
    }
    /// The folder on this Mac that Bring Back from a Machine… comes into: of the key folder's project.
    private var bringBackTarget: DaemonAPI.FolderSummary? {
        guard let keyFolder else { return nil }
        let group = model.allProjectGroups.first { $0.folders.contains { $0.key == keyFolder.key } }
        return model.bringBackTarget(group?.folders ?? [keyFolder])
    }

    /// The sidebar's pages, in its order (#10019): ⌘1 to ⌘8, Needs you first (#10430).
    private var pages: [(title: String, item: SidebarItem)] {
        [(MainWindowNeedsYou.title, .needsYouPage), (MessagesList.title, .messages), (MainWindowWork.title, .work(.issue)),
         (MainWindowConnectors.title, .projectConnectorsStatus), (MainWindowWorkflows.title, .allWorkflows),
         ("Machines", .allMachines), (MainWindowReports.title, .spending), (MainWindowArtifactsPage.title, .allArtifacts)]
    }

    private func addMachine() {
        if window == nil { model.bringMainWindowForward(opening: openWindow) }
        keyRequests.folderSheet = .addMachine
    }

    var body: some Commands {
        // The standard Show/Hide Sidebar (⌃⌘S).
        SidebarCommands()

        // Dragon Rider ▸ Install dragon Command… (#6875): Settings ▸ Machines ▸ This Mac, whose
        // Command line section installs it, as VS Code and Docker put theirs in the app menu.
        CommandGroup(after: .appSettings) {
            Button(DragonCommand.menuItem) { model.settingsPaneAsked = .machines; openSettings() }
            // Add Machine… also works when there is no project window.
            Button(ProjectMenus.addMachine) { addMachine() }
        }

        CommandGroup(replacing: .newItem) {
            Button("New session") { newSession() }
                .keyboardShortcut(MenuKeys.newSession)
                .needsProject(needsProject)
            Button("New session in a worktree") { newSession(inWorktree: true) }
                .keyboardShortcut(MenuKeys.newWorktreeSession)
                .disabled(!model.draftWorktrees.canMakeNew)
                .needsProject(needsProject)
            Button(BackgroundStartScene.title) { newBackgroundSession() }
                .keyboardShortcut(MenuKeys.newBackgroundSession)
                .needsProject(needsProject)
            Divider()
            // A folder makes a new project (#8734).
            Button(ProjectMenus.newProject) { newProject() }
            Divider()
            Button("Add folder…") { addFolder() }
                .keyboardShortcut(MenuKeys.addFolder)
            Button("Clone folder from Git URL…") { clone() }
                .keyboardShortcut(MenuKeys.cloneFolder)
            // On a server (037).
            FolderOnMenus(model: model, requests: requests)
            // As the Machines header's `+` (#3973): the sheet, on the default provider (#4634).
            Button("New Machine…") { model.newMachine() }
                .keyboardShortcut("m", modifiers: [.command, .shift])
                .disabled(model.needsFirstRun || ControlConfig.endpoint == nil)
            // As Machine setup… in the sidebar's Machines menu (#2755); a machine joins a control plane, so
            // with none (the window is at first run) there is nothing to add it to.
            Button(AddMachine.Words.menuItem) { addMachine() }
                .keyboardShortcut("o", modifiers: [.command, .control])
                .disabled(model.needsFirstRun)
            Divider()
            Button("Show in Finder") { showInFinder() }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(folderForFinder == nil)
                .needsProject(needsProject)
            Button(ProjectSettingsWords.menuItem) { projectSettings() }
                .keyboardShortcut(",", modifiers: [.command, .option])
                .disabled(keyFolder == nil)
                .needsProject(needsProject)
            // The key window's folder (#8754, the #8585 spec).
            Button(ProjectSettingsWords.folderMenuItem) {
                if let keyFolder { keyRequests.folderSettings = FolderSettingsAsk(folder: keyFolder.key) }
            }
            .keyboardShortcut(",", modifiers: [.command, .option, .control])
            .disabled(keyFolder == nil)
            .needsProject(needsProject)
            // The key window's project's branches back from a server into its folder on this
            // Mac (#1473, #10545); only while a server can bring them back.
            if !model.bringBackSources.isEmpty {
                Button(MachinePickerAsk.bringBackMenu) {
                    if let bringBackTarget { keyRequests.askBringBack(into: bringBackTarget, from: model.bringBackSources) }
                }
                .disabled(bringBackTarget == nil)
                .needsProject(needsProject)
            }
        }

        // A Markdown page's text (#1419), as Safari and Preview have it.
        CommandGroup(after: .toolbar) {
            Button("Actual Size") { pageZoom?.actualSize() }
                .keyboardShortcut("0")
                .disabled(pageZoom?.isActualSize ?? true)
            Button("Zoom In") { pageZoom?.zoomIn() }
                .keyboardShortcut("+")
                .disabled(!(pageZoom?.canZoomIn ?? false))
            Button("Zoom Out") { pageZoom?.zoomOut() }
                .keyboardShortcut("-")
                .disabled(!(pageZoom?.canZoomOut ?? false))
            Divider()
        }

        CommandGroup(after: .sidebar) {
            // Group the sessions by None, Project, Machine or State (#10374), with no shortcut.
            Picker(SessionGrouping.menuTitle, selection: Bindable(SessionGroupingStore.window).grouping) {
                ForEach(SessionGrouping.allCases) { Text($0.title).tag($0) }
            }
            Divider()
            // The sidebar's pages (#10019), ⌘1–⌘8 in its order, as the rail's sections had them (#8740).
            ForEach(Array(pages.enumerated()), id: \.offset) { index, page in
                Button(page.title) { show(page.item) }
                    .keyboardShortcut(MenuKeys.page(at: index))
            }
            Divider()
            Button(inspectorWords) { toggleInspector() }
                .keyboardShortcut(MenuKeys.inspector)
                .disabled(sessionAgent == nil || !inspectorFits)
            Divider()
            ForEach(Array(panes.enumerated()), id: \.element) { index, pane in
                Button(pane.title) { show(pane) }
                    .keyboardShortcut(MenuKeys.pane(at: index))
                    // A question card's options are ⌥1…n (#8740), so these stay on while one is up.
                    .disabled(sessionAgent == nil || !inspectorFits)
            }
            // A second key for the Terminal pane (#10773): a menu item has one key, and ⌥⌘3 stays.
            Button("Open Terminal") { show(.terminal) }
                .keyboardShortcut(MenuKeys.terminal)
                .disabled(sessionAgent == nil || !inspectorFits)
            Divider()
            // Settings ▸ Resources (#10025).
            Button("Resources") { model.showResources(); openSettings() }
                .keyboardShortcut(MenuKeys.resources)
            // Settings ▸ Runtimes (#10025; was Status's page, #3998).
            Button("Runtimes") { model.showRuntimes(); openSettings() }
                .keyboardShortcut(MenuKeys.runtimes)
            // The person's own, in Settings ▸ You (#3998).
            Button("Connectors") { model.settingsPaneAsked = .connectors; openSettings() }
            // Settings ▸ You ▸ Secrets (#5257, #10025).
            Button("Secrets") { model.showSecrets(); openSettings() }
                .disabled(ControlConfig.endpoint == nil)
            // Settings ▸ You ▸ Accounts (#5258, #10025).
            Button("Accounts") { model.showAccounts(); openSettings() }
                .disabled(ControlConfig.endpoint == nil)
            Divider()
            // A menu item rather than a shortcut on the button. The button only
            // exists while you are scrolled away from the end, which is precisely
            // when a keyboard route is no help if it lives on the button.
            Button("Jump to latest") { popped?.scrollToEnd() }
                .keyboardShortcut(.downArrow, modifiers: .command)
                .disabled(sessionAgent == nil)
            // Next to the chat, not in Settings (#2383); no key, as none is clearly right.
            Button(ChatThoughts.menuTitle(showsThoughts: showsThoughts)) { showsThoughts.toggle() }
                .help(ChatThoughts.menuHelp)
            Divider()
            // ⌘F is always Find in transcript (#4787): greyed, and still ⌘F, with no chat open in the
            // window in front or on a host too old to find (#1748, #1867). ⌘K finds sessions.
            let find = ChatFindItem.of(chatOpen: findChat != nil,
                                       hostFinds: model.agent(findChat?.id, has: Capability.agentsFind1))
            Button("Find in transcript") { keyRequests.wantsChatFind = true }
                .keyboardShortcut(MenuKeys.findInChat)
                .disabled(!find.isEnabled)
                .help(find == .needsUpdate ? UpdateWords.hostNeedsUpdate : "Find words in this chat's prompts and replies")
        }

        CommandMenu("Session") {
            let agent = sessionAgent
            // Held while something is already on its way to it (#87).
            let acting = agent.flatMap { model.acting($0.id) } != nil
            Button("Stop") { act { await model.stop($0.id) } }
                .keyboardShortcut(MenuKeys.stop)
                .disabled(agent.map { !model.canStop($0) } ?? true || acting)
            // Title case, as menu items are; the button says it in a sentence.
            Button("Carry on") { act { await model.carryOn($0.id) } }
                .keyboardShortcut(.return, modifiers: [.command, .shift])
                .disabled(agent.map { !model.isBlocked($0) } ?? true)
            // Undo after Archive (#1534): ⌘Z while the strip offers it, and only then, so a
            // text field's own Undo is the key's the rest of the time.
            if model.archiveUndo != nil {
                Button("Undo archive") { Task { await model.undoArchive() } }
                    .keyboardShortcut("z")
            }
            // The same for Unarchive, Rename and label changes (#4793).
            if let undo = model.sessionUndo {
                Button(undo.menuTitle) { Task { await model.undoSessionChange() } }
                    .keyboardShortcut("z")
            }
            if agent?.state == .archived {
                Button("Unarchive") { act { await model.unarchive($0.id) } }
                    .keyboardShortcut(.delete, modifiers: [.command, .option])
            } else {
                Button("Archive") { archive() }
                    .keyboardShortcut(MenuKeys.archive)
                    .disabled(agent == nil || acting)
            }
            // At the top of its folder whatever its state (#180).
            let pinned = agent.map(model.isPinned) ?? false
            Button(pinned ? "Unpin" : "Pin") {
                guard let agent else { return }
                Task { await model.setPinned(agent, !pinned) }
            }
            .disabled(agent == nil || agent?.state == .archived)
            // High, Medium, Low or From issue (#5849), as the row's menu has it.
            if let agent, agent.state != .archived {
                SessionPriorityMenu(agent: agent) { priority in
                    Task { await model.setPriority(agent.id, priority) }
                }
            }
            // The person's title (#751), edited in the key window's toolbar.
            Button("Rename…") { rename() }
            .disabled(agent == nil || agent?.state == .archived)
            // The words selected in a reply, into the prompt as a quote (#1553). The reply's
            // own menu is the text's, so the key is the way to it there.
            Button("Quote in prompt") {
                guard let agent, let words = ChatSelection.text() else { NSSound.beep(); return }
                model.offeredQuote = PromptOffer(agentID: agent.id, words: words)
            }
            .keyboardShortcut("'", modifiers: [.command, .shift])
            .disabled(agent == nil || agent?.state == .archived)
            Divider()
            Button("Branch") { act { await model.fork($0.id) } }
                .keyboardShortcut(MenuKeys.branch)
                .disabled(agent == nil || agent?.state == .archived)
            Divider()
            // Beside the main window or on another screen (#826). Its own window is
            // already one.
            Button("Open in new window") {
                guard let agent else { return }
                openWindow(id: MainWindow.poppedSceneID, value: agent.id)
            }
            .keyboardShortcut("o", modifiers: [.command, .option, .shift])
            .disabled(agent == nil || (popped != nil && window == nil))
        }

        // The main window. The windows open are listed below it by the system, by title.
        CommandGroup(before: .windowList) {
            // The main window (#10019): one sidebar for every project. Each project window is listed
            // below by the system.
            Button(AllProjectsSidebar.mainWindowItem) { model.bringMainWindowForward(opening: openWindow) }
                .keyboardShortcut(MenuKeys.mainWindow)
            #if DEBUG
            // Each standard component in each state, light and dark (#8629). Debug builds only.
            Button(ComponentGallery.title) { openWindow(id: ComponentGallery.id) }
            #endif
            Divider()
        }

        CommandMenu("Go") {
            // Every session, folder, issue, pull request and action, found by its words (#4787).
            // A terminal with the keyboard takes ⌘K first, to clear (#401).
            Button(CommandMenuWords.menuItem) { openCommandMenu() }
                .keyboardShortcut(MenuKeys.commandMenu)
                .disabled(window == nil)
            // ⌘P, as in every editor: the session's files by name (#415).
            Button("Open file…") { keyRequests.showsFileSearch = true }
                .keyboardShortcut(MenuKeys.openFile)
                .disabled(!canSearchFiles)
            Divider()
            // A Work page's own window has its Back and Forward (#5475).
            Button("Back") { workWindow?.pages.step(back: true) }
                .keyboardShortcut(MenuKeys.back)
                .disabled(!(workWindow?.pages.canGoBack ?? false))
            Button("Forward") { workWindow?.pages.step(back: false) }
                .keyboardShortcut(MenuKeys.forward)
                .disabled(!(workWindow?.pages.canGoForward ?? false))
            Divider()
            Button("Next session that needs you") {
                nextNeedingAttention()
            }
                .keyboardShortcut(MenuKeys.nextNeedingAttention)
                // Each folder's count, not the list itself: the menu bar is drawn again
                // whenever what it reads changes, and the list reads every session (#165).
                .disabled(!foldersInListOrder.contains { model.work.shelf($0.key).toVisit > 0 })
                .help("Needs you")
        }

        // A source file's completion (#1688), named in a menu. As the system's own ⌥Esc, it
        // goes to the text view's delegate first, which asks the language server; a plain
        // `complete:` action would skip it.
        CommandGroup(after: .textEditing) {
            Button("Complete") {
                let complete = #selector(NSResponder.complete(_:))
                if let text = NSApp.keyWindow?.firstResponder as? NSTextView {
                    text.doCommand(by: complete)
                } else {
                    NSApp.sendAction(complete, to: nil, from: nil)
                }
            }
            .keyboardShortcut(.escape, modifiers: .option)
        }

        // ⌘P is Open file…; there is nothing here to print.
        CommandGroup(replacing: .printItem) {}

        CommandGroup(replacing: .help) {
            Button("Dragon Rider Help") { NSWorkspace.shared.open(HelpSite.url) }
                .keyboardShortcut("?")
            Divider()
            Button("Report a problem…") { requests.showsReportProblem = true }
            // Agents Host's diagnostics (#678, #4227), also in Settings ▸ Machines ▸ This Mac.
            if let host = HostScenes.model {
                Menu("Diagnostics") {
                    Button("Copy diagnostics") { Task { await host.copyDiagnostics() } }
                    Button("Save diagnostics…") { Task { await host.saveDiagnostics() } }
                    Button("Show logs") { host.showLogs() }
                }
            }
        }
    }

    // MARK: File

    /// File ▸ Add Folder…: in a project window (#8736), into that project with no picker, which
    /// the window does; else the panel with its Project picker (#2671).
    private func addFolder() {
        if window == nil { model.bringMainWindowForward(opening: openWindow) }
        keyRequests.folderSheet = .chooseFolder()
    }

    /// File ▸ Clone Folder from Git URL…, over the key window or the main one.
    private func clone() {
        if window == nil { model.bringMainWindowForward(opening: openWindow) }
        keyRequests.folderSheet = .clone()
    }

    /// File ▸ Project Settings…: the key window's folder's project.
    private func projectSettings() {
        guard let keyFolder else { return }
        if model.selectedFolderKey != keyFolder.key { model.select(keyFolder.key) }
        keyRequests.projectSettings = .general
    }

    /// File ▸ New Session in Background (⇧⌘N): in a project window's project (#8757); its
    /// folder pill picks only that project's folders.
    private func newBackgroundSession() {
        if let project = window?.locked { model.backgroundStartProject = project }
        openWindow(id: BackgroundStartScene.id)
    }

    /// File ▸ New Project… (#8734): the folder panel; the new folder's project is in the sidebar.
    private func newProject() {
        Task { _ = await model.newProject() }
    }

    /// File ▸ New Session (⌘N): the start form (#5798), in the picked session's project, else the
    /// window's filter's, else the newest's (#10007). With no window in front, in the main window.
    private func newSession(inWorktree: Bool = false) {
        model.draftWorktree = inWorktree ? .new : nil
        if let window {
            window.askNewSession()
        } else {
            openWindow(id: BackgroundStartScene.id)
        }
    }

    /// The open chat's folder, or else the key window's project's. Only on this Mac:
    /// a server's folder is not somewhere Finder can go.
    private var folderForFinder: (URL, MachineRef)? {
        if let agent = sessionAgent {
            return model.isOnThisMac(agent.host) ? (agent.cwd, agent.host) : nil
        }
        guard let summary = keyFolder, model.isOnThisMac(summary.host), summary.exists else { return nil }
        return (summary.folder.folder, summary.host)
    }

    private func showInFinder() {
        guard let (folder, host) = folderForFinder else { return }
        model.reveal(folder, on: host)
    }

    // MARK: View

    /// "Show Inspector" in title case (#8748), as the menu bar's other items.
    private var inspectorWords: String {
        inspectorFits && keyFrame.isOpen ? InspectorWords.hide : InspectorWords.show
    }

    private var inspectorFits: Bool { SidebarFrame.fits(inWindowOf: keyFrame.windowWidth) }

    private func toggleInspector() {
        let frame = keyFrame
        if frame.isOpen { frame.isOpen = false } else if inspectorFits { frame.open() }
    }

    private func show(_ pane: SidebarPane) {
        let frame = keyFrame
        frame.pane = pane
        if !frame.isOpen, inspectorFits { frame.open() }
    }

    /// A sidebar page in the key window, or in the main window, which comes forward (#7078): a
    /// command never changes a window behind the one the person looks at.
    private func show(_ page: SidebarItem) {
        if let window { window.show(page) } else { model.showInMainWindow(page) }
    }

    // MARK: Session

    private func act(_ work: @escaping (Agent) async -> Void) {
        guard let agent = sessionAgent else { return }
        Task { await work(agent) }
    }

    /// Session ▸ Rename…: the title's field in a sheet over the key window's chat (#1452,
    /// #10623): a session's own, a main window's or a project window's.
    private func rename() {
        guard let agent = sessionAgent, agent.state != .archived else { return }
        model.renaming = Renaming(id: agent.id, place: .ownWindow)
    }

    private func archive() {
        guard let agent = sessionAgent, agent.state != .archived else { return }
        Task { await model.archive(agent.id, andLeave: true) }
    }

    // MARK: Command menu

    /// ⌘K (#4787): the key main window's or project window's command menu.
    private func openCommandMenu() {
        guard let window else { return }
        let actions = commandMenuActions
        window.requests.showsFileSearch = false
        window.requests.commandMenu = actions
        Task {
            // The Work lists' issues and PRs, read once; a list read already is not read again.
            await model.workLists[.issue].load(model: model)
            await model.workLists[.pr].load(model: model)
        }
    }

    /// The actions ⌘K offers, as the menu bar has them, with the same keys; only those that
    /// can be done now.
    private var commandMenuActions: [CommandMenuAction] {
        let agent = sessionAgent
        let acting = agent.flatMap { model.acting($0.id) } != nil
        let live = agent.map { $0.state != .archived } ?? false
        var actions: [CommandMenuAction] = []
        func add(_ title: String, _ key: KeyboardShortcut? = nil, list listKey: ListKey? = nil, keywords: [String] = [],
                 when: Bool = true, _ perform: @escaping @MainActor () -> Void) {
            if when {
                actions.append(CommandMenuAction(title, key: key, listKey: listKey, keywords: keywords, perform: perform))
            }
        }
        let hasProject = !needsProject
        add("New session", MenuKeys.newSession, when: hasProject) { newSession() }
        add("New session in a worktree", MenuKeys.newWorktreeSession,
            when: hasProject && model.draftWorktrees.canMakeNew) { newSession(inWorktree: true) }
        add(BackgroundStartScene.title, MenuKeys.newBackgroundSession, keywords: ["start", "window"],
            when: hasProject) { newBackgroundSession() }
        add("Archive Session", MenuKeys.archive, list: .archive, when: live && !acting) { archive() }
        add("Unarchive Session", when: agent?.state == .archived) { act { await model.unarchive($0.id) } }
        add("Stop Session", MenuKeys.stop, when: agent.map { model.canStop($0) } ?? false && !acting) {
            act { await model.stop($0.id) }
        }
        add("Rename Session…", list: .rename, when: live) { rename() }
        add("Branch Session", MenuKeys.branch, when: live) { act { await model.fork($0.id) } }
        let pinned = agent.map(model.isPinned) ?? false
        add(pinned ? "Unpin Session" : "Pin Session", when: live) {
            guard let agent else { return }
            Task { await model.setPinned(agent, !pinned) }
        }
        add("Find in transcript", MenuKeys.findInChat,
            when: findChat != nil && model.agent(findChat?.id, has: Capability.agentsFind1)) {
            keyRequests.wantsChatFind = true
        }
        add("Open file…", MenuKeys.openFile, when: canSearchFiles) { keyRequests.showsFileSearch = true }
        add("Next session that needs you", MenuKeys.nextNeedingAttention,
            when: foldersInListOrder.contains { model.work.shelf($0.key).toVisit > 0 }) { nextNeedingAttention() }
        add(inspectorWords, MenuKeys.inspector,
            when: agent != nil && inspectorFits) { toggleInspector() }
        add(ProjectMenus.newProject, keywords: ["folder", "start"]) { newProject() }
        add(ProjectMenus.addMachine, keywords: ["server", "host"]) { addMachine() }
        add("Add folder…", MenuKeys.addFolder) { addFolder() }
        add("Clone folder from Git URL…", MenuKeys.cloneFolder) { clone() }
        add("Show in Finder", when: folderForFinder != nil) { showInFinder() }
        add("Resources", MenuKeys.resources) { model.showResources(); openSettings() }
        add("Runtimes", MenuKeys.runtimes) { model.showRuntimes(); openSettings() }
        for (index, page) in pages.enumerated() {
            add(page.title, MenuKeys.page(at: index), keywords: page.item == .spending ? ["cost", "spend", "tokens", "time"] : []) {
                show(page.item)
            }
        }
        add("Settings…", KeyboardShortcut(","), keywords: ["preferences"]) { openSettings() }
        return actions
    }

    // MARK: Go

    private var foldersInListOrder: [DaemonAPI.FolderSummary] { model.foldersInListOrder }

    /// Every session needing the person, folder by folder in the list's order, and
    /// after each folder's Needs you, its unread finishes (#70).
    private func needingAttention(in folders: [DaemonAPI.FolderSummary]) -> [UUID] {
        folders.flatMap { summary in
            model.agents(in: summary.key, group: .needsAttention)
                + AgentGroup.live.filter { $0 != .needsAttention }
                    .flatMap { model.agents(in: summary.key, group: $0) }
                    .filter(\.showsUnread)
        }.map(\.id)
    }

    /// The one after the chat that is open, round to the first; so pressing it again and again
    /// visits each in turn. In a project window, its project's only; with no window in front,
    /// in the main window.
    private func nextNeedingAttention() {
        let folders = window?.locked.map { foldersInListOrder.filter($0.holds) } ?? foldersInListOrder
        let ids = needingAttention(in: folders)
        guard !ids.isEmpty else { return }
        let current: UUID? = if case .session(let id)? = window?.pick { id } else { nil }
        let next = current.flatMap { ids.firstIndex(of: $0) }.map { ($0 + 1) % ids.count } ?? 0
        show(.session(ids[next]))
    }
}

private extension View {
    /// Off, with the help tag "Add a project first", while `needed` (#8733).
    @ViewBuilder func needsProject(_ needed: Bool) -> some View {
        if needed { disabled(true).help(ProjectMenus.addProjectFirst) } else { self }
    }
}
