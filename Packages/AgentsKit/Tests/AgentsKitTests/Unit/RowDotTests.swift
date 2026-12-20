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

/// The other sidebar lists' dots (#9836, flag `dot-rows`): workflows, machines and Welcome's projects.
@Suite("Row dot: workflows, machines, projects")
struct OtherRowDotTests {
    private func summary(archived: Bool = false, running: Bool = false, enabled: Bool = true,
                         approval: Bool = false, problem: WorkflowProblem? = nil,
                         overLimit: WorkflowLimit? = nil) -> WorkflowSummary {
        var workflow = Workflow(workflowID: "nightly", folder: URL(fileURLWithPath: "/tmp/work"))
        workflow.problem = problem
        return WorkflowSummary(workflow: workflow, isArchived: archived, isEnabled: enabled,
                               overLimit: overLimit, isRunning: running,
                               awaitingApproval: approval ? WorkflowApproval(digest: "abc", isNew: true) : nil)
    }

    @Test func aWorkflowSaysItsState() {
        #expect(RowDot.workflow(summary()) == .idle)
        #expect(RowDot.workflow(summary(enabled: false)) == .disabled)
        #expect(RowDot.workflow(summary(enabled: false)).words == "Disabled")
        #expect(RowDot.workflow(summary(running: true)) == .working)
        #expect(RowDot.workflow(summary(approval: true)) == .attention)
        #expect(RowDot.workflow(summary(overLimit: .folder)) == .attention)
        #expect(RowDot.workflow(summary(problem: .unreadable("Bad file"))) == .failed)
        #expect(RowDot.workflow(summary(enabled: false, approval: true)) == .disabled)
        #expect(RowDot.workflow(summary(archived: true, enabled: false)) == .gone)
    }

    @Test func aMachineSaysItsOwnState() {
        #expect(RowDot.machine(.online, failed: false, needsYou: false) == .done)
        #expect(RowDot.machine(.online, failed: false, needsYou: true) == .attention)
        #expect(RowDot.machine(.busy, failed: false, needsYou: false) == .working)
        #expect(RowDot.machine(.stopped, failed: false, needsYou: false) == .idle)
        #expect(RowDot.machine(.offline, failed: false, needsYou: false) == .gone)
        #expect(RowDot.machine(.offline, failed: true, needsYou: false) == .failed)
        #expect(RowDot.machine(.attention, failed: false, needsYou: false) == .attention)
    }

    @Test func aProjectSaysItsMostUrgentSession() {
        #expect(RowDot.project(working: 0, needsYou: 0, isOffline: false) == .idle)
        #expect(RowDot.project(working: 2, needsYou: 0, isOffline: false) == .working)
        #expect(RowDot.project(working: 2, needsYou: 1, isOffline: false) == .attention)
        #expect(RowDot.project(working: 2, needsYou: 1, isOffline: true) == .gone)
    }
}

extension OtherRowDotTests {
    @Test func theControlPlaneRowIsGoneWhenNotReached() {
        #expect(ControlPlaneMachine.rowDot(nil, reached: false) == .gone)
        #expect(ControlPlaneMachine.rowDot(nil, reached: true) == .done)
    }
}
