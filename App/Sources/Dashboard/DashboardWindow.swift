import AgentsKitCore
import SwiftUI

/// The Dashboard in a window of its own (#5772), beside the main window: the Dashboard on one side of
/// the screen and a session on the other. The same board as the main window's, live, with its own filter.
/// What a row opens (a session, a Work page) opens in the main window, or in the session's own folder
/// window, never here: that is the point of two windows.
enum DashboardWindowScene {
    /// The scene id (`AgentsApp`): what opens the window again by, and what the saved window is named after.
    static let id = "dashboard"
    static let title = "Dashboard"
}

struct DashboardWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    /// What a row's cards reach for in the main window (`PermissionView` reads the frame and the
    /// states, `ElicitationView` the requests). Here, none of it is drawn: the window has no
    /// inspector. Without them, a waiting permission crashed the window (#8370).
    @State private var frame = SidebarFrame()
    @State private var states = SidebarStates()
    @State private var requests = WindowRequests()

    var body: some View {
        DashboardView()
            .environment(frame)
            .environment(states)
            .environment(requests)
            .paperGround()
            .windowFloor(width: 480, height: 360)
            .tint(Paper.accent)
            .environment(\.showMainWindow, ShowMainWindow(run: { [model, openWindow] in
                model.bringMainWindowForward(opening: openWindow)
            }))
            // A session's link opens it where a notification would (#3353).
            .environment(\.openURL, OpenURLAction { url in
                guard case .agent(let id) = AttentionLink.parse(url) else { return .systemAction }
                model.openSessionFromDashboard(id, ownWindow: true, opening: openWindow)
                return .handled
            })
    }
}

extension AppModel {
    /// A session from a Dashboard row. In the Dashboard's own window it shows in its folder's window when
    /// one is open, else in the main window, brought forward (#5772); in the main window it opens there.
    func openSessionFromDashboard(_ id: UUID, ownWindow: Bool, opening openWindow: OpenWindowAction) {
        guard ownWindow else { return openAgent(id) }
        if !showInFolderWindow(id) { showInMainWindow(id, opening: openWindow) }
    }

    /// A Work page from a Dashboard row, in the main window, brought forward from the Dashboard's own window.
    func showWorkFromDashboard(_ place: WorkPlace, ownWindow: Bool, opening openWindow: OpenWindowAction) {
        showWork(place)
        if ownWindow { bringMainWindowForward(opening: openWindow) }
    }

    /// The main window, in front, after a Dashboard row opened a form there (#5535).
    func showMainFromDashboard(ownWindow: Bool, opening openWindow: OpenWindowAction) {
        if ownWindow { bringMainWindowForward(opening: openWindow) }
    }
}
