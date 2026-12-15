import Foundation
import Testing
@testable import AgentsKitCore

/// The iPad's four columns (#9240, gate #9126): the list hides first, then the inspector opens
/// over the chat; the rail's items and presses; ⌃⌘S.
struct PadColumnsTests {
    @Test func thirteenInchLandscapeHasAllFourColumns() {
        #expect(PadColumns.layout(width: 1376, inspectorOpen: false) == .init(showsList: true, inspector: .closed))
        // The inspector takes half of what the chat and it have: (1376 − 72 − 320) / 2.
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true) == .init(showsList: true, inspector: .column(width: 492)))
    }

    @Test func elevenInchLandscapeKeepsTheListAndTheChatsLeastWidth() {
        // 1194 − 72 − 320 = 802: half is 401, and the chat keeps 401 ≥ 380.
        #expect(PadColumns.layout(width: 1194, inspectorOpen: true) == .init(showsList: true, inspector: .column(width: 401)))
    }

    @Test func elevenInchPortraitHidesTheListFirst() {
        // 834 − 72 − 320 = 442 holds the chat alone.
        #expect(PadColumns.layout(width: 834, inspectorOpen: false).showsList)
        // With the inspector, 442 cannot hold 380 and 320: the list hides, and 762 is split in half.
        #expect(PadColumns.layout(width: 834, inspectorOpen: true) == .init(showsList: false, inspector: .column(width: 381)))
    }

    @Test func theListHidesWhenTheChatWouldBeUnder380() {
        #expect(PadColumns.layout(width: 772, inspectorOpen: false).showsList)
        #expect(!PadColumns.layout(width: 771, inspectorOpen: false).showsList)
    }

    @Test func theInspectorOpensOverTheChatWhenEachCannotHave320() {
        // 72 + 320 + 320 = 712 is the least for a column.
        #expect(PadColumns.layout(width: 712, inspectorOpen: true).inspector == .column(width: 320))
        #expect(PadColumns.layout(width: 711, inspectorOpen: true) == .init(showsList: false, inspector: .overlay(width: 360)))
    }

    @Test func aDragStaysWithinAThirdEachWay() {
        // The room is 984: a third is 328, and the chat keeps max(380, 328).
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 900).inspector == .column(width: 604))
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 100).inspector == .column(width: 328))
        #expect(PadColumns.layout(width: 1376, inspectorOpen: true, preferredInspector: 450).inspector == .column(width: 450))
    }

    @Test func theRailHasTheSectionsTheRemoteDrawsInTheRailsOrder() {
        #expect(PadColumns.railSections() == [.sessions, .work, .workflows, .artifacts, .connectors, .machines, .reports, .status])
        #expect(PadColumns.railSections { _ in true } == ProjectWindowTitle.Section.allCases)
    }

    @Test func keyboardStepsThroughAvailableSectionsAndWraps() {
        #expect(PadColumns.stepSection(from: .workflows, forward: true) == .artifacts)
        #expect(PadColumns.stepSection(from: .artifacts, forward: true) == .connectors)
        #expect(PadColumns.stepSection(from: .machines, forward: false) == .connectors)
        #expect(PadColumns.stepSection(from: .status, forward: true) == .sessions)
        #expect(PadColumns.stepSection(from: .sessions, forward: false) == .status)
        #expect(SectionRail.keyNumber(of: .machines) == 6)
    }

    @Test func aPressWithTheListAColumnShowsTheSection() {
        let press = PadColumns.press(.work, chosen: .sessions, showsList: true, listOver: false)
        #expect(press == .init(section: .work, listOver: false))
    }

    @Test func aPressWithTheListHiddenSlidesItOver() {
        // Another section: its list over the chat.
        #expect(PadColumns.press(.machines, chosen: .sessions, showsList: false, listOver: false)
            == .init(section: .machines, listOver: true))
        #expect(PadColumns.press(.machines, chosen: .sessions, showsList: false, listOver: true)
            == .init(section: .machines, listOver: true))
        // The chosen one: in, then out.
        #expect(PadColumns.press(.sessions, chosen: .sessions, showsList: false, listOver: false).listOver)
        #expect(!PadColumns.press(.sessions, chosen: .sessions, showsList: false, listOver: true).listOver)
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

    @Test func aPickFromOutsideGoesToItsSection() {
        #expect(PadColumns.section(of: .session(UUID())) == .sessions)
        #expect(PadColumns.section(of: .machine(.mac)) == .machines)
        #expect(PadColumns.section(of: .runtimes) == .status)
        #expect(PadColumns.section(of: nil) == nil)
    }
}
