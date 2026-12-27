import AgentsKitCore
import Foundation

/// One project at a time (#8961, epic #8952): the Remote shows the project its picker names,
/// as a Mac window shows its own (#8728), and sends that project's ID on every project-scoped
/// call and in `presence/report`. The web page does the same (`Web/src/model/projectPick.ts`).
/// An iPad scene opened for a project has a model of its own (#9521, `RemoteScenes`), so the
/// project on a call is the scene's, and a pick in one scene does not change another.
extension RemoteModel {
    static let pickedProjectKey = "remote.pickedProject"

    /// The sidebar's groups, one per project, in its order: the picker's choices. The Mac's
    /// folders are every project's (#10700), not only the shown project's that the catch-up sent.
    var projectGroups: [SidebarProjects.Group] {
        SidebarProjects.groups(SidebarOrder.folders(ProjectPick.pickerFolders(folders, mac: macPickerFolders),
                                                    servers: hostSections.map(\.id).filter { $0 != .mac }))
    }

    /// Read every Mac folder for the project menu (#10700), from a host that scopes its catch-up
    /// by project. One that does not sent them all in the catch-up.
    func refreshPickerFolders() async {
        guard host(.mac, has: Capability.projectScope1) else {
            macPickerFolders = nil
            return
        }
        guard let listed = try? await client.call(DaemonAPI.Method.foldersList,
                                                  DaemonAPI.FoldersListRequest(includeArchived: false),
                                                  returning: [DaemonAPI.FolderSummary].self) else { return }
        // Tagged as the Mac's, as `replaceFolders(_:from:)` tags what a host lists.
        macPickerFolders = listed.map { var summary = $0; summary.host = .mac; return summary }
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

    /// The shown project changed: each client sends its ID from now on, each host hears it in
    /// `presence/report`, and a host that scopes by it (`project.scope/1`) lists again for it.
    /// A host that does not sent every project's records already, and the sidebar shows one.
    func projectChanged() async {
        syncLiveActivityProject()
        let project = ProjectPick.wireProject(shownProject)
        defer {
            if !Task.isCancelled { publishProjectAttention() }
        }
        if featuredProject == nil { publishProjectAttention() }
        guard project != sentProject else { return }
        let before = sentProject
        sentProject = project
        await client.setProject(project, projectOf: projectOfCall)
        for other in otherHosts.values { await other.setProject(project, projectOf: projectOfCall) }
        await controlPlane?.setProject(project)
        presence?.connected()
        // The first project named after the first catch-up: what was read is every project's.
        guard before != nil else { return }
        if host(.mac, has: Capability.projectScope1) {
            clearProjectAttention()
            if let catchingUp { await catchingUp.value }
            guard !Task.isCancelled else { return }
            work.notePoint(nil, of: .mac)
            await catchUp()
        }
        for (id, other) in otherHosts where reachableHosts.contains(id) && host(id, has: Capability.projectScope1) {
            if let agents = try? await other.listAgents(DaemonAPI.ListRequest(includeArchived: false, lean: true)) {
                work.replaceAgents(agents, from: id)
            }
        }
    }
}
