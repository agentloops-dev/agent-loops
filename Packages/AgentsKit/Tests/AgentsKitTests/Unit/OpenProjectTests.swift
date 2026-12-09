import Foundation
import Testing
@testable import AgentsKitCore

/// File ▸ Open Project… and Open Recent (#8732): the two groups, search, the recent list and
/// a project that is gone.
@Suite("Open Project")
@MainActor
struct OpenProjectTests {
    private let devbox = MachineRef(rawValue: "devbox01")
    private let now = Date(timeIntervalSince1970: 1_000_000)

    private func summary(_ path: String, host: MachineRef = .mac, project: String? = nil) -> DaemonAPI.FolderSummary {
        let url = URL(filePath: path)
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: url.lastPathComponent,
                                               exists: true, lastActivityAt: Date(timeIntervalSince1970: 0), counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    private func lists(_ folders: [DaemonAPI.FolderSummary], open: Set<ProjectWindowKey> = [],
                       recents: [RecentProject] = [], ids: Set<String>? = nil, loaded: Bool = true,
                       offline: Set<MachineRef> = []) -> OpenProjectList.Lists {
        let names = ["p-shop": "shop", "p-docs": "docs", "p-infra": "infra"]
        return OpenProjectList.lists(
            groups: SidebarProjects.groups(folders),
            name: { group in group.main.project.flatMap { names[$0] } ?? group.main.name },
            machine: { $0 == .mac ? "This Mac" : $0.rawValue },
            open: open, recents: recents, projectIDs: ids, foldersLoaded: loaded,
            offline: { offline.contains($0) })
    }

    @Test func theProjectsWithAWindowComeFirstThenTheLastOpened() throws {
        let folders = [summary("/w/shop", project: "p-shop"), summary("/w/shop", host: devbox, project: "p-shop"),
                       summary("/w/docs", project: "p-docs"), summary("/w/infra", project: "p-infra"),
                       summary("/w/alone")]
        let recents = [RecentProject(key: .project("p-infra"), name: "infra", openedAt: now),
                       RecentProject(key: .project("p-docs"), name: "docs", openedAt: now - 60)]
        let lists = lists(folders, open: [.project("p-shop")], recents: recents)
        #expect(lists.open.map(\.name) == ["shop"])
        let shop = try #require(lists.open.first)
        #expect(shop.isOpen)
        #expect(shop.detail == "2 folders · This Mac, devbox01")
        // The last opened first, then the never opened by name.
        try #require(lists.recent.map(\.name) == ["infra", "docs", "alone"])
        #expect(lists.recent[2].detail == "1 folder · This Mac")
        #expect(lists.recent.allSatisfy { !$0.isOpen && $0.canOpen })
    }

    @Test func aRecentProjectThatWasRemovedShowsAndCannotBeChosen() {
        let recents = [RecentProject(key: .project("p-old"), name: "site-2025", openedAt: now),
                       RecentProject(key: .project("p-away"), name: "mobile", openedAt: now - 10)]
        let lists = lists([summary("/w/docs", project: "p-docs")], recents: recents, ids: ["p-docs", "p-away"])
        let old = lists.recent.first { $0.name == "site-2025" }
        #expect(old?.availability == .gone)
        #expect(old?.canOpen == false)
        // Its control plane still has it: its machines are offline, and it opens.
        let away = lists.recent.first { $0.name == "mobile" }
        #expect(away?.availability == .offline)
        #expect(away?.canOpen == true)
        // Before the control plane's first read, nothing is called gone.
        let unread = self.lists([], recents: recents, ids: nil)
        #expect(unread.recent.allSatisfy { $0.availability == .offline })
    }

    @Test func aProjectWhoseMachinesAreAllOfflineStillOpens() throws {
        let lists = lists([summary("/w/infra", host: devbox, project: "p-infra")], offline: [devbox])
        let infra = try #require(lists.recent.first)
        #expect(infra.availability == .offline)
        #expect(infra.canOpen)
    }

    @Test func searchFiltersByTheProjectsNameAndMachines() {
        let lists = lists([summary("/w/shop-web", project: "p-shop"), summary("/w/docs", project: "p-docs"),
                           summary("/w/infra", host: devbox, project: "p-infra")])
        #expect(OpenProjectList.filter(lists.all, "IN").map(\.name) == ["infra"])
        // "web" is in a folder's name, not a project's.
        #expect(OpenProjectList.filter(lists.all, "web").isEmpty)
        // A machine's name matches, as in the Welcome window (#8889); every word must.
        #expect(OpenProjectList.filter(lists.all, "devbox").map(\.name) == ["infra"])
        #expect(OpenProjectList.filter(lists.all, "this DOCS").map(\.name) == ["docs"])
        #expect(OpenProjectList.filter(lists.all, "  ").count == 3)
        #expect(OpenProjectList.Words.matches(1, of: 5) == "1 of 5 projects")
        #expect(OpenProjectList.Words.noMatch(" payments ") == "No project matches “payments”")
    }

    @Test func openRecentIsTheLastTenByName() {
        let recents = (0..<12).map { RecentProject(key: .project("p\($0)"), name: "project \(11 - $0)", openedAt: now - Double($0)) }
        let lists = lists([], recents: recents)
        let menu = OpenProjectList.recentMenu(lists)
        #expect(menu.count == 10)
        // The 10 opened last ("project 11" … "project 2"), by name.
        #expect(menu.map(\.name) == (2...11).map { "project \($0)" })
    }

    @Test func theRecentListKeepsTheLastTenNewestFirst() throws {
        let defaults = MemoryDefaults()
        let recent = RecentProjects(defaults: defaults)
        for n in 0..<12 { recent.note(.project("p\(n)"), name: "p\(n)", at: now + Double(n)) }
        #expect(recent.entries.count == RecentProjects.limit)
        #expect(recent.entries.first?.key == .project("p11"))
        // Opened again: it goes first, once.
        recent.note(.project("p5"), name: "p5", at: now + 100)
        #expect(recent.entries.first?.key == .project("p5"))
        #expect(recent.entries.filter { $0.key == .project("p5") }.count == 1)
        // Renamed: it keeps its place.
        recent.rename(.project("p11"), to: "renamed")
        try #require(recent.entries.count > 1)
        #expect(recent.entries[1].name == "renamed")
        // Kept with the window's defaults.
        #expect(RecentProjects(defaults: defaults).entries == recent.entries)
        recent.forget(.project("p5"))
        #expect(!recent.entries.contains { $0.key == .project("p5") })
        recent.clear()
        #expect(RecentProjects(defaults: defaults).entries.isEmpty)
    }
}
