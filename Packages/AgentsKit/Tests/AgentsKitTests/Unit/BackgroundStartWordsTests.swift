import Foundation
import Testing
@testable import AgentsKitCore

/// New Session in Background (⇧⌘N) and Reach for one project (#8757).
@Suite("Background start")
struct BackgroundStartWordsTests {
    private let web = FolderKey(host: .mac, folder: URL(filePath: "/Users/me/code/shop/web"))
    private let api = FolderKey(host: MachineRef(rawValue: "build-01"), folder: URL(filePath: "/srv/shop/api"))
    private let other = FolderKey(host: .mac, folder: URL(filePath: "/Users/me/code/docs"))

    @Test func sessionPlaceFollowsTheCurrentCheckout() {
        let root = web.folder
        func list(_ branch: String?, folder: Bool) -> DaemonAPI.WorktreesListResponse {
            .init(isRepository: true, worktrees: [
                .init(name: "shop", root: root, branch: branch, isFolderPath: folder,
                      exists: true, madeByApp: false, agents: [])
            ])
        }
        for branch in ["main", "master", "release/next", nil] {
            #expect(ReachWords.sessionPlace(nil, listed: list(branch, folder: true)) == branch)
        }
        #expect(ReachWords.sessionPlace(nil, listed: .notARepository) == nil)
        let tree = AgentWorktree(name: "shop", root: root, branch: "agents/shop", folder: api.folder,
                                 base: nil, madeByApp: true)
        #expect(ReachWords.sessionPlace(tree, listed: nil) == "agents/shop · shop")
        #expect(ReachWords.sessionPlace(tree, listed: list("cart", folder: false)) == "cart · shop")
        #expect(ReachWords.sessionPlace(tree, listed: list("shop", folder: false)) == "shop")
        #expect(ReachWords.sessionPlace(tree, listed: list(nil, folder: false)) == "shop")
    }

    @Test func sessionRuntimeUsesTheResolvedID() {
        #expect(LevelWords.runtimeName("codex") == "Codex")
        #expect(LevelWords.runtimeName("auto") == "Auto")
    }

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

/// New Session in Background has one choice of folder: the folder pill (#9175).
@Suite("One folder choice")
struct OneFolderChoiceTests {
    @Test func reachSaysItsNameWhenItReachesNothingMore() {
        #expect(ReachWords.pillTitle(folders: 0, servers: 0) == "Reach")
        #expect(ReachWords.pillTitle(folders: 1, servers: 0) == "2 folders")
        #expect(ReachWords.pillTitle(folders: 2, servers: 1) == "3 folders · 1 connector")
        #expect(ReachWords.pillTitle(folders: 0, servers: 3) == "3 connectors")
    }

    @Test func theWorktreePillNamesTheBranchNotTheFolder() {
        #expect(ReachWords.worktreeTitle(chosen: nil, folderBranch: "main") == "main")
        #expect(ReachWords.worktreeTitle(chosen: "New worktree", folderBranch: "main") == "New worktree")
        #expect(ReachWords.worktreeTitle(chosen: nil, folderBranch: nil) != "Folder")
    }

    // MARK: Project and persona pills (#9437)

    private func summary(_ path: String, project: String?, host: MachineRef = .mac) -> DaemonAPI.FolderSummary {
        let url = URL(filePath: path)
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: url.lastPathComponent, exists: true,
                                               lastActivityAt: Date(timeIntervalSince1970: 0), counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    @Test func theProjectPillListsEachProjectOnceInTheSidebarsOrder() {
        let shop = SidebarProjects.Group(main: summary("/code/shop/web", project: "shop"),
                                         others: [summary("/srv/shop/web", project: "shop", host: MachineRef(rawValue: "build-01"))])
        let docs = SidebarProjects.Group(main: summary("/code/docs", project: nil))
        let names: [ProjectWindowKey: String] = [.project("shop"): "shop", ProjectWindowKey(docs.main): "docs"]
        let list = BackgroundStart.projects([shop, docs, shop], chosen: .project("shop")) { names[$0] ?? "?" }
        #expect(list.map(\.name) == ["shop", "docs"])
        #expect(list.first?.key == .project("shop"))
    }

    @Test func theChosenProjectStaysInTheListWhenItsFoldersAreNotKnown() {
        let docs = SidebarProjects.Group(main: summary("/code/docs", project: "docs"))
        let list = BackgroundStart.projects([docs], chosen: .project("gone")) { key in
            if case .project(let id) = key { return id }
            return "?"
        }
        #expect(list.map(\.name) == ["gone", "docs"])
    }

    @Test func thePersonaPillSaysThePickedOneElseNone() {
        let reviewer = Persona(id: "reviewer", name: "Reviewer", origin: .folder)
        #expect(BackgroundStart.personaTitle(picked: "reviewer", usable: [reviewer]) == "Reviewer")
        #expect(BackgroundStart.personaTitle(picked: nil, usable: [reviewer]) == BackgroundStart.noPersona)
        #expect(BackgroundStart.personaTitle(picked: "gone", usable: [reviewer]) == "No persona")
    }

    @Test func aPersonaPickedByHandStaysOnlyWhereTheNewFolderHasIt() {
        let reviewer = Persona(id: "reviewer", name: "Reviewer", origin: .folder)
        let broken = Persona(id: "lead", origin: .folder, problem: "no front matter")
        #expect(BackgroundStart.keptPersona("reviewer", in: [reviewer]) == reviewer)
        #expect(BackgroundStart.keptPersona("reviewer", in: []) == nil, "the new folder has no such persona: cleared")
        #expect(BackgroundStart.keptPersona("lead", in: [broken]) == nil, "one that cannot be read is never picked")
        #expect(BackgroundStart.keptPersona(nil, in: [reviewer]) == nil)
    }

    @Test func theWordsTypedGoToTheNewProjectAndLoseNothingKeptThere() {
        #expect(BackgroundStart.carriedWords("Check the links", kept: nil) == "Check the links")
        #expect(BackgroundStart.carriedWords("Check the links", kept: "  ") == "Check the links")
        #expect(BackgroundStart.carriedWords("", kept: "Older words") == "Older words")
        #expect(BackgroundStart.carriedWords("Check the links", kept: "Check the links") == "Check the links")
        #expect(BackgroundStart.carriedWords("Check the links", kept: "Older words") == "Check the links\n\nOlder words")
    }
}
