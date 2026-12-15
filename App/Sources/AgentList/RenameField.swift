import AgentsKitCore
import SwiftUI

/// A session's title being edited (#751), and where: its sidebar row, or the toolbar of
/// the window it is open in (#1452). A session can be open in more than one window at
/// once, and only the one the field is for shows it.
struct Renaming: Equatable {
    var id: UUID
    var place: Place = .row(nil)

    enum Place: Equatable {
        /// Its row in a sidebar. A session can have two, a smart group's and its folder's
        /// (#5917): the one asked in, or nil until the first in sight takes it.
        case row(UUID?)
        /// The main window's toolbar, over its chat.
        case mainWindow
        /// A folder's own window's toolbar (#1089).
        case folderWindow(FolderKey)
        /// The session's own window's toolbar (#826).
        case ownWindow
    }
}

/// The title as a field, in place of the text (#751): Return keeps it, Escape or
/// leaving it puts the title back as it was. Emptied, the runtime names the session again.
struct RenameField: View {
    @Environment(AppModel.self) private var model
    let agent: Agent
    @State private var text: String
    @FocusState private var focused: Bool

    init(agent: Agent) {
        self.agent = agent
        _text = State(initialValue: agent.title ?? "")
    }

    var body: some View {
        TextField("Title", text: $text, prompt: Text(agent.titleFromRuntime ?? "Untitled"))
            .textFieldStyle(.plain)
            .focused($focused)
            .onSubmit { keep() }
            .onExitCommand { model.renaming = nil }
            .onChange(of: focused) { _, now in if !now { model.renaming = nil } }
            .onAppear { focused = true }
            .help("Return renames it; an empty title gives the runtime's back. Escape cancels.")
    }

    private func keep() {
        let id = agent.id
        let title = text
        model.renaming = nil
        // Return on the title as it was renames nothing, and leaves the runtime naming it.
        guard Agent.cleanedTitle(title) != agent.title else { return }
        Task { await model.rename(id, to: title) }
    }
}

/// A toolbar's Pin button (#586): the session in Pinned, at the top of the sidebar, or out of it.
/// The main window's and a session's own window's; on when the session is pinned (#8866).
struct PinButton: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    var body: some View {
        let pinned = model.isPinned(agent)
        Button {
            Task { await model.setPinned(agent, !pinned) }
        } label: {
            Label(pinned ? "Unpin" : "Pin", toolbarIcon: pinned ? "pin.slash" : "pin")
        }
        .disabled(agent.state == .archived)
        .help(pinned ? "Take this session out of Pinned in the sidebar"
                     : "Keep this session in Pinned, at the top of the sidebar")
        .paperToolbarButton(isOn: pinned)
    }
}

/// A chat toolbar's Archive or Unarchive button (#9230): a project window's and a session's
/// own window's, the same action and Undo archive as Session ▸ Archive. Archived, the chat
/// stays open, saying so: the window is closed by the person, not from under them.
struct ArchiveButton: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    var body: some View {
        let action = ArchiveToolbarAction(state: agent.state)
        Button {
            Task {
                switch action {
                case .archive: await model.archive(agent.id, andLeave: true)
                case .unarchive: await model.unarchive(agent.id)
                }
            }
        } label: {
            Label(action.title, toolbarIcon: action.icon)
        }
        .help(action.help)
        .paperToolbarButton()
    }
}

/// A toolbar's Rename button, with the title's field in a popover under it (#751): the
/// main window's, a folder's own window's and a session's own window's, each with its
/// own place, so Session ▸ Rename… opens it in the window in front (#1452).
struct RenameButton: View {
    @Environment(AppModel.self) private var model
    let agent: Agent
    let place: Renaming.Place

    private var renaming: Renaming { Renaming(id: agent.id, place: place) }

    var body: some View {
        Button {
            model.renaming = renaming
        } label: {
            Label("Rename", toolbarIcon: "pencil")
        }
        .disabled(agent.state == .archived)
        .help("Give this session a title of your own, which the runtime's no longer replaces")
        .paperToolbarButton()
        .popover(isPresented: Binding(
            get: { model.renaming == renaming },
            set: { if !$0, model.renaming == renaming { model.renaming = nil } }),
                 arrowEdge: .bottom) {
            RenameField(agent: agent)
                .appText(.reading)
                .frame(width: 320)
                .padding(10)
        }
    }
}
