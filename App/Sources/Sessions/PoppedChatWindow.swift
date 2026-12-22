import AgentsKitCore
import AppKit
import SwiftUI

/// A session with its own chat and inspector, independent of the main selection (#10137).
///
/// It follows the session: archived, it says so and offers Unarchive, as the main
/// window's chat does; deleted, it says that instead of showing an empty chat.
struct PoppedChatWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.appearsActive) private var appearsActive
    @Environment(\.openWindow) private var openWindow
    /// The session, as the window was opened with it and is restored with it.
    let id: UUID?
    @State private var chat: PoppedChat?
    @State private var frame = SidebarFrame(defaults: nil, initiallyOpen: true)
    @State private var webHolders = WebHolders()
    @State private var states = SidebarStates()
    @State private var requests = WindowRequests()

    private var agent: Agent? { id.flatMap { model.work.agent($0) } }

    var body: some View {
        Group {
            if let chat, agent != nil {
                GeometryReader { pane in
                    ChatWithInspector(chat: chat, width: pane.size.width,
                                      overChat: InspectorPlace.isOver(windowWidth: pane.size.width))
                }
                .onGeometryChange(for: Double.self) { $0.size.width } action: { frame.windowWidth = $0 }
            } else if chat?.looked == true || id == nil {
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
        .paperGround()
        // Its content cannot make it taller than the screen (#5739).
        .windowFloor(width: 420, height: 360)
        .toolbar { toolbar }
        .navigationTitle(AppCheckout.windowTitle(agent?.title))
        .navigationSubtitle(agent.flatMap { model.work.folder(FolderKey(host: $0.host, folder: $0.folderPath))?.name } ?? "")
        .focusedSceneValue(\.poppedChat, chat)
        .focusedSceneValue(\.poppedFrame, frame)
        .environment(webHolders)
        .environment(frame)
        .environment(states)
        .environment(requests)
        .tint(Paper.accent)
        // A file a chat links to is on its host, as in the main window. A session's link
        // opens it where a notification would (#3353).
        .environment(\.openURL, OpenURLAction { url in
            if case .agent(let id) = AttentionLink.parse(url) {
                if !model.showInFolderWindow(id) { model.showInMainWindow(id, opening: openWindow) }
                return .handled
            }
            guard let fileURL = ChatLinkURL.fileURL(from: url) else { return .systemAction }
            model.open(fileURL, on: agent?.host ?? .mac)
            return .handled
        })
        .task(id: id) {
            guard let id, chat?.id != id else { return }
            if let chat { model.closePopout(chat) }
            chat = model.openPopout(id)
        }
        .onDisappear {
            if let chat { model.closePopout(chat) }
            chat = nil
        }
        // In front, it is the conversation being watched, and is read there (#70).
        .onChange(of: appearsActive, initial: true) {
            if let id { model.popout(id, isInFront: appearsActive) }
        }
    }

    /// Pin, Rename and Archive; a project window's toolbar draws the same Archive (#9230).
    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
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
}

extension FocusedValues {
    @Entry var poppedFrame: SidebarFrame?

    /// The session in the key window, when that is a window of its own (#826): what the
    /// Session menu acts on then, rather than the main window's selection.
    @Entry var poppedChat: PoppedChat?
}

extension AppModel {
    /// Bring the main window to a linked session (#826).
    func showInMainWindow(_ id: UUID, opening openWindow: OpenWindowAction) {
        openAgent(id)
        bringMainWindowForward(opening: openWindow)
    }

    /// The main window, in front: Window ▸ Agents (All Folders), ⌘0 (#1089). Minimised,
    /// it comes back out of the Dock; closed, SwiftUI has let it go, so a new one opens
    /// (#1454).
    func bringMainWindowForward(opening openWindow: OpenWindowAction) {
        guard let window = NSApp.windows.first(where: MainWindow.isMain) else {
            return openWindow(id: MainWindow.sceneID)
        }
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
    }
}

/// Which of the app's windows is the main one: not Settings, not a session's own, and not
/// a folder's own (#1089).
enum MainWindow {
    /// The main window's scene id (`AgentsApp`): what opens it again once closed (#1454).
    /// AppKit names its windows `main-AppWindow-<n>`, and saves and restores them by it.
    static let sceneID = "main"

    /// The scene id of a session's own window (`AgentsApp`).
    static let poppedSceneID = "session"

    /// By its scene id alone: `canBecomeMain` is false for a minimised window (#1454).
    static func isMain(_ window: NSWindow) -> Bool {
        window.identifier?.rawValue.hasPrefix("\(sceneID)-AppWindow") == true
    }
}
