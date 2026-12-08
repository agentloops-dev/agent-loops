import Foundation
import Testing
@testable import AgentsKitCore

/// The sidebar row's time and the chat's "Last activity" read one moment (#8545).
@Suite("Last activity")
struct ActivityWordsLastActivityTests {
    private func agent(_ state: AgentState, lastActivity: Date) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"), state: state)
        agent.lastActivityAt = lastActivity
        return agent
    }

    /// A row says `lastActivity(of:)`; the quiet foot says the same moment, never a
    /// transcript entry's.
    @Test func quietFootSaysTheRowsMoment() {
        let at = Date(timeIntervalSince1970: 1_800_000_000)
        for state in [AgentState.waitingOnUser, .finished, .stopped] {
            let quiet = agent(state, lastActivity: at)
            #expect(ActivityWords.lastActivity(of: quiet) == at)
            #expect(ActivityWords.quietSince(quiet, footTaken: false) == ActivityWords.lastActivity(of: quiet))
        }
    }

    /// At work, starting, or with the foot taken by the Now card or coming back: no quiet line.
    @Test func noQuietLineWhileTheFootIsTaken() {
        let at = Date(timeIntervalSince1970: 1_800_000_000)
        #expect(ActivityWords.quietSince(agent(.running, lastActivity: at), footTaken: false) == nil)
        #expect(ActivityWords.quietSince(agent(.starting, lastActivity: at), footTaken: false) == nil)
        #expect(ActivityWords.quietSince(agent(.finished, lastActivity: at), footTaken: true) == nil)
    }
}
