import AgentsKitCore
import SwiftUI

/// Workflows in the new main window (#10015, #10401): every project's workflows in the Mail layout,
/// under the toolbar's project filter. A row shows the workflow's page beside the list;
/// + New Workflow… opens Project Settings ▸ Workflows for the filtered project, as a project
/// window's + does.
struct MainWindowWorkflowsPage: View {
    @Environment(AppModel.self) private var model
    @Environment(WindowRequests.self) private var requests
    /// The toolbar's project filter (#10009): nil shows every project's workflows, and yours.
    let filter: ProjectWindowKey?
    @Binding var find: String
    /// The workflow whose page is open, from a row.
    @Binding var opened: Opened?
    /// A session from the workflow's runs, picked in the window's sidebar.
    let openSession: (UUID) -> Void
    /// Who the workflow page's opener belongs to: one for the page's life.
    @State private var owner = Owner()

    /// A workflow's page: its folder and its id.
    struct Opened: Hashable {
        let folder: FolderKey
        let workflowID: Workflow.ID
    }

    private final class Owner {}

    /// Each project's folder to read workflows from: on this Mac when it has one, as Connectors reads it.
    private var projects: [MainWindowWorkflows.Project] {
        model.allProjectGroups.map { group in
            let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
            return MainWindowWorkflows.Project(
                key: ProjectWindowKey(group.main),
                name: model.projectWindowName(ProjectWindowKey(group.main)) ?? group.main.name,
                folder: folder, workflows: model.work.workflows(in: folder.folder))
        }
    }

    /// The folder + adds to: the filtered project's, when it is on this Mac (Project Settings
    /// edits this Mac's files). Nil with All projects.
    private var addFolder: FolderKey? {
        guard let filter, let group = filter.group(in: model.allProjectGroups) else { return nil }
        let folder = SidebarProjects.connectorsFolder(group) { !model.hostUnreachable($0) }.key
        return folder.host == .mac ? folder : nil
    }

    /// The sidebar's sub-entry that is open (#10401): "" is every workflow. The sidebar sets it.
    @SceneStorage("allProjectsWindow.workflowShow") private var show = ""

    var body: some View {
        list
            .toolbar {
                ToolbarItem {
                    TextField("Find workflows", text: $find)
                        .textFieldStyle(.roundedBorder)
                        .frame(width: 132)
                }
                .paperToolbarBackground()
                ToolbarItem {
                    Button { requests.projectSettings = .workflows } label: {
                        Label { Text(MainWindowWorkflows.newWorkflow) } icon: { Image(toolbarIcon: "plus") }
                    }
                    .paperToolbarButton()
                    .help(Text(addHelp))
                    .disabled(addFolder == nil)
                }
                .paperToolbarBackground()
            }
            // Edit File… on a workflow's page, and + New Workflow…: Project Settings of its folder.
            .settingsSheets(requests, folder: opened?.folder ?? addFolder)
    }

    private var addHelp: LocalizedStringKey {
        addFolder != nil ? LocalizedStringKey(MainWindowWorkflows.newWorkflow)
            : LocalizedStringKey(filter == nil ? MainWindowWorkflows.pickProjectToAdd : MainWindowWorkflows.addOnItsMac)
    }

    /// What the workflow's page opens: back to the list, another workflow, or a session.
    private func open(_ item: SidebarItem?) {
        switch item {
        case nil: opened = nil
        case .session(let id)?: openSession(id)
        case .workflow(let id, let folder)?: opened = Opened(folder: folder, workflowID: id)
        default: break
        }
    }

    private var list: some View {
        let projects = self.projects
        let yours = WorkflowsSectionList.user(projects.map(\.folder)) { model.work.workflows(in: $0.folder) }
        let query = find.trimmingCharacters(in: .whitespaces)
        let workflows = MainWindowWorkflows.rows(projects, yours: yours, filter: filter).filter {
            MainWindowWorkflows.matches($0, show)
                && (query.isEmpty || $0.name.localizedCaseInsensitiveContains(query))
        }
        let rows = workflows.map { row in
            MailListRow(id: Opened(folder: row.folder, workflowID: row.workflowID),
                        dot: row.failed ? .failure : nil, name: row.name,
                        trailing: MainWindowWorkflows.trailing(row),
                        line2: [row.kind, row.project ?? "Yours"].joined(separator: " \u{00B7} "),
                        preview: row.result)
        }
        let filterName = filter.flatMap { model.projectWindowName($0) }
        return MailListPage(
            rows: rows, isReading: !model.firstListDrawn,
            emptyTitle: filterName.map { "No workflows in \($0)" } ?? "No workflows",
            emptyLine: show.isEmpty ? "A workflow is a file in a project's folder." : "None match this list.",
            selection: $opened
        ) { opened in
            WorkflowPage(workflowID: opened.workflowID)
                .id(opened)
                .paperGround()
                .environment(\.windowFolder, opened.folder)
                .environment(\.windowOpen, WindowOpener(owner: owner, open: open))
        }
    }
}
