import Foundation
import Testing
@testable import AgentsKitCore

/// New Session in Background (⇧⌘N) and Reach for one project (#8757).
@Suite("Background start")
struct BackgroundStartWordsTests {
    private let web = FolderKey(host: .mac, folder: URL(filePath: "/Users/me/code/shop/web"))
    private let api = FolderKey(host: MachineRef(rawValue: "build-01"), folder: URL(filePath: "/srv/shop/api"))
    private let other = FolderKey(host: .mac, folder: URL(filePath: "/Users/me/code/docs"))

    @Test func keepsItsFolderWhileItIsTheProjects() {
        #expect(BackgroundStart.folder(kept: api, front: web, folders: [web, api]) == api)
    }

    @Test func aFolderOfAnotherProjectGivesWayToTheFrontWindows() {
        #expect(BackgroundStart.folder(kept: other, front: api, folders: [web, api]) == api)
        #expect(BackgroundStart.folder(kept: other, front: nil, folders: [web, api]) == web)
    }

    @Test func aProjectWithNoFolderHasNone() {
        #expect(BackgroundStart.folder(kept: web, front: web, folders: []) == nil)
    }

    @Test func theWordsNameTheProjectAndTheMachine() {
        #expect(BackgroundStart.noFolderTitle(project: "shop") == "shop has no folder yet")
        #expect(BackgroundStart.noRuntimeTitle(machine: "build-01") == "No agent runtime on build-01")
    }

    @Test func reachOffersTheProjectsOtherFoldersOnce() {
        let shopWeb = URL(filePath: "/Users/me/code/shop/web")
        let shopAPI = URL(filePath: "/Users/me/code/shop/api")
        let shopJobs = URL(filePath: "/Users/me/code/shop/jobs")
        let offered = ReachWords.offered(project: [shopWeb, shopAPI, shopJobs, URL(filePath: "/Users/me/code/shop/jobs/")],
                                         cwd: shopAPI, reached: [shopWeb])
        #expect(offered == [shopJobs])
    }
}
