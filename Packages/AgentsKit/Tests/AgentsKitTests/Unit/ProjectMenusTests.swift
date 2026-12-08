import Foundation
import Testing
@testable import AgentsKitCore

/// The menu bar, the Window menu and the Dock with one window per project (#8734).
@Suite("Project menus")
struct ProjectMenusTests {
    private let now = Date(timeIntervalSince1970: 1_000_000)

    private func row(_ key: ProjectWindowKey, _ name: String, open: Bool = false, gone: Bool = false,
                     openedAt: Date? = nil) -> OpenProjectList.Row {
        OpenProjectList.Row(key: key, name: name, detail: "1 folder · This Mac", isOpen: open,
                            availability: gone ? .gone : .available, openedAt: openedAt)
    }

    @Test func aWindowItemIsTheProjectThenSectionAndPage() {
        #expect(ProjectMenus.windowItem(title: "shop", subtitle: "Sessions · Fix the cart") == "shop — Sessions · Fix the cart")
        #expect(ProjectMenus.windowItem(title: "shop", subtitle: " ") == "shop")
    }

    @Test func theBadgeShowsOnlyACount() {
        #expect(ProjectMenus.badge(0) == nil)
        #expect(ProjectMenus.badge(3) == "3")
    }

    @Test func theDockListsTheWindowsThenNewSessionOpenProjectAndOpenRecent() {
        let shop = row(.project("p-shop"), "shop", open: true, openedAt: now)
        let docs = row(.project("p-docs"), "docs", open: true, openedAt: now - 10)
        let infra = row(.project("p-infra"), "infra", openedAt: now - 20)
        let lists = OpenProjectList.Lists(open: [docs, shop], recent: [infra])
        #expect(ProjectMenus.dock(lists, lastUsed: .project("p-shop")) == [
            .window(.project("p-docs"), name: "docs"),
            .window(.project("p-shop"), name: "shop"),
            .separator,
            .newSession(.project("p-shop")),
            .openProject,
            .openRecent([docs, infra, shop]),
        ])
    }

    @Test func newSessionIsOffWithNoUsableLastProject() {
        let gone = row(.project("p-old"), "old", gone: true, openedAt: now)
        let lists = OpenProjectList.Lists(open: [], recent: [gone])
        // No window open: no separator before New Session.
        #expect(ProjectMenus.dock(lists, lastUsed: .project("p-old")).first == .newSession(nil))
        #expect(ProjectMenus.dock(lists, lastUsed: nil).first == .newSession(nil))
        #expect(ProjectMenus.dock(lists, lastUsed: .project("p-unknown")).first == .newSession(nil))
    }
}
