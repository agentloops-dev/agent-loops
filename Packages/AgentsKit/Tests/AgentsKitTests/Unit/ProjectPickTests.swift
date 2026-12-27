import Foundation
import Testing
@testable import AgentsKitCore

/// One project at a time on the Remote (#8961): the project shown, and its ID on each
/// project-scoped call, as the web page's projectPick.test.mjs.
@Suite("Project pick")
struct ProjectPickTests {
    private func summary(_ path: String, project: String? = nil) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: path)),
                                              name: URL(filePath: path).lastPathComponent,
                                              exists: true, lastActivityAt: Date(timeIntervalSince1970: 1),
                                              counts: [:])
        summary.project = project
        return summary
    }

    @Test func thePickedProjectWhileItHasAFolderElseTheFirst() {
        let groups = SidebarProjects.groups([summary("/a", project: "p-a"), summary("/b", project: "p-b"), summary("/lone")])
        #expect(ProjectPick.shown(groups, picked: .project("p-b")) == .project("p-b"))
        #expect(ProjectPick.shown(groups, picked: .project("gone")) == .project("p-a"))
        #expect(ProjectPick.shown(groups, picked: nil) == .project("p-a"))
        #expect(ProjectPick.shown([], picked: .project("p-b")) == nil)
    }

    @Test func aFolderInNoProjectIsNeverSentAsOne() throws {
        let lone = SidebarProjects.groups([summary("/lone")])
        let key = try #require(ProjectPick.shown(lone, picked: nil))
        #expect(ProjectPick.wireProject(key) == nil)
        #expect(ProjectPick.wireProject(.project("p-a")) == "p-a")
    }

    @Test func aProjectScopedCallGetsTheProjectAndOthersKeepTheirs() {
        #expect(ProjectPick.withProject("agents/list", .object(["lean": .bool(true)]), project: "p-a")
                == .object(["lean": .bool(true), "project": .string("p-a")]))
        #expect(ProjectPick.withProject("agents/list", nil, project: "p-a") == .object(["project": .string("p-a")]))
        #expect(ProjectPick.withProject("agents/prompt", .object(["project": .string("p-b")]), project: "p-a")
                == .object(["project": .string("p-b")]))
        #expect(ProjectPick.withProject("machines/list", .object([:]), project: "p-a") == .object([:]))
        #expect(ProjectPick.withProject("agents/list", .object([:]), project: nil) == .object([:]))
    }

    @Test(arguments: [DaemonAPI.Method.forgeNext, DaemonAPI.Method.forgeHold])
    func workNextCallsSendTheProject(_ method: String) {
        let request: JSONValue = .object(["folder": .string("/project-a")])
        #expect(ProjectPick.withProject(method, request, project: "p-a")
                == .object(["folder": .string("/project-a"), "project": .string("p-a")]))
    }

    @Test func aFoldersOwnProjectAndTheWholeFolderListAreNeverFilled() {
        for method in ["folders/add", "folders/setProject", "folders/list"] {
            #expect(ProjectPick.withProject(method, .object([:]), project: "p-a") == .object([:]))
        }
    }

    @Test func thePickerListsEveryMacProjectNotOnlyTheScopedOnes() {
        var server = summary("/srv", project: "p-s")
        server.host = MachineRef(rawValue: "devbox")
        // The scoped catch-up: the shown project's folder, one added since the whole read, a server's.
        let listed = [summary("/a", project: "p-a"), summary("/new", project: "p-a"), server]
        let whole = [summary("/a", project: "p-a"), summary("/b", project: "p-b"), summary("/c", project: "p-c")]
        let paths = ProjectPick.pickerFolders(listed, mac: whole).map(\.folder.folder.path)
        #expect(Set(paths) == ["/srv", "/a", "/b", "/c", "/new"])
        #expect(paths.count == 5)
        let groups = SidebarProjects.groups(ProjectPick.pickerFolders(listed, mac: whole))
        #expect(Set(groups.compactMap(\.main.project)) == ["p-a", "p-b", "p-c", "p-s"])
    }

    @Test func withNoWholeReadThePickerListsWhatWasListed() {
        let listed = [summary("/a", project: "p-a")]
        #expect(ProjectPick.pickerFolders(listed, mac: nil) == listed)
    }
}
