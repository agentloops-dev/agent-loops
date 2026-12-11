import AgentsKitCore
import SwiftUI

/// Work in a project's window (#8762, epic #8761): Issues, Pull requests and Releases of this
/// window's project only, never of every project (Alex, 2026-12-09). The window has lists of its
/// own, fixed to its project. The window also keeps its Work place and history.
@MainActor
final class ProjectWorkModel: WorkModelForwarding {
    private let base: AppModel
    private let window: FolderWindowState
    let workLists: WorkLists

    init(base: AppModel, window: FolderWindowState, lists: WorkLists) {
        self.base = base
        self.window = window
        workLists = lists
    }

    var workHistory: LineageHistory<WorkPlace> {
        get { window.workHistory }
        set { window.workHistory = newValue }
    }

    func showWork(_ place: WorkPlace) { window.showWork(place) }

    var workBase: any WorkModel { base }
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
        // The id New Session and the daemon know the project by (#8765): Goals and Lanes send it in their reads.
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
