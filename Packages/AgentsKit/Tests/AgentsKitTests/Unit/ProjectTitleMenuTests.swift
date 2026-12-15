import Foundation
import Testing
@testable import AgentsKitCore

/// The Remote's project title menu and the view with no project (#9241, gates #9124 and #9126).
struct ProjectTitleMenuTests {
    private func folder(_ name: String, project: String?) -> DaemonAPI.FolderSummary {
        let url = URL(filePath: "/Users/someone/\(name)")
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: name, exists: true,
                                              lastActivityAt: Date(timeIntervalSince1970: 1), counts: [:])
        summary.project = project
        return summary
    }

    private var harbor: SidebarProjects.Group { SidebarProjects.Group(main: folder("harbor-web", project: "p-harbor")) }
    private var lighthouse: SidebarProjects.Group { SidebarProjects.Group(main: folder("lighthouse", project: "p-light")) }

    @Test func aNewPairingWithManyProjectsShowsNoProject() {
        #expect(ProjectTitleMenu.showsNoProject(asked: false, paired: true, picked: nil, groups: [harbor, lighthouse]))
    }

    @Test func aPickedProjectShowsThatProject() {
        let picked = ProjectWindowKey(harbor.main)
        #expect(!ProjectTitleMenu.showsNoProject(asked: false, paired: true, picked: picked, groups: [harbor, lighthouse]))
        // A pick whose project is gone is no pick.
        #expect(ProjectTitleMenu.showsNoProject(asked: false, paired: true, picked: picked, groups: [lighthouse,
            SidebarProjects.Group(main: folder("marina", project: "p-marina"))]))
    }

    @Test func oneProjectOrNoneShowsNoChooser() {
        #expect(!ProjectTitleMenu.showsNoProject(asked: false, paired: true, picked: nil, groups: [harbor]))
        #expect(!ProjectTitleMenu.showsNoProject(asked: false, paired: true, picked: nil, groups: []))
    }

    @Test func allProjectsShowsItWhenAsked() {
        let picked = ProjectWindowKey(harbor.main)
        #expect(ProjectTitleMenu.showsNoProject(asked: true, paired: true, picked: picked, groups: [harbor]))
        #expect(ProjectTitleMenu.showsNoProject(asked: true, paired: true, picked: picked, groups: []))
    }

    @Test func notPairedShowsPairing() {
        #expect(!ProjectTitleMenu.showsNoProject(asked: true, paired: false, picked: nil, groups: [harbor, lighthouse]))
    }

    @Test func projectRowSaysWhatWaitsWorksAndItsMachines() {
        #expect(ProjectTitleMenu.projectDetail(working: 2, waiting: 1, machines: 3) == "1 waiting · 2 working · 3 machines")
        #expect(ProjectTitleMenu.projectDetail(working: 0, waiting: 0, machines: 1) == "No sessions · 1 machine")
        #expect(ProjectTitleMenu.projectDetail(working: 1, waiting: 0, machines: 2) == "1 working · 2 machines")
    }

    @Test func footerCountsProjectsAndMachines() {
        #expect(ProjectTitleMenu.footer(projects: 4, machines: 5) == "4 projects · 5 machines")
        #expect(ProjectTitleMenu.footer(projects: 1, machines: 1) == "1 project · 1 machine")
    }

    @Test func searchMatchesEveryWordOfTheName() {
        let names = ["Harbor", "Lighthouse", "Tidewater API", "Marina site"]
        #expect(ProjectTitleMenu.filter(names, query: "", name: { $0 }) == names)
        #expect(ProjectTitleMenu.filter(names, query: "tide api", name: { $0 }) == ["Tidewater API"])
        #expect(ProjectTitleMenu.filter(names, query: "  HAR ", name: { $0 }) == ["Harbor"])
        let unmatched = ProjectTitleMenu.filter(names, query: "dock", name: { $0 })
        #expect(unmatched.isEmpty)
    }

    @Test func theMenuReadsAsTheGateDrewIt() {
        #expect(ProjectTitleMenu.allProjects == "All Projects")
        #expect(ProjectTitleMenu.projectSettings == "Project Settings…")
        #expect(ProjectTitleMenu.openInNewWindow == "Open in New Window")
        #expect(ProjectTitleMenu.label(project: "Harbor") == "Project: Harbor")
        #expect(ProjectTitleMenu.Section.allCases.map(\.rawValue) == ["Projects", "Machines", "Status"])
    }
}
