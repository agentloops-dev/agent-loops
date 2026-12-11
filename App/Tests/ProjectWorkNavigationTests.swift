import AgentsKitCore
import Foundation
import Testing
@testable import Agents

@MainActor
@Suite("Project Work navigation")
struct ProjectWorkNavigationTests {
    @Test("Opening the selected Work list adds a history entry and Back restores the item")
    func reopenSelectedList() {
        let shop = folder("shop")
        let window = FolderWindowState(key: shop.key, project: ProjectWindowKey(shop))
        let list = WorkPlace(kind: .issue)
        let item = WorkPlace(kind: .issue, ref: "github:issue:example/shop#42", fromList: true)
        window.showWork(item)
        #expect(window.selectedWorkDetailKind == .issue)

        window.showSelectedWorkList()
        window.showSelectedWorkList()
        #expect(window.pick == .work(.issue))
        #expect(window.history.workPlace == list)
        #expect(window.history.pages.places.places.map(\.work) == [list, item, list])
        #expect(window.selectedWorkDetailKind == nil)

        window.step(back: true) { _ in true }
        #expect(window.history.workPlace == item)
        #expect(window.pick == .work(.issue))

        window.step(back: false) { _ in true }
        #expect(window.history.workPlace == list)
    }

    @Test("A Next link and Back and Forward affect only the destination window")
    func navigationIsLocal() throws {
        let app = AppModel(controlLink: nil, windowCopy: nil)
        let shop = folder("shop")
        let ops = folder("ops")
        app.work.replaceFolders([shop, ops])
        var opened: ProjectWindowKey?
        app.openProjectWindow = { opened = $0 }
        let shopWindow = app.openProjectWindowState(ProjectWindowKey(shop), main: shop.key)
        let opsWindow = app.openProjectWindowState(ProjectWindowKey(ops), main: ops.key)
        let shopWork = ProjectWorkModel(base: app, lists: app.workLists(for: shopWindow), window: shopWindow)
        let opsWork = ProjectWorkModel(base: app, lists: app.workLists(for: opsWindow), window: opsWindow)
        let next = WorkPlace(kind: .next)
        let pulls = WorkPlace(kind: .pr)
        let blocker = WorkPlace(kind: .issue, ref: "github:issue:example/ops#88")
        shopWindow.pick = .work(.next)
        opsWindow.pick = .work(.pr)

        try #require(shopWork.openOutside(.projectWindow(ops.key, blocker)))
        #expect(opened == ProjectWindowKey(ops))
        #expect(opsWork.workPlace == blocker)
        #expect(opsWindow.pick == .work(.issue))
        #expect(opsWindow.section == .work)
        #expect(shopWork.workPlace == next)
        #expect(app.workHistory.current == nil)
        // Back from the page the link opened is shop's window (#9314).
        #expect(opsWindow.backToOther?.window == ProjectWindowKey(shop))
        #expect(app.backName(in: opsWindow) == "shop")

        opened = nil
        app.goBack(in: opsWindow)
        #expect(opened == ProjectWindowKey(shop))
        #expect(opsWork.workPlace == blocker)

        // Within ops' window, Back and Forward go along its own pages, and leave shop's as they are.
        opsWindow.step(back: true) { _ in true }
        #expect(opsWork.workPlace == pulls)
        #expect(opsWindow.pick == .work(.pr))
        #expect(shopWork.workPlace == next)

        opsWindow.step(back: false) { _ in true }
        #expect(opsWork.workPlace == blocker)
        #expect(shopWork.workPlace == next)
    }

    @Test("Back from an issue is its list, and a section change comes back to the issue (#9314)")
    func backToTheList() {
        let app = AppModel(controlLink: nil, windowCopy: nil)
        let shop = folder("shop")
        app.work.replaceFolders([shop])
        app.openProjectWindow = { _ in }
        let window = app.openProjectWindowState(ProjectWindowKey(shop), main: shop.key)
        let work = ProjectWorkModel(base: app, lists: app.workLists(for: window), window: window)
        let issue = WorkPlace(kind: .issue, ref: "github:issue:example/shop#1", fromList: true)
        window.pick = .work(.issue)
        work.showWork(issue)
        #expect(app.backName(in: window) == "Issues")

        window.pick = .machine(.mac)
        #expect(app.backName(in: window) == "#1")
        app.goBack(in: window)
        #expect(window.pick == .work(.issue))
        #expect(work.workPlace == issue)

        app.goBack(in: window)
        #expect(work.workPlace == WorkPlace(kind: .issue))
        #expect(!window.canGoBack { app.isThere($0) })
    }

    @Test("A link to a closed project opens its window at the item")
    func closedDestination() throws {
        let app = AppModel(controlLink: nil, windowCopy: nil)
        let shop = folder("shop")
        let ops = folder("ops")
        app.work.replaceFolders([shop, ops])
        app.openProjectWindow = { _ in }
        let shopWindow = app.openProjectWindowState(ProjectWindowKey(shop), main: shop.key)
        shopWindow.pick = .work(.next)
        let shopWork = ProjectWorkModel(base: app, lists: app.workLists(for: shopWindow), window: shopWindow)
        let blocker = WorkPlace(kind: .issue, ref: "github:issue:example/ops#88")

        try #require(shopWork.openOutside(.projectWindow(ops.key, blocker)))
        let opsWindow = app.openProjectWindowState(ProjectWindowKey(ops), main: ops.key)
        #expect(opsWindow.history.workPlace == blocker)
        #expect(opsWindow.pick == .work(.issue))
        #expect(opsWindow.backToOther?.window == ProjectWindowKey(shop))
        #expect(opsWindow.section == .work)
        #expect(shopWork.workPlace == WorkPlace(kind: .next))
    }

    private func folder(_ project: String) -> DaemonAPI.FolderSummary {
        let url = URL(fileURLWithPath: "/tmp/project-work-navigation/\(project)")
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: url), name: project, exists: true,
                                              lastActivityAt: .distantPast, counts: [:])
        summary.project = project
        return summary
    }
}
