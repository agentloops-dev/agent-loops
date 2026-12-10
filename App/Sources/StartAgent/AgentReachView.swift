import AgentsKitCore
import SwiftUI

/// Everywhere an agent may work, and what else it can reach.
///
/// Work that spans two repositories is the ordinary case rather than the odd one, and
/// an MCP server is how an agent reaches something that is not a file at all.
struct AgentReachView: View {
    @Environment(\.dismiss) private var dismiss
    let cwd: URL?
    /// The session's folders and connectors, written back only by Done (#9175).
    @Binding var reachedFolders: [URL]
    @Binding var reachedServers: [MCPServer]

    /// The project's other folders on the session's machine, offered first by Add Folder… (#8757).
    var projectFolders: [URL] = []
    /// The session's machine, beside each folder: "This Mac", "build-01".
    var machine = ""
    @State private var serverName = ""
    @State private var serverCommand = ""
    /// The copies the sheet edits: Cancel leaves the session's as they were (#9175).
    @State private var folders: [URL]
    @State private var servers: [MCPServer]

    init(cwd: URL?, folders: Binding<[URL]>, servers: Binding<[MCPServer]>,
         projectFolders: [URL] = [], machine: String = "") {
        self.cwd = cwd
        _reachedFolders = folders
        _reachedServers = servers
        self.projectFolders = projectFolders
        self.machine = machine
        _folders = State(initialValue: folders.wrappedValue)
        _servers = State(initialValue: servers.wrappedValue)
    }

    /// The approved sheet (#8757, the #8589 wireframes, section 9): a regular sheet of 520: the folders it reaches on one card, Add Folder… with the
    /// project's other folders first, then its connectors with the line that adds one.
    var body: some View {
        PaperSheet(title: ReachWords.title) {
            Text(ReachWords.subtitle)
                .appText(.supporting)
                .foregroundStyle(Paper.secondary)

            VStack(alignment: .trailing, spacing: Paper.Space.xs) {
                addFolderMenu
                PaperSettingsSection(ReachWords.folders) {
                    if let cwd {
                        reachRow(cwd, note: ReachWords.whereItRuns, remove: nil)
                    }
                    ForEach(folders, id: \.self) { folder in
                        reachRow(folder, note: machine) { folders.removeAll { $0 == folder } }
                    }
                }
            }

            PaperSettingsSection(ReachWords.connectors, note: ReachWords.connectorNote) {
                ForEach(servers) { server in
                    HStack(spacing: Paper.Space.s) {
                        Text(server.name).appText(.reading)
                        Spacer(minLength: 0)
                        removeButton(server.name) { servers.removeAll { $0.id == server.id } }
                    }
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
                }
                serverLine
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
            }
        } actions: {
            Button("Cancel", role: .cancel) { dismiss() }
                .keyboardShortcut(.cancelAction)
            Button("Done", action: done)
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
        }
        .frame(width: Paper.SheetWidth.regular)
    }

    /// Add Folder…: the project's other folders first, then Other Folder…, the folder panel.
    /// A folder of another project can be reached by path; it does not join this one.
    private var addFolderMenu: some View {
        let offered = ReachWords.offered(project: projectFolders, cwd: cwd, reached: folders)
        return Menu {
            ForEach(offered, id: \.self) { folder in
                Button(folder.lastPathComponent) { folders.append(folder) }
                    .help(folder.path(percentEncoded: false))
            }
            if !offered.isEmpty { Divider() }
            Button(ReachWords.otherFolder, action: addFolder)
        } label: {
            // A link's look: the accent's words, as the wireframe has it.
            Text(ReachWords.addFolder).foregroundStyle(Paper.accent)
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .appText(.supporting)
        .fixedSize()
    }

    /// One folder it reaches: its name, a note (where it runs, or the machine), and Remove.
    private func reachRow(_ folder: URL, note: String, remove: (() -> Void)?) -> some View {
        HStack(spacing: Paper.Space.s) {
            Image(icon: "folder").glyph(size: 14).foregroundStyle(Paper.secondary)
            Text(folder.lastPathComponent).appText(.reading)
            Text(note).appText(.fine).foregroundStyle(Paper.secondary)
            Spacer(minLength: 0)
            if let remove { removeButton(folder.lastPathComponent, action: remove) }
        }
        .help(folder.path(percentEncoded: false))
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
    }

    private func removeButton(_ name: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(icon: "xmark")
        }
        .paperIconButton()
        .foregroundStyle(.secondary)
        .help("Remove \(name)")
        .accessibilityLabel("Remove \(name)")
    }

    /// A connector by hand: its name and the command, as you would type it.
    private var serverLine: some View {
        HStack(spacing: Paper.Space.s) {
            TextField("Name", text: $serverName)
                .textFieldStyle(.roundedBorder)
                .frame(width: 120)
            TextField("Command, as you would type it", text: $serverCommand)
                .textFieldStyle(.roundedBorder)
            Button("Add", action: addServer)
                .buttonStyle(.paper)
                .disabled(serverName.isEmpty || serverCommand.isEmpty)
        }
    }

    private func addFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.prompt = "Add"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        guard url != cwd, !folders.contains(url) else { return }
        folders.append(url)
    }

    /// Done keeps what the sheet shows, and a connector typed but not yet added.
    private func done() {
        if !serverName.isEmpty, !serverCommand.isEmpty { addServer() }
        reachedFolders = folders
        reachedServers = servers
        dismiss()
    }

    private func addServer() {
        let parts = serverCommand.split(separator: " ").map(String.init)
        guard let command = parts.first else { return }
        servers.append(MCPServer(name: serverName,
                                 transport: .stdio(command: command,
                                                   args: Array(parts.dropFirst()),
                                                   env: [:])))
        serverName = ""
        serverCommand = ""
    }
}
