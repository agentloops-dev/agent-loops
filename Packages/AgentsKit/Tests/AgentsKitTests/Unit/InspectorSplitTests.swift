@testable import AgentsKitCore
import Testing

/// #8903: the inspector opens on half the room beside the sidebar, and a drag stops when
/// the session or the inspector has a third of it.
@Suite("Inspector split")
struct InspectorSplitTests {
    @Test(arguments: [700.0, 1200.0, 2400.0])
    func theInspectorOpensOnHalfTheRoom(total: Double) {
        #expect(InspectorSplit.opening(inRoomOf: total) == total / 2)
    }

    @Test(arguments: [960.0, 1200.0, 2400.0])
    func eachSideKeepsAThird(total: Double) {
        // Dragged as far as it goes each way.
        let narrowest = InspectorSplit.clamp(0, inRoomOf: total)
        let widest = InspectorSplit.clamp(total * 10, inRoomOf: total)
        #expect(abs(narrowest - total / 3) < 0.001)
        #expect(abs((total - widest) - total / 3) < 0.001)
    }

    @Test func aWidthInsideTheLimitsIsKept() {
        #expect(InspectorSplit.clamp(500, inRoomOf: 1200) == 500)
        #expect(InspectorSplit.clamp(700, inRoomOf: 1200) == 700)
    }

    @Test func aWidthKeptFromAWiderWindowShrinksWithTheWindow() {
        // 1200 kept from a 1800 room is two-thirds; in a 1200 room it is held at 800.
        #expect(InspectorSplit.clamp(1200, inRoomOf: 1200) == 800)
    }

    @Test func theSessionsOldFloorNoLongerSqueezesTheInspector() {
        // Before #8903 the session kept 520 points, so in a 1200 room the inspector had
        // at most 680. Now it may have two-thirds.
        #expect(InspectorSplit.most(inRoomOf: 1200) == 800)
    }

    @Test func inANarrowRoomTheSessionKeepsRoomForItsPrompt() {
        // The prompt's one row needs about 307 points: in a 700 room the inspector stops
        // at 380, not at two-thirds (467), and still opens on half.
        #expect(InspectorSplit.most(inRoomOf: 700) == 380)
        #expect(InspectorSplit.opening(inRoomOf: 700) == 350)
        // It never has less than its own third.
        #expect(InspectorSplit.most(inRoomOf: 600) == 280)
        #expect(abs(InspectorSplit.most(inRoomOf: 450) - 150) < 0.001)
    }

    @Test(arguments: [443.0, 513.0, 553.0, 584.0, 599.0, 600.0, 744.0])
    func projectOverlayFitsWithTheSidebar(detail: Double) {
        let room = InspectorSplit.projectRoom(detailWidth: detail, overChat: true)
        #expect(InspectorSplit.fits(inRoomOf: room))
        #expect(InspectorSplit.most(inRoomOf: room) + 8 <= detail)
        #expect(InspectorSplit.projectRoom(detailWidth: detail, overChat: false) == detail)
        if detail >= 600 { #expect(room == detail) }
    }

    @Test func aRoomTooNarrowForThreeColumnsHasNoInspector() {
        #expect(!InspectorSplit.fits(inRoomOf: 599))
        #expect(InspectorSplit.fits(inRoomOf: 600))
        #expect(!InspectorSplit.fits(inRoomOf: 0))
    }
}
