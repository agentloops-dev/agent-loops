import AgentsKitCore
import Foundation
import Testing
@testable import Agents

/// #9433: a project window's Issues, Pull requests and Releases read only its project: each read names the project,
/// and what is kept (the cache's answer, this device's copy, the machines' scopes) is kept apart for each project.
@MainActor
@Suite("Project Work lists read only their project")
struct ProjectWorkListScopeTests {
    @Test("Each window's list asks for its own project; the app's own list for none")
    func eachWindowAsksItsProject() {
        let app = AppModel(controlLink: nil, windowCopy: nil)
        let shop = folder("shop", project: "shop")
        let other = folder("other", project: "other")
        app.work.replaceFolders([shop, other])
        app.openProjectWindow = { _ in }
        let mac = app.thisMacHostID ?? .mac
        let shopWindow = app.openProjectWindowState(ProjectWindowKey(shop), main: shop.key)
        let otherWindow = app.openProjectWindowState(ProjectWindowKey(other), main: other.key)

        for kind in [WorkList.Kind.issue, .pr] {
            let shopList = app.workLists(for: shopWindow)[kind]
            let otherList = app.workLists(for: otherWindow)[kind]
            let appList = app.workLists[kind]
            #expect(shopList.listAllRequest().project == "shop")
            #expect(otherList.listAllRequest().project == "other")
            #expect(appList.listAllRequest().project == nil)
            #expect(shopList.projectAsk(on: mac).project == "shop")
            #expect(shopList.projectAsk(on: mac).folder == nil)
            #expect(appList.projectAsk(on: mac).project == nil)

            #expect(shopList.cacheQuery.project == "shop")
            #expect(otherList.cacheQuery.project == "other")
            #expect(appList.cacheQuery.project == nil)
            #expect(shopList.cacheQuery != otherList.cacheQuery)
            #expect(Set([shopList.copyAsk, otherList.copyAsk, appList.copyAsk]).count == 3)
            #expect(shopList.ask != otherList.ask)
        }
        let releases = [app.workLists(for: shopWindow)[.release].copyAsk, app.workLists(for: otherWindow)[.release].copyAsk,
                        app.workLists[.release].copyAsk]
        #expect(Set(releases).count == 3)
    }

    @Test("A folder in no project asks each machine for that folder")
    func aFolderInNoProjectAsksForItsFolder() {
        let app = AppModel(controlLink: nil, windowCopy: nil)
        let loose = folder("loose", project: nil)
        app.work.replaceFolders([loose])
        app.openProjectWindow = { _ in }
        let mac = app.thisMacHostID ?? .mac
        let window = app.openProjectWindowState(ProjectWindowKey(loose), main: loose.key)
        let issues = app.workLists(for: window)[.issue]
        #expect(issues.listAllRequest().project == nil)
        #expect(issues.projectAsk(on: mac).project == nil)
        #expect(issues.projectAsk(on: mac).folder == "/tmp/project-work-list-scope/loose")
        #expect(issues.projectAsk(on: MachineRef(rawValue: "elsewhere")).folder == nil)
    }

    private func folder(_ name: String, project: String?) -> DaemonAPI.FolderSummary {
        let url = URL(fileURLWithPath: "/tmp/project-work-list-scope/\(name)")
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: name, exists: true,
                                              lastActivityAt: .distantPast, counts: [:])
        summary.project = project
        return summary
    }
}
