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

    /// Set by a menu item, taken (and cleared) by `FolderListView`, which owns the sheets.
    var folderSheet: FolderSheet?

    /// Set to put the keyboard in a new session's prompt, and cleared by the prompt that
    /// takes it. A flag rather than an event, because New session from inside a chat
    /// asks before the folder page — and its prompt — exists.
    var wantsPromptFocus = false

    /// Set by File ▸ Start In… (⌃⌘P, #8746), taken (and cleared) by the new session's folder
    /// pill in a project's window, which opens its list.
    var wantsStartIn = false

    /// New Session in Background's foot (#8757): Start sets it, and the prompt bar, which says
    /// in `canStart` whether a start can go, takes it (and clears it) and sends.
    var wantsStart = false
    var canStart = false

    /// Set to put the keyboard in the sidebar's search field.
    var wantsSessionSearchFocus = false

    /// Set by Find in transcript (#1532), taken (and cleared) by the main window's chat, which
    /// shows its find bar.
    var wantsChatFind = false

    /// Set by Prompts (#1658), taken (and cleared) by the main window's chat, which shows
    /// its Prompts list.
    var wantsPrompts = false

    /// New Meeting's sheet is up (#7585), with the flag `meeting-mode` on.
    var newMeeting = false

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

    /// The folder whose Drop Box sheet is up (#231), or nil. Set by the folder's
    /// context menu, taken down by the sheet's Done.
    var dropboxFolder: FolderKey?

    /// The folder and host of the Bring back from ‹host›… sheet that is up (#1473), or nil.
    var bringBackFromHost: BringBackFromHostRequest?

    /// The machine picker a menu item opened (#5621): Add Folder On…, Bring Back from a Machine…, or nil.
    var machinePicker: MachinePickerAsk?

    func focusPrompt() { wantsPromptFocus = true }
    func focusSessionSearch() { wantsSessionSearchFocus = true }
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
    let terminal: FolderTerminalFrame

    /// The session in the key window when that is a window of its own (#826).
    @FocusedValue(\.poppedChat) private var popped
    /// The folder in the key window when that is a folder's own (#1089).
    @FocusedValue(\.folderWindow) private var focusedFolderWindow
    /// Welcome's rail (#9092), while Welcome is the key window and has it.
    @FocusedValue(\.welcomeRail) private var welcomeRail
    /// The Work page in the key window when that is a window of its own (#5475).
    @FocusedValue(\.workWindow) private var workWindow
    /// A Markdown page on screen in the key window (#1419), for View ▸ Zoom.
    @FocusedValue(\.pageZoom) private var pageZoom
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    /// Whether the chat draws the agent's thoughts (#1725), turned on and off here (#2383).
    @AppStorage(ChatThoughts.showsKey, store: WindowDefaults.store) private var showsThoughts = ChatThoughts.showsAtFirst
    /// Meeting mode's New Meeting (#7585), behind its flag.
    @AppStorage(FeatureFlag.meetingMode.key, store: WindowDefaults.store) private var meetingModeOn = false
    @AppStorage(FeatureFlag.chatSharpened.key, store: WindowDefaults.store) private var chatSharpenedOn = false

    private var folderWindow: FolderWindowState? {
        if let focusedFolderWindow { return focusedFolderWindow }
        #if DEBUG
        // The walk socket sends menu actions without activating the app. With no key
        // window, a walk with one project uses that project's command context.
        if ControlConfig.walk != nil, NSApp.keyWindow == nil, model.projectWindows.count == 1 {
            return model.projectWindows.values.first
        }
        #endif
        return nil
    }

    /// What the Session menu acts on: the key window's session, which is the main
    /// window's selection unless a session's (#826) or a folder's (#1089) own window is
    /// in front.
    private var sessionAgent: Agent? {
        if workWindow != nil { return nil }
        if let popped { return model.work.agent(popped.id) }
        if let folderWindow {
            guard case .session(let id)? = folderWindow.pick else { return nil }
            return model.work.agent(id)
        }
        return model.selectedAgent
    }

    /// The key window's inspector, shell and sheets: a folder's window has its own.
    private var keyFrame: SidebarFrame { folderWindow?.frame ?? frame }
    private var keyTerminal: FolderTerminalFrame { folderWindow?.terminal ?? terminal }
    private var keyRequests: WindowRequests { folderWindow?.requests ?? requests }
    /// Open file searches the session picked in the active project or folder window.
    private var canSearchFiles: Bool { folderWindow != nil && sessionAgent != nil }
    /// The chat Find in transcript searches: the main window's, or on the approved design
    /// (`chat-sharpened`) a project's window's (#8747). Never a session's own window's.
    private var findChat: Agent? {
        guard popped == nil, workWindow == nil else { return nil }
        if folderWindow != nil { return model.flags.isOn(.chatSharpened) ? sessionAgent : nil }
        return model.selectedAgent
    }
    private var panes: [SidebarPane] {
        meetingModeOn ? SidebarPane.allCases : SidebarPane.allCases.filter { $0 != .meeting }
    }
    /// The section rail (#8564) is on: ⌘1–⌘8 are its sections and the inspector panes are ⌥⌘1…
    /// (#8740).
    private var rail: Bool { model.flags.isOn(.sectionRail) }
    /// The project's window in front, with the rail.
    private var railWindow: FolderWindowState? { rail && folderWindow?.project != nil ? folderWindow : nil }
    /// The items that need a project are off while no project's window is in front
    /// (closing the last window, #8733): the help tag says why.
    private var needsProject: Bool { folderWindow?.project == nil }
    /// The key window's folder: a folder's own window's, or the main window's selected one.
    private var keyFolder: DaemonAPI.FolderSummary? {
        guard let folderWindow else { return model.selectedFolderSummary }
        return model.liveFolders.first { $0.key == folderWindow.key }
    }

    var body: some Commands {
        // The standard Show/Hide Sidebar (⌃⌘S) for the folders column.
        SidebarCommands()

        // Dragon Rider ▸ Install dragon Command… (#6875): Settings ▸ Machines ▸ This Mac, whose
        // Command line section installs it, as VS Code and Docker put theirs in the app menu.
        CommandGroup(after: .appSettings) {
            Button(DragonCommand.menuItem) { model.settingsPaneAsked = .machines; openSettings() }
            // Add Machine… (#8734): Settings ▸ Machines, the same in every window.
            Button(ProjectMenus.addMachine) { model.settingsPaneAsked = model.addMachinePane; openSettings() }
        }

        CommandGroup(replacing: .newItem) {
            Button("New session") { newSession() }
                .keyboardShortcut(MenuKeys.newSession)
                .disabled(keyFolder == nil)
                .needsProject(needsProject)
            Button("New session in a worktree") { newSession(inWorktree: true) }
                .keyboardShortcut(MenuKeys.newWorktreeSession)
                .disabled(keyFolder == nil || !model.draftWorktrees.canMakeNew)
                .needsProject(needsProject)
            Button(BackgroundStartScene.title) { newBackgroundSession() }
                .keyboardShortcut(MenuKeys.newBackgroundSession)
                .disabled(model.foldersInListOrder.isEmpty)
                .needsProject(needsProject)
            // Start in (⌃⌘P, #8746): the new session's folder and machine, in a project's window.
            if chatSharpenedOn {
                Button(StartIn.menuItem) { startIn() }
                    .keyboardShortcut(MenuKeys.startIn)
                    .disabled(startInWindow == nil)
                    .needsProject(needsProject)
            }
            // Meeting mode (#7585), behind its flag: a session that listens to a meeting.
            if meetingModeOn {
                Button(MeetingLines.sheetTitle + "…") { keyRequests.newMeeting = true }
                    .keyboardShortcut(MenuKeys.newMeeting)
                    .disabled(model.foldersInListOrder.isEmpty)
                    .needsProject(needsProject)
            }
            Divider()
            // One main window per project (#8732, #8734): a folder makes a new project; ⌘O opens
            // one, as Open is on the Mac.
            Button(ProjectMenus.newProject) { newProject() }
            Button(OpenProjectList.Words.menuItem) { openWindow(id: OpenProjectScene.id) }
                .keyboardShortcut(MenuKeys.openProject)
            OpenRecentMenu(model: model, openWindow: openWindow)
            Divider()
            Button("Add folder…") { addFolder() }
                .keyboardShortcut(MenuKeys.addFolder)
                .needsProject(needsProject)
            Button("Clone folder from Git URL…") { requests.folderSheet = .clone() }
                .keyboardShortcut(MenuKeys.cloneFolder)
                .needsProject(needsProject)
            // Let's build your idea, again (#5132): the question page, for a person who is set up.
            Button(FirstBuild.newAppItem) { newApp() }
                .disabled(model.needsFirstRun || model.asksFirstBuild)
            // On a server (037).
            FolderOnMenus(model: model, requests: requests)
            // As the Machines header's `+` (#3973): the sheet, on the default provider (#4634).
            Button("New machine…") { model.newMachine() }
                .keyboardShortcut("m", modifiers: [.command, .shift])
                .disabled(model.needsFirstRun || ControlConfig.endpoint == nil)
            // As Machine setup… in the sidebar's Machines menu (#2755); a machine joins a control plane, so
            // with none (the window is at first run) there is nothing to add it to.
            Button(AddMachine.Words.menuItem) { requests.folderSheet = .addMachine }
                .keyboardShortcut("o", modifiers: [.command, .control])
                .disabled(model.needsFirstRun)
            Divider()
            Button("Show in Finder") { showInFinder() }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(folderForFinder == nil)
                .needsProject(needsProject)
            Button(ProjectSettingsWords.menuItem) { keyRequests.projectSettings = .general }
                .keyboardShortcut(",", modifiers: [.command, .option])
                .disabled(keyFolder == nil)
                .needsProject(needsProject)
            // The key window's folder (#8754, the #8585 spec), with the `settings-sharpened` flag on.
            if model.flags.isOn(.settingsSharpened) {
                Button(ProjectSettingsWords.folderMenuItem) {
                    if let keyFolder { keyRequests.folderSettings = FolderSettingsAsk(folder: keyFolder.key) }
                }
                .keyboardShortcut(",", modifiers: [.command, .option, .control])
                .disabled(keyFolder == nil)
                .needsProject(needsProject)
            }
        }

        // A Markdown page's text (#1419), as Safari and Preview have it. ⌘0 is Actual
        // Size while a page is in front, and View ▸ Achievements otherwise (#3986).
        CommandGroup(after: .toolbar) {
            Button("Actual Size") { pageZoom?.actualSize() }
                .keyboardShortcut(pageZoom == nil ? nil : KeyboardShortcut("0"))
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
            // The rail's sections (#8740), ⌘1–⌘8 in its order, in the project's window in front.
            if rail, let welcomeRail {
                // Welcome's sections (#9092), ⌘1–⌘3, while Welcome is in front.
                ForEach(WelcomeRail.Section.allCases, id: \.self) { section in
                    Button(section.rawValue) { welcomeRail.sectionAsked = section }
                        .keyboardShortcut(MenuKeys.welcomeSection(section))
                }
                Divider()
            } else if rail {
                ForEach(SectionRail.Section.allCases, id: \.self) { section in
                    Button(section.rawValue) { railWindow?.sectionAsked = section }
                        .keyboardShortcut(MenuKeys.section(section))
                        .disabled(railWindow == nil)
                        .needsProject(needsProject)
                }
                Button("Next Section") { railWindow?.stepSection(by: 1) }
                    .keyboardShortcut(MenuKeys.nextSection)
                    .disabled(railWindow?.listHasKeyboard != true)
                Button("Previous Section") { railWindow?.stepSection(by: -1) }
                    .keyboardShortcut(MenuKeys.previousSection)
                    .disabled(railWindow?.listHasKeyboard != true)
                Divider()
            }
            Button(inspectorWords) { toggleInspector() }
                .keyboardShortcut(MenuKeys.inspector(rail: rail))
                .disabled(sessionAgent == nil || popped != nil || (!keyFrame.isOpen && !inspectorFits))
            Divider()
            ForEach(Array(panes.enumerated()), id: \.element) { index, pane in
                Button(pane.title) { show(pane) }
                    .keyboardShortcut(MenuKeys.pane(at: index, rail: rail))
                    // Off while a question card is up: ⌘1…n answer that card instead; with the
                    // rail its options are ⌥1…n (#8740). A session's own window has no inspector (#826).
                    .disabled(sessionAgent == nil || !inspectorFits || (answeringCard && !rail) || popped != nil)
            }
            // The folder's own shell (#418), the editor's key for a terminal. ⌘J,
            // the usual panel key, is Next session that needs you.
            Button(keyTerminal.isOpen ? "Hide Folder Terminal" : "Folder Terminal") { keyTerminal.toggle() }
                .keyboardShortcut(MenuKeys.terminal)
                .disabled(!keyTerminal.isOpen && keyFolder?.exists != true)
            Divider()
            Button("Events") { inMain { model.showEvents() } }
                .keyboardShortcut(MenuKeys.events)
            Button("Resources") { inMain { model.showResources() } }
                .keyboardShortcut(MenuKeys.resources)
            // Status's page (#3998).
            Button("Runtimes") { inMain { model.showRuntimes() } }
                .keyboardShortcut(MenuKeys.runtimes)
            // The person's own, in Settings ▸ You (#3998).
            Button("Connectors") { model.settingsPaneAsked = .connectors; openSettings() }
            // Status ▸ Secrets, a page of its own (#5257).
            Button("Secrets") { inMain { model.showSecrets() } }
                .disabled(ControlConfig.endpoint == nil)
            // Status ▸ Accounts, a page of its own (#5258).
            Button("Accounts") { inMain { model.showAccounts() } }
                .disabled(ControlConfig.endpoint == nil)
            // Work (#8902) and Docs (#8897), always.
            // A list each, as the sidebar's Work group (#4004).
            Menu("Work") {
                ForEach(WorkList.Kind.allCases) { kind in
                    Button(kind.title) { inMain { model.sidebarItem = .work(kind) } }
                }
            }
            Button("Docs") { inMain { model.showDocs(model.docsHistory.current ?? DocsPlace()) } }
            Button(MessagesList.title) { inMain { model.sidebarItem = .messages } }
            // ⌘1…n are the inspector panes, so ⌘0 is next to them (#3986); Actual Size keeps it
            // while a Markdown page is in front.
            Button("Achievements") { inMain { model.showAchievements() } }
                .keyboardShortcut(pageZoom == nil ? KeyboardShortcut("0") : nil)
            Button("Cost") { inMain { model.showsSpending = true } }
                .keyboardShortcut(MenuKeys.cost)
            Button("Velocity") { inMain { model.showsVelocity = true } }
            Button("Cycle time") { inMain { model.showsCycletime = true } }
            // Agents as a web page on this Mac, found from here (#109).
            Button("Open in browser") { openInBrowser() }
                .disabled(model.controlPlaneHosts == nil)
            Divider()
            // A menu item rather than a shortcut on the button. The button only
            // exists while you are scrolled away from the end, which is precisely
            // when a keyboard route is no help if it lives on the button.
            Button("Jump to latest") { if let popped { popped.scrollToEnd() } else { model.scrollToEnd() } }
                .keyboardShortcut(.downArrow, modifiers: .command)
                .disabled(sessionAgent == nil)
            // Next to the chat, not in Settings (#2383); no key, as none is clearly right.
            Button(ChatThoughts.menuTitle(showsThoughts: showsThoughts)) { showsThoughts.toggle() }
                .help(ChatThoughts.menuHelp)
            Divider()
            // ⌘F is always Find in transcript (#4787): greyed, and still ⌘F, with no chat open in the
            // main window or on a host too old to find (#1748, #1867), so the key never moves
            // the focus to Find session. Find session keeps ⌥⌘F for one release; ⌘K finds
            // sessions now.
            let find = ChatFindItem.of(chatOpen: findChat != nil,
                                       hostFinds: model.agent(findChat?.id, has: Capability.agentsFind1))
            Button("Find in transcript") { keyRequests.wantsChatFind = true }
                .keyboardShortcut(MenuKeys.findInChat)
                .disabled(!find.isEnabled)
                .help(find == .needsUpdate ? UpdateWords.hostNeedsUpdate : "Find words in this chat's prompts and replies")
            // With the rail (#8740): Sessions and its search field, in the project's window in front.
            Button("Find session") { findSession() }
                .keyboardShortcut(MenuKeys.findSession)
                .disabled(railWindow == nil && model.selectedFolderSummary == nil)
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
            // The same for Unarchive, Rename, the labels, Mute and Later (#4793).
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
            // No push, banner or Mac notification for it, and still in Needs You (#2003).
            let muted = agent?.isMuted ?? false
            Button(MuteWords.label(muted: muted)) { act { await model.setMuted($0.id, !muted) } }
                .help(MuteWords.help(muted: muted))
                .disabled(agent.map { !model.canMute($0) } ?? true)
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
            // The person's prompts in the main window's chat, to go to one or branch from it
            // (#1658). ⇧⌘P is free: Print is gone, and ⌘P is Open file….
            Button("Prompts") { requests.wantsPrompts = true }
                .keyboardShortcut(MenuKeys.prompts)
                .disabled(popped != nil || folderWindow != nil || model.selectedAgent == nil)
            Divider()
            Button("Branch") { act { await model.fork($0.id) } }
                .keyboardShortcut(MenuKeys.branch)
                .disabled(agent == nil || agent?.state == .archived)
            // Under a lead, at the top or under its starter (#7539).
            Button(model.parentMenuTitle) { model.movingUnderLead = agent?.id }
                .disabled(!(agent.map(model.canSetParent) ?? false))
            if model.sessionRefsOn {
                Button(SessionWorkRefs.editTitle) { model.editingRefs = agent?.id }
                    .disabled(!(agent.map(model.canEditRefs) ?? false))
            }
            Divider()
            // Beside the main window or on another screen (#826). Its own window is
            // already one. ⇧ since ⌥⌘O opens the folder's window (#1089).
            Button("Open in new window") {
                guard let agent else { return }
                openWindow(id: MainWindow.poppedSceneID, value: agent.id)
            }
            .keyboardShortcut("o", modifiers: [.command, .option, .shift])
            .disabled(agent == nil || popped != nil)
        }

        // The main window, and a folder's own (#1089). The windows open are listed
        // below these by the system, by title.
        CommandGroup(before: .windowList) {
            // The main window is Welcome to Dragon Rider (#8733). Each project window is listed
            // below by the system, as "project — section · page" (#8734); a project opens from
            // File ▸ Open Project….
            Button(WelcomeWindow.menuItem) { model.bringMainWindowForward(opening: openWindow) }
                .keyboardShortcut(MenuKeys.welcome)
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
                .disabled(folderWindow == nil)
            // ⌘P, as in every editor: the session's files by name (#415).
            Button("Open file…") { keyRequests.showsFileSearch = true }
                .keyboardShortcut(MenuKeys.openFile)
                .disabled(!canSearchFiles)
            Divider()
            // Along every page the window showed (#5784), as the toolbar's ‹ ›.
            // A Work page's own window has its own (#5475).
            Button("Back") { if let workWindow { workWindow.pages.step(back: true) } else { model.goBack() } }
                .keyboardShortcut(MenuKeys.back)
                .disabled(!(workWindow?.pages.canGoBack ?? model.canGoBack))
            Button("Forward") { if let workWindow { workWindow.pages.step(back: false) } else { model.goForward() } }
                .keyboardShortcut(MenuKeys.forward)
                .disabled(!(workWindow?.pages.canGoForward ?? model.canGoForward))
            Divider()
            // ⌥⌘↓ and ⌥⌘↑ go through the list in front: a Work page's list while one opened
            // from it is shown (#3257), else the folder's sessions. One item per key, so the
            // window never sees the key twice. Off in a Work page's own window, whose list is
            // the main window's: nothing moves behind it (#7053). Off in a session's or a
            // folder's own window too, whose session is not the main window's list (#7078).
            let ownWindow = workWindow != nil || popped != nil || folderWindow != nil
            let item = model.showsWork && !ownWindow ? model.workNeighbours : nil
            Button(item == nil ? "Next Session" : "Next Item") {
                if item == nil { step(by: 1) } else { Task { await model.stepWork(forward: true) } }
            }
            .keyboardShortcut(MenuKeys.nextSession)
            .disabled(ownWindow || (item == nil ? sessionsHere.isEmpty : !model.workHasNext))
            Button(item == nil ? "Previous Session" : "Previous Item") {
                if item == nil { step(by: -1) } else { Task { await model.stepWork(forward: false) } }
            }
            .keyboardShortcut(MenuKeys.previousSession)
            .disabled(ownWindow || (item == nil ? sessionsHere.isEmpty : item?.previous == nil))
            Button("Next session that needs you") {
                if railWindow != nil { nextNeedingAttention() } else { inMain { nextNeedingAttention() } }
            }
                .keyboardShortcut(MenuKeys.nextNeedingAttention)
                // Each folder's count, not the list itself: the menu bar is drawn again
                // whenever what it reads changes, and the list reads every session (#165).
                .disabled(!foldersInListOrder.contains { model.work.shelf($0.key).toVisit > 0 })
                .help("Needs you")
            Divider()
            ForEach(Array(foldersInListOrder.prefix(9).enumerated()), id: \.element.key) { index, summary in
                Button(summary.name) { inMain { model.showFolder(summary.key) } }
                    // ⌃⌘ rather than ⌃ alone, which Mission Control takes for Spaces.
                    .keyboardShortcut(MenuKeys.folder(at: index))
            }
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

    /// The page in the default browser, paired in the same step the first time; or why not,
    /// in an alert, rather than a page that isn't there.
    private func openInBrowser() {
        guard let control = ControlConfig.endpoint.flatMap({ ControlSettingsModel(endpoint: $0) }) else { return }
        Task {
            let why = await control.openInBrowser()
            control.stop()
            guard let why else { return }
            let alert = NSAlert()
            alert.messageText = "Dragon Rider cannot open in a browser"
            alert.informativeText = why
            alert.runModal()
        }
    }

    /// File ▸ Add Folder…: in a project's window (#8736), into that project with no picker,
    /// which the window does; else the panel with its Project picker (#2671).
    private func addFolder() {
        if let folderWindow, folderWindow.project != nil {
            folderWindow.requests.folderSheet = .chooseFolder()
        } else {
            requests.folderSheet = .chooseFolder()
        }
    }

    /// File ▸ New Session in Background (⇧⌘N): with `settings-sharpened` on, in the key
    /// window's project (#8757); its folder pill picks only that project's folders.
    private func newBackgroundSession() {
        if model.flags.isOn(.settingsSharpened), let project = folderWindow?.project {
            model.backgroundStartProject = project
        }
        openWindow(id: BackgroundStartScene.id)
    }

    /// The project's window that Start In… (⌃⌘P, #8746) works in: the key window's, when it is
    /// a project's and the project has more than one place to start.
    private var startInWindow: FolderWindowState? {
        guard let folderWindow, let project = folderWindow.project, model.folders(of: project).count > 1 else { return nil }
        return folderWindow
    }

    /// File ▸ Start In… (⌃⌘P, #8746): the new session's page, with its folder pill's list open.
    private func startIn() {
        guard let window = startInWindow else { return }
        if case .folder = window.pick {} else { window.pick = .folder(model.newSessionFolder(in: window)) }
        window.requests.wantsStartIn = true
    }

    /// File ▸ New Project… (#8734): the folder panel; the new folder's project window opens.
    private func newProject() {
        Task {
            guard let key = await model.newProject() else { return }
            model.lastProjectWindow = key
            openWindow(id: ProjectWindowScene.id, value: key)
        }
    }

    /// In the key window: a folder's own window opens its new session (#1513), as its
    /// New session button does; the main window composes in its selected folder.
    private func newSession(inWorktree: Bool = false) {
        if let folderWindow {
            folderWindow.pick = .folder(model.newSessionFolder(in: folderWindow))
        } else {
            guard model.selectedFolderKey != nil else { return }
            model.composing = true
        }
        // Either way, so a plain New session after a worktree one is back in the folder.
        model.draftWorktree = inWorktree ? .new : nil
        keyRequests.focusPrompt()
    }

    /// The open chat's folder, or else the selected folder's. Only on this Mac:
    /// a server's folder is not somewhere Finder can go.
    private var folderForFinder: (URL, MachineRef)? {
        if let agent = model.selectedAgent {
            return model.isOnThisMac(agent.host) ? (agent.cwd, agent.host) : nil
        }
        guard let summary = model.selectedFolderSummary, model.isOnThisMac(summary.host), summary.exists else { return nil }
        return (summary.folder.folder, summary.host)
    }

    private func showInFinder() {
        guard let (folder, host) = folderForFinder else { return }
        model.reveal(folder, on: host)
    }

    // MARK: View

    /// "Show Inspector" in title case on the approved design (#8748), as the menu bar's other items.
    private var inspectorWords: String {
        if model.flags.isOn(.chatSharpened) {
            return keyFrame.isOpen ? InspectorWords.hide : InspectorWords.show
        }
        return keyFrame.isOpen ? "Hide inspector" : "Show inspector"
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

    // MARK: Session

    private func act(_ work: @escaping (Agent) async -> Void) {
        guard let agent = sessionAgent else { return }
        Task { await work(agent) }
    }

    /// Session ▸ Rename…: the title's field in the key window's toolbar, and only that
    /// window's (#1452). In the main window a workflow can be open over the chat with the
    /// session still selected (#926); the field is in the chat's toolbar, so back to it.
    private func rename() {
        guard let agent = sessionAgent, agent.state != .archived else { return }
        if popped != nil {
            model.renaming = Renaming(id: agent.id, place: .ownWindow)
        } else if let folderWindow {
            model.renaming = Renaming(id: agent.id, place: .folderWindow(folderWindow.key))
        } else {
            model.openWorkflow = nil
            model.renaming = Renaming(id: agent.id, place: .mainWindow)
        }
    }

    private func archive() {
        guard let agent = sessionAgent, agent.state != .archived else { return }
        Task { await model.archive(agent.id, andLeave: true) }
    }

    // MARK: Command menu

    /// Brings the main window forward when a session's, a folder's or a Work page's own
    /// window is in front, then does `show` there (#7078): a command that shows something
    /// in the main window never changes it behind the window the person looks at.
    private func inMain(_ show: () -> Void) {
        if popped != nil || folderWindow != nil || workWindow != nil { model.bringMainWindowForward(opening: openWindow) }
        show()
    }

    /// New App… (#5132): the question page in the main window, in front.
    private func newApp() {
        inMain { model.newApp() }
    }

    /// ⌘K (#4787): the active project or folder window's command menu.
    private func openCommandMenu() {
        guard let folderWindow else { return }
        let actions = commandMenuActions
        folderWindow.requests.showsFileSearch = false
        folderWindow.requests.commandMenu = actions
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
        let folder = keyFolder
        add("New session", MenuKeys.newSession, when: folder != nil) { newSession() }
        add("New session in a worktree", MenuKeys.newWorktreeSession,
            when: folder != nil && model.draftWorktrees.canMakeNew) { newSession(inWorktree: true) }
        add(BackgroundStartScene.title, MenuKeys.newBackgroundSession, keywords: ["start", "window"],
            when: !model.foldersInListOrder.isEmpty) { newBackgroundSession() }
        add(StartIn.menuItem, MenuKeys.startIn, keywords: ["folder", "machine", "start"],
            when: chatSharpenedOn && startInWindow != nil) { startIn() }
        add(MeetingLines.sheetTitle + "…", MenuKeys.newMeeting, keywords: ["meeting", "listen", "transcript"],
            when: meetingModeOn && !model.foldersInListOrder.isEmpty) { keyRequests.newMeeting = true }
        for summary in foldersInListOrder where summary.key != folder?.key {
            add("New session in \(summary.name)", keywords: ["start"]) {
                model.showFolder(summary.key)
                model.composing = true
                model.draftWorktree = nil
                requests.focusPrompt()
            }
        }
        add("Archive Session", MenuKeys.archive, list: .archive, when: live && !acting) { archive() }
        add("Unarchive Session", when: agent?.state == .archived) { act { await model.unarchive($0.id) } }
        add("Stop Session", MenuKeys.stop, when: agent.map { model.canStop($0) } ?? false && !acting) {
            act { await model.stop($0.id) }
        }
        add("Rename Session…", list: .rename, when: live) { rename() }
        // A question it asked, out of Needs you for an hour, as the list's l does (#4796).
        if let agent, let request = model.work.laterRequest(askedBy: agent.id) {
            add(ListKey.laterWord, list: .later, keywords: ["Needs you"]) {
                Task { await model.deferRequest(request, ListKey.laterTime.params(id: request.id)) }
            }
        }
        add("Next Session", MenuKeys.nextSession, list: .next, when: !sessionsHere.isEmpty) { step(by: 1) }
        add("Previous Session", MenuKeys.previousSession, list: .previous, when: !sessionsHere.isEmpty) { step(by: -1) }
        add("Branch Session", MenuKeys.branch, when: live) { act { await model.fork($0.id) } }
        add("Move Session Under Lead…", when: agent.map(model.canSetParent) ?? false) { model.movingUnderLead = agent?.id }
        add(SessionWorkRefs.editTitle, keywords: ["issue", "pull request", "ref"],
            when: agent.map(model.canEditRefs) ?? false) { model.editingRefs = agent?.id }
        let pinned = agent.map(model.isPinned) ?? false
        add(pinned ? "Unpin Session" : "Pin Session", when: live) {
            guard let agent else { return }
            Task { await model.setPinned(agent, !pinned) }
        }
        let chatOpen = popped == nil && folderWindow == nil && model.selectedAgent != nil
        add("Find in transcript", MenuKeys.findInChat,
            when: findChat != nil && model.agent(findChat?.id, has: Capability.agentsFind1)) {
            keyRequests.wantsChatFind = true
        }
        add("Prompts", MenuKeys.prompts, when: chatOpen) { requests.wantsPrompts = true }
        add("Open file…", MenuKeys.openFile, when: canSearchFiles) { keyRequests.showsFileSearch = true }
        add("Next session that needs you", MenuKeys.nextNeedingAttention,
            when: foldersInListOrder.contains { model.work.shelf($0.key).toVisit > 0 }) { nextNeedingAttention() }
        add(inspectorWords, MenuKeys.inspector(rail: rail),
            when: agent != nil && popped == nil && (keyFrame.isOpen || inspectorFits)) { toggleInspector() }
        add(keyTerminal.isOpen ? "Hide Folder Terminal" : "Folder Terminal", MenuKeys.terminal,
            when: keyTerminal.isOpen || keyFolder?.exists == true) { keyTerminal.toggle() }
        add(ProjectMenus.newProject, keywords: ["folder", "start"]) { newProject() }
        add(OpenProjectList.Words.menuItem, MenuKeys.openProject) { openWindow(id: OpenProjectScene.id) }
        add(ProjectMenus.addMachine, keywords: ["server", "host"]) { model.settingsPaneAsked = model.addMachinePane; openSettings() }
        add("Add folder…", MenuKeys.addFolder) { addFolder() }
        add("Clone folder from Git URL…", MenuKeys.cloneFolder) { requests.folderSheet = .clone() }
        add(FirstBuild.newAppItem, keywords: ["Let's build your idea", "first build"],
            when: !model.needsFirstRun && !model.asksFirstBuild) { newApp() }
        add("Show in Finder", when: folderForFinder != nil) { showInFinder() }
        add("Events", MenuKeys.events) { model.showEvents() }
        add("Resources", MenuKeys.resources) { model.showResources() }
        add("Runtimes", MenuKeys.runtimes) { model.showRuntimes() }
        for kind in WorkList.Kind.allCases {
            add("Work: \(kind.title)") { model.sidebarItem = .work(kind) }
        }
        add("Achievements") { model.showAchievements() }
        add("Cost", MenuKeys.cost, keywords: ["spend", "tokens", "time"]) { model.showsSpending = true }
        add("Docs") { model.showDocs(model.docsHistory.current ?? DocsPlace()) }
        add("Settings…", KeyboardShortcut(","), keywords: ["preferences"]) { openSettings() }
        return actions
    }

    // MARK: Go

    /// A permission or elicitation card is on the open chat: ⌘1…n belong to its
    /// answers, not to the inspector panes.
    private var answeringCard: Bool {
        !model.permissionsForSelection.isEmpty || model.elicitationForSelection != nil
    }

    private var foldersInListOrder: [DaemonAPI.FolderSummary] { model.foldersInListOrder }

    /// The selected folder's live sessions, in the order its page draws them.
    private var sessionsHere: [UUID] { model.sessionsInFront }

    private func step(by offset: Int) {
        let ids = sessionsHere
        guard !ids.isEmpty else { return }
        let next: Int
        if let current = model.selection, let at = ids.firstIndex(of: current) {
            next = (at + offset + ids.count) % ids.count
        } else {
            next = offset > 0 ? 0 : ids.count - 1
        }
        model.openAgent(ids[next])
    }

    /// Every session needing the person, folder by folder in the list's order, and
    /// after each folder's Needs you, its unread finishes (#70).
    private var needingAttention: [UUID] { needingAttention(in: foldersInListOrder) }

    private func needingAttention(in folders: [DaemonAPI.FolderSummary]) -> [UUID] {
        folders.flatMap { summary in
            model.agents(in: summary.key, group: .needsAttention)
                + AgentGroup.live.filter { $0 != .needsAttention }
                    .flatMap { model.agents(in: summary.key, group: $0) }
                    .filter(\.showsUnread)
        }.map(\.id)
    }

    /// Find Session (⌥⌘F): the main window's search field; with the rail (#8740), the project's
    /// window shows Sessions and puts the keyboard in its search field.
    private func findSession() {
        if let window = railWindow {
            window.sectionAsked = .sessions
            window.requests.focusSessionSearch()
        } else {
            inMain { requests.focusSessionSearch() }
        }
    }

    /// The one after the chat that is open, round to the first; so pressing it again
    /// and again visits each in turn. With the rail (#8740), the project's window in front
    /// shows Sessions first, then its next session that needs you.
    private func nextNeedingAttention() {
        if let window = railWindow, let project = window.project {
            let ids = needingAttention(in: foldersInListOrder.filter(project.holds))
            guard !ids.isEmpty else { return }
            let current: UUID? = if case .session(let id)? = window.pick { id } else { nil }
            let next = current.flatMap { ids.firstIndex(of: $0) }.map { ($0 + 1) % ids.count } ?? 0
            window.sectionAsked = .sessions
            window.pick = .session(ids[next])
            return
        }
        let ids = needingAttention
        guard !ids.isEmpty else { return }
        let next = model.selection.flatMap { ids.firstIndex(of: $0) }.map { ($0 + 1) % ids.count } ?? 0
        model.openAgent(ids[next])
    }
}

private extension View {
    /// Off, with the help tag "Open a project first", while `needed` (#8733).
    @ViewBuilder func needsProject(_ needed: Bool) -> some View {
        if needed { disabled(true).help(WelcomeWindow.openProjectFirst) } else { self }
    }
}
