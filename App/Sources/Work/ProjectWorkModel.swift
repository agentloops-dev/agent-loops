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
        let mine = thisMacHostID ?? .mac
        let keys = window.project.map(folders(of:)) ?? [window.key]
        let name: String = switch window.project {
        case .project(let id)?: projectNames.name(of: id) ?? id
        default: window.key.folder.lastPathComponent
        }
        // The id New Session and the daemon know the project by (#8765): the project window's reads send it.
        let id: String = switch window.project {
        case .project(let id)?: id
        case .folder(let key)?: "folder:\(key.stored)"
        case nil: "folder:\(window.key.stored)"
        }
        return WorkList.Project(id: id, name: name,
                                folders: Set(keys.map {
                                    WorkList.folderKey(host: $0.host == .mac ? mine : $0.host,
                                                       path: $0.folder.path(percentEncoded: false))
                                }))
    }

    /// The lists of a window of its own (#8762): made once a project, and kept while the app runs,
    /// so a window opened again finds its lists as it left them.
    func workLists(for window: FolderWindowState) -> WorkLists {
        let project = workProject(of: window)
        if let lists = projectWorkLists[project.id] { return lists }
        let lists = WorkLists(project: project, sharing: workLists)
        projectWorkLists[project.id] = lists
        return lists
    }

    /// A project window's Docs (#8766): its folders' docs only, kept while the app runs, as its Work lists.
    func docsList(for window: FolderWindowState) -> DocsListState {
        let project = workProject(of: window)
        if let list = projectDocsLists[project.id] { return list }
        let list = DocsListState(project: project, app: docsList)
        projectDocsLists[project.id] = list
        return list
    }

    /// A project window's Messages (#8766): its folders' messaging connectors only.
    func messagesList(for window: FolderWindowState) -> MessagesListState {
        let project = workProject(of: window)
        if let list = projectMessagesLists[project.id] { return list }
        let list = MessagesListState(project: project)
        projectMessagesLists[project.id] = list
        return list
    }
}
