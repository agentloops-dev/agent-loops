import AgentsKitCore
import AppKit
import SwiftUI

/// Where what is not a view opens a page (#10019): a notification, the Dock, a link in another
/// window. One main window has every project; a project's window has one (#10010). A session
/// opens in its project's window when one is open, else in the main window, which opens when it
/// is closed.
extension AppModel {
    /// The folders of a project, on every machine (#8736).
    func folders(of project: ProjectWindowKey) -> [FolderKey] {
        liveFolders.filter(project.holds).map(\.key)
    }

    /// The project a folder is in, as its window goes by (#8729).
    func projectWindowKey(of key: FolderKey) -> ProjectWindowKey {
        liveFolders.first { $0.key == key }.map(ProjectWindowKey.init) ?? .folder(key)
    }

    /// A main window or a project window has opened: the model holds its state while it is open,
    /// so a notification can open a page in it.
    func openWindowState(_ window: AllProjectsWindowState) {
        if let project = window.locked {
            projectWindows[project] = window
        } else {
            mainWindow = window
            // A notification clicked while it was closed.
            if let pick = mainWindowPickAsked {
                mainWindowPickAsked = nil
                window.show(pick)
            }
        }
    }

    /// Its window has closed.
    func closeWindowState(_ window: AllProjectsWindowState) {
        if let project = window.locked {
            if projectWindows[project] === window { projectWindows[project] = nil }
        } else if mainWindow === window {
            mainWindow = nil
        }
    }

    /// Keeps the scene's own action, for what is not a view (a notification, the Dock). It holds
    /// the model weakly, as the model holds it.
    func keepWindowOpeners(_ openWindow: OpenWindowAction) {
        openMainWindow = { [weak self] in self?.bringMainWindowForward(opening: openWindow) }
        openProjectWindow = { key in openWindow(id: AllProjectsWindowScene.projectID, value: key) }
    }

    /// A session in its project's window when one is open, else in the main window (#8735):
    /// the window comes forward at the session, also when it was closed. False with the session
    /// or a window's action not known yet.
    @discardableResult
    func showInProjectWindow(_ id: UUID) -> Bool {
        guard let agent = work.agent(id) else { return false }
        return show(.session(id), inProjectOf: FolderKey(host: agent.host, folder: agent.folderPath))
    }

    /// A folder's project in its window, else the main window (#8735), at `pick` when given.
    @discardableResult
    func showInProjectWindow(folder key: FolderKey, at pick: SidebarItem? = nil) -> Bool {
        show(pick, inProjectOf: key)
    }

    /// Another project's Work item (#8763): its project's window, on Work at the item's list. False
    /// with the window's action not known yet.
    @discardableResult
    func showWork(_ place: WorkPlace, inProjectOf key: FolderKey) -> Bool {
        guard let openProjectWindow else { return false }
        let project = projectWindowKey(of: key)
        if let window = projectWindows[project] {
            window.showWork(place)
        } else {
            projectWindowWork[project] = place
        }
        openProjectWindow(project)
        return true
    }

    /// The main window, at `pick` when given (#8735): where a machine's or an account's
    /// notification opens. False with the window's action not known yet.
    @discardableResult
    func showInMainWindow(_ pick: SidebarItem?) -> Bool {
        guard let openMainWindow else { return false }
        if let pick {
            if let mainWindow { mainWindow.show(pick) } else { mainWindowPickAsked = pick }
        }
        openMainWindow()
        return true
    }

    /// Bring the main window to a linked session (#826), or its project's window when one is open.
    func showInMainWindow(_ id: UUID, opening openWindow: OpenWindowAction) {
        if let agent = work.agent(id), let window = projectWindows[projectWindowKey(of: FolderKey(host: agent.host, folder: agent.folderPath))],
           let project = window.locked, let openProjectWindow {
            window.show(.session(id))
            openProjectWindow(project)
            return
        }
        if let mainWindow { mainWindow.show(.session(id)) } else { mainWindowPickAsked = .session(id) }
        bringMainWindowForward(opening: openWindow)
    }

    /// The main window, in front: Window ▸ Main Window (#1089, #10010). Minimised, it comes back
    /// out of the Dock; closed, SwiftUI has let it go, so a new one opens (#1454).
    func bringMainWindowForward(opening openWindow: OpenWindowAction) {
        guard let window = NSApp.windows.first(where: MainWindow.isMain) else {
            return openWindow(id: MainWindow.sceneID)
        }
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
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

    /// Opens the project's window when one is open, else the main window, at `pick`; kept for the
    /// window's state when the window is closed.
    private func show(_ pick: SidebarItem?, inProjectOf key: FolderKey) -> Bool {
        let project = projectWindowKey(of: key)
        if let window = projectWindows[project], let openProjectWindow {
            if let pick { window.show(pick) }
            openProjectWindow(project)
            return true
        }
        return showInMainWindow(pick)
    }
}

extension EnvironmentValues {
    /// The folder whose own window this is (#1089); nil in the main window.
    @Entry var windowFolder: FolderKey? = nil
    /// How a window opens what is picked on its pages (#1090): a session, or nil for the folder
    /// itself. Nil where the page opens nothing.
    @Entry var windowOpen: WindowOpener? = nil
    /// How often a window's session rows take their sessions' changes (#8946). None: live.
    @Entry var sessionPace: SessionPace? = nil
}

extension View {
    /// A page's title for the window.
    func pageTitle(_ title: String) -> some View {
        navigationTitle(title)
    }
}

/// No window tabs (#2384), the Dock's reopen, and the URLs the app is opened with (#4225).
final class AgentsAppDelegate: NSObject, NSApplicationDelegate {
    /// The app's model, handed over when the app starts.
    @MainActor static weak var model: AppModel?

    /// No tabs: before the launch finishes, when AppKit puts its tab items in the View menu;
    /// turned off later, they left a blank row at its end (#2384).
    @MainActor func applicationWillFinishLaunching(_ notification: Notification) {
        NSWindow.allowsAutomaticWindowTabbing = false
        // A scratch copy's window sizes stay out of the person's window (#5636).
        ScratchWindowFrames.start()
    }

    @MainActor func applicationDidFinishLaunching(_ notification: Notification) {
        BackgroundStartShortcut.shared.start()
        DragonCommand.shared.tool.upgradeLegacyInstall()
    }

    /// A Dock click with no window open: the system opens the first scene's window, the main
    /// window (#10019). The app never quits when its last window closes; ⌘Q quits.
    @MainActor func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool { true }
}

/// How a window opens what its pages pick (#1090): one per window, the same while the window
/// is, so the views that read it are not drawn again for nothing.
@MainActor
struct WindowOpener: Equatable {
    /// Whose opener it is: two of one window's are equal.
    private let owner: ObjectIdentifier
    private let open: (SidebarItem?) -> Void
    private let showWork: (WorkPlace) -> Bool

    /// The main window opens a workflow's page in its Workflows page and a session in its
    /// sidebar (#10015). `owner` is that window's own state.
    init(owner: AnyObject, open: @escaping (SidebarItem?) -> Void, work: @escaping (WorkPlace) -> Bool = { _ in false }) {
        self.owner = ObjectIdentifier(owner)
        self.open = open
        showWork = work
    }

    /// A session, a workflow or a page in this window; nil for the folder itself.
    func callAsFunction(_ item: SidebarItem?) { open(item) }

    /// Work's place in the window (#9314); false where the window has no Work.
    func work(_ place: WorkPlace) -> Bool { showWork(place) }

    nonisolated static func == (a: WindowOpener, b: WindowOpener) -> Bool { a.owner == b.owner }
}
