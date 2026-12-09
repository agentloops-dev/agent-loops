import Foundation
import Testing
@testable import AgentsKitCore

/// Welcome to Dragon Rider, the no-project window, and closing the last window (#8733).
@Suite("Welcome window")
struct WelcomeWindowTests {
    private let build = MachineRef(rawValue: "build-01")

    private func summary(_ path: String, on host: MachineRef = .mac, project: String? = nil,
                         active: TimeInterval) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: path)),
                                              name: URL(filePath: path).lastPathComponent,
                                              exists: true, lastActivityAt: Date(timeIntervalSince1970: active),
                                              counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    private func label(_ host: MachineRef) -> String { host == .mac ? "This Mac" : host.rawValue }

    @Test func rowsAreProjectsTheLastOpenedFirstThenByName() throws {
        let groups = SidebarProjects.groups([
            summary("/src/docs", active: 100),
            summary("/src/shop-web", project: "shop", active: 50),
            summary("/src/shop-api", on: build, project: "shop", active: 300),
            summary("/src/blog", project: "blog", active: 900),
            summary("/src/api", project: "api", active: 800),
        ])
        let docs = try #require(groups.first { $0.main.project == nil })
        // Recent means opened on this Mac, as in Open Project and Open Recent (#8889): the
        // last opened first, then the never opened by name, whatever their activity.
        let recents = [RecentProject(key: .project("shop"), name: "shop", openedAt: Date(timeIntervalSince1970: 20)),
                       RecentProject(key: .folder(docs.main.key), name: "docs", openedAt: Date(timeIntervalSince1970: 10))]
        let rows = WelcomeWindow.rows(groups, recents: recents, projectName: { $0 },
                                      hostLabel: label, isOffline: { _ in false })
        try #require(rows.map(\.title) == ["shop", "docs", "api", "blog"])
        #expect(rows.prefix(2).map(\.key) == [.project("shop"), .folder(docs.main.key)])
        #expect(rows.prefix(2).map(\.detail) == ["2 folders · This Mac, build-01", "1 folder · This Mac"])
        #expect(rows.map(\.openedAt) == [Date(timeIntervalSince1970: 20), Date(timeIntervalSince1970: 10), nil, nil])
        #expect(rows.allSatisfy { $0.offline == nil })
    }

    @Test func theFirstRunAndSearchSayWhatOpenProjectSays() {
        #expect(WelcomeWindow.noProjectsDetail == OpenProjectList.Words.emptyDetail)
        #expect(WelcomeWindow.search == OpenProjectList.Words.search)
    }

    @Test func aProjectWhoseMachinesAreAllOfflineSaysSo() {
        let groups = SidebarProjects.groups([summary("/srv/site", on: build, active: 1)])
        let rows = WelcomeWindow.rows(groups, recents: [], projectName: { _ in nil }, hostLabel: label, isOffline: { $0 == build })
        #expect(rows.first?.offline == "build-01")
    }

    @Test func searchMatchesEveryWordInTheNameOrMachines() {
        let groups = SidebarProjects.groups([
            summary("/src/docs", active: 1),
            summary("/srv/infra", on: build, active: 2),
        ])
        let rows = WelcomeWindow.rows(groups, recents: [], projectName: { _ in nil }, hostLabel: label, isOffline: { _ in false })
        #expect(WelcomeWindow.filter(rows, query: "").count == 2)
        #expect(WelcomeWindow.filter(rows, query: "build").map(\.detail) == ["1 folder · build-01"])
        #expect(WelcomeWindow.filter(rows, query: "DOCS this").count == 1)
        #expect(WelcomeWindow.filter(rows, query: "nothing").isEmpty)
    }

    @Test func statesAreFirstLoadFirstRunAndLoaded() {
        #expect(WelcomeWindow.state(foldersLoaded: false, rows: 3) == .loading)
        #expect(WelcomeWindow.state(foldersLoaded: true, rows: 0) == .firstRun)
        #expect(WelcomeWindow.state(foldersLoaded: true, rows: 2) == .loaded)
        #expect(WelcomeWindow.subtitle(hasProjects: false) == "Add a folder to make your first project.")
    }

    @Test func itClosesWhenAProjectWindowOpens() {
        #expect(WelcomeWindow.closes(projectWindowsBefore: 0, after: 1))
        #expect(WelcomeWindow.closes(projectWindowsBefore: 2, after: 3))
        #expect(!WelcomeWindow.closes(projectWindowsBefore: 2, after: 1))
        #expect(!WelcomeWindow.closes(projectWindowsBefore: 1, after: 1))
    }

    @Test func aDockClickOpensTheLastUsedProjectWhileItIsKnown() {
        let shop = ProjectWindowKey.project("shop")
        #expect(WelcomeWindow.reopen(last: shop, known: [shop]) == .project(shop))
        #expect(WelcomeWindow.reopen(last: shop, known: [.project("docs")]) == .welcome)
        #expect(WelcomeWindow.reopen(last: nil, known: [shop]) == .welcome)
    }
}
