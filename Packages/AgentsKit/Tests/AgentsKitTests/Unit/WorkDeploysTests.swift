import Foundation
import Testing
@testable import AgentsKitCore

/// Work ▸ Deploys (#5270): the grid's columns, rows and words, and several machines as one.
struct WorkDeploysTests {
    typealias T = DaemonAPI.DeployTargetNow

    static let utc = TimeZone(identifier: "UTC")!
    static let t0 = Date(timeIntervalSince1970: 1_762_599_060) // 8 Nov 2025, 10:51 UTC

    static func target(_ component: String, _ env: String, _ tier: DaemonAPI.EnvironmentTier, labels: [String: String]? = nil,
                       live: [(String?, String, Double?, Date)] = [], next: [(String, DaemonAPI.DeployState)] = []) -> T {
        let t = DaemonAPI.DeployTarget(component: .init(system: "github", id: "alexec/agents/\(component)", name: component),
                                       environment: .init(system: "github", name: env, tier: tier), labels: labels)
        func deploy(_ name: String?, _ sha: String, _ state: DaemonAPI.DeployState) -> DaemonAPI.Deploy {
            .init(system: "github", id: sha, target: t,
                  version: .init(artifacts: [.init(kind: "commit", system: "github", id: sha)], name: name), state: state,
                  url: "https://github.com/alexec/agents/actions/runs/1/job/2")
        }
        return T(target: t,
                 live: live.map { .init(deploy: deploy($0.0, $0.1, .succeeded), release: $0.0.map { "github:release:alexec/agents#\($0)" },
                                        since: $0.3, share: $0.2) },
                 next: next.map { .init(deploy: deploy($0.0, "ccc", $0.1)) })
    }

    @Test func columnsGoInTierOrderAndRowsByName() throws {
        let grid = WorkDeploys.grid([
            Self.target("Remote", "app-store", .production, live: [("v0.18.0", "aaa", 100, Self.t0)]),
            Self.target("Remote", "testflight", .testing, live: [("v0.18.0", "aaa", 100, Self.t0)]),
            Self.target("Mac app", "github-releases", .production, live: [("v0.18.0", "aaa", 100, Self.t0)]),
            Self.target("Docs", "github-pages", .production, live: [(nil, "1357c99abc", 100, Self.t0)]),
        ])
        try #require(grid.rows.map(\.name) == ["Docs", "Mac app", "Remote"])
        let docs = try #require(grid.rows.first?.cells.dropFirst(2).first?.first?.live.first)
        let remote = try #require(grid.rows.last)
        #expect(grid.columns.map(\.name) == ["testflight", "app-store", "github-pages", "github-releases"])
        #expect(remote.cells.map(\.count) == [1, 1, 0, 0])
        #expect(WorkDeploys.versionWords(docs.deploy.version) == "1357c99")
        #expect(WorkDeploys.tierChip(.production) == "production")
        #expect(WorkDeploys.tierChip(.testing) == nil)
    }

    @Test func words() throws {
        #expect(WorkDeploys.sinceWords(Self.t0, timeZone: Self.utc) == "since 8 Nov, 10:51")
        #expect(WorkDeploys.shareWords(100) == nil)
        #expect(WorkDeploys.shareWords(90) == "90 %")
        #expect(WorkDeploys.shareWords(12.5) == "12.5 %")
        let canary = Self.target("Remote", "production", .production, labels: ["region": "eu"],
                                 live: [("v0.18.0", "aaa", 90, Self.t0), ("v0.19.0", "bbb", 10, Self.t0)],
                                 next: [("v0.20.0", .waiting)])
        #expect(WorkDeploys.labelsLine(canary.target) == "region eu")
        try #require(canary.next.count == 1)
        #expect(WorkDeploys.nextWords(canary.next[0]) == "next: v0.20.0, waiting")
        #expect(WorkDeploys.cellLabel(component: "Remote", environment: "production", [canary], timeZone: Self.utc)
            == "Remote in production: region eu, v0.18.0 live at 90 % since 8 Nov, 10:51, v0.19.0 live at 10 % since 8 Nov, 10:51, next: v0.20.0, waiting")
        #expect(WorkDeploys.cellLabel(component: "Docs", environment: "testflight", []) == "Docs in testflight: none")
    }

    /// Find on the page (#10013): component, environment, labels and versions, every word, any case.
    @Test func findKeepsTargetsWithEveryWord() {
        let targets = [
            Self.target("Remote", "app-store", .production, live: [("v0.18.0", "aaa", 100, Self.t0)]),
            Self.target("Mac app", "github-releases", .production, labels: ["region": "eu"],
                        live: [("v0.19.0", "bbb", 100, Self.t0)], next: [("v0.20.0", .waiting)]),
        ]
        let names = { (find: String) in WorkDeploys.found(targets, find: find).map { WorkDeploys.componentName($0.target.component) } }
        #expect(names("") == ["Remote", "Mac app"])
        #expect(names("  ") == ["Remote", "Mac app"])
        #expect(names("remote") == ["Remote"])
        #expect(names("APP-STORE") == ["Remote"])
        #expect(names("region eu") == ["Mac app"])
        #expect(names("v0.20") == ["Mac app"])
        #expect(names("mac v0.18").isEmpty)
    }

    @Test func twoMachinesKeepTheNewerTarget() {
        let old = Self.target("Remote", "testflight", .testing, live: [("v0.17.0", "aaa", 100, Self.t0)])
        let new = Self.target("Remote", "testflight", .testing, live: [("v0.18.0", "bbb", 100, Self.t0.addingTimeInterval(60))])
        let docs = Self.target("Docs", "github-pages", .production, live: [(nil, "ddd", 100, Self.t0)])
        let merged = WorkDeploys.merge([[old, docs], [new]])
        #expect(merged.map { $0.live[0].deploy.version.name } == ["v0.18.0", nil])
        #expect(WorkDeploys.merge([[new], [old]]).map { $0.live[0].deploy.version.name } == ["v0.18.0"])
    }

    @Test func aTierThisBuildDoesNotKnowIsOther() throws {
        let got = try JSONDecoder().decode([DaemonAPI.EnvironmentTier].self, from: Data(#"["production","canary"]"#.utf8))
        #expect(got == [.production, .other])
    }

    @Test func aDeployNodeOpensNoWorkPage() {
        #expect(WorkList.kind(of: .init(kind: "deploy", ref: "github:deploy:alexec/agents#1")) == nil)
        #expect(WorkList.Kind.deploy.title == "Deploys")
    }

    /// #8766: a failed deploy says "Failed:", what and when, in the card and to a screen reader; a merge keeps the
    /// machine each target came from, for Try Again.
    @Test func aFailedDeployIsSaidAndKeepsItsMachine() throws {
        var target = Self.target("web", "production", .production, live: [("v2.4.0", "aaa", 100, Self.t0)])
        let failed = DaemonAPI.Deploy(system: "github", id: "4", ref: "github:deploy:shop/web#4", target: target.target,
                                      version: .init(artifacts: [.init(kind: "commit", system: "github", id: "3b4bef9a")]),
                                      state: .failed, finished: Self.t0.addingTimeInterval(600))
        target.failed = .init(deploy: failed)
        #expect(WorkDeploys.failedWords(try #require(target.failed), timeZone: Self.utc) == "Failed: 3b4bef9, 8 Nov, 11:01")
        #expect(WorkDeploys.cellLabel(component: "web", environment: "production", [target], timeZone: Self.utc)
            == "web in production: Failed: 3b4bef9, 8 Nov, 11:01, v2.4.0 live since 8 Nov, 10:51")
        let other = Self.target("api", "production", .production, live: [("v1.9.2", "bbb", 100, Self.t0)])
        let kept = WorkDeploys.mergeKeepingSource([[other], [target]])
        #expect(kept.map(\.answer) == [0, 1])
        #expect(kept.map(\.target) == WorkDeploys.merge([[other], [target]]))
    }

    /// #8766: a project's machines are its folders' hosts; a folder in no project has no id a call can name.
    @Test func aProjectsHostsAndScope() {
        let box = MachineRef(rawValue: "box")
        let shop = WorkList.Project(id: "shop", name: "shop", folders: [WorkList.folderKey(host: .mac, path: "/w/web/"),
                                                                     WorkList.folderKey(host: box, path: "/w/api")])
        #expect(shop.hosts == [.mac, box])
        #expect(shop.scope == "shop")
        #expect(shop.has(folder: "/w/web", on: .mac))
        #expect(!shop.has(folder: "/w/web", on: box))
        #expect(WorkList.Project(id: "folder:mac|/w/x", name: "x", folders: []).scope == nil)
    }

    /// #9434: a folder window's calls name its folder on its machine, so Deploys and Mark All as Read never go
    /// unscoped; a project names its id, and no folder.
    @Test func aFolderWindowNamesItsFolder() {
        let box = MachineRef(rawValue: "box")
        let folder = WorkList.Project(id: "folder:box|/w/api", name: "api", folders: [WorkList.folderKey(host: box, path: "/w/api/")])
        #expect(folder.scope == nil)
        #expect(folder.folder(on: box) == "/w/api")
        #expect(folder.folder(on: .mac) == nil)
        #expect(DaemonAPI.DeployTargetsRequest(project: folder.scope, folder: folder.folder(on: box))
            == DaemonAPI.DeployTargetsRequest(folder: "/w/api"))
        let shop = WorkList.Project(id: "shop", name: "shop", folders: [WorkList.folderKey(host: box, path: "/w/api")])
        #expect(shop.folder(on: box) == nil)
    }
}
