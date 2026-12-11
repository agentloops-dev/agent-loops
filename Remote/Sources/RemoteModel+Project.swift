import AgentsKitCore
import Foundation

/// One project at a time (#8961, epic #8952): the Remote shows the project its picker names,
/// as a Mac window shows its own (#8728), and sends that project's ID on every project-scoped
/// call and in `presence/report`. The web page does the same (`Web/src/model/projectPick.ts`).
extension RemoteModel {
    static let pickedProjectKey = "remote.pickedProject"

    /// The sidebar's groups, one per project, in its order: the picker's choices.
    var projectGroups: [SidebarProjects.Group] {
        SidebarProjects.groups(SidebarOrder.folders(folders, servers: hostSections.map(\.id).filter { $0 != .mac }))
    }

    /// The project drawn: the one picked while it has a folder, else the first.
    var shownProject: ProjectWindowKey? { ProjectPick.shown(projectGroups, picked: pickedProject) }

    /// The name of the project in view, as the picker says it; "this project" before one is shown.
    var shownProjectName: String {
        guard let shown = shownProject,
              let group = projectGroups.first(where: { ProjectWindowKey($0.main) == shown }) else { return "this project" }
        return ProjectPick.wireProject(shown).flatMap { projectNames.name(of: $0) } ?? group.main.name
    }

    /// Tab and rail counts use the same records as their lists, with no additional reads.
    func projectBadges(smartOff: String) -> [SectionRail.Section: SectionRail.Badge] {
        SectionRail.projectBadges(work: work, folders: shownFolders.map(\.key), machines: machines,
                                  smartRows: SidebarSmartRow.on(off: smartOff)) { host in
            let status = MachineSetupWords.status(machineRow(host)?.setup, online: !machineOffline(host))
            return MachinePageWords.rowNeedsYou(need: need(of: host), status: status.kind)
        }
    }

    func pickProject(_ key: ProjectWindowKey) {
        guard pickedProject != key else { return }
        pickedProject = key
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
        let project = ProjectPick.wireProject(shownProject)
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
