import AgentsKitCore
import SwiftUI

/// Connectors in the new main window (#10014, epic #10005): every project's connectors on the list
/// page pattern, under the toolbar's project filter. A row opens its project's Connectors page;
/// + Add Connector… opens the catalogue for the filtered project.
struct MainWindowConnectorsPage: View {
    @Environment(AppModel.self) private var model
    /// The toolbar's project filter (#10009): nil shows every project's connectors.
    let filter: ProjectWindowKey?
    @Binding var find: String
    /// The Connectors folder whose page is open, from a row.
    @Binding var opened: FolderKey?
    /// The folder the catalogue adds to, while it is open.
    @State private var adding: AddTo?

    private struct AddTo: Identifiable {
        let folder: FolderKey
        var id: String { folder.stored }
    }

    var body: some View {
        if let opened {
            MCPServersView(folder: opened)
                .paperGround()
                .toolbar {
                    ToolbarItem(placement: .navigation) {
                        Button("Back to Connectors", toolbarIcon: "chevron.left") { self.opened = nil }
                            .paperToolbarButton()
                            .help("Back to Connectors")
                    }
                    .paperToolbarBackground()
                }
        } else {
            MainWindowConnectorList(filter: filter, find: $find, open: { opened = $0 }, add: { adding = AddTo(folder: $0) })
                .sheet(item: $adding) { add in
                    AddMCPSheet(destination: .folder(folder: add.folder.folder.path),
                                onAdded: { Task { await model.refreshMCPHealth(add.folder.host) } })
                }
        }
    }
}

private struct MainWindowConnectorList: View {
    @Environment(AppModel.self) private var model
    let filter: ProjectWindowKey?
    @Binding var find: String
    let open: (FolderKey) -> Void
    let add: (FolderKey) -> Void
    @State private var problem: String?
    @State private var retry = 0

    /// Each project's Connectors folder: on this Mac when it has one, as a project window reads it.
    private var folders: [DaemonAPI.FolderSummary] {
        model.allProjectGroups.map { SidebarProjects.connectorsFolder($0) { !model.hostUnreachable($0) } }
    }

    private var projects: [MainWindowConnectors.Project] {
        model.allProjectGroups.map { group in
            let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
            return MainWindowConnectors.Project(
                key: ProjectWindowKey(group.main),
                name: model.projectWindowName(ProjectWindowKey(group.main)) ?? group.main.name,
                folder: folder, servers: model.work.mcpServers(in: folder),
                ended: model.endedConnections.inFolders[folder])
        }
    }

    /// The folder + adds to: the filtered project's, when it is on this Mac (the catalogue writes this
    /// Mac's files, #1336). Nil with All projects.
    private var addFolder: FolderKey? {
        guard let filter, let group = filter.group(in: model.allProjectGroups) else { return nil }
        let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
        return folder.host == .mac ? folder : nil
    }

    var body: some View {
        let filterName = filter.flatMap { model.projectWindowName($0) }
        let connectors = MainWindowConnectors.rows(projects, filter: filter)
        let rows = connectors.map {
            PaperListPageRow(id: $0.id, name: $0.name, kind: $0.kind, state: $0.state, projects: $0.projects)
        }
        let byID = Dictionary(connectors.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        VStack(spacing: 0) {
            if let problem {
                PaneBanner(tone: .failure, "Could not read connectors.", detail: problem) {
                    Button(WorkLook.tryAgain) { retry += 1 }
                }
            }
            PaperListPage(title: LocalizedStringKey(MainWindowConnectors.title), findPrompt: "Find connectors",
                          addTitle: LocalizedStringKey(MainWindowConnectors.addConnector),
                          addHelp: addFolder != nil ? nil
                              : LocalizedStringKey(filter == nil ? MainWindowConnectors.pickProjectToAdd
                                                                 : MainWindowConnectors.addOnItsMac),
                          emptyMessage: filterName.map { LocalizedStringKey("No connectors in \($0).") }
                              ?? "No connectors.",
                          noMatchesMessage: filterName.map { LocalizedStringKey("No connectors match in \($0).") }
                              ?? "No connectors match.",
                          rows: rows, find: $find,
                          open: { id in if let folder = byID[id]?.folders.first { open(folder) } },
                          add: addFolder.map { folder in { add(folder) } })
        }
        .task(id: ReadKey(folders: folders.map(\.key), connected: model.isConnected, retry: retry)) {
            await read()
        }
    }

    private struct ReadKey: Equatable {
        let folders: [FolderKey]
        let connected: Bool
        let retry: Int
    }

    /// Each machine's connectors once, and the connections that ended, as a project window reads them.
    private func read() async {
        await model.refreshHostedMCP()
        var problems: [String] = []
        for host in Set(folders.map(\.host)) where !model.hostUnreachable(host) {
            if let problem = await model.refreshMCPHealth(host) { problems.append(problem) }
        }
        guard !Task.isCancelled else { return }
        problem = problems.first
        await model.refreshEndedConnections(folders: folders)
    }
}
