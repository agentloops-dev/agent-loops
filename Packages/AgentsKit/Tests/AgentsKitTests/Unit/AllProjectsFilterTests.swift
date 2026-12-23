import Foundation
import Testing
@testable import AgentsKitCore

/// The new main window's project filter (#10009, #10223): each project, never All projects, and the
/// machines that hold a folder of the project.
struct AllProjectsFilterTests {
    private let devbox = MachineRef(rawValue: "devbox")
    private let cloud = MachineRef(rawValue: "cloud")

    private func folder(_ name: String, on host: MachineRef = .mac, project: String?) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: "/Users/someone/\(name)")),
                                              name: name, exists: true,
                                              lastActivityAt: Date(timeIntervalSince1970: 1), counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    private var harbor: SidebarProjects.Group {
        SidebarProjects.Group(main: folder("harbor-web", project: "p-harbor"),
                              others: [folder("harbor-api", on: devbox, project: "p-harbor")])
    }
    private var lighthouse: SidebarProjects.Group {
        SidebarProjects.Group(main: folder("lighthouse", on: cloud, project: "p-light"))
    }
    private var loose: SidebarProjects.Group {
        SidebarProjects.Group(main: folder("scratch", on: devbox, project: nil))
    }

    @Test func eachProjectInOrderAndNoAllProjects() {
        let choices = AllProjectsFilter.choices([harbor, lighthouse, loose]) { group in
            switch group.main.project {
            case "p-harbor": "Harbor"
            case "p-light": "Lighthouse"
            default: nil
            }
        }
        #expect(choices.map(\.name) == ["Harbor", "Lighthouse", "scratch"])
        #expect(choices.map(\.key) == [ProjectWindowKey(harbor.main), ProjectWindowKey(lighthouse.main),
                                       ProjectWindowKey(loose.main)])
    }

    private func name(_ group: SidebarProjects.Group) -> String? {
        group.main.project == "p-light" ? "Lighthouse" : group.main.project == "p-harbor" ? "Harbor" : nil
    }

    @Test func thePickedProjectStaysWhileItHasAFolder() {
        let groups = [harbor, lighthouse]
        #expect(AllProjectsFilter.active(.project("p-light"), in: groups, newest: harbor.main.key, name: name) == .project("p-light"))
    }

    /// The newest session's folder costs a pass over every session, so a settled filter never asks (#10267).
    @Test func theNewestSessionIsAskedOnlyWhenTheFilterIsNotSettled() {
        let groups = [harbor, lighthouse]
        var asked = 0
        func newest() -> FolderKey? { asked += 1; return harbor.main.key }
        _ = AllProjectsFilter.active(.project("p-light"), in: groups, newest: newest(), name: name)
        #expect(asked == 0)
        _ = AllProjectsFilter.active(.project("p-gone"), in: groups, newest: newest(), name: name)
        #expect(asked == 1)
    }

    /// A gone or no project: the newest session's project, else the first by name (#10223).
    @Test func aGoneOrNoProjectFallsBackToTheNewestSessionsThenTheFirstByName() {
        let groups = [lighthouse, harbor, loose]
        let newest = harbor.others[0].key
        #expect(AllProjectsFilter.active(.project("p-gone"), in: groups, newest: newest, name: name) == .project("p-harbor"))
        #expect(AllProjectsFilter.active(nil, in: groups, newest: newest, name: name) == .project("p-harbor"))
        #expect(AllProjectsFilter.active(nil, in: groups, newest: nil, name: name) == .project("p-harbor"))
        #expect(AllProjectsFilter.active(nil, in: [loose, lighthouse], newest: nil, name: name) == .project("p-light"))
        #expect(AllProjectsFilter.active(nil, in: [], newest: nil, name: name) == nil)
    }

    @Test func aProjectIncludesOnlyItsOwnMachines() {
        let groups = [harbor, lighthouse, loose]
        let harborKey = ProjectWindowKey.project("p-harbor")
        let lighthouseKey = ProjectWindowKey.project("p-light")
        #expect(AllProjectsFilter.includes(.mac, filter: harborKey, in: groups))
        #expect(AllProjectsFilter.includes(devbox, filter: harborKey, in: groups))
        #expect(!AllProjectsFilter.includes(cloud, filter: harborKey, in: groups))
        #expect(AllProjectsFilter.includes(cloud, filter: lighthouseKey, in: groups))
        #expect(!AllProjectsFilter.includes(.mac, filter: lighthouseKey, in: groups))
        // A folder in no project is a project of its own.
        let looseKey = ProjectWindowKey(loose.main)
        #expect(AllProjectsFilter.includes(devbox, filter: looseKey, in: groups))
        #expect(!AllProjectsFilter.includes(.mac, filter: looseKey, in: groups))
        #expect(!AllProjectsFilter.includes(.mac, filter: .project("p-gone"), in: groups))
    }

    /// A project window (#10010) shows its project's group only; the main window shows every one.
    @Test func aProjectWindowShowsOnlyItsProjectsGroup() {
        let groups = [harbor, lighthouse, loose]
        #expect(AllProjectsFilter.groups(groups, locked: nil).map(\.main.key) == groups.map(\.main.key))
        #expect(AllProjectsFilter.groups(groups, locked: .project("p-harbor")).map(\.main.key) == [harbor.main.key])
        #expect(AllProjectsFilter.groups(groups, locked: ProjectWindowKey(loose.main)).map(\.main.key) == [loose.main.key])
        #expect(AllProjectsFilter.groups(groups, locked: .project("p-gone")).isEmpty)
        // Recent and Pinned read the folders of the groups shown: both of Harbor's, on two machines.
        let folders = AllProjectsSidebar.folders(AllProjectsFilter.groups(groups, locked: .project("p-harbor")))
        #expect(folders == harbor.folders.map(\.key))
    }

    @Test func theMenuItemNamesTheProject() {
        #expect(AllProjectsFilter.openProjectWindow("Harbor") == "Open Harbor in a Project Window")
    }
}
