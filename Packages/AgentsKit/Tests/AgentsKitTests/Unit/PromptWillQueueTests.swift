import Foundation
import Testing
@testable import AgentsKitCore

/// #7853: an agent held only by a question takes the person's message now, as the answer,
/// so the prompt bar says Send, not Queue.
@Suite("A prompt while a question is open goes now")
struct PromptWillQueueTests {
    private func agent(_ state: AgentState) -> Agent {
        Agent(id: UUID(), runtimeID: "claude", cwd: URL(filePath: "/tmp/work/api"), title: "Fix the widget", state: state)
    }

    private func question(for agent: Agent, secret: ElicitationRequest.Secret? = nil) -> ElicitationRequest {
        let property = ElicitationSchema.Property(name: "question_0", title: "Where?",
                                                  kind: .string(format: nil, minLength: nil, maxLength: nil, choices: nil))
        return ElicitationRequest(agentID: agent.id, message: "Where should it go?",
                                  mode: .form(ElicitationSchema(properties: [property])), secret: secret)
    }

    private func permission(for agent: Agent) -> PermissionRequest {
        PermissionRequest(agentID: agent.id, toolCall: ToolCall(title: "rm -rf build"), options: [])
    }

    @Test func aQuestionSends() {
        let waiting = agent(.waitingOnUser)
        #expect(!AgentsModel.willQueue(waiting, permissions: [], elicitations: [question(for: waiting)]))
    }

    @Test func aPermissionQueues() {
        let waiting = agent(.waitingOnUser)
        #expect(AgentsModel.willQueue(waiting, permissions: [permission(for: waiting)], elicitations: [question(for: waiting)]))
        #expect(AgentsModel.willQueue(waiting, permissions: [permission(for: waiting)], elicitations: []))
    }

    @Test func aSecretQueues() {
        let waiting = agent(.waitingOnUser)
        let ask = question(for: waiting, secret: .init(name: "OPENAI_API_KEY"))
        #expect(AgentsModel.willQueue(waiting, permissions: [], elicitations: [ask]))
    }

    @Test func anotherAgentsQuestionQueues() {
        let waiting = agent(.waitingOnUser)
        #expect(AgentsModel.willQueue(waiting, permissions: [], elicitations: [question(for: agent(.waitingOnUser))]))
    }

    @Test func aRunningTurnQueues() {
        let running = agent(.running)
        #expect(AgentsModel.willQueue(running, permissions: [], elicitations: [question(for: running)]))
    }
}
