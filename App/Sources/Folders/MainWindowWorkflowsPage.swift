import AgentsKitCore
import SwiftUI

/// Workflows in the new main window (#10015, epic #10005): every project's workflows on the list
/// page pattern, under the toolbar's project filter. A row opens the workflow's page, with Back;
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

    var body: some View {
        Group {
            if let opened {
                WorkflowPage(workflowID: opened.workflowID)
                    .paperGround()
                    .environment(\.windowFolder, opened.folder)
                    .environment(\.windowOpen, WindowOpener(owner: owner, open: open))
                    .toolbar {
                        ToolbarItem(placement: .navigation) {
                            Button("Back to Workflows", toolbarIcon: "chevron.left") { self.opened = nil }
                                .paperToolbarButton()
                                .help("Back to Workflows")
                        }
                        .paperToolbarBackground()
                    }
            } else {
                list
            }
        }
        // Edit File… on a workflow's page, and + New Workflow…: Project Settings of its folder.
        .settingsSheets(requests, folder: opened?.folder ?? addFolder)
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
        let workflows = MainWindowWorkflows.rows(projects, yours: yours, filter: filter)
        let rows = workflows.map {
            PaperListPageRow(id: $0.id, name: $0.name, kind: $0.kind, state: $0.state, projects: $0.project.map { [$0] } ?? [])
        }
        let byID = Dictionary(workflows.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let filterName = filter.flatMap { model.projectWindowName($0) }
        return PaperListPage(
            title: LocalizedStringKey(MainWindowWorkflows.title), findPrompt: "Find workflows",
            addTitle: LocalizedStringKey(MainWindowWorkflows.newWorkflow),
            addHelp: addFolder != nil ? nil
                : LocalizedStringKey(filter == nil ? MainWindowWorkflows.pickProjectToAdd : MainWindowWorkflows.addOnItsMac),
            emptyMessage: filterName.map { LocalizedStringKey("No workflows in \($0).") } ?? "No workflows.",
            noMatchesMessage: filterName.map { LocalizedStringKey("No workflows match in \($0).") } ?? "No workflows match.",
            rows: rows, find: $find,
            open: { id in
                if let row = byID[id] { opened = Opened(folder: row.folder, workflowID: row.workflowID) }
            },
            add: addFolder.map { _ in { requests.projectSettings = .workflows } })
    }
}
