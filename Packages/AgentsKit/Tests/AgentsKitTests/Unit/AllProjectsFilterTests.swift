import Foundation
import Testing
@testable import AgentsKitCore

/// The new main window's project filter (#10009): All projects, then each project, and the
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

    @Test func allProjectsIsFirstThenEachProjectInOrder() {
        let choices = AllProjectsFilter.choices([harbor, lighthouse, loose]) { group in
            switch group.main.project {
            case "p-harbor": "Harbor"
            case "p-light": "Lighthouse"
            default: nil
            }
        }
        #expect(choices.map(\.name) == ["All projects", "Harbor", "Lighthouse", "scratch"])
        #expect(choices.map(\.key) == [nil, ProjectWindowKey(harbor.main), ProjectWindowKey(lighthouse.main),
                                       ProjectWindowKey(loose.main)])
    }

    @Test func aGoneProjectFallsBackToAllProjects() {
        let groups = [harbor, lighthouse]
        #expect(AllProjectsFilter.active(nil, in: groups) == nil)
        #expect(AllProjectsFilter.active(.project("p-harbor"), in: groups) == .project("p-harbor"))
        #expect(AllProjectsFilter.active(.project("p-gone"), in: groups) == nil)
        #expect(AllProjectsFilter.active(ProjectWindowKey(loose.main), in: groups) == nil)
    }

    @Test func allProjectsIncludesEveryMachineAndAProjectOnlyItsOwnMachines() {
        let groups = [harbor, lighthouse, loose]
        let harborKey = ProjectWindowKey.project("p-harbor")
        let lighthouseKey = ProjectWindowKey.project("p-light")
        for host in [MachineRef.mac, devbox, cloud] {
            #expect(AllProjectsFilter.includes(host, filter: nil, in: groups))
        }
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

    /// Messages with All projects names each row's project (#10011), by its folder on its machine;
    /// this Mac's folders under the id the pages' rows name it by.
    @Test func eachFolderNamesItsProjectWithThisMacByItsID() {
        let thisMac = MachineRef(rawValue: "mac-id")
        let names = AllProjectsFilter.projectNames([harbor, lighthouse, loose], thisMac: thisMac) { group in
            group.main.project == "p-harbor" ? "Harbor" : nil
        }
        #expect(names[WorkList.folderKey(host: thisMac, path: "/Users/someone/harbor-web")] == "Harbor")
        #expect(names[WorkList.folderKey(host: devbox, path: "/Users/someone/harbor-api")] == "Harbor")
        #expect(names[WorkList.folderKey(host: cloud, path: "/Users/someone/lighthouse")] == "lighthouse")
        #expect(names[WorkList.folderKey(host: devbox, path: "/Users/someone/scratch")] == "scratch")
        #expect(names[WorkList.folderKey(host: .mac, path: "/Users/someone/harbor-web")] == nil)
        #expect(names[WorkList.folderKey(host: devbox, path: "")] == nil)
    }
}
