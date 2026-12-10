@testable import AgentsKitCore
import Testing

/// #8748: the inspector opens over the chat under 1060 pt, and the Changes pane steps through
/// its changes with Previous Change and Next Change in words.
@Suite("Inspector layout")
struct InspectorLayoutTests {
    @Test(arguments: [700.0, 860.0, 1059.0])
    func underTenSixtyItOpensOverTheChat(width: Double) {
        #expect(InspectorPlace.isOver(windowWidth: width))
    }

    @Test(arguments: [1060.0, 1440.0])
    func fromTenSixtyItIsBesideTheChat(width: Double) {
        #expect(!InspectorPlace.isOver(windowWidth: width))
    }

    @Test func beforeTheFirstStepNextGoesToTheFirst() {
        let steps = ChangeSteps(count: 3, current: nil)
        #expect(steps.words == "3 changes")
        #expect(!steps.hasPrevious)
        #expect(steps.hasNext)
        #expect(steps.next == 0)
    }

    @Test func inTheMiddleBothGo() {
        let steps = ChangeSteps(count: 3, current: 1)
        #expect(steps.words == "Change 2 of 3")
        #expect(steps.hasPrevious && steps.hasNext)
        #expect(steps.previous == 0)
        #expect(steps.next == 2)
    }

    @Test func onTheLastNextIsOff() {
        let steps = ChangeSteps(count: 3, current: 2)
        #expect(steps.words == "Change 3 of 3")
        #expect(!steps.hasNext)
    }

    @Test func oneChangeIsSaidInTheSingular() {
        #expect(ChangeSteps(count: 1, current: nil).words == "1 change")
    }

    @Test func aStepPastTheEndIsForgotten() {
        // The file lost an edit since the last step: no "Change 4 of 2".
        let steps = ChangeSteps(count: 2, current: 3)
        #expect(steps.current == nil)
        #expect(steps.words == "2 changes")
    }

    @Test func noChangesHasNoNext() {
        #expect(!ChangeSteps(count: 0, current: nil).hasNext)
    }
}
