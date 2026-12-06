import AgentsKitCore
import AppKit
import SwiftUI

/// File ▸ New Session in Background (⇧⌘N, #5798): a small window of its own that starts a
/// session, closes, and leaves the main window where it was. The new session shows in the
/// sidebar, as every new one does; nothing goes to it.
///
/// The form is New Session's own: the Project and On menus over the chat's `PromptBar`, with
/// its pills, in the mode it is in for a new chat. As in a folder's own window (#1089) there is
/// one draft, and it follows the window in front: this window takes it while it is in front,
/// and the main window takes it back when it comes to the front.
enum BackgroundStartScene {
    static let id = "background-start"
    static let title = "New session in background"
}

extension EnvironmentValues {
    /// In New Session in Background's window (#5798): the prompt bar is always a new session's.
    @Entry var startsInBackground = false
}

extension AppModel {
    /// The folder ⇧⌘N starts in at first: the open session's, else the selected one, else the first.
    var backgroundStartDefaultFolder: FolderKey? {
        let live = foldersInListOrder.map(\.key)
        if let agent = selectedAgent {
            let key = FolderKey(host: agent.host, folder: agent.folderPath)
            if live.contains(key) { return key }
        }
        if let key = selectedFolderKey, live.contains(key) { return key }
        return live.first
    }
}

/// Return starts the session. Escape or the close button closes the window and keeps the prompt.
struct BackgroundStartWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismissWindow) private var dismissWindow
    @Environment(\.appearsActive) private var appearsActive
    /// Its own, so the prompt takes the keyboard here and the main window's sheets stay there.
    @State private var requests = WindowRequests()

    private var key: FolderKey? { model.backgroundStartKey }
    @State private var addingMachine: ControlSettingsModel?

    private var summary: DaemonAPI.FolderSummary? { model.liveFolders.first { $0.key == key } }

    var body: some View {
        VStack(spacing: 6) {
            if let summary {
                OfflineStrip(host: summary.host)
                FolderGuardedChanges(folder: summary.key)
                NewSessionHeading(summary: summary) { model.backgroundStartKey = $0 }
                KeptStarts(folder: summary.key)
                PromptBar(folderIsFixed: true)
                    .padding(.top, 10)
            } else {
                EmptyState.noFolder
            }
        }
        .padding(.top, 18)
        .frame(width: 680)
        .fixedSize(horizontal: false, vertical: true)
        .paperGround()
        .navigationTitle(BackgroundStartScene.title)
        .environment(requests)
        .environment(\.windowFolder, key)
        .environment(\.startsInBackground, true)
        .onAppear {
            if key == nil || summary == nil { model.backgroundStartKey = model.backgroundStartDefaultFolder }
            adopt()
            requests.focusPrompt()
        }
        .onChange(of: key) { adopt() }
        // One draft for every window: it follows the one in front (#1089).
        .onChange(of: appearsActive) { _, active in
            if active { adopt() }
        }
        .onChange(of: requests.folderSheet) { _, sheet in
            guard case .addMachine? = sheet else { return }
            requests.folderSheet = nil
            addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
        }
        .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
            if let control = addingMachine {
                AddMachineSheet(control: control)
                    .task { await control.start() }
                    .onDisappear { control.stop() }
                    .paperSheet()
            }
        }
        .onDisappear { leave() }
        .onExitCommand { close() }
    }

    /// The draft is this window's while it is in front: its folder, and a start opens nothing.
    private func adopt() {
        guard let key else { return }
        let previous = model.draftFolderKey
        model.composingWindow = key
        model.composingInBackground = true
        model.startedInBackground = { _ in close() }
        guard previous != key else { return }
        if previous?.folder == key.folder { model.reloadDraftFolderChoices() }
        model.draftCwd = key.folder
        Task { await model.loadDraftOptions() }
    }

    private func leave() {
        BackgroundStartShortcut.shared.restoreFocus()
        model.backgroundNamedMachine = nil
        model.backgroundMachineOS = nil
        model.startedInBackground = nil
        if model.composingInBackground {
            model.composingInBackground = false
            model.composingWindow = nil
        }
    }

    private func close() {
        dismissWindow(id: BackgroundStartScene.id)
    }
}
