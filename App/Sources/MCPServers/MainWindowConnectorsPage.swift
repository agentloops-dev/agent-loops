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

extension AppModel {
    /// Every project's connectors, or the filtered project's, as the Connectors page reads them.
    func connectorRows(filter: ProjectWindowKey?) -> [MainWindowConnectors.Row] {
        MainWindowConnectors.rows(connectorProjects(), filter: filter)
    }

    /// Every project, with its Connectors folder and its connectors (none when it has none yet).
    func connectorProjects() -> [MainWindowConnectors.Project] {
        allProjectGroups.map { group in
            let folder = SidebarProjects.connectorsFolder(group) { !hostUnreachable($0) }.key
            return MainWindowConnectors.Project(
                key: ProjectWindowKey(group.main),
                name: projectWindowName(ProjectWindowKey(group.main)) ?? group.main.name,
                folder: folder, servers: work.mcpServers(in: folder), ended: endedConnections.inFolders[folder])
        }
    }
}

private struct MainWindowConnectorList: View {
    @Environment(\.mailRefreshes) private var refreshes
    @Environment(AppModel.self) private var model
    let filter: ProjectWindowKey?
    @Binding var find: String
    let open: (FolderKey) -> Void
    let add: (FolderKey) -> Void
    @State private var selection: String?
    @State private var problem: String?
    @State private var retry = 0

    /// Each project's Connectors folder: on this Mac when it has one, as a project window reads it.
    private var folders: [DaemonAPI.FolderSummary] {
        model.allProjectGroups.map { SidebarProjects.connectorsFolder($0) { !model.hostUnreachable($0) } }
    }

    /// The folder + adds to: the filtered project's, when it is on this Mac (the catalogue writes this
    /// Mac's files, #1336). Nil with All projects.
    private var addFolder: FolderKey? {
        guard let filter, let group = filter.group(in: model.allProjectGroups) else { return nil }
        let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
        return folder.host == .mac ? folder : nil
    }

    var body: some View {
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let connectors = model.connectorRows(filter: filter).filter {
            query.isEmpty || [$0.name, $0.kind, $0.projects.joined(separator: " ")].contains { $0.localizedStandardContains(query) }
        }
        let rows = connectors.map { row in
            MailListRow(id: row.id, dot: row.needsYou ? .warning : nil, name: row.name,
                        trailing: row.state, line2: ([row.kind] + row.projects).joined(separator: " \u{00B7} "),
                        preview: row.line)
        }
        let byID = Dictionary(connectors.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        MailListPage(rows: rows, problem: problem.map { "Could not read connectors. \($0)" },
                     isReading: !model.firstListDrawn,
                     emptyTitle: "No connectors",
                     emptyLine: "Connectors give a project's agents their tools. \(MainWindowConnectors.projectPage) opens a project's set-up.",
                     selection: $selection) { id in
            if let row = byID[id] { ConnectorDetail(row: row, open: open) }
        }
        .toolbar {
            ToolbarItem {
                TextField("Find connectors", text: $find).mailFindField()
            }
            .paperToolbarBackground()
            ToolbarItem {
                ProjectPagesButton(pages: MainWindowConnectors.pages(model.connectorProjects(), filter: filter), open: open)
            }
            .paperToolbarBackground()
            ToolbarItem {
                Button { addFolder.map(add) } label: {
                    Label { Text(MainWindowConnectors.addConnector) } icon: { Image(toolbarIcon: "plus") }
                }
                .paperToolbarButton()
                .help(Text(addFolder != nil ? LocalizedStringKey(MainWindowConnectors.addConnector)
                           : LocalizedStringKey(filter == nil ? MainWindowConnectors.pickProjectToAdd
                                                              : MainWindowConnectors.addOnItsMac)))
                .disabled(addFolder == nil)
            }
            .paperToolbarBackground()
        }
        .task(id: ReadKey(folders: folders.map(\.key), connected: model.isConnected, retry: retry, refreshes: refreshes)) {
            await read()
        }
    }

    private struct ReadKey: Equatable {
        let folders: [FolderKey]
        let connected: Bool
        let retry: Int
        let refreshes: Int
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

/// Opens a project's Connectors page (#10552): its set-up slots and Platform connectors, also for a
/// project with no connector yet. One project in the filter: a button; All projects: a menu of them.
private struct ProjectPagesButton: View {
    let pages: [MainWindowConnectors.Page]
    let open: (FolderKey) -> Void

    var body: some View {
        if pages.count == 1, let page = pages.first {
            Button { open(page.folder) } label: { label }
                .paperToolbarButton()
                .help(MainWindowConnectors.projectPageHelp(page.name))
        } else {
            Menu {
                ForEach(pages) { page in
                    Button(page.name) { open(page.folder) }
                }
            } label: { label }
                .paperToolbarButton()
                .help(MainWindowConnectors.projectPageMenuHelp)
                .disabled(pages.isEmpty)
        }
    }

    private var label: some View {
        Label { Text(MainWindowConnectors.projectPage) } icon: { Image(toolbarIcon: "gearshape") }
    }
}

/// One connector in the detail column (#10400): a sign-in banner when it needs one, the projects
/// that use it, and its tools. Sign In… and Edit… open the project's Connectors page, where those are done.
private struct ConnectorDetail: View {
    let row: MainWindowConnectors.Row
    let open: (FolderKey) -> Void

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(row.name).appText(.title)
                    Text(row.kind).foregroundStyle(Paper.secondary)
                    Text(row.state).foregroundStyle(Paper.secondary)
                }
                if row.state == MainWindowConnectors.signInAgain {
                    PaneBanner(tone: .failure, row.line) {
                        Button("Sign In\u{2026}") { edit() }
                    }
                } else if row.needsYou {
                    PaneBanner(tone: .failure, row.line)
                }
                section("Used by") {
                    ForEach(row.projects, id: \.self) { Text($0) }
                }
                Button("Edit\u{2026}") { edit() }
            }
            .padding(Paper.Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func edit() {
        if let folder = row.folders.first { open(folder) }
    }

    private func section<Content: View>(_ title: String, @ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Text(title).appText(.supporting).fontWeight(.semibold).foregroundStyle(Paper.secondary)
            content()
        }
    }
}
