import AgentsKitCore
import SwiftUI

/// A session's title being edited (#751), and where: its sidebar row, or a sheet over
/// the window it is open in (#1452, #10623). A session can be open in more than one window at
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
        /// The rename sheet over the chat of the window in front (#826, #10623).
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

/// Session ▸ Rename…'s field in a small sheet over the chat (#10623): the main window's, a
/// project window's and a session's own window's. The toolbar's Rename button, which the
/// field's popover hung from (#751, #1452), is gone; Return keeps the title, Escape cancels.
struct RenameSheet: ViewModifier {
    @Environment(AppModel.self) private var model
    let agent: Agent?

    private var renaming: Renaming? { agent.map { Renaming(id: $0.id, place: .ownWindow) } }

    func body(content: Content) -> some View {
        content.sheet(isPresented: Binding(
            get: { renaming != nil && model.renaming == renaming },
            set: { if !$0, model.renaming == renaming { model.renaming = nil } })) {
            if let agent {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Rename Session").appText(.title)
                    RenameField(agent: agent)
                        .appText(.reading)
                        .padding(6)
                        .background(.quaternary, in: RoundedRectangle(cornerRadius: Paper.Radius.code))
                    Text("Return renames it; an empty title gives the runtime's back. Escape cancels.")
                        .appText(.supporting)
                        .foregroundStyle(.secondary)
                }
                .frame(width: 360)
                .padding(16)
                .paperSheet()
            }
        }
    }
}
