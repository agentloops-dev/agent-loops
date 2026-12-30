@testable import AgentsKitCore
import Testing

/// #8748, #10366: the inspector opens over the chat when the chat's column is under 800 pt,
/// and the Changes pane steps through its changes with Previous Change and Next Change in words.
@Suite("Inspector layout")
struct InspectorLayoutTests {
    @Test(arguments: [320.0, 640.0, 799.0])
    func inAColumnUnderEightHundredItOpensOverTheChat(width: Double) {
        #expect(InspectorPlace.isOver(columnWidth: width))
    }

    @Test(arguments: [800.0, 1060.0, 1440.0])
    func inAColumnFromEightHundredItIsBesideTheChat(width: Double) {
        #expect(!InspectorPlace.isOver(columnWidth: width))
    }

    /// #10366: the default main window, 1240 pt, with its sidebar at any width it can be
    /// dragged to (220–380), has the inspector beside the chat.
    @Test(arguments: [220.0, 260.0, 380.0])
    func aDefaultWindowWithItsSidebarIsBesideTheChat(sidebar: Double) {
        #expect(!InspectorPlace.isOver(columnWidth: 1240 - sidebar))
    }

    /// A narrow main window, 900 pt with a 260 pt sidebar, still has the inspector over the chat.
    @Test func aNarrowWindowWithItsSidebarIsOverTheChat() {
        #expect(InspectorPlace.isOver(columnWidth: 900 - 260))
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
