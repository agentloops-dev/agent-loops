import AgentsKitCore
import SwiftUI

/// The folder itself, with no session picked: an empty new chat (066, look/ frame A).
///
/// It is laid out as a chat is, with the prompt at the foot of the pane, so starting a
/// session and carrying one on happen in the same place, and sending turns this pane
/// into the session without the bar moving. Above the prompt, the folder's name and
/// where it is, where a chat's transcript would be. The folder's sessions and workflows
/// are under it in the sidebar (#145), and the button to its settings, a sheet
/// (`FolderSettingsSheet`), is in the detail's toolbar. Anything in it waiting for somebody's OK — a plugin, a
/// workflow — is one banner across the top, since no agent gets it until somebody looks.
///
/// The prompt is the chat's own `PromptBar`, not a copy of it — the runtime picker, the
/// options, the folders and servers, attachments, dictation, the lot — in the mode it is
/// in for a new chat, with the folder already set to this folder.
struct FolderAgentsView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.appearsActive) private var appearsActive
    /// Behind, its folder's summary at most once every 3 s (#8946).
    @Environment(\.sessionPace) private var pace
    @Environment(WindowRequests.self) private var requests
    /// The folder of the window this is in, when that is a folder's own (#1089): its
    /// folder, whatever the main window has selected.
    @Environment(\.windowFolder) private var windowFolder
    @Binding var selection: UUID?

    private var folder: URL? { windowFolder?.folder ?? model.selectedFolder }
    private var summary: DaemonAPI.FolderSummary? {
        guard let windowFolder else { return model.selectedFolderSummary }
        // Its own folder, observed alone: not every folder's change (#8883).
        return model.observedFolder(windowFolder, pace: pace).flatMap { $0.folder.isArchived ? nil : $0 }
    }

    var body: some View {
        Group {
            if let summary {
                page(summary)
            } else {
                // The selected folder is gone. There is nowhere to start a session.
                EmptyState.noFolder
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .navigationTitle("")
            }
        }
    }

    private func page(_ summary: DaemonAPI.FolderSummary) -> some View {
        NewSessionForm(summary: summary, move: windowFolder == nil ? { model.showFolder($0) } : nil) {
            EmptyView()
        }
        .pageTitle(summary.name)
        .onAppear { adopt(folder) }
        .onChange(of: summary.key) { _, key in
            adopt(key.folder, again: true)
        }
        // One draft for every window: it follows the one in front (#1089), and the
        // form of the one at the back is parked (#8888).
        .onChange(of: appearsActive) { _, active in
            if active { adopt(folder, again: true) }
        }
        .task(id: folder) {
            if let folder { await model.refreshPlugins(in: folder) }
        }
    }

    /// Point the prompt at this folder, so what you type starts an agent here. A switch
    /// back to this window takes back its parked form, with no call to the host (#8888).
    private func adopt(_ folder: URL?, again: Bool = false) {
        model.adoptDraft(folder: folder, window: windowFolder, again: again)
    }
}

/// The Mac New Session form, in the project pane or the background window.
struct NewSessionForm<Notice: View>: View {
    let summary: DaemonAPI.FolderSummary
    let move: ((FolderKey) -> Void)?
    @ViewBuilder let notice: () -> Notice

    @State private var promptFocused = false
    @State private var typed = 0
    @State private var pointer: CGPoint?

    var body: some View {
        VStack(spacing: 0) {
            OfflineStrip(host: summary.host)
            FolderGuardedChanges(folder: summary.key)
            notice()
            Spacer(minLength: Paper.Space.xxl)
            Huddle(promptFocused: promptFocused, pointer: pointer, typed: typed)
                .padding(.bottom, Paper.Space.l)
            NewSessionHeading(summary: summary)
            Spacer(minLength: Paper.Space.xxl)
            KeptStarts(folder: summary.key)
            PromptBar(folderIsFixed: true, newSessionControls: NewSessionControls(summary: summary, move: move), presence: { promptFocused = $0; typed = $1 })
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onContinuousHover(coordinateSpace: .global) { phase in
            if case let .active(location) = phase { pointer = location } else { pointer = nil }
        }
    }
}

/// A part of a page.
struct SectionHeading: View {
    let title: String

    var body: some View {
        Text(title)
            .appText(.reading).fontWeight(.semibold)
            .padding(.top, 22)
            .padding(.bottom, 2)
            .padding(.leading, 2)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityAddTraits(.isHeader)
    }
}
