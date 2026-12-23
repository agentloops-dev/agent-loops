import Foundation
import Testing
@testable import AgentsKitCore

/// The menu bar's project items and the Dock's badge (#8734, #10019).
@Suite("Project menus")
struct ProjectMenusTests {
    @Test func theBadgeShowsOnlyACount() {
        #expect(ProjectMenus.badge(0) == nil)
        #expect(ProjectMenus.badge(3) == "3")
    }
}
