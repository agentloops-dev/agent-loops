import AgentsKitCore
import SwiftUI

/// A project's Connectors page, with its set-up first (#1336), or the person's own Connectors page, with
/// their connections first. Then every MCP server in one `mcp.json` and how each is doing
/// (#753): in Settings ▸ You (#3998), the person's own `~/.agents/mcp.json` (#589); under a project, its
/// repository's `.agents/mcp.json`, read in one of its folders (#3407).
///
/// A hosted server (#488) says what its one copy is doing; any other, what the host found
/// when it last checked it, and Check Now checks them again. Add Connector… opens the
/// catalogue, and a row's Remove… takes it out (#2154); Settings is where servers are edited.
struct MCPServersView: View {
    @Environment(AppModel.self) private var model
    /// The window's requests, for a project's Project Settings; the Settings window may have none.
    @Environment(WindowRequests.self) private var requests: WindowRequests?
    @Environment(\.openSettings) private var openSettings
    /// Nil for the person's own servers, on this Mac.
    var folder: FolderKey?
    @State private var checking = false
    @State private var reading = true
    @State private var readProblem: String?
    /// The catalogue, open with what it searches for: Notion from the Docs slot (#3248), or
    /// nothing, and on which marketplace (#3314). An item, so the sheet gets the search it was
    /// opened with.
    @State private var adding: CatalogueSearch?

    struct CatalogueSearch: Identifiable {
        var words: String
        var marketplace: String?
        var id: String { "\(marketplace ?? "")|\(words)" }
    }
    /// The connector Remove… asks about (#2154).
    @State private var removing: DaemonAPI.MCPServerHealth?
    /// Why the last Remove… did not take it out.
    @State private var removeProblem: String?

    private var host: MachineRef { folder?.host ?? .mac }
    private var snapshot: DaemonAPI.MCPHealthSnapshot? { model.work.mcpHealthSnapshot(host) }

    private var servers: [DaemonAPI.MCPServerHealth] {
        guard let folder else { return snapshot?.personal ?? [] }
        return model.work.mcpServers(in: folder)
    }

    private var problem: String? { readProblem ?? snapshot?.problem(in: folder?.folder.path) }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                // The set-up (#1336): a folder's slots, or the person's connections; on a host
                // too old to have them (#1748), the line that says so in their place (#1866).
                if let folder {
                    if model.host(host, has: Capability.connectorsSetup1) {
                        ConnectorSetupView(folder: folder, folderName: folderName ?? folder.folder.lastPathComponent,
                                           addConnector: { adding = CatalogueSearch(words: $0, marketplace: $1) })
                    } else {
                        Text(UpdateWords.hostNeedsUpdate).foregroundStyle(.secondary)
                    }
                } else if model.host(host, has: Capability.connections1) {
                    YourConnectionsView()
                } else {
                    Text(UpdateWords.hostNeedsUpdate).foregroundStyle(.secondary)
                }
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(folder == nil ? "Your connectors" : "Project connectors")
                        .appText(.fine).fontWeight(.semibold).foregroundStyle(.secondary)
                        .textCase(.uppercase)
                        .accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 16)
                    // The oldest check, in place of a time on each row (#5145).
                    if let read = MCPHealthWords.readAt(servers) { LastUpdateText(read: read) }
                    // The catalogue writes this Mac's files (#1336 keeps that): a server's
                    // folder gets its connectors from Settings on the Mac it is on.
                    if host == .mac {
                        Button("Add Connector\u{2026}") { adding = CatalogueSearch(words: "") }.buttonStyle(.paper)
                    }
                    Button("Refresh") {
                        checking = true
                        Task {
                            await model.checkMCPHealth(folder: folder)
                            checking = false
                        }
                    }
                    .buttonStyle(.paper)
                    .disabled(checking || !servers.contains { !$0.hosted })
                    .help("Check every connector that is not hosted again now")
                }
                .appText(.fine)
                .padding(.top, 6)
                if let problem {
                    PaneBanner(tone: .failure, "Could not read connectors.", detail: problem) {
                        Button("Retry") { Task { await load() } }
                            .disabled(reading)
                    }
                }
                if let removeProblem {
                    PaneBanner(tone: .failure, removeProblem)
                }
                if reading, snapshot == nil, problem == nil {
                    WorkPlaceholderRows()
                } else if servers.isEmpty, problem == nil {
                    Text(folder == nil ? MCPHealthWords.personalEmpty : MCPHealthWords.folderEmpty)
                        .appText(.supporting).foregroundStyle(.secondary)
                        .padding(.horizontal, 14).padding(.vertical, 12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(servers.enumerated()), id: \.element.id) { index, server in
                            if index > 0 { Divider().padding(.leading, 32) }
                            MCPHealthRow(server: server, inFolder: folder != nil, act: { act($0) })
                                .padding(.horizontal, 14)
                                .padding(.vertical, 10)
                                // Every connector (#2154), one written by hand in mcp.json too,
                                // a server folder's on its own host (#2199).
                                .contextMenu {
                                    Button("Remove\u{2026}", role: .destructive) { removing = server }
                                        // Its mcp.json is on that machine (#2266).
                                        .disabled(model.hostUnreachable(host))
                                }
                        }
                    }
                    .padding(.vertical, 4)
                    .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                }
                Text(folder == nil ? MCPHealthWords.personalIntro : MCPHealthWords.folderIntro)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                // Settings ▸ You ▸ Connectors (#8752): these are yours, in every project; a
                // project's own stay in its window.
                if folder == nil {
                    Text(MCPHealthWords.yoursEverywhere)
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(.horizontal, 32).padding(.vertical, 24)
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .pageTitle(folderName.map { "\($0) \u{2014} Connectors" } ?? "Connectors")
        .task(id: host) { await load() }
        // The Connectors section's + (#9329): the catalogue, as Add Connector… opens it.
        .onChange(of: requests?.wantsAddConnector, initial: true) { _, wants in
            guard wants == true, folder != nil else { return }
            requests?.wantsAddConnector = false
            if host == .mac { adding = CatalogueSearch(words: "") }
        }
        .heldAlert(removing.map { "Remove \($0.name)?" } ?? "",
                   isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                   presenting: removing) { server in
            Button("Remove", role: .destructive) { Task { await remove(server) } }
            Button("Cancel", role: .cancel) {}
        } message: { server in
            Text(MCPHealthWords.removes(server.name, inFolder: folder != nil,
                                        on: host == .mac ? nil : model.hosts.label(host))
                 + (folder != nil ? " " + MCPHealthWords.removesCommitted : ""))
        }
        .sheet(item: $adding) { search in
            AddMCPSheet(destination: folder.map { .folder(folder: $0.folder.path) } ?? .personal,
                        query: search.words, marketplace: search.marketplace,
                        onAdded: { Task { await load() } })
        }
    }

    /// The project's name when the sidebar groups several folders under it (#3278, #3407),
    /// else the folder's, as before.
    private var folderName: String? {
        folder.flatMap { model.work.folder($0) }.map { model.projectNames.name(of: $0.project) ?? $0.name }
    }

    /// Its secrets stay: Settings' Remove… is where one is forgotten too.
    private func load() async {
        reading = true
        defer { if !Task.isCancelled { reading = false } }
        await model.refreshHostedMCP()
        let problem = await model.refreshMCPHealth(host)
        if !Task.isCancelled { readProblem = problem }
    }

    /// A row's one action (#9290): Try Again checks this page's connectors again; the others open where the
    /// connectors are edited, Project Settings for a project's and Settings for the person's own.
    private func act(_ action: MCPHealthWords.Action) {
        if action == .tryAgain {
            checking = true
            Task {
                await model.checkMCPHealth(folder: folder)
                checking = false
            }
        } else if folder != nil {
            requests?.projectSettings = .mcp
        } else {
            model.settingsPaneAsked = .agentConfiguration
            openSettings()
        }
    }

    private func remove(_ server: DaemonAPI.MCPServerHealth) async {
        let destination: DaemonAPI.SkillDestination = folder.map { .folder(folder: $0.folder.path) } ?? .personal
        removeProblem = await model.mcpRemove(server.name, at: destination, forgetSecret: nil, on: host)
            .map { MCPCatalogWords.notRemoved(server.name, $0) }
        await model.refreshMCPHealth(host)
    }
}

/// Settings ▸ You ▸ Connectors' warning (#3998): a connector of the person's own that does not
/// answer, or a connection that ended (#587, #589, #3407), in words; nil when all is well. The
/// rail shows it as its warning sign, as the web's Settings list marks its row.
extension AppModel {
    var connectorsWarning: String? {
        let tally = MCPHealthWords.tally(work.mcpHealthSnapshot()?.personal ?? [])
        let ended = endedConnections.on(.mac)
        guard tally?.failing == true || !ended.isEmpty else { return nil }
        return [tally?.failing == true ? tally?.words : nil, ConnectorSetupWords.endedLine(ended)]
            .compactMap { $0 }.joined(separator: ". ")
    }
}
