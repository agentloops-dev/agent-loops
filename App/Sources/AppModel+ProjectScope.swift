import AgentsKitCore
import Foundation
import os

/// Each project window asks for and watches only its project (#8960, epic #8952).
///
/// A call that names a folder or a session carries that folder's `project` (`ProjectScope`),
/// so a host with `project.scope/1` checks it. This Mac's connection to each host names the
/// projects of its open windows in `presence/report.projects`, so a host sends it nothing
/// about the others: a busy project with no window open costs this app no frames and no
/// redraws. The windows still pick their project's rows from the one model they share.
extension AppModel {
    /// How each host's client finds the project of a call: the folder's or the session's.
    nonisolated var projectOfCall: ProjectOfCall {
        { [weak self] host, params in await self?.project(ofCall: params, on: host ?? .mac) }
    }

    /// The project of a call that names `params`, on `host`. Nil when it names no folder or
    /// session known here.
    func project(ofCall params: [String: JSONValue], on host: MachineRef) -> String? {
        ProjectScope.project(of: params, on: host,
                             agentFolder: { [work] id in
                                 work.agent(id).map { FolderKey(host: $0.host, folder: $0.folderPath) }
                             },
                             folderProject: { [liveFolders] key in
                                 let path = key.folder.path
                                 return liveFolders.first { $0.host == key.host && $0.key.folder.path == path }?.project
                             })
    }

    /// The projects this app's windows show: each project window's, each folder window's
    /// folder's and each session window's session's. Nil with none: the Mac then hears every
    /// project, as before, so a closed project's banners still come.
    var watchedProjects: [String]? {
        var projects: [String?] = projectWindows.keys.map { key -> String? in
            guard case .project(let id) = key else { return nil }
            return id
        }
        if !folderWindows.isEmpty || !popouts.isEmpty {
            let folders = liveFolders
            func project(of key: FolderKey) -> String? {
                folders.first { $0.key == key }?.project
            }
            projects += folderWindows.keys.map(project(of:))
            projects += popouts.keys.compactMap { work.agent($0) }
                .map { project(of: FolderKey(host: $0.host, folder: $0.folderPath)) }
        }
        return ProjectScope.watched(projects)
    }

    /// Whether a folder's sessions count on the Dock's face (Alex, 2026-12-08): with windows
    /// open, only their projects', since a host no longer tells this Mac of the others.
    func countsOnDock(_ folder: DaemonAPI.FolderSummary, watched: Set<String>?) -> Bool {
        guard let watched else { return true }
        guard let project = folder.project, !project.isEmpty else { return true }
        return watched.contains(project)
    }

    /// Says the open windows' projects to every host whenever they change, and catches up
    /// on a project a window opened while it was not heard. Once, from the start.
    func keepWatchedProjects() {
        guard !watchedProjectsKept else { return }
        watchedProjectsKept = true
        noteWatchedProjects()
    }

    private func noteWatchedProjects() {
        let now = withObservationTracking {
            watchedProjects
        } onChange: { [weak self] in
            Task { @MainActor in self?.noteWatchedProjects() }
        }
        let before = watchedNow
        guard now != before else { return }
        watchedNow = now
        Self.scopeLog.info("watching \(now?.joined(separator: ",") ?? "every project", privacy: .public)")
        let said = presence?.projects(now)
        guard ProjectScope.missed(before: before, now: now) else { return }
        // What it did not hear while it watched other projects: the hosts' changes since the
        // last catch-up, which a host keeps for every project. Read once the hosts have heard
        // the new projects, so a change between the two is not lost.
        catchingUpWatched?.cancel()
        catchingUpWatched = Task { [weak self] in
            await said?.value
            guard !Task.isCancelled else { return }
            await self?.catchUpWatched()
        }
    }

    /// Every host's sessions, folders and cards read again, for a project whose
    /// notifications did not come.
    private func catchUpWatched() async {
        if hasMacHost {
            await refreshAgents()
            await refreshFolders()
            await refreshPermissions()
            await refreshElicitations()
        }
        await refreshServersWork()
    }

    nonisolated static let scopeLog = Logger(subsystem: "com.alexecollins.Agents", category: "project-scope")
}
