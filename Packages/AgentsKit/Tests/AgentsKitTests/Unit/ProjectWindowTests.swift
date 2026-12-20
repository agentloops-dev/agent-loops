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
        #expect(ProjectWindowTitle.section(of: .archivedWorkflows(key)) == .workflows)
        #expect(ProjectWindowTitle.section(of: .projectArtifacts(key)) == .artifacts)
        // Docs moved from Work to Artifacts (#10024).
        #expect(ProjectWindowTitle.section(of: .docs) == .artifacts)
        #expect(ProjectWindowTitle.section(of: .folderMCPServers(key)) == .connectors)
        #expect(ProjectWindowTitle.fixedPage(of: .folder(key)) == "New Session")
        #expect(ProjectWindowTitle.fixedPage(of: .session(UUID())) == nil)
        #expect(ProjectWindowTitle.subtitle(section: .sessions, page: "Fix the login bug") == "Sessions · Fix the login bug")
        #expect(ProjectWindowTitle.subtitle(section: .work, page: "  ") == "Work")
        #expect(ProjectWindowTitle.subtitle(section: .work, page: nil) == "Work")
    }

    // New Session (⌘N) and Add Folder… (⇧⌘A) in the window's project (#8736).

    @Test func aNewSessionStartsInTheSelectedSessionsFolderElseTheLastElseTheMain() {
        let main = FolderKey(host: .mac, folder: api)
        let other = FolderKey(host: devbox, folder: api)
        let outside = FolderKey(host: .mac, folder: web)
        let folders = [main, other]
        #expect(ProjectWindowNewSession.folder(session: other, last: main, main: main, folders: folders) == other)
        #expect(ProjectWindowNewSession.folder(session: nil, last: other, main: main, folders: folders) == other)
        #expect(ProjectWindowNewSession.folder(session: nil, last: nil, main: main, folders: folders) == main)
        // Never outside the window's project.
        #expect(ProjectWindowNewSession.folder(session: outside, last: outside, main: main, folders: folders) == main)
    }

    @Test func theDraftRowShowsOnlyOnceThePromptHasWords() {
        // A window opens on New Session with nothing typed: no row (#9331).
        #expect(!ProjectWindowNewSession.showsDraftRow(prompt: ""))
        #expect(!ProjectWindowNewSession.showsDraftRow(prompt: " \n\t"))
        // Typed: the row shows.
        #expect(ProjectWindowNewSession.showsDraftRow(prompt: "f"))
        #expect(ProjectWindowNewSession.showsDraftRow(prompt: "  fix the rail "))
        // Empty again: the row goes.
        #expect(!ProjectWindowNewSession.showsDraftRow(prompt: ""))
    }

    @Test func aFolderJoinsTheWindowsProjectUnlessItIsInAnother() {
        #expect(ProjectWindowAddFolder.outcome(window: .project("p1"), folderProject: nil) == .add(project: "p1"))
        #expect(ProjectWindowAddFolder.outcome(window: .project("p1"), folderProject: "") == .add(project: "p1"))
        #expect(ProjectWindowAddFolder.outcome(window: .project("p1"), folderProject: "p1") == .add(project: "p1"))
        #expect(ProjectWindowAddFolder.outcome(window: .project("p1"), folderProject: "p2") == .move(from: "p2"))
        let alone = ProjectWindowKey.folder(FolderKey(host: .mac, folder: web))
        #expect(ProjectWindowAddFolder.outcome(window: alone, folderProject: nil) == .add(project: nil))
        #expect(ProjectWindowAddFolder.outcome(window: alone, folderProject: "p2") == .move(from: "p2"))
    }

    @Test func aFolderNotAddedYetNamesItsProjectOnDisk() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("pw-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createDirectory(at: folder.appendingPathComponent(".agents"), withIntermediateDirectories: true)
        #expect(ProjectWindowAddFolder.projectOnDisk(folder) == nil)
        try Data(#"{"project":"p2","helpers":3}"#.utf8).write(to: folder.appendingPathComponent(".agents/folder.json"))
        #expect(ProjectWindowAddFolder.projectOnDisk(folder) == "p2")
    }

    @Test func theWarningNamesBothProjects() {
        #expect(ProjectWindowAddFolder.warningTitle(folder: "api") == "“api” is in another project")
        #expect(ProjectWindowAddFolder.moveButton(to: "shop") == "Move to shop")
        #expect(ProjectWindowAddFolder.warningMessage(from: "web", to: "shop").contains("Move it to shop?"))
    }

    // A project window's prompt bar goes by its own folder, not the main window's (#8884).

    @Test func aProjectWindowsChargeToNamesItsOwnProject() {
        let own = summary(api, host: devbox, project: "p1")
        let selected = FolderKey(host: .mac, folder: web)
        let key = PromptBarFolder.key(window: own.key, selected: selected)
        #expect(key == own.key)
        #expect(PromptBarFolder.host(window: own.key, selectedHost: .mac) == devbox)
        let names = ["p1": "shop", "p2": "zephyr-api"]
        let folders = [own, summary(web, project: "p2")]
        let caption = PromptBarFolder.caption(folders.first { $0.key == key }) { $0.flatMap { names[$0] } }
        #expect(caption == "shop")
    }

    @Test func theMainWindowsPromptBarGoesByTheSelectedFolder() {
        let selected = FolderKey(host: devbox, folder: web)
        #expect(PromptBarFolder.key(window: nil, selected: selected) == selected)
        #expect(PromptBarFolder.host(window: nil, selectedHost: devbox) == devbox)
        #expect(PromptBarFolder.caption(summary(web)) { _ in nil } == "web")
        #expect(PromptBarFolder.caption(nil) { _ in "shop" } == nil)
    }

    // A project window's Project Settings goes by its own folder, not the main window's (#9142).

    @Test func aProjectWindowsProjectSettingsNamesItsOwnProject() {
        let own = summary(api, host: devbox, project: "p1")
        let selected = FolderKey(host: .mac, folder: web)
        #expect(ProjectSettingsFolder.key(window: own.key, selected: selected) == own.key)
        #expect(ProjectSettingsFolder.key(window: nil, selected: selected) == selected)
        #expect(ProjectSettingsFolder.key(window: nil, selected: nil) == nil)
    }
}
