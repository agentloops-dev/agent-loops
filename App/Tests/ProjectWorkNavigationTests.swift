import AgentsKitCore
import Foundation
import Testing
@testable import Agents

@MainActor
@Suite("Project Work navigation")
struct ProjectWorkNavigationTests {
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
        let shopWork = ProjectWorkModel(base: app, window: shopWindow, lists: app.workLists(for: shopWindow))
        let opsWork = ProjectWorkModel(base: app, window: opsWindow, lists: app.workLists(for: opsWindow))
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
        #expect(shopWork.workHistory.places == [next])
        #expect(app.workHistory.current == nil)

        opsWork.workHistory.back()
        #expect(opsWork.workPlace == pulls)
        #expect(opsWindow.pick == .work(.pr))
        #expect(shopWork.workPlace == next)

        opsWork.workHistory.forward()
        #expect(opsWork.workPlace == blocker)
        #expect(shopWork.workPlace == next)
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
        let shopWork = ProjectWorkModel(base: app, window: shopWindow, lists: app.workLists(for: shopWindow))
        let blocker = WorkPlace(kind: .issue, ref: "github:issue:example/ops#88")

        try #require(shopWork.openOutside(.projectWindow(ops.key, blocker)))
        let opsWindow = app.openProjectWindowState(ProjectWindowKey(ops), main: ops.key)
        #expect(opsWindow.workHistory.places == [blocker])
        #expect(opsWindow.pick == .work(.issue))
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
