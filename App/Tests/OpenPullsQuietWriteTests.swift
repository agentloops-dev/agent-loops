import AgentsKitCore
import Foundation
import Observation
import Synchronization
import Testing
@testable import Agents

/// #10079: each quiet sidebar row reads its pull requests as it comes into sight. A session with no
/// pull request writes nothing, so the other rows that read `openPulls` are not drawn again at each
/// scroll step of a 500-session list.
@Suite("Open pull requests write only a change")
@MainActor
struct OpenPullsQuietWriteTests {
    private func moves(_ model: AppModel, after change: () async -> Void) async -> Bool {
        let moved = Mutex(false)
        withObservationTracking { _ = model.openPulls } onChange: { moved.withLock { $0 = true } }
        await change()
        return moved.withLock { $0 }
    }

    @Test("A session with no pull request ref leaves the table and its readers alone")
    func noPullRequestWritesNothing() async {
        let model = AppModel(controlLink: nil, windowCopy: nil)
        let agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"), title: "No pull request")
        #expect(SessionPulls.turn(agent) == nil)
        #expect(await !moves(model) { await model.loadOpenPulls(agent) })
        #expect(model.openPulls[agent.id] == nil)
    }

    @Test("A session whose pull request words go away still clears them")
    func goneWordsAreCleared() async {
        let model = AppModel(controlLink: nil, windowCopy: nil)
        let agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"), title: "Merged")
        model.openPulls[agent.id] = "Open pull request PR #12"
        #expect(await moves(model) { await model.loadOpenPulls(agent) })
        #expect(model.openPulls[agent.id] == nil)
    }
}
