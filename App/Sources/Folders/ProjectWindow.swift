import AgentsKitCore
import AppKit
import SwiftUI

/// The scene of a project's main window (#8729, epic #8728): one per project, behind the
/// `project-windows` flag.
enum ProjectWindowScene {
    /// The scene id (`AgentsApp`). Renaming it renames the saved windows.
    static let id = "project"
}

/// One project in its main window (#8729): the sidebar lists every folder of the project,
/// on every machine, and what it picks shows beside it, as a folder's own window does
/// (#1089). The title is the project; the subtitle is "section · page". Opening a project
/// that has a window brings that window to the front: the scene keeps one window per key.
/// Each window keeps its own pick, inspector, shell and sheets in its `FolderWindowState`.
struct ProjectWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.appearsActive) private var appearsActive
    /// The project, as the window was opened with it and is restored with it.
    let key: ProjectWindowKey?
    @State private var window: FolderWindowState?
    /// The picked session's own page of its transcript, as a folder's window has.
    @State private var chat: PoppedChat?

    /// The project's folders, the one on this Mac first, in the sidebar's order.
    private var group: SidebarProjects.Group? {
        guard let key else { return nil }
        return key.group(in: SidebarProjects.groups(SidebarOrder.folders(model.liveFolders, servers: model.hosts.servers)))
    }

    var body: some View {
        let group = group
        Group {
            if let window, let group {
                FolderWindowColumns(window: window, summary: group.main, others: group.others, chat: chat)
                    .environment(\.windowTitleIsFixed, true)
            } else if key == nil || model.hasLoadedFolders {
                ContentUnavailableView("This project is not open", icon: "folder.badge.questionmark",
                                       description: Text("Its folders have been archived or removed. Close this window."))
            } else {
                ProgressView()
                    .controlSize(.small)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .paperGround()
        // Its content cannot make it taller than the screen (#5739).
        .windowFloor(width: 640, height: 420)
        .navigationTitle(AppCheckout.windowTitle(group.map(title)))
        .navigationSubtitle(group == nil ? "" : subtitle)
        .focusedSceneValue(\.folderWindow, window)
        .tint(Paper.accent)
        // The project's name, from the control plane, when the sidebar has not read it.
        .task(id: group?.main.project) {
            guard let id = group?.main.project, model.projectNames.name(of: id) == nil else { return }
            await model.projectNames.load([id], from: model.controlRequests)
        }
        // Its state once its folders are known: a restored window draws before they load.
        .task(id: TaskKey(project: key, main: group?.main.key)) {
            guard let key, let main = group?.main.key, window?.project != key else { return }
            if let window { model.closeFolderWindowState(window) }
            window = model.openProjectWindowState(key, main: main)
            model.keepWindowOpeners(openWindow)
        }
        .followsPick(window: $window, chat: $chat)
        // Where a machine's or an account's notification opens (#8735): the window last
        // opened or brought to the front.
        .onAppear { if let key { model.lastProjectWindow = key } }
        .onChange(of: appearsActive) {
            if appearsActive, let key { model.lastProjectWindow = key }
        }
        // A budget's Ask for More, when its notification opened this window (#8735).
        .modifier(BudgetAskPresentation(window: key?.stored ?? "") { [model] ask in
            try await PolicyLayersWords.askForMore(on: model.controlRequests, ask)
        })
    }

    private struct TaskKey: Equatable {
        let project: ProjectWindowKey?
        let main: FolderKey?
    }

    /// The project's name; with none known, the group's label, as the sidebar says it.
    private func title(_ group: SidebarProjects.Group) -> String {
        model.projectNames.name(of: group.main.project)
            ?? SidebarProjects.label(group, projectName: nil) { model.hosts.label($0) }
    }

    /// "section · page": where the window is, from what it has picked.
    private var subtitle: String {
        let pick = window?.pick
        return ProjectWindowTitle.subtitle(section: ProjectWindowTitle.section(of: pick),
                                           page: ProjectWindowTitle.fixedPage(of: pick) ?? page(of: pick))
    }

    /// The name of a page that the model names: a session's title, a workflow's name, a
    /// pinned page's title.
    private func page(of pick: SidebarItem?) -> String? {
        switch pick {
        case .session(let id):
            return model.work.agent(id)?.title
        case .workflow(let id, let key):
            return model.work.workflows(in: key.folder).first { $0.workflow.id == id }?.workflow.name
        case .pin(let path, let key):
            return model.work.pinOrView(path, in: key.folder)?.title
        case .machine(let host):
            return model.hosts.label(host)
        default:
            return nil
        }
    }
}
