import AgentsKitCore
import AppKit
import SwiftUI

struct AgentsApp: App {
    @State private var model = AppModel()
    /// The Dock's menu of folders (#1089).
    @NSApplicationDelegateAdaptor(AgentsAppDelegate.self) private var delegate

    /// Light, dark or the Mac's own, from Settings. Applied to the whole app from here,
    /// once at launch and on every change, so no window decides for itself.
    @AppStorage(Appearance.defaultsKey, store: WindowDefaults.store) private var appearance = Appearance.system

    /// One window, so one of each: the menus act on the window they were made with.
    @State private var requests = WindowRequests()
    @State private var frame = SidebarFrame()

    init() {
        // Before anything can throw: the next layout crash names its view (#76).
        CrashHook.install()
        // And the next hang names its stack (#237).
        HangReporter.install()
        // Paper v2's faces (#4975), before the first window draws in them.
        PaperFonts.register()
        // The defaults of scratch copies that have gone (#1029).
        Task.detached(priority: .utility) { WindowDefaults.sweep() }
        // The browser pane's website data stays under its bounds (#6796).
        Task { await BrowserPaneStore.run() }
        #if DEBUG
        // A scratch copy's walk socket (#1172), for run-app's walk.py; only with --walk.
        WalkServer.startIfWalking()
        #endif
    }

    var body: some Scene {
        // Still a `WindowGroup`, but one window in practice: File ▸ New Window is
        // replaced by New Session (see `AgentsCommands`), and tabbing is off. Not a
        // `Window` scene: the window saved by this group would restore into nothing.
        // Its id is what Window ▸ Agents (All Folders) opens it again by once closed
        // (#1454), and what the saved window is named after. Renaming the id renames
        // the saved window: the one saved last time matches no scene, and the app
        // opens with none.
        WindowGroup(id: MainWindow.sceneID) {
            ContentView(requests: requests, frame: frame)
                .environment(model)
                .onChange(of: appearance, initial: true) { Appearance.apply(appearance) }
        }
        .defaultSize(width: 1_100, height: 720)
        // The window is its content's size: any size from the main window's least, and
        // Welcome to Dragon Rider's fixed 860 × 560 (#8733).
        .windowResizability(.contentSize)
        .commands {
            AgentsCommands(model: model, requests: requests, frame: frame)
        }

        // A session in a window of its own (#826), from Session ▸ Open in New Window or a
        // row's menu. One window per session: opening one already open brings it forward.
        WindowGroup(id: MainWindow.poppedSceneID, for: UUID.self) { $id in
            PoppedChatWindow(id: id)
                .environment(model)
        }
        .defaultSize(width: 1_100, height: 720)

        // A folder in a window of its own (#1089), from Open in New Window on its heading,
        // ⌥⌘O, a double-click on the heading, the Window menu or the Dock. One per folder:
        // opening one already open brings it forward. Saved and opened again at launch.
        WindowGroup(id: FolderWindowScene.id, for: FolderKey.self) { $key in
            FolderWindow(key: key)
                .environment(model)
        }
        .defaultSize(width: 1_240, height: 760)

        // A project's main window (#8729): one per project, from everything that opens a
        // folder's window. Opening one already open brings it forward.
        WindowGroup(id: ProjectWindowScene.id, for: ProjectWindowKey.self) { $key in
            ProjectWindow(key: key)
                .environment(model)
        }
        .defaultSize(width: 1_240, height: 760)

        // Window ▸ New Main Window (#10006, epic #10005): one sidebar for every project, beside
        // today's windows. Each press opens another.
        WindowGroup(id: AllProjectsWindowScene.id) {
            AllProjectsWindow()
                .environment(model)
        }
        .defaultSize(width: 1_240, height: 760)

        // A project window of the new layout (#10010, epic #10005): the main window's layout,
        // the filter locked to one project. One per project: opening it again brings it forward.
        WindowGroup(id: AllProjectsWindowScene.projectID, for: ProjectWindowKey.self) { $key in
            AllProjectsWindow(locked: key)
                .environment(model)
        }
        .defaultSize(width: 1_240, height: 760)

        // File ▸ Open Project… (⌘O, #8732): a small window of its own,
        // never a sheet, so it works with no project window. One only; never restored at launch.
        Window(OpenProjectScene.title, id: OpenProjectScene.id) {
            OpenProjectWindow()
                .environment(model)
                // New Project… adds a folder in the main window.
                .environment(requests)
        }
        .windowResizability(.contentSize)
        // Centred on the screen (the design system, Open Project… (⌘O)).
        .defaultWindowPlacement { _, _ in WindowPlacement(.center) }
        .restorationBehavior(.disabled)

        // A Work page in a window of its own (#5475), keyed by its kind and ref, from Open in New
        // Window or ⌘-click in Work. One per page: opening one already open brings it forward.
        // Saved and opened again at launch.
        WindowGroup(id: OpenWorkWindow.sceneID, for: WorkWindowKey.self) { $key in
            WorkWindow(key: $key)
                .environment(model)
        }
        .defaultSize(width: 980, height: 760)

        // An artifact in a window of its own (#3034), from Exchanged's "Open in New Window"
        // context-menu item. One window per artifact: opening one already open brings it
        // forward.
        WindowGroup(id: ArtifactWindowScene.id, for: ArtifactWindowKey.self) { $key in
            ArtifactWindow(key: key)
                .environment(model)
        }
        .defaultSize(width: 720, height: 560)

        // The agent browser or a simulator in a window of its own (#4141), from Open on a
        // live tile or Open the page on a hand-off. One per session and source: opening one
        // already open brings it forward.
        WindowGroup(id: TakeOverKey.sceneID, for: TakeOverKey.self) { $key in
            TakeOverWindow(key: key)
                .environment(model)
        }
        .defaultSize(width: 1_024, height: 768)

        // A server runtime's sign-in (#4698) in a window of its own (#5203), so the person
        // works on in the others while it waits on the browser. One per machine and runtime;
        // not restored at launch, where it would start a sign-in nobody asked for.
        WindowGroup(id: ServerSignInScene.id, for: ServerSignInKey.self) { $key in
            ServerSignInWindow(key: key)
                .environment(model)
        }
        .windowResizability(.contentSize)
        .restorationBehavior(.disabled)

        // New Session in Background (#5798), ⇧⌘N: one small window that starts a session and
        // closes, the main window left where it was. Never restored at launch.
        Window(BackgroundStartScene.title, id: BackgroundStartScene.id) {
            BackgroundStartWindow()
                .environment(model)
        }
        .windowResizability(.contentSize)
        .restorationBehavior(.disabled)

        #if DEBUG
        // The component gallery (#8629): Window ▸ Component Gallery, Debug builds only. It reads
        // no model. Never restored at launch.
        Window(ComponentGallery.title, id: ComponentGallery.id) {
            ComponentGalleryView()
        }
        .defaultSize(width: 1_100, height: 800)
        .restorationBehavior(.disabled)
        #endif

        // The app's first Settings scene, and what gives it ⌘, and the menu item.
        // A scene rather than a page beside Spending, which Spending itself is not:
        // that one is read-only by construction, and a limit is the one number in
        // this app a person types.
        // Opens at one size for every pane. The view's minimum is that size, so
        // the window can be dragged larger and not smaller. The grow box itself
        // is added in `SettingsGrowBox`: this scene does not put one on.
        Settings {
            SettingsWindow()
                .paperGround()
                .environment(model)
                // A folder's line in Agents ▸ Policy opens its Project Settings (#6534).
                .environment(requests)
        }
        .defaultSize(width: SettingsWindow.size.width, height: SettingsWindow.size.height)
        .windowResizability(.contentMinSize)

        // This Mac's host (#4225): the menu bar item, in the same app.
        HostScenes(app: model)
    }
}
