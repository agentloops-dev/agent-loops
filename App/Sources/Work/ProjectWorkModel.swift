import AgentsKitCore
import SwiftUI

/// Work in a project's window (#8762, epic #8761): Issues, Pull requests and Releases of this
/// window's project only, never of every project (Alex, 2026-12-09). The window has lists of its
/// own, fixed to its project, so two project windows never share a filter or a row, and a place
/// of its own (#9314); every other read and write is the app's, as before.
@MainActor
final class ProjectWorkModel: WorkModelForwarding {
    private let base: AppModel
    let workLists: WorkLists
    /// The window: Work's place is its own (#9314), so Back in it goes along its own pages,
    /// and a link followed here leaves another project's Work as it was.
    private let window: FolderWindowState

    init(base: AppModel, lists: WorkLists, window: FolderWindowState) {
        self.base = base
        workLists = lists
        self.window = window
    }

    var workHistory: LineageHistory<WorkPlace> {
        get { window.history.work }
        set { window.setWork(newValue) }
    }

    func showWork(_ place: WorkPlace) { window.showWork(place) }

    /// Another project's item opens in its window, whose Back comes here (#8763, #9314).
    func openOutside(_ place: WorkOutside) -> Bool {
        if case let .projectWindow(key, place) = place { return base.showWork(place, inProjectOf: key, from: window) }
        return base.openOutside(place)
    }

    func forgeProjectItem(_ node: DaemonAPI.LineageNode, cursor: String?) async throws -> DaemonAPI.ForgeItemDetail? {
        let method = node.kind == "pr" ? DaemonAPI.Method.forgePull : DaemonAPI.Method.forgeIssue
        let request = DaemonAPI.ForgeItemRequest(node: node, cursor: cursor)
        return try await base.controlRequests?.projectForge(method, request,
            project: ProjectPick.wireProject(window.project), returning: DaemonAPI.ForgeItemDetail.self)
    }

    func forge<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable, returning: R.Type,
                                        on host: MachineRef) async throws -> R {
        if let result = try await base.controlRequests?.projectForge(method, params,
                project: ProjectPick.wireProject(window.project), returning: R.self) {
            return result
        }
        return try await base.forge(method, params, returning: R.self, on: host)
    }

    func controlAll<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable,
                                             returning: R.Type) async throws -> R? {
        if ["forge/projectList", DaemonAPI.Method.forgeDiff, DaemonAPI.Method.forgeReady,
            DaemonAPI.Method.forgeCancelAutoMerge].contains(method) {
            return try await base.controlRequests?.projectForge(method, params,
                project: ProjectPick.wireProject(window.project), returning: R.self)
        }
        return try await base.controlAll(method, params, returning: R.self)
    }

    var workBase: any WorkModel { base }
    var isProjectWindow: Bool { true }
}

/// The project window whose Work link opened another project's item (#9314): "Back to <name>".
struct ProjectWorkOrigin {
    let window: ProjectWindowKey
    let name: String
}

extension AppModel {
    /// The Work project of a window of its own (#8762): its project's folders on every machine, or
    /// a folder's own window's folder, keyed as Work matches a forge item's folder.
    func workProject(of window: FolderWindowState) -> WorkList.Project {
        if let project = window.project { return workProject(of: project) }
        return workProject(id: "folder:\(window.key.stored)", name: window.key.folder.lastPathComponent, folders: [window.key])
    }

    /// The Work project of a project (#10011): the new main window's project filter reads it as a project window does.
    func workProject(of project: ProjectWindowKey) -> WorkList.Project {
        let name: String = switch project {
        case .project(let id): projectNames.name(of: id) ?? id
        case .folder(let key): key.folder.lastPathComponent
        }
        // The id New Session and the daemon know the project by (#8765): the project window's reads send it.
        let id: String = switch project {
        case .project(let id): id
        case .folder(let key): "folder:\(key.stored)"
        }
        return workProject(id: id, name: name, folders: folders(of: project))
    }

    private func workProject(id: String, name: String, folders keys: [FolderKey]) -> WorkList.Project {
        let mine = thisMacHostID ?? .mac
        return WorkList.Project(id: id, name: name,
                                folders: Set(keys.map {
                                    WorkList.folderKey(host: $0.host == .mac ? mine : $0.host,
                                                       path: $0.folder.path(percentEncoded: false))
                                }))
    }

    /// The lists of a window of its own (#8762): made once a project, and kept while the app runs,
    /// so a window opened again finds its lists as it left them.
    func workLists(for window: FolderWindowState) -> WorkLists {
        workLists(for: workProject(of: window))
    }

    /// A project's Work lists (#8762, #10012): the new main window's project filter shares them with
    /// the project's window.
    func workLists(for project: WorkList.Project) -> WorkLists {
        if let lists = projectWorkLists[project.id] { return lists }
        let lists = WorkLists(project: project, sharing: workLists)
        projectWorkLists[project.id] = lists
        return lists
    }

    /// A project window's Messages (#8766): its folders' messaging connectors only.
    func messagesList(for window: FolderWindowState) -> MessagesListState {
        messagesList(for: workProject(of: window))
    }

    /// A project's Messages, made once a project and kept while the app runs (#8766, #10011).
    func messagesList(for project: WorkList.Project) -> MessagesListState {
        if let list = projectMessagesLists[project.id] { return list }
        let list = MessagesListState(project: project)
        projectMessagesLists[project.id] = list
        return list
    }
}
