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

    /// A row says `lastActivity(of:)`, in every state: the foot reads the same moment.
    @Test func lastActivityIsTheAgentsRecord() {
        let at = Date(timeIntervalSince1970: 1_800_000_000)
        for state in [AgentState.running, .starting, .waitingOnUser, .finished, .stopped] {
            #expect(ActivityWords.lastActivity(of: agent(state, lastActivity: at)) == at)
        }
    }

    /// The foot shows at all times (#1564): "just now" under a minute, also while it works.
    @Test func footSaysJustNowUnderAMinute() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        #expect(ActivityWords.quiet(since: now.addingTimeInterval(-30), startedAt: now.addingTimeInterval(-40), now: now)
            == "Last activity just now · started just now")
        #expect(ActivityWords.quiet(since: now.addingTimeInterval(-30), startedAt: now.addingTimeInterval(-7200), now: now)
            == "Last activity just now · started 2 hours ago")
    }
}
