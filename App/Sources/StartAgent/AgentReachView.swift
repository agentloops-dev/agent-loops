import AgentsKitCore
import SwiftUI

/// Everywhere an agent may work, and what else it can reach.
///
/// Work that spans two repositories is the ordinary case rather than the odd one, and
/// an MCP server is how an agent reaches something that is not a file at all.
struct AgentReachView: View {
    @Environment(\.dismiss) private var dismiss
    let cwd: URL?
    @Binding var folders: [URL]
    @Binding var servers: [MCPServer]

    /// The project's other folders on the session's machine, offered first by Add Folder… (#8757).
    var projectFolders: [URL] = []
    /// The session's machine, beside each folder: "This Mac", "build-01".
    var machine = ""
    /// The approved sheet (#8757, the #8589 wireframes, section 9), with `settings-sharpened` on.
    var sharpened = false

    @State private var serverName = ""
    @State private var serverCommand = ""

    var body: some View {
        if sharpened {
            approved
        } else {
            classic
        }
    }

    // MARK: The approved sheet (#8757)

    /// A regular sheet of 520: the folders it reaches on one card, Add Folder… with the
    /// project's other folders first, then its connectors with the line that adds one.
    private var approved: some View {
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
            Button("Done") { dismiss() }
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

    // MARK: Before the approved design

    private var classic: some View {
        PaperSheet(title: "Folders and connectors") {
            VStack(alignment: .leading, spacing: 6) {
                Text("Folders").appText(.reading).fontWeight(.semibold)
                if let cwd {
                    Label(cwd.lastPathComponent, icon: "folder")
                        .appText(.reading)
                        .foregroundStyle(.secondary)
                        .help(cwd.path(percentEncoded: false))
                }
                ForEach(folders, id: \.self) { folder in
                    HStack {
                        Label(folder.lastPathComponent, icon: "folder")
                            .appText(.reading)
                            .help(folder.path(percentEncoded: false))
                        Spacer()
                        Button {
                            folders.removeAll { $0 == folder }
                        } label: {
                            Image(icon: "xmark")
                        }
                        .paperIconButton()
                        .foregroundStyle(.secondary)
                        .help("Remove \(folder.lastPathComponent)")
                        .accessibilityLabel("Remove \(folder.lastPathComponent)")
                    }
                }
                Button("Add a folder", action: addFolder)
                    .buttonStyle(.paper)
                    .appText(.fine)
            }

            Divider()

            VStack(alignment: .leading, spacing: 6) {
                Text("Connectors").appText(.reading).fontWeight(.semibold)
                ForEach(servers) { server in
                    HStack {
                        Text(server.name).appText(.reading)
                        Spacer()
                        Button {
                            servers.removeAll { $0.id == server.id }
                        } label: {
                            Image(icon: "xmark")
                        }
                        .paperIconButton()
                        .foregroundStyle(.secondary)
                        .help("Remove \(server.name)")
                        .accessibilityLabel("Remove \(server.name)")
                    }
                }
                HStack(spacing: 8) {
                    TextField("Name", text: $serverName)
                        .textFieldStyle(.roundedBorder)
                        .frame(width: 120)
                    TextField("Command, as you would type it", text: $serverCommand)
                        .textFieldStyle(.roundedBorder)
                    Button("Add", action: addServer)
                        .buttonStyle(.paper)
                        .disabled(serverName.isEmpty || serverCommand.isEmpty)
                }
                Text("A connector that will not start is reported against the agent and does not stop it.")
                    .appText(.fine)
                    .foregroundStyle(.secondary)
            }

        } actions: {
            Button("Cancel", role: .cancel) { dismiss() }
                .keyboardShortcut(.cancelAction)
            Button("Done") { dismiss() }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
        }
        .frame(width: Paper.SheetWidth.regular)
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
