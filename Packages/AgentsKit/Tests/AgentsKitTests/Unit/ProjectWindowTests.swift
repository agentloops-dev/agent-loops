import Foundation
import Testing
@testable import AgentsKitCore

/// One Mac window per project (#8729): which window a folder opens, how the window is kept,
/// and its subtitle.
@Suite("Project windows")
struct ProjectWindowTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let web = URL(filePath: "/tmp/work/web")
    private let devbox = MachineRef(rawValue: "devbox01")

    private func summary(_ folder: URL, host: MachineRef = .mac, project: String? = nil) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: folder), name: folder.lastPathComponent,
                                               exists: true, lastActivityAt: Date(timeIntervalSince1970: 0), counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    @Test func everyFolderOfAProjectOpensTheSameWindow() {
        let here = summary(api, project: "p1")
        let there = summary(api, host: devbox, project: "p1")
        #expect(ProjectWindowKey(here) == ProjectWindowKey(there))
        #expect(ProjectWindowKey(here) == .project("p1"))
        #expect(ProjectWindowKey(here).holds(there))
        #expect(!ProjectWindowKey(here).holds(summary(web, project: "p2")))
    }

    @Test func aFolderInNoProjectIsAWindowAlone() {
        let alone = summary(web)
        #expect(ProjectWindowKey(alone) == .folder(alone.key))
        #expect(ProjectWindowKey(summary(web, project: "")) == .folder(alone.key))
        #expect(!ProjectWindowKey(alone).holds(summary(web, host: devbox)))
    }

    @Test func theKeyIsKeptAsOneString() throws {
        for key in [ProjectWindowKey.project("p1"), .folder(FolderKey(host: devbox, folder: api))] {
            #expect(ProjectWindowKey(stored: key.stored) == key)
            let data = try JSONEncoder().encode(key)
            #expect(try JSONDecoder().decode(ProjectWindowKey.self, from: data) == key)
        }
        #expect(ProjectWindowKey(stored: "project:") == nil)
        #expect(ProjectWindowKey(stored: "nothing") == nil)
    }

    @Test func theGroupIsTheProjectsFolders() {
        let groups = SidebarProjects.groups([summary(api, project: "p1"), summary(web),
                                             summary(api, host: devbox, project: "p1")])
        let group = ProjectWindowKey.project("p1").group(in: groups)
        #expect(group?.folders.count == 2)
        #expect(ProjectWindowKey.project("gone").group(in: groups) == nil)
    }

    @Test func theSubtitleIsSectionAndPage() {
        let key = FolderKey(folder: api)
        #expect(ProjectWindowTitle.section(of: nil) == .sessions)
        #expect(ProjectWindowTitle.section(of: .session(UUID())) == .sessions)
        #expect(ProjectWindowTitle.section(of: .archivedWorkflows(key)) == .work)
        #expect(ProjectWindowTitle.section(of: .projectArtifacts(key)) == .reports)
        #expect(ProjectWindowTitle.section(of: .folderMCPServers(key)) == .status)
        #expect(ProjectWindowTitle.fixedPage(of: .folder(key)) == "New Session")
        #expect(ProjectWindowTitle.fixedPage(of: .session(UUID())) == nil)
        #expect(ProjectWindowTitle.subtitle(section: .sessions, page: "Fix the login bug") == "Sessions · Fix the login bug")
        #expect(ProjectWindowTitle.subtitle(section: .work, page: "  ") == "Work")
        #expect(ProjectWindowTitle.subtitle(section: .work, page: nil) == "Work")
    }
}
