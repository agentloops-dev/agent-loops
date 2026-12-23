import AgentsKitCore
import SwiftUI

/// Work of one project (#8762, #10012): Issues, Pull requests and Releases of the project only,
/// never of every project (Alex, 2026-12-09). Each project has lists of its own, so two windows of
/// one project share them and two projects never share a filter or a row.
extension AppModel {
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

    /// A project's Work lists (#8762, #10012): the new main window's project filter shares them with
    /// the project's window.
    func workLists(for project: WorkList.Project) -> WorkLists {
        if let lists = projectWorkLists[project.id] { return lists }
        let lists = WorkLists(project: project, sharing: workLists)
        projectWorkLists[project.id] = lists
        return lists
    }

    /// A project's Messages, made once a project and kept while the app runs (#8766, #10011).
    func messagesList(for project: WorkList.Project) -> MessagesListState {
        if let list = projectMessagesLists[project.id] { return list }
        let list = MessagesListState(project: project)
        projectMessagesLists[project.id] = list
        return list
    }
}
