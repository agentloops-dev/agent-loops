import Foundation
import Testing
@testable import AgentsKitCore

/// The iPad's columns (#9240, #10256): the sidebar hides first, then the inspector opens
/// over the chat; ⌃⌘S.
struct PadColumnsTests {
    @Test func thirteenInchLandscapeHasAllThreeColumns() {
        #expect(PadColumns.layout(width: 1376, inspectorOpen: false) == .init(showsList: true, inspector: .closed))
        // The inspector takes half of what the chat and it have: (1376 − 320) / 2.
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true) == .init(showsList: true, inspector: .column(width: 528)))
    }

    @Test func elevenInchLandscapeKeepsTheListAndTheChatsLeastWidth() {
        // 1194 − 320 = 874: half is 437, and the chat keeps 437 ≥ 380.
        #expect(PadColumns.layout(width: 1194, inspectorOpen: true) == .init(showsList: true, inspector: .column(width: 437)))
    }

    @Test func elevenInchPortraitHidesTheListFirst() {
        // 834 − 320 = 514 holds the chat alone.
        #expect(PadColumns.layout(width: 834, inspectorOpen: false).showsList)
        // With the inspector, 514 cannot hold 380 and 320: the list hides, and 834 is split in half.
        #expect(PadColumns.layout(width: 834, inspectorOpen: true) == .init(showsList: false, inspector: .column(width: 417)))
    }

    @Test func theListHidesWhenTheChatWouldBeUnder380() {
        #expect(PadColumns.layout(width: 700, inspectorOpen: false).showsList)
        #expect(!PadColumns.layout(width: 699, inspectorOpen: false).showsList)
    }

    @Test func theInspectorOpensOverTheChatWhenEachCannotHave320() {
        // 320 + 320 = 640 is the least for a column.
        #expect(PadColumns.layout(width: 640, inspectorOpen: true).inspector == .column(width: 320))
        #expect(PadColumns.layout(width: 639, inspectorOpen: true) == .init(showsList: false, inspector: .overlay(width: 360)))
    }

    @Test func aDragStaysWithinAThirdEachWay() {
        // The room is 1056: a third is 352, and the chat keeps max(380, 352).
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 900).inspector == .column(width: 676))
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 100).inspector == .column(width: 352))
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 450).inspector == .column(width: 450))
    }

    @Test func controlCommandSHidesAndShowsTheList() {
        let hidden = PadColumns.toggleList(.init(), fits: true)
        #expect(hidden == .init(hidden: true, over: false))
        #expect(PadColumns.toggleList(hidden, fits: true) == .init(hidden: false, over: false))
        // No room for the column: over the chat and back.
        #expect(PadColumns.toggleList(.init(hidden: true, over: true), fits: true) == hidden)

        let over = PadColumns.toggleList(.init(), fits: false)
        #expect(over == .init(hidden: false, over: true))
        #expect(PadColumns.toggleList(over, fits: false) == .init(hidden: false, over: false))
    }
}

/// The iPad's one sidebar (#10256): the Mac main window's rows, less Reports.
struct PadSidebarTests {
    @Test func theRowsAreTheMacsInItsOrderWithoutReports() {
        #expect(PadSidebar.Page.allCases.map(\.title)
            == ["Messages", "Work", "Connectors", "Workflows", "Machines", "Artifacts"])
        #expect(PadSidebar.newSession == "New session")
        #expect(!PadSidebar.Page.allCases.map(\.title).contains("Reports"))
    }

    @Test func onlyMessagesIsAPageInItself() {
        #expect(PadSidebar.Page.messages.item == .messages)
        #expect(PadSidebar.Page.allCases.filter { $0.item != nil } == [.messages])
        #expect(PadSidebar.Page.artifacts.keyNumber == 6)
    }

    @Test func aPickFromOutsideLightsItsRow() {
        #expect(PadSidebar.page(of: .messages) == .messages)
        #expect(PadSidebar.page(of: .work(.issue)) == .work)
        #expect(PadSidebar.page(of: .machine(.mac)) == .machines)
        #expect(PadSidebar.page(of: .session(UUID())) == nil)
        #expect(PadSidebar.page(of: nil) == nil)
    }
}
