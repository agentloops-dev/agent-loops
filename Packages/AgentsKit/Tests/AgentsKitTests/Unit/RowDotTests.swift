import Foundation
import Testing
@testable import AgentsKitCore

/// The session row's dot (#9835, flag `dot-rows`): the six states of the epic's table (#9832).
@Suite("Row dot")
struct RowDotTests {
    private func agent(_ state: AgentState, report outcome: WorkOutcome? = nil,
                       endedReason: EndedReason? = nil) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"),
                          state: state, endedReason: endedReason)
        agent.report = outcome.map { WorkReport(outcome: $0, message: "Status", at: Date()) }
        return agent
    }

    private func dot(_ agent: Agent, offline: Bool = false, listening: Bool = false) -> RowDot {
        RowDot.session(agent, group: agent.group(), isOffline: offline, isListening: listening)
    }

    @Test func workingIsBlue() {
        #expect(dot(agent(.running)) == .working)
        #expect(dot(agent(.starting)) == .working)
    }

    @Test func aQuestionIsYellow() {
        #expect(dot(agent(.waitingOnUser)) == .attention)
    }

    @Test func askingToBeArchivedIsYellow() {
        var asking = agent(.finished, report: .done, endedReason: .endTurn)
        asking.archiveRequest = .requested(at: Date())
        #expect(dot(asking) == .attention)
    }

    @Test func doneIsGreen() {
        #expect(dot(agent(.finished, report: .done, endedReason: .endTurn)) == .done)
    }

    @Test func queuedAndPausedAreGrey() {
        #expect(dot(agent(.queued)) == .idle)
        #expect(dot(agent(.stopped, endedReason: .cancelled)) == .idle)
    }

    @Test func aCrashIsRed() {
        #expect(dot(agent(.stopped, endedReason: .processDied)) == .failed)
        #expect(dot(agent(.stopped, endedReason: .runtimeError)) == .failed)
    }

    @Test func archivedAndOfflineAreARing() {
        #expect(dot(agent(.archived)) == .gone)
        #expect(dot(agent(.running), offline: true) == .gone)
    }

    @Test func listeningIsBlue() {
        #expect(dot(agent(.finished, report: .done, endedReason: .endTurn), listening: true) == .working)
    }
}
