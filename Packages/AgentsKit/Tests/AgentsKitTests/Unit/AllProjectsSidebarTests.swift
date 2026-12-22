import Foundation
import Testing
@testable import AgentsKitCore

/// Window ▸ New Main Window's sidebar (#10006): every project's folders, and where New session starts.
struct AllProjectsSidebarTests {
    private func folder(_ name: String, project: String?) -> DaemonAPI.FolderSummary {
        let url = URL(filePath: "/Users/someone/\(name)")
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: name, exists: true,
                                              lastActivityAt: Date(timeIntervalSince1970: 1), counts: [:])
        summary.project = project
        return summary
    }

    private var harbor: SidebarProjects.Group {
        SidebarProjects.Group(main: folder("harbor-web", project: "p-harbor"), others: [harborAPI])
    }
    private var harborAPI: DaemonAPI.FolderSummary { folder("harbor-api", project: "p-harbor") }
    private var lighthouse: SidebarProjects.Group { SidebarProjects.Group(main: folder("lighthouse", project: "p-light")) }

    @Test func listsEveryFolderOfEveryProjectOnce() {
        let keys = AllProjectsSidebar.folders([harbor, lighthouse, lighthouse])
        #expect(keys == [harbor.main.key, harborAPI.key, lighthouse.main.key])
    }

    @Test func eachFolderIsLabelledWithItsProject() {
        let labels = AllProjectsSidebar.labels([harbor, lighthouse]) { $0.main.project == "p-harbor" ? "Harbor" : nil }
        #expect(labels[harborAPI.key] == "Harbor")
        // With no name known, the main folder's name.
        #expect(labels[lighthouse.main.key] == "lighthouse")
    }

    @Test func newSessionStartsInThePickedThenTheFilterThenTheNewestProject() {
        let groups = [harbor, lighthouse]
        let lighthouseProject = ProjectWindowKey(lighthouse.main)
        let harborProject = ProjectWindowKey(harbor.main)
        #expect(AllProjectsSidebar.newSessionProject(picked: lighthouse.main.key, filter: harborProject,
                                                     newest: harbor.main.key, groups: groups)
                    == lighthouseProject)
        #expect(AllProjectsSidebar.newSessionProject(picked: nil, filter: lighthouseProject,
                                                     newest: harbor.main.key, groups: groups)
                    == lighthouseProject)
        // A picked folder that is no live project's falls to the filter.
        #expect(AllProjectsSidebar.newSessionProject(picked: FolderKey(host: .mac, folder: URL(filePath: "/gone")),
                                                     filter: lighthouseProject, newest: harbor.main.key, groups: groups)
                    == lighthouseProject)
        // A filter whose project is gone falls to the newest.
        #expect(AllProjectsSidebar.newSessionProject(picked: nil, filter: .project("p-gone"),
                                                     newest: harborAPI.key, groups: groups)
                    == harborProject)
        #expect(AllProjectsSidebar.newSessionProject(picked: nil, filter: nil,
                                                     newest: harborAPI.key, groups: groups)
                    == harborProject)
        #expect(AllProjectsSidebar.newSessionProject(picked: nil, filter: nil, newest: nil, groups: groups)
                    == harborProject)
        #expect(AllProjectsSidebar.newSessionProject(picked: nil, filter: nil, newest: nil, groups: []) == nil)
    }
}
