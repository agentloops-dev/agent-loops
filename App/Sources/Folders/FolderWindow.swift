import AgentsKitCore
import AppKit
import SwiftUI

/// The scene of a folder's own window (#1089): one per folder, restored at launch.
enum FolderWindowScene {
    /// The scene id (`AgentsApp`), and how `MainWindow` tells its windows from the main one.
    static let id = "folder"
}

/// What one folder's own window shows (#1089): its pick, and the inspector, shell and
/// sheets that are this window's and not the main window's. Held by the model while the
/// window is open, so a notification or the "elsewhere" button can open a session in it.
@MainActor @Observable
final class FolderWindowState {
    /// The folder: for a project's window (#8729), the project's main folder when it opened,
    /// where its new sessions start and whose settings it shows.
    let key: FolderKey
    /// The project, when this is a project's window (#8729) and not a folder's own.
    let project: ProjectWindowKey?
    /// What its sidebar has picked: a session, the new session, a workflow or a page.
    var pick: SidebarItem? {
        didSet {
            history.show(pick)
            if pick != oldValue { listOverPage = false }
        }
    }
    /// Its Back and Forward along every page it showed, and Work's place in it (#9314).
    private(set) var history = WindowHistory()
    /// The project whose link opened the page on show (#8763, #9314): Back goes to its window.
    private(set) var cameFrom: CameFrom?

    /// Another project's window, whose Work link opened `place` here.
    struct CameFrom: Equatable {
        let window: ProjectWindowKey
        let name: String
        let place: PagePlace
    }

    /// Work in this window opens a place: a list, or an item from a list, a link, ⌘K or a
    /// card. The list's row is picked (an issue from Next picks Issues, as the main window
    /// did); Back goes to the page before, a session, a machine or Next, not to that list.
    func showWork(_ place: WorkPlace) {
        let picking: SidebarItem? = pick == .work(place.kind) ? nil : .work(place.kind)
        history.showWork(place, picking: picking)
        if let picking { pick = picking }
    }

    /// Another project's Work link opened `place` here (#8763): Back goes to that window.
    func showWork(_ place: WorkPlace, from other: ProjectWindowKey, named name: String) {
        showWork(place)
        cameFrom = history.pages.current.map { CameFrom(window: other, name: name, place: $0) }
    }

    /// Work's places as its page changed them (Previous and Next).
    func setWork(_ places: LineageHistory<WorkPlace>) { history.setWork(places) }

    /// Docs' page changed (#9471): Back goes from a doc to the list.
    func showDocs(_ place: DocsPlace) { history.showDocs(place) }

    /// Messages opened a conversation or went to its list (#9471): Back goes from it to the list.
    func showConversation(_ id: String?) { history.showConversation(id) }

    /// The other project's window Back goes to, while the page it opened is on show.
    var backToOther: CameFrom? {
        guard let cameFrom, history.pages.current == cameFrom.place else { return nil }
        return cameFrom
    }

    func canGoBack(isThere: (PagePlace) -> Bool) -> Bool { backToOther != nil || history.canGoBack(isThere: isThere) }
    func canGoForward(isThere: (PagePlace) -> Bool) -> Bool { history.canGoForward(isThere: isThere) }

    /// Back or Forward along the window's pages. Back from a page another project's link
    /// opened is `backToOther`, which the window's caller opens.
    func step(back: Bool, isThere: (PagePlace) -> Bool) {
        let item = back ? history.back(isThere: isThere) : history.forward(isThere: isThere)
        if let item, item != pick { pick = item }
    }

    var selectedWorkDetailKind: WorkList.Kind? {
        guard let place = history.workPlace, place.ref != nil, pick == .work(place.kind) else { return nil }
        return place.kind
    }

    func showSelectedWorkList() {
        guard let kind = selectedWorkDetailKind else { return }
        showWork(WorkPlace(kind: kind))
    }
    /// A session just started here: its chat opens without the inspector (#358).
    var justStarted: UUID?
    /// The folder last used in a project's window (#8736): of the session last picked, or the
    /// new session's. Where New Session (⌘N) starts with no session picked.
    var lastFolder: FolderKey?
    /// The rail's section on show (#8564): kept with the window.
    var section: SectionRail.Section = SectionRail.first
    var sessionWriteFailure: SessionWriteFailure?
    /// The last page picked in each section (#9500): a section change shows that section's own
    /// page, or none, never the page of the section left (Achievements under Machines).
    var sectionPicks: [SectionRail.Section: SidebarItem] = [:]
    /// The person's choice for the docked list. A resize only changes how the list can open.
    private(set) var sidebarDocked = true
    private(set) var sidebarIsNarrow = false
    /// In a narrow window, the list shown over the page (#8564).
    var listOverPage = false

    var sidebarIsShown: Bool { sidebarIsNarrow ? listOverPage : sidebarDocked }
    var sidebarToggleTitle: String { sidebarIsShown ? "Hide Sidebar" : "Show Sidebar" }

    func setSidebarNarrow(_ narrow: Bool) {
        guard sidebarIsNarrow != narrow else { return }
        sidebarIsNarrow = narrow
        listOverPage = false
    }

    func toggleSidebar() {
        withAnimation(Paper.Motion.standard) {
            if sidebarIsNarrow {
                listOverPage.toggle()
            } else {
                sidebarDocked.toggle()
            }
        }
    }

    /// Switch the page before opening the list. Picking the section's old page can close
    /// an overlay, so open it after that pick.
    func showSection(_ section: SectionRail.Section, togglesOverlay: Bool) {
        let closesOverlay = togglesOverlay && self.section == section && listOverPage
        withAnimation(Paper.Motion.standard) {
            self.section = section
            if SectionRail.home(of: pick) != section, pick != sectionPicks[section] {
                pick = sectionPicks[section]
            }
            if sidebarIsNarrow {
                listOverPage = !closesOverlay
            } else {
                sidebarDocked = true
            }
        }
    }
    /// A section asked for by its key (#8740): ⌘1–⌘8, Find Session or ⌃Tab. Taken (and
    /// cleared) by the window, which shows it with its list.
    var sectionAsked: SectionRail.Section?
    /// The section's list has the keyboard (#8740): View ▸ Next Section (⌃Tab) and Previous
    /// Section (⌃⇧Tab) are on only then, so ⌃Tab elsewhere (the prompt) is the system's.
    var listHasKeyboard = false
    /// ⌃Tab changed the section from the list (#8740): the new section's list takes the
    /// keyboard as it appears, so the next ⌃Tab goes on. Taken (and cleared) by that list.
    var listKeepsKeyboard = false

    /// View ▸ Next Section or Previous Section (#8740): `offset` sections on, round the ends,
    /// with the keyboard kept in the list.
    func stepSection(by offset: Int) {
        listKeepsKeyboard = true
        sectionAsked = SectionRail.section(from: section, by: offset)
    }
    /// Needs you's "N more requests" opened (#8566): every card shows, in this window only.
    var showsAllCards = false
    /// The window is under 900 pt tall (#9332): at most 2 Needs you cards show.
    var isShort = false
    /// The words in the rail's search field (#8739): kept when the section changes, so a
    /// click on another section that matches shows it with the same search.
    var search = ""
    /// Names its session search to the model (#9213): what the hosts found for it is its own,
    /// and a search in another window leaves it as it is.
    let searchID = UUID()
    /// The Needs you card whose primary ⌘↩ pressed (#8951), until the card has opened what it holds.
    var pressedCard: String?
    /// The Notice dismissed last here, while its toast offers Undo (#8951).
    var cardUndo: CardUndo?
    /// Its own inspector, kept for this folder's window (Alex, #1089).
    let frame: SidebarFrame
    let terminal = FolderTerminalFrame()
    let requests = WindowRequests()
    let states = SidebarStates()
    /// Its Browser panes' pages, kept as the main window keeps its own.
    let webHolders = WebHolders()
    @ObservationIgnored fileprivate var windows = 0

    init(key: FolderKey, project: ProjectWindowKey? = nil) {
        self.key = key
        self.project = project
        frame = SidebarFrame(keyedBy: project.map { "project.\($0.stored)" } ?? "folder.\(key.stored)")
    }

    func show(started id: UUID) {
        justStarted = id
        pick = .session(id)
    }
}

extension AppModel {
    /// A folder's window has opened (#1089).
    func openFolderWindowState(_ key: FolderKey) -> FolderWindowState {
        let window = folderWindows[key] ?? FolderWindowState(key: key)
        window.windows += 1
        if folderWindows[key] == nil { folderWindows[key] = window }
        return window
    }

    /// Its window has closed. The last one lets it go.
    func closeFolderWindowState(_ window: FolderWindowState) {
        window.windows -= 1
        guard window.windows <= 0 else { return }
        endSessionSearch(in: window.searchID)
        if let project = window.project {
            guard projectWindows[project] === window else { return }
            projectWindows[project] = nil
            // Opened again (a Dock click, #8733), it is at the section and page it had.
            if let pick = window.pick, projectWindowPicks[project] == nil { projectWindowPicks[project] = pick }
        } else {
            guard folderWindows[window.key] === window else { return }
            folderWindows[window.key] = nil
        }
        if let composing = composingWindow, composing == window.key
            || window.project.map({ projectWindowKey(of: composing) == $0 }) == true {
            composingWindow = nil
        }
    }

    /// The folders of a project's window (#8736), on every machine.
    func folders(of project: ProjectWindowKey) -> [FolderKey] {
        liveFolders.filter(project.holds).map(\.key)
    }

    /// Where New Session (⌘N) starts in a window of its own (#8736): in a project's window, the
    /// folder of the session picked, else the last folder used, else the project's main one.
    /// A folder's own window starts in its folder.
    func newSessionFolder(in window: FolderWindowState) -> FolderKey {
        guard let project = window.project else { return window.key }
        var session: FolderKey?
        if case .session(let id)? = window.pick, let agent = work.agent(id) {
            session = FolderKey(host: agent.host, folder: agent.folderPath)
        }
        return ProjectWindowNewSession.folder(session: session, last: window.lastFolder, main: window.key,
                                              folders: folders(of: project))
    }

    /// A project's window has opened (#8729): one state per project, its main folder `main`.
    func openProjectWindowState(_ project: ProjectWindowKey, main: FolderKey,
                                section: SectionRail.Section = SectionRail.first) -> FolderWindowState {
        let window = projectWindows[project] ?? FolderWindowState(key: main, project: project)
        window.windows += 1
        if projectWindows[project] == nil {
            // Welcome's Needs you link, while it was closed (#9328).
            window.section = projectWindowSections.removeValue(forKey: project) ?? section
            projectWindows[project] = window
        }
        // A notification clicked while it was closed (#8735).
        if let pick = projectWindowPicks.removeValue(forKey: project) { window.pick = pick }
        // Another project's link, while it was closed (#8763, #9314).
        if let (place, origin) = projectWindowWork.removeValue(forKey: project) { showWork(place, in: window, from: origin) }
        return window
    }

    /// The project a folder is in, as its window goes by (#8729).
    func projectWindowKey(of key: FolderKey) -> ProjectWindowKey {
        liveFolders.first { $0.key == key }.map(ProjectWindowKey.init) ?? .folder(key)
    }

    /// The window of its own that a folder's sessions show in: its project's window
    /// (#8729). Nil with none open.
    func ownWindow(of key: FolderKey) -> FolderWindowState? {
        projectWindows[projectWindowKey(of: key)]
    }

    /// Opens a folder's project in its window, or brings it forward (#8729), so a project
    /// never has a second one.
    func openWindow(forFolder key: FolderKey, opening openWindow: OpenWindowAction) {
        openWindow(id: ProjectWindowScene.id, value: projectWindowKey(of: key))
    }

    /// Keeps the scene's own action as `openFolderWindow` and `openProjectWindow`, for what
    /// is not a view (a notification, the Dock). They hold the model weakly, as it holds them.
    func keepWindowOpeners(_ openWindow: OpenWindowAction) {
        openFolderWindow = { [weak self] key in self?.openWindow(forFolder: key, opening: openWindow) }
        openProjectWindow = { key in openWindow(id: ProjectWindowScene.id, value: key) }
        openOpenProject = { openWindow(id: OpenProjectScene.id) }
    }

    /// A session in its project's window (#8735): the window comes forward at the session,
    /// also when it was closed. False with the session or a window's action not known yet.
    @discardableResult
    func showInProjectWindow(_ id: UUID) -> Bool {
        guard let agent = work.agent(id) else { return false }
        return showInProjectWindow(folder: FolderKey(host: agent.host, folder: agent.folderPath), at: .session(id))
    }

    /// A folder's page in its project's window (#8735): where a folder's own question is.
    @discardableResult
    func showInProjectWindow(folder key: FolderKey, at pick: SidebarItem? = nil) -> Bool {
        show(pick ?? .folder(key), inProjectWindow: projectWindowKey(of: key))
    }

    /// Another project's item (#8763): the window of the project `key` is in, brought forward or
    /// opened, at Work's place. Back there goes to `from`, the window whose link it was (#9314).
    /// False with the window's action not known yet.
    @discardableResult
    func showWork(_ place: WorkPlace, inProjectOf key: FolderKey, from: FolderWindowState? = nil) -> Bool {
        // Matched as Work matches a folder (`host|path`): a forge source names its folder by its path.
        let mine = thisMacHostID ?? .mac
        func named(_ k: FolderKey) -> String {
            WorkList.folderKey(host: k.host == .mac ? mine : k.host, path: k.folder.path(percentEncoded: false))
        }
        let want = named(key)
        guard let summary = liveFolders.first(where: { named($0.key) == want }), let openProjectWindow else { return false }
        let project = ProjectWindowKey(summary)
        let origin = from?.project.map { ProjectWorkOrigin(window: $0, name: projectWindowName($0)) }
        if let window = projectWindows[project] {
            showWork(place, in: window, from: origin)
        } else {
            projectWindowWork[project] = (place, origin)
        }
        openProjectWindow(project)
        return true
    }

    /// Work's place in a project's window (#9314), from another project's link when `origin` names it.
    private func showWork(_ place: WorkPlace, in window: FolderWindowState, from origin: ProjectWorkOrigin?) {
        window.section = .work
        window.listOverPage = false
        if let origin, origin.window != window.project {
            window.showWork(place, from: origin.window, named: origin.name)
        } else {
            window.showWork(place)
        }
    }

    /// A project window's name, for "Back to <project>" (#9314).
    private func projectWindowName(_ key: ProjectWindowKey) -> String {
        guard let summary = liveFolders.first(where: key.holds) else { return "" }
        return projectNames.name(of: summary.project) ?? summary.name
    }

    /// The last-used project window, at `pick` when given (#8735): where a machine's or an
    /// account's notification opens. False with none used yet.
    @discardableResult
    func showInLastProjectWindow(_ pick: SidebarItem?) -> Bool {
        guard let key = lastProjectWindow else { return false }
        return show(pick, inProjectWindow: key)
    }

    /// A notification's subtitle and group (#8735): its project and folder, or "Your
    /// machines" / "Your account".
    func projectBanner(for need: Need, token: String) -> ProjectBanner? {
        if let other = ProjectBanner.notProject(token: token) { return other }
        let key = need.agentID.flatMap { work.agent($0) }.map { FolderKey(host: $0.host, folder: $0.folderPath) }
            ?? FolderKey(host: .mac, folder: need.folder)
        let summary = liveFolders.first { $0.key == key }
        return .project(projectWindowKey(of: key), name: projectNames.name(of: summary?.project),
                        folder: summary?.name ?? need.headline.h1)
    }

    /// Opens a project's window, or brings it forward, at `pick`: kept for the window's
    /// state when the window is closed.
    private func show(_ pick: SidebarItem?, inProjectWindow key: ProjectWindowKey) -> Bool {
        guard let openProjectWindow else { return false }
        if let pick {
            if let window = projectWindows[key] { window.pick = pick } else { projectWindowPicks[key] = pick }
        }
        openProjectWindow(key)
        return true
    }

    /// A session in its folder's own window, or its project's, when one is open (#1089,
    /// #8729): what a notification and "elsewhere" do. False when there is none, for the
    /// main window.
    @discardableResult
    func showInFolderWindow(_ id: UUID) -> Bool {
        guard let agent = work.agent(id) else { return false }
        let key = FolderKey(host: agent.host, folder: agent.folderPath)
        guard let window = ownWindow(of: key) else { return false }
        window.pick = .session(id)
        openFolderWindow?(key)
        return true
    }

    /// The sessions in other folders that need the person (#1089): what "elsewhere" counts.
    func needingYou(besides keys: Set<FolderKey>) -> (count: Int, first: Agent?) {
        let others = liveFolders.map(\.key).filter { !keys.contains($0) }
        let on = SidebarSmartRow.on(off: WindowDefaults.store.string(forKey: SidebarSmartRow.offDefaultsKey)
            ?? SidebarSmartRow.offAtFirst)
        let first = SidebarSmartRow.needsYou.agents(in: work, folders: others, query: "", on: on).first
        return (SidebarSmartRow.needsYou.count(in: work, folders: others, on: on), first)
    }
}

/// A folder in a window of its own (#1089): a sidebar of only this folder, and what it
/// picks beside it, with the inspector and the folder's shell as the main window has
/// them. The main window is not touched by it.
struct FolderWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    /// The folder, as the window was opened with it and is restored with it.
    let key: FolderKey?
    @State private var window: FolderWindowState?
    /// The picked session's own page of its transcript, as a session's window has (#826).
    @State private var chat: PoppedChat?

    private var summary: DaemonAPI.FolderSummary? {
        key.flatMap { key in model.liveFolders.first { $0.key == key } }
    }

    var body: some View {
        Group {
            if let window, let summary {
                FolderWindowColumns(window: window, summary: summary, chat: chat)
            } else if key == nil || model.hasLoadedFolders {
                ContentUnavailableView("This folder is not open", icon: "folder.badge.questionmark",
                                       description: Text("It has been archived or removed. Close this window."))
            } else {
                ProgressView()
                    .controlSize(.small)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .paperGround()
        // Its content cannot make it taller than the screen (#5739).
        .windowFloor(width: 640, height: 420)
        .navigationTitle(AppCheckout.windowTitle(summary?.name))
        .navigationSubtitle(summary.map(place) ?? "")
        .focusedSceneValue(\.folderWindow, window)
        .tint(Paper.accent)
        .task(id: key) {
            guard let key, window?.key != key else { return }
            if let window { model.closeFolderWindowState(window) }
            window = model.openFolderWindowState(key)
            model.keepWindowOpeners(openWindow)
        }
        .followsPick(window: $window, chat: $chat)
    }

    /// "this Mac", or the server's name: where the folder is.
    private func place(_ summary: DaemonAPI.FolderSummary) -> String {
        model.isOnThisMac(summary.host) ? "this Mac" : model.hosts.label(summary.host)
    }
}

/// What a folder's own window and a project's window (#8729) both do with their pick: a
/// session picked opens its own page of the transcript, anything else lets it go, and the
/// window's state goes when the window does.
private struct FollowsPick: ViewModifier {
    @Environment(AppModel.self) private var model
    @Environment(\.appearsActive) private var appearsActive
    @Binding var window: FolderWindowState?
    @Binding var chat: PoppedChat?

    func body(content: Content) -> some View {
        content
            .onChange(of: window?.pick) { _, pick in follow(pick) }
            .onChange(of: window != nil) { follow(window?.pick) }
            .onChange(of: appearsActive, initial: true) {
                if let chat { model.popout(chat.id, isInFront: appearsActive) }
            }
            .onDisappear {
                if let chat { model.closePopout(chat) }
                chat = nil
                if let window { model.closeFolderWindowState(window) }
                window = nil
            }
    }

    /// A session picked opens its own page of the transcript; anything else lets it go.
    private func follow(_ pick: SidebarItem?) {
        guard case .session(let id) = pick else {
            if let chat { model.closePopout(chat) }
            chat = nil
            return
        }
        guard chat?.id != id else { return }
        if let chat { model.closePopout(chat) }
        let opened = model.openPopout(id)
        chat = opened
        model.popout(id, isInFront: appearsActive)
        // A chat just started opens on the chat alone (#358); a meeting on its notes (#8016).
        if window?.justStarted == id {
            window?.justStarted = nil
            if model.meetings.meeting(for: id) == nil { window?.frame.isOpen = false }
        }
    }
}

extension View {
    /// The pick of a window of its own (#1089, #8729), followed: see `FollowsPick`.
    func followsPick(window: Binding<FolderWindowState?>, chat: Binding<PoppedChat?>) -> some View {
        modifier(FollowsPick(window: window, chat: chat))
    }
}

/// The two columns of a folder's window, or a project's (#8729): its sidebar and what is
/// picked in it.
struct FolderWindowColumns: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let window: FolderWindowState
    let summary: DaemonAPI.FolderSummary
    /// A project's other folders, in its window (#8729): listed under the main one.
    var others: [DaemonAPI.FolderSummary] = []
    let chat: PoppedChat?
    @State private var columns = NavigationSplitViewVisibility.all
    /// How far the card toast floats over a chat's prompt bar (#8951), as the main window's does.
    @State private var toastLift: CGFloat = 0
    /// The window is under 1060 pt (#8748): the inspector opens over the chat rather than
    /// beside it.
    @State private var inspectorOver = false
    /// Under 860 pt (#8586): a new session's folder pill drops the machine (#8746).
    @State private var startInNarrow = false
    @State private var addingMachine: ControlSettingsModel?
    private var chatAgent: Agent? { chat.flatMap { model.work.agent($0.id) } }

    /// The section rail (#8564): a project's window has it; a folder's own window does not.
    private var hasRail: Bool { window.project != nil }

    var body: some View {
        railed(split)
        .onGeometryChange(for: Bool.self) { InspectorPlace.isOver(windowWidth: Double($0.size.width)) } action: { inspectorOver = $0 }
        .environment(window.frame)
        .environment(window.terminal)
        .environment(window.requests)
        .environment(window.states)
        .environment(window.webHolders)
        .environment(\.windowFolder, draftFolder ?? window.key)
        .environment(\.startIn, startIn)
        // The window's own width, not the pane's: only the pill's words follow it.
        .onGeometryChange(for: Bool.self) { SectionRail.isNarrow($0.size.width) } action: { startInNarrow = $0 }
        // Needs you shows fewer cards in a short window (#9332).
        .onGeometryChange(for: Bool.self) { NeedsYouCards.isShort(windowHeight: Double($0.size.height)) } action: {
            window.isShort = $0
        }
        // Work ▸ Next lays its rows out for it (#8763).
        .environment(\.narrowWindow, startInNarrow)
        // The pages' tiles and meters follow it too (#8775): 2 across, each name above its meter.
        .environment(\.windowIsNarrow, startInNarrow)
        .environment(\.windowOpen, WindowOpener(window: window))
        .environment(\.windowPick, window.pick)
        // A file a chat links to is on the folder's host, as in the main window. A session's
        // link picks it here when it is this folder's, else where a notification would (#3353).
        .environment(\.openURL, OpenURLAction { url in
            if case .agent(let id) = AttentionLink.parse(url) {
                if !model.showInFolderWindow(id) { model.showInMainWindow(id, opening: openWindow) }
                return .handled
            }
            guard let fileURL = ChatLinkURL.fileURL(from: url) else { return .systemAction }
            model.open(fileURL, on: summary.host)
            return .handled
        })
        // The project's settings or the folder's, over this window (066, #3280).
        .settingsSheets(window.requests, folder: window.key)
        // New Meeting (#7585, #8759), behind meeting-mode: over the project's window, in its project.
        .sheet(isPresented: Bindable(window.requests).newMeeting) {
            NewMeetingSheet(folder: model.newSessionFolder(in: window))
                .environment(\.windowFolder, window.key)
                .paperSheet()
        }
        #if DEBUG
        .walkSeesRequests(window.requests)
        #endif
        // The folder last used, for New Session (#8736).
        .onChange(of: window.pick, initial: true) { _, pick in
            window.requests.showsFileSearch = false
            switch pick {
            case .session(let id): if let agent = model.work.agent(id) {
                window.lastFolder = FolderKey(host: agent.host, folder: agent.folderPath)
            }
            case .folder(let key): window.lastFolder = key
            default: break
            }
        }
        .onChange(of: window.requests.folderSheet) { _, sheet in
            guard case .addMachine? = sheet else { return }
            window.requests.folderSheet = nil
            addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
        }
        .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
            if let addingMachine {
                AddMachineSheet(control: addingMachine, start: .newMachine)
                    .task { await addingMachine.start() }
                    .onDisappear { addingMachine.stop() }
                    .paperSheet()
            }
        }
        // Add Folder… in a project's window (#8736): no project picker.
        .addsFolderToProject(window)
    }

    /// The rail at the far left, then the list and the page (#8564). The rail is outside the
    /// split view, so hiding the list (⌃⌘S) or a narrow window keeps it.
    @ViewBuilder
    private func railed(_ content: some View) -> some View {
        if hasRail {
            HStack(spacing: 0) {
                SectionRailView(window: window, folders: [summary] + others) {
                    window.showSection($0, togglesOverlay: true)
                }
                // The list and the page start under the title bar, with a rule (#9005): the
                // list's glass ran up under the title bar from the rail's edge and hid the zoom
                // button, as the three buttons are wider than the rail.
                VStack(spacing: 0) {
                    // The title bar is one band in the rail's colour, the buttons on it.
                    Rectangle().fill(Paper.rule).frame(height: 1)
                        .background(Paper.rail.ignoresSafeArea(edges: .top))
                    content
                        .overlay(alignment: .leading) { listOverPage }
                }
            }
            .onGeometryChange(for: Bool.self) { SectionRail.isNarrow($0.size.width) } action: { window.setSidebarNarrow($0) }
            // The mouse's back and forward buttons (#9314), as the toolbar's ‹ ›.
            .pageBackForward(back: { model.goBack(in: window) }, forward: { model.goForward(in: window) })
            // A pick from outside the list (a notification, a menu, a link) shows its section.
            .onChange(of: window.pick) { _, pick in
                if let pick, let home = SectionRail.home(of: pick) {
                    window.sectionPicks[home] = pick
                    if home != window.section {
                        withAnimation(Paper.Motion.standard) { window.section = home }
                    }
                }
            }
            // A section change clears the detail (#9500): the new section's last page, else none.
            .onChange(of: window.section) { _, section in
                if SectionRail.home(of: window.pick) != section, window.pick != window.sectionPicks[section] {
                    window.pick = window.sectionPicks[section]
                }
            }
            // A section's key (#8740): its section, with the list.
            .onChange(of: window.sectionAsked, initial: true) { _, asked in
                guard let asked else { return }
                window.sectionAsked = nil
                window.showSection(asked, togglesOverlay: false)
            }
        } else {
            content
        }
    }

    /// A narrow window's list (#8564): over the page at level 1, from a press on the rail. A
    /// pick, Escape or a click on the page puts it away.
    @ViewBuilder
    private var listOverPage: some View {
        if window.sidebarIsNarrow, window.listOverPage {
            ZStack(alignment: .leading) {
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { window.listOverPage = false }
                    .accessibilityHidden(true)
                FolderWindowSidebar(window: window, summary: summary, others: others, draftFolder: draftFolder)
                    .frame(width: Paper.Size.sidebarWidth)
                    .frame(maxHeight: .infinity)
                    .background(Paper.sidebar)
                    .onExitCommand { window.listOverPage = false }
            }
            .transition(.opacity)
        }
    }

    /// The project owns sidebar visibility so a native collapse cannot change the saved
    /// wide-window choice or open a docked column under the narrow overlay.
    private var columnVisibility: Binding<NavigationSplitViewVisibility> {
        if hasRail {
            return .constant(!window.sidebarIsNarrow && window.sidebarIsShown ? .all : .detailOnly)
        }
        return $columns
    }

    private var split: some View {
        NavigationSplitView(columnVisibility: columnVisibility) {
            FolderWindowSidebar(window: window, summary: summary, others: others, draftFolder: draftFolder)
                .columnFloor()
                .navigationSplitViewColumnWidth(min: hasRail ? Paper.Size.sidebarWidthMin : 220,
                                                ideal: hasRail ? Paper.Size.sidebarWidth : 260,
                                                max: hasRail ? Paper.Size.sidebarWidthMax : 380)
        } detail: {
            GeometryReader { pane in
                VStack(spacing: 0) {
                    detail(inPaneOf: pane.size.width)
                        .frame(maxHeight: .infinity)
                        // "Dismissed." with Undo, after a Needs you card (#8951).
                        .onPreferenceChange(ToastLiftKey.self) { toastLift = $0 }
                        .overlay(alignment: .bottom) { CardUndoToast(window: window, lift: toastLift) }
                        .animation(ResponseMotion.response, value: window.cardUndo?.id)
                    if window.terminal.isOpen, summary.exists {
                        FolderTerminalPanel(folder: summary, pageHeight: pane.size.height)
                    }
                }
            }
            .onGeometryChange(for: Double.self) { $0.size.width } action: { window.frame.windowWidth = $0 }
            .overlay { fileSearch }
            .overlay { commandMenu }
            .toolbar {
                FolderWindowToolbar(window: window, summary: summary, others: others, showsChat: chat != nil,
                                     agent: chatAgent)
            }
            .modifier(ProjectSidebarToolbar(window: window))
        }
    }

    @ViewBuilder
    private var fileSearch: some View {
        if window.requests.showsFileSearch, let agent = chatAgent {
            FileSearch(place: agent.cwd.lastPathComponent,
                       search: { await model.findFiles($0, for: agent.id) },
                       choose: { file in
                           window.requests.showsFileSearch = false
                           let state = window.states.state(for: agent.id)
                           state.folder = file.url.deletingLastPathComponent()
                           state.openFile = file.url
                           state.openLine = nil
                           window.frame.pane = .files
                           if !window.frame.isOpen { window.frame.open() }
                       },
                       dismiss: { window.requests.showsFileSearch = false })
            .id(agent.id)
        }
    }

    @ViewBuilder
    private var commandMenu: some View {
        if let actions = window.requests.commandMenu {
            CommandMenuView(items: CommandMenuItems.items(model, actions: actions,
                                                          here: model.newSessionFolder(in: window)),
                            repos: CommandMenuItems.repos(model),
                            choose: { item in
                                window.requests.commandMenu = nil
                                if let action = actions.first(where: { $0.item.id == item.id }) {
                                    action.perform()
                                } else {
                                    CommandMenuItems.open(item, model, window: window)
                                }
                            },
                            dismiss: { window.requests.commandMenu = nil })
                .task { await model.userScope.readMenuFiles(model) }
        }
    }

    /// The folder for an explicit or default New Session page in this project.
    private var draftFolder: FolderKey? {
        guard window.project != nil else { return nil }
        switch window.pick {
        case .folder(let key) where ([summary] + others).contains(where: { $0.key == key }):
            return key
        case nil where window.section == .sessions:
            return model.newSessionFolder(in: window)
        default:
            return nil
        }
    }

    /// The inspector opens over the chat (#8748): a window under 1060 pt.
    private var overChat: Bool { inspectorOver }
    /// Start in (#8746): a project's window, its folders on every machine. From its own group,
    /// not every live folder, so another project's change does not draw it again (#8883).
    private var startIn: StartInPlace? {
        guard window.project != nil else { return nil }
        return StartInPlace(requests: window.requests, folders: ([summary] + others).map(\.key),
                            isNarrow: startInNarrow) { key in
            model.draftMachineOS = nil
            model.draftNamedMachine = key
            window.pick = .folder(key)
        }
    }

    @ViewBuilder
    private func detail(inPaneOf width: CGFloat) -> some View {
        switch window.pick {
        case .session:
            if let chat {
                let showsInspector = window.frame.isOpen && SidebarFrame.fits(inWindowOf: width)
                // The inspector with its resize handle, beside the chat or over it.
                let inspectorWidth = SidebarFrame.drawnWidth(window.frame.width, inWindowOf: width) + 8
                HStack(spacing: 0) {
                    ChatView()
                        .sessionMachineLinks(chat.id)
                        .frame(maxWidth: .infinity)
                    // From 1060 pt the chat leaves the inspector its room.
                    if showsInspector, !overChat {
                        Color.clear
                            .frame(width: inspectorWidth)
                            .accessibilityHidden(true)
                    }
                }
                // One inspector, in one place in the tree at every width (#9205): only its
                // room beside the chat and Esc change at 1060 pt, so crossing it
                // does not build every pane again. Under 1060 pt (#8748) it is over the chat
                // at level 1 and Esc puts it away.
                .overlay(alignment: .trailing) {
                    if showsInspector {
                        AboveAppKit {
                            SidebarView(windowWidth: width)
                                .sessionMachineLinks(chat.id)
                        }
                        .frame(width: inspectorWidth)
                        .background {
                            Paper.ground
                                .opacity(overChat ? 1 : 0)
                        }
                        .transition(.move(edge: .trailing))
                    }
                }
                .onExitCommand(perform: showsInspector && overChat ? { window.frame.isOpen = false } : nil)
                .environment(\.poppedChat, chat)
                .opensMeetingPane(for: chat.id, in: window.frame)
                .paperGround()
            }
        case .workflow(let id, _):
            WorkflowPage(workflowID: id).paperGround()
        case .archivedSessions(let key):
            ArchivedSessionsPage(folder: key).paperGround()
        case .archivedWorkflows(let key):
            ArchivedWorkflowsPage(folder: key).paperGround()
        case .projectArtifacts(let key):
            ProjectArtifactsPage(folder: key).paperGround()
        case .folderMCPServers(let key):
            MCPServersView(folder: key).paperGround()
        case .review(let id, let key):
            ReviewDestination(id: id, folder: key).paperGround()
        case .machine(let host):
            // A machine's own page, from the list, the rail or its notification (#9913).
            MachineDestination(host: host)
        case .allMachines:
            MachinesListPage { window.pick = .machine($0) }
        case let pick? where hasRail && SectionPageDetail.shows(pick):
            // A page from the rail's Work, Machines, Reports or Status list (#8564).
            SectionPageDetail(pick: pick, window: window)
        case .pin(let path, let key):
            // A pinned view, or a server's list view (#2032), as the main window draws it.
            if let pin = model.work.pinOrView(path, in: key.folder), let view = pin.view {
                PinnedViewPage(folder: key.folder, pin: pin, view: view,
                               call: { method, params in try await model.client(for: key.host).call(method, params) },
                               unpin: {
                                   if pin.isServerView {
                                       await model.setViewHidden(path, true, in: key)
                                   } else {
                                       await model.unpin(path, in: key)
                                   }
                               },
                               startAgent: { model.offerStart($0, in: key) },
                               connected: model.isConnected)
                    .id(pin.path)
                    .paperGround()
            } else {
                PinnedPage(folder: key, path: path).paperGround()
            }
        case nil where hasRail && window.section != .sessions:
            // A section with no page picked yet (#9500): nothing of the section left.
            ContentUnavailableView("Pick a page in \(window.section.rawValue)", icon: window.section.railIcon)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .paperGround()
        default:
            // The folder itself, or nothing picked yet: a new session in it, the empty chat
            // with its prompt (066).
            FolderAgentsView(selection: Binding(get: { nil }, set: { id in id.map { window.pick = .session($0) } }))
                .paperGround()
        }
    }
}

/// A folder's window's sidebar (#1089): New Session, Pinned and Needs You of this
/// folder only, its sessions, workflows and pages, and Folder Settings… at the foot.
/// No Status, no Usage and no other folders: those are the main window's. A project's
/// window (#8729) lists each of the project's folders the same way, and has the project's
/// own search, Needs you with the machine and account cards, and every smart group (#8731).
private struct FolderWindowSidebar: View {
    @Environment(AppModel.self) private var model
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    /// Quiet rows (#9835): each session and needs-you row is a coloured dot and the title.
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false
    let window: FolderWindowState
    let summary: DaemonAPI.FolderSummary
    let others: [DaemonAPI.FolderSummary]
    let draftFolder: FolderKey?
    /// Its own folds: Sessions folded here leaves the main window's folder open.
    @State private var folds = SidebarFolds(defaults: WindowDefaults.store, scope: ".folderWindow")
    @State private var picked: Set<SidebarItem> = []
    @FocusState private var listFocused: Bool
    /// What the folds filter by: the field's words once typing pauses (#176).
    @State private var searched = ""

    private var isProject: Bool { window.project != nil }

    /// A folder's window: Pinned and Needs You, as Settings ▸ Sidebar has them on: Working and
    /// Unread are this folder's sessions, so they stay in its list (#1089). A project's window:
    /// every group Settings ▸ Sidebar has on, as the main window has them (#8731).
    private var smartGroups: Set<SidebarSmartRow> {
        let on = SidebarSmartRow.on(off: smartOff)
        return isProject ? on : on.intersection([.pinned, .needsYou])
    }

    private var folders: [DaemonAPI.FolderSummary] { [summary] + others }

    /// A secret offer shows here when this project has a folder on its machine, or when no
    /// project has (#8731).
    private func showsOffer(_ offer: DaemonAPI.SecretOffer) -> Bool {
        ProjectWindowCards.showsOffer(on: offer.machine, projectMachines: model.machineIDs(of: folders),
                                      machinesWithFolders: model.machineIDs(of: model.liveFolders))
    }

    /// The new session being drafted in a project's window (#8736): a "New session" row at the
    /// top of the list until it is sent, only once its prompt has words (#9331).
    private var draft: DaemonAPI.FolderSummary? {
        guard let key = draftFolder,
              ProjectWindowNewSession.showsDraftRow(prompt: model.draftPromptWords) else { return nil }
        return folders.first { $0.key == key }
    }

    /// The section rail (#8564): a project's window has it; a folder's own window does not.
    private var hasRail: Bool { isProject }

    var body: some View {
        Group {
            if hasRail {
                // The top line, the section's list (a cross-fade when the section changes, no
                // slide) and the foot line (#8564). The top line's + adds the section's own thing (#9329).
                VStack(spacing: 0) {
                    SectionListTop(window: window, folders: folders)
                    // Search under the top line (#8564), of the section on show only (#8739).
                    SectionSearchField(query: Bindable(window).search, section: window.section)
                    Group {
                        if window.section == .sessions {
                            let finds = SectionSearchFinds(model: model, folders: folders, words: searched)
                            if finds.sessionsShown {
                                // The folds the search made, which the list takes (#9327).
                                sessions(made: finds.isSearching ? finds.folds : [])
                            } else {
                                SectionNoMatch(section: .sessions, finds: finds) { section in
                                    withAnimation(Paper.Motion.standard) { window.section = section }
                                }
                            }
                        } else {
                            SectionPagesList(window: window, folders: folders, words: searched)
                        }
                    }
                    .id(window.section)
                    .transition(.opacity)
                    .frame(maxHeight: .infinity)

                    // Quiet rows (#9967, flag `dot-rows`) drop the foot line: the list ends at its last row.
                    if !dotRowsOn {
                        SectionListFoot(folders: folders)
                    }
                }
                .modifier(ProjectSearch(searcher: window.searchID, scope: window.project, query: Bindable(window).search, searched: $searched))
                .background(Paper.sidebar)
            } else {
                // The footer is under the list, not a bottom inset of it (#8891): an AppKit sidebar
                // list draws its rows over its inset, so the last rows showed through Project Settings.
                VStack(spacing: 0) {
                    sessions()
                    settingsFooter
                }
                .background(Paper.sidebar)
                .toolbar {
                    ToolbarItem { FolderNewSessionButton(window: window) }
                        .paperToolbarBackground()
                }
            }
        }
        .onAppear { folds.set(summary.key, open: true) }
        .onChange(of: picked) { _, picks in
            // A Needs you card (#8951) is picked for the keys; the page stays as it was.
            if picks.count == 1, let pick = picks.first, window.pick != pick {
                if case .card = pick { return }
                window.pick = pick
            }
        }
        .onChange(of: window.pick, initial: true) { _, pick in
            if let pick, !picked.contains(pick) { picked = [pick] }
        }
    }

    /// The one Needs you card picked in the list (#8951), while it is on show.
    private var pickedCard: NeedsYouCard? {
        guard picked.count == 1, case .card(let id)? = picked.first else { return nil }
        return NeedsYouCard.all(in: model, showsOffer: showsOffer).first { $0.id == id }
    }

    /// Its sessions. With the rail (#9131): the Needs you cards (at most 3) and what else waits
    /// that is not a session, then one flat list, pinned first, then newest. A folder's own
    /// window, with no rail: its smart groups and its folder.
    /// `made`: the folds the rail's search made for these words, which the list takes (#9327).
    private func sessions(made: [SidebarFolderFold] = []) -> some View {
        List(selection: $picked) {
            if hasRail {
                // Needs you at the top of Sessions (#8566), with no header (#9131). With quiet rows
                // (#9968), its rows are in Recent, the list's second group.
                let waits = SmartFold(row: .needsYou, folders: folders.map(\.key), folds: folds, query: searched,
                                      cards: NeedsYouCardsView(window: window, showsOffer: showsOffer), headless: true)
                if !dotRowsOn { waits }
                RailSessionRows(folders: folders, query: searched, searchID: window.searchID, draft: draft, folds: folds,
                                made: made, waits: dotRowsOn ? waits : nil, showsOffer: showsOffer)
            } else {
                // A folder's own window: its smart groups, then its one folder.
                ForEach(SidebarSmartRow.allCases.filter(smartGroups.contains), id: \.self) { row in
                    SmartFold(row: row, folders: folders.map(\.key), folds: folds, query: searched)
                }
                FolderFold(summary: summary, folds: folds, query: searched, smartGroups: smartGroups, inWindow: true)
            }
        }
        // With the rail, the list's column searches (#8739): see `body`.
        .paperRowMatch(searched)
        .environment(\.sessionSearchWords, searched)
        // ⌘L puts the picked session's request in Later (#8566), as l does in the main window's list.
        .onKeyPress(characters: CharacterSet(charactersIn: "l"), phases: .down) { press in
            guard hasRail, press.modifiers == .command, case .session(let id)? = window.pick,
                  let request = model.work.laterRequest(askedBy: id) else { return .ignored }
            Task { await model.deferRequest(request, ListKey.laterTime.params(id: request.id)) }
            return .handled
        }
        // ⌘↩ presses the picked card's primary (#8951). A key equivalent, so it goes before the
        // prompt bar's Send, which has the same key; off unless the list has the keyboard.
        .background {
            let card = hasRail && listFocused ? pickedCard.flatMap { $0.kind.takesCommandReturn ? $0 : nil } : nil
            Button("") { if let card { model.pressPrimary(of: card, in: window) } }
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(card == nil)
                .opacity(0)
                .accessibilityHidden(true)
        }
        // Delete dismisses a picked Notice (#8951).
        .onDeleteCommand {
            if hasRail, let card = pickedCard { model.dismissPicked(card, in: window) }
        }
        // The rail's rows are `PaperRow`s (#8738), which draw their own selection; the note at
        // the foot says what a drag's drop does.
        .environment(\.paperSessionList, hasRail)
        .paperRowDots(dotRowsOn)
        .background { if hasRail { SidebarHighlightOff() } }
        .overlay(alignment: .bottom) { if hasRail { ParentDropTipView() } }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if hasRail, dotRowsOn, let failure = window.sessionWriteFailure {
                Toast(tone: .failure, text: failure.text, id: failure.id, textLines: nil) {
                    if window.sessionWriteFailure?.id == failure.id { window.sessionWriteFailure = nil }
                }
                .padding(Paper.Space.s)
            }
        }
        .listStyle(.sidebar)
        // The rows draw the selection grey and keep their ink (#9004): without this the table's
        // own accent fill lay over them in a focused window, black text on blue.
        .background(SidebarHighlightOff())
        .focused($listFocused)
        .sectionListKeyboard(window, focused: $listFocused)
        .environment(\.sidebarPicks, SidebarPicks(items: picked, listFocused: listFocused))
        .environment(\.sidebarRowSize, .small)
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
    }

    /// Project Settings, at the foot of the sidebar on its own solid ground (#8891).
    private var settingsFooter: some View {
        HStack {
            ProjectSettingsCog(window: window)
            Spacer()
        }
        .appText(.supporting)
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .overlay(alignment: .top) { Divider() }
    }
}

/// Project Settings for this window.
struct ProjectSettingsCog: View {
    let window: FolderWindowState

    var body: some View {
        // A cog with no words (#8908); the menu item has the key, the help tag shows it.
        Button {
            window.requests.projectSettings = .general
        } label: {
            Label(ProjectSettingsWords.menuItem, icon: "gearshape").labelStyle(.iconOnly)
        }
        .paperIconButton()
        .help(ProjectSettingsWords.footerHelp)
    }
}

/// A project window's search (#8731, #8739): the list draws its field under its top line
/// (`SectionSearchField`); this filters the project's sessions, as the main window's sidebar
/// filters what it holds, once typing pauses (#176), and asks every machine for the archived
/// sessions and what was said that match. A folder's window has none.
private struct ProjectSearch: ViewModifier {
    /// Names this window's own search to the model (#9213): another window's search leaves its
    /// matches as they are.
    let searcher: UUID
    /// The project (or lone folder) whose sessions the hosts are asked for (#9212).
    let scope: ProjectWindowKey?
    @Binding var query: String
    @Binding var searched: String
    @Environment(AppModel.self) private var model

    func body(content: Content) -> some View {
        content.task(id: query) {
            let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled, words != searched else { return }
            // As the main window's search (#9333): perf-window.sh follows it.
            let timing = Perf.begin("rail-search")
            searched = words
            Perf.endWhenDrawn(timing, "\(words.count) characters")
            // The words cleared end this window's search; another window's stays (#9213).
            await model.searchSessions(words, in: searcher, scope: scope)
        }
    }
}

/// New Session over a folder's window's sidebar (#5447; was the list's first row): in this
/// folder, with no menu of others, as the main window's New (#7903) has it with the rest.
private struct FolderNewSessionButton: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    var body: some View {
        Button {
            window.pick = .folder(model.newSessionFolder(in: window))
            window.requests.focusPrompt()
        } label: {
            Label("New session", toolbarIcon: "square.and.pencil")
        }
        .help(window.project == nil ? "Start a new session in this folder (⌘N)" : "Start a new session in this project (⌘N)")
        .paperToolbarButton()
    }
}

/// Use the same sidebar action as the View menu in a project's window.
private struct ProjectSidebarToolbar: ViewModifier {
    let window: FolderWindowState

    func body(content: Content) -> some View {
        if window.project != nil {
            content
                .toolbar(removing: .sidebarToggle)
                .toolbar {
                    ToolbarItem(placement: .navigation) {
                        Button(action: window.toggleSidebar) {
                            Label(window.sidebarToggleTitle, toolbarIcon: "sidebar.left")
                        }
                            .help(window.sidebarToggleTitle)
                    }
                }
        } else {
            content
        }
    }
}

/// A folder's window's toolbar: "✋ N elsewhere" while another folder's session needs
/// the person, Rename (#1452) and Archive (#9230) for the session shown, the folder's shell, and the
/// inspector beside a chat.
private struct FolderWindowToolbar: ToolbarContent {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @AppStorage(FeatureFlag.meetingMode.key, store: WindowDefaults.store) private var meetingModeOn = false
    let window: FolderWindowState
    let summary: DaemonAPI.FolderSummary
    let others: [DaemonAPI.FolderSummary]
    let showsChat: Bool
    /// The session whose chat the window shows.
    let agent: Agent?

    var body: some ToolbarContent {
        // A project's window goes Back and Forward along its pages (#9314).
        if window.project != nil {
            ToolbarItemGroup(placement: .navigation) {
                WindowBackForward(window: window)
            }
        }
        if meetingModeOn, let agent, model.meetings.meeting(for: agent.id) != nil {
            ToolbarItem {
                Picker(MeetingSwitchWords.help, selection: Binding(
                    get: { model.meetings.showsChat.contains(agent.id) },
                    set: { model.meetings.setShowsChat($0, for: agent.id) })) {
                    Text(MeetingSwitchWords.transcript).tag(false)
                    Text(MeetingSwitchWords.chat).tag(true)
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
                .help(MeetingSwitchWords.help)
            }
        }
        // Words, not an icon: it keeps the system's look when the icon buttons are sharpened.
        ToolbarItemGroup {
            // A project's window counts only its project (#8731): no other project's sessions.
            let elsewhere = window.project == nil ? model.needingYou(besides: Set(([summary] + others).map(\.key)))
                : (count: 0, first: nil)
            if elsewhere.count > 0 {
                Button {
                    guard let agent = elsewhere.first else { return }
                    // In its own folder's window when that is open, else the main window.
                    if !model.showInFolderWindow(agent.id) { model.showInMainWindow(agent.id, opening: openWindow) }
                } label: {
                    Label("✋ \(elsewhere.count) elsewhere", icon: "hand.raised")
                        .labelStyle(.titleOnly)
                }
                .help("Sessions in other folders need you. Go to the first.")
            }
        }
        ToolbarItemGroup {
            // Here, not only in the main window's, so Session ▸ Rename… has a field in
            // this window (#1452).
            if showsChat, let agent {
                RenameButton(agent: agent, place: .folderWindow(window.key))
                ArchiveButton(agent: agent)
            }
            Button {
                window.terminal.toggle()
            } label: {
                Label("Shell", toolbarIcon: "apple.terminal")
            }
            .disabled(!summary.exists)
            .help("The folder's own shell (⌃`)")
            .paperToolbarButton(isOn: window.terminal.isOpen)
        }
        // In a narrow window these go to » first (#8747).
        .visibilityPriority(.low)
        .paperToolbarBackground()
        // The inspector toggle last and kept in the bar, with the title, however narrow the
        // window (#8586): a group of its own, never sent to ».
        if showsChat {
            ToolbarItem { SidebarToggle() }
                .visibilityPriority(.high)
                .paperToolbarBackground()
        }
    }
}

extension EnvironmentValues {
    /// The folder whose own window this is (#1089); nil in the main window.
    @Entry var windowFolder: FolderKey? = nil
    /// How a folder's own window opens what is picked on its pages (#1090): a session, or
    /// nil for the folder itself. Nil in the main window, whose selection does it.
    @Entry var windowOpen: WindowOpener? = nil
    /// What a folder's own window has picked (#1090), for its pages' lists to light.
    @Entry var windowPick: SidebarItem? = nil
    /// Whether the window's title is its own and not its pages' (#8729): a project's window
    /// is titled by the project, whatever page it shows.
    @Entry var windowTitleIsFixed = false
}

extension View {
    /// A page's title for the window, unless the window's title is fixed (#8729).
    func pageTitle(_ title: String) -> some View {
        modifier(PageTitle(title: title))
    }
}

private struct PageTitle: ViewModifier {
    @Environment(\.windowTitleIsFixed) private var fixed
    let title: String

    func body(content: Content) -> some View {
        if fixed { content } else { content.navigationTitle(title) }
    }
}

extension FocusedValues {
    /// The key window's folder, when that is a folder's own window (#1089): what the
    /// menus act on then, rather than the main window's.
    @Entry var folderWindow: FolderWindowState?
}

/// The Dock's menu (#1089): each folder, to open in a window of its own; no window tabs (#2384);
/// and the URLs the app is opened with (#4225).
final class AgentsAppDelegate: NSObject, NSApplicationDelegate {
    /// The app's model, handed over when the app starts.
    @MainActor static weak var model: AppModel?

    /// No tabs: the only way left to a second window, and a second window would be a
    /// mirror of the first, because what is selected lives on the one model. Before the
    /// launch finishes, when AppKit puts its tab items in the View menu; turned off later,
    /// they left a blank row at its end (#2384).
    @MainActor func applicationWillFinishLaunching(_ notification: Notification) {
        NSWindow.allowsAutomaticWindowTabbing = false
        // A scratch copy's window sizes stay out of the person's window (#5636).
        ScratchWindowFrames.start()
    }

    @MainActor func applicationDidFinishLaunching(_ notification: Notification) {
        BackgroundStartShortcut.shared.start()
        DragonCommand.shared.tool.upgradeLegacyInstall()
    }

    /// A Dock click with no window open (#8733): the last-used project's window, at its
    /// section and page. With none, or its project gone, the system opens the first scene's
    /// window, which is Welcome to Dragon Rider. The app never
    /// quits when its last window closes; ⌘Q quits.
    @MainActor func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        guard !hasVisibleWindows, let model = Self.model,
              let openProjectWindow = model.openProjectWindow else { return true }
        guard case .project(let key) = WelcomeWindow.reopen(last: model.lastProjectWindow,
                                                             known: model.allProjectGroups.map { ProjectWindowKey($0.main) }) else { return true }
        openProjectWindow(key)
        return false
    }

    @MainActor func applicationDockMenu(_ sender: NSApplication) -> NSMenu? {
        guard let model = Self.model else { return nil }
        // One window per project (#8734): its windows, New Session, Open Project… and Open Recent.
        guard model.openProjectWindow != nil else { return nil }
        return ProjectDockMenu.menu(model: model, target: self)
    }

    /// A project window, or a recent project, from the Dock (#8734).
    @MainActor @objc func openProject(_ item: NSMenuItem) {
        guard let stored = item.representedObject as? String, let key = ProjectWindowKey(stored: stored) else { return }
        NSApp.activate()
        Self.model?.lastProjectWindow = key
        Self.model?.openProjectWindow?(key)
    }

    /// New Session in the last-used project, from the Dock (#8734).
    @MainActor @objc func newSession(_ item: NSMenuItem) {
        guard let stored = item.representedObject as? String, let key = ProjectWindowKey(stored: stored) else { return }
        NSApp.activate()
        Self.model?.newSessionInProject(key)
    }

    /// Open Project…, from the Dock (#8734).
    @MainActor @objc func showOpenProject(_ item: NSMenuItem) {
        NSApp.activate()
        Self.model?.openOpenProject?()
    }

    /// Open Recent ▸ Clear Menu, from the Dock (#8734).
    @MainActor @objc func clearRecent(_ item: NSMenuItem) {
        Self.model?.recentProjects.clear()
    }
}

/// How a folder's own window opens what its pages pick (#1090): one per window, the same
/// while the window is, so the views that read it are not drawn again for nothing.
@MainActor
struct WindowOpener: Equatable {
    let window: FolderWindowState

    /// A session, a workflow or a page in this window; nil for the folder itself.
    func callAsFunction(_ item: SidebarItem?) {
        window.pick = item ?? .folder(window.key)
    }

    /// Work's place in a project's window (#9314); false in a folder's own window, which has no Work.
    func work(_ place: WorkPlace) -> Bool {
        guard window.project != nil else { return false }
        window.showWork(place)
        return true
    }

    nonisolated static func == (a: WindowOpener, b: WindowOpener) -> Bool { a.window === b.window }
}

extension View {
    /// A section's list (#8740): it tells the window when it has the keyboard, for ⌃Tab, and
    /// after ⌃Tab it takes the keyboard as it appears, as the list before it had it.
    func sectionListKeyboard(_ window: FolderWindowState, focused: FocusState<Bool>.Binding) -> some View {
        onChange(of: focused.wrappedValue, initial: true) { _, has in window.listHasKeyboard = has }
        .onAppear {
            guard window.listKeepsKeyboard else { return }
            window.listKeepsKeyboard = false
            // After the cross-fade puts it in the window: a list not yet there cannot take it.
            Task { @MainActor in focused.wrappedValue = true }
        }
    }
}
