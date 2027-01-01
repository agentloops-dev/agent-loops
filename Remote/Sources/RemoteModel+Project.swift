import AgentsKitCore
import Foundation

/// One project at a time (#8961, epic #8952): the Remote shows the project its picker names,
/// as a Mac window shows its own (#8728), and sends that project's ID on every project page's
/// call. The one sidebar and `presence/report` are every project's (#10770).
/// An iPad scene opened for a project has a model of its own (#9521, `RemoteScenes`), so the
/// project on a call is the scene's, and a pick in one scene does not change another.
extension RemoteModel {
    static let pickedProjectKey = "remote.pickedProject"

    /// The sidebar's groups, one per project, in its order: the picker's choices. The catch-up
    /// is every project's (#10770), so these are every project's folders.
    var projectGroups: [SidebarProjects.Group] {
        SidebarProjects.groups(SidebarOrder.folders(folders, servers: hostSections.map(\.id).filter { $0 != .mac }))
    }

    /// The project drawn, as the Mac's filter names it (#10223): the one picked while it has a folder,
    /// else the first by name; no All projects (#10258). The newest session's project is not asked: that builds the whole
    /// session list on each read (#10267).
    var shownProject: ProjectWindowKey? {
        let groups = projectGroups
        return AllProjectsFilter.active(pickedProject, in: groups) { projectName(of: $0) }
    }

    /// Widgets and Live Activities use the same project as the current scene. Nil only with no
    /// project at all (#10258): the filter always names one.
    var featuredProject: ProjectWindowKey? { shownProject }

    func syncLiveActivityProject() {
        // On launch, wait for the folder list before deciding what the scene shows.
        guard featuredProject != nil || sessionsSnapshot == .ready else { return }
        liveActivities.useProject(featuredProject)
    }

    /// The folder whose Project Settings… the title menu opens: the project in view's main one.
    var shownProjectFolder: FolderKey? { shownProject?.group(in: projectGroups)?.main.key }

    /// The project in view's name, for its title menu.
    var shownProjectName: String? {
        guard let group = shownProject?.group(in: projectGroups) else { return nil }
        return projectName(of: group)
    }

    /// A project's name as the picker says it: the control plane's, else its folder's label.
    func projectName(of group: SidebarProjects.Group) -> String {
        ProjectPick.wireProject(ProjectWindowKey(group.main)).flatMap { projectNames.name(of: $0) }
            ?? SidebarProjects.label(group, projectName: nil) { hostLabel($0) }
    }

    /// Tab and rail counts use the same records as their lists, with no additional reads.
    func projectBadges() -> [SectionRail.Section: SectionRail.Badge] {
        SectionRail.projectBadges(work: work, folders: shownFolders.map(\.key), machines: machines,
                                  smartRows: SidebarSmartRow.all,
                                  machinesAvailable: machineRowsLive && !machinesReadFailed)
    }

    func pickProject(_ key: ProjectWindowKey) {
        guard pickedProject != key else { return }
        pickedProject = key
        // A scene's own project (#9521) is the scene's: the last pick kept is the device's model's.
        guard ownsDevice else { return }
        // store-bounds: not a store: one fixed key, the last pick
        WindowDefaults.store.set(key.stored, forKey: Self.pickedProjectKey)
    }

    /// The project of a call that names a folder or session (#8960): that folder's, so an
    /// answer to another project's banner goes in its own project.
    nonisolated var projectOfCall: ProjectOfCall {
        { [weak self] host, params in await self?.project(ofCall: params, on: host ?? .mac) }
    }

    func project(ofCall params: [String: JSONValue], on host: MachineRef) -> String? {
        ProjectScope.project(of: params, on: host,
                             agentFolder: { [work] id in
                                 work.agent(id).map { FolderKey(host: $0.host, folder: $0.folderPath) }
                             },
                             folderProject: { [folders] key in
                                 let path = key.folder.path
                                 return folders.first { $0.host == key.host && $0.key.folder.path == path }?.project
                             })
    }

    /// The shown project changed: each client sends its ID on a project page's calls from now on.
    /// The sidebar's reads are every project's (`ProjectPick.everyProject`, #10770), and
    /// `presence/report` hears every project, so nothing is read again.
    func projectChanged() async {
        syncLiveActivityProject()
        let project = ProjectPick.wireProject(shownProject)
        defer {
            if !Task.isCancelled { publishProjectAttention() }
        }
        if featuredProject == nil { publishProjectAttention() }
        guard project != sentProject else { return }
        sentProject = project
        await client.setProject(project, projectOf: projectOfCall)
        for other in otherHosts.values { await other.setProject(project, projectOf: projectOfCall) }
        await controlPlane?.setProject(project)
    }
}
