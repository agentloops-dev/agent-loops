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
    /// Behind, its folder's summary at most once a second (#8946).
    @Environment(\.sessionPace) private var pace
    @Environment(WindowRequests.self) private var requests
    /// The folder of the window this is in, when that is a folder's own (#1089): its
    /// folder, whatever the main window has selected.
    @Environment(\.windowFolder) private var windowFolder
    @Binding var selection: UUID?
    /// What the Blobs over the page look at (#987): the prompt, and the pointer while it
    /// has focus.
    @State private var promptFocused = false
    @State private var typed = 0
    @State private var pointer: CGPoint?

    private var folder: URL? { windowFolder?.folder ?? model.selectedFolder }
    private var summary: DaemonAPI.FolderSummary? {
        guard let windowFolder else { return model.selectedFolderSummary }
        // Its own folder, observed alone: not every folder's change (#8883).
        return model.observedFolder(windowFolder, pace: pace).flatMap { $0.folder.isArchived ? nil : $0 }
    }

    var body: some View {
        Group {
            if summary == nil {
                // No folder: one that was selected has gone (a rebuilt server, 043) or there
                // are none yet. A page with a prompt here would start an agent nowhere.
                EmptyState.noFolder
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .navigationTitle("")
            } else {
                page
            }
        }
    }

    private var page: some View {
        VStack(spacing: 0) {
            // The same strip as over a chat: a prompt here goes to that host too (#83).
            if let summary {
                OfflineStrip(host: summary.host)
            }
            if let summary {
                FolderGuardedChanges(folder: summary.key)
            }
            Spacer(minLength: 24)
            Huddle(promptFocused: promptFocused, pointer: pointer, typed: typed)
                .padding(.bottom, 16)
            if let summary {
                NewSessionHeading(summary: summary, move: windowFolder == nil ? { model.showFolder($0) } : nil)
            }
            Spacer(minLength: 24)
            if let summary {
                KeptStarts(folder: summary.key)
            }
            // Its own margins, the same as in a chat. The folder is this folder's and
            // not the bar's to change.
            PromptBar(folderIsFixed: true, presence: { promptFocused = $0; typed = $1 })
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onContinuousHover(coordinateSpace: .global) { phase in
            if case let .active(location) = phase { pointer = location } else { pointer = nil }
        }
        .pageTitle(summary?.name ?? "Folder")
        .onAppear { adopt(folder) }
        .onChange(of: folder) { _, folder in
            adopt(folder)
        }
        // One draft for every window: it follows the one in front (#1089).
        .onChange(of: appearsActive) { _, active in
            if active { adopt(folder, again: true) }
        }
        .task(id: folder) {
            if let folder { await model.refreshPlugins(in: folder) }
        }
    }

    /// Point the prompt at this folder, so what you type starts an agent here.
    private func adopt(_ folder: URL?, again: Bool = false) {
        let window = model.composingWindow
        let host = model.draftHost
        if model.draftCwd != folder { model.draftMachineOS = nil }
        model.composingWindow = windowFolder
        // The draft is this window's again, not New Session in Background's (#5798).
        model.composingInBackground = false
        guard let folder, model.draftCwd != folder || (again && window != windowFolder) else { return }
        if model.draftCwd == folder, host != model.draftHost { model.reloadDraftFolderChoices() }
        model.draftCwd = folder
        Task { await model.loadDraftOptions() }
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
