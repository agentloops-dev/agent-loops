import AgentsKitCore
import Testing

@Suite struct TurnStepTests {
    let heads: [(id: Int, top: Double)] = [(id: 1, top: 0), (id: 2, top: 500), (id: 3, top: 1200)]

    @Test func backGoesToTheHeadAboveTheScreen() {
        #expect(TurnStep.target(heads, visibleTop: 700, back: true) == 2)
    }

    @Test func forwardGoesToTheHeadBelowTheScreenTop() {
        #expect(TurnStep.target(heads, visibleTop: 700, back: false) == 3)
    }

    @Test func aHeadJustGoneToIsNotGoneToAgain() {
        // `goTo` put head 2 20 under the screen's top.
        #expect(TurnStep.target(heads, visibleTop: 480, back: true) == 1)
        #expect(TurnStep.target(heads, visibleTop: 480, back: false) == 3)
    }

    @Test func pastTheEndsThereIsNone() {
        #expect(TurnStep.target(heads, visibleTop: -20, back: true) == nil)
        #expect(TurnStep.target(heads, visibleTop: 1180, back: false) == nil)
    }
}
