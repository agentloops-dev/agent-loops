import Foundation
import Testing
@testable import AgentsKitCore

/// The sessions on Work's items, as `Web/test/work-sessions.test.mjs` has it on the web page.
@Suite("Work sessions")
struct WorkSessionsTests {
    typealias Node = DaemonAPI.LineageNode
    let day = Date(timeIntervalSince1970: 1_793_000_000)

    /// "lead" in the list gives the Lead persona (#9860); the rest are work refs' words (#9848).
    func agent(_ words: [String], state: AgentState, at: TimeInterval = 0) -> Agent {
        var a = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"))
        a.workOn(words)
        a.state = state
        a.createdAt = day.addingTimeInterval(at)
        return a
    }

    @Test func startingWorkMatchesTheFullIssueIdentity() throws {
        var running = agent(["#42"], state: .running)
        let target = try #require(running.worksOn?.first?.ref)
        var other = target
        other.key.scopeID = "another/repo"
        #expect(WorkSessions.hasActiveSession(on: [target], in: [running]))
        #expect(!WorkSessions.hasActiveSession(on: [other], in: [running]))
        other = target
        other.key.instance = "github.example"
        #expect(!WorkSessions.hasActiveSession(on: [other], in: [running]))
        running.state = .stopped
        #expect(!WorkSessions.hasActiveSession(on: [target], in: [running]))
    }

    @Test func aRowsSessionIsALiveOneLabelledWithTheItemOneThatNeedsYouFirst() {
        let issue = Node(kind: "issue", ref: "github:alexec/Agents#5453")
        let stopped = agent(["#5453"], state: .stopped, at: 900)
        let old = agent(["#5453"], state: .running, at: 100)
        let newer = agent(["#5453", "lane"], state: .starting, at: 200)
        let asks = agent(["#5453"], state: .waitingOnUser, at: 50)
        let other = agent(["#5454"], state: .running, at: 300)
        let pr = agent(["P#5453"], state: .running, at: 400)
        #expect(WorkSessions.workingSession(on: issue, in: [stopped, old, newer, other, pr])?.id == newer.id)
        #expect(WorkSessions.workingSession(on: issue, in: [old, asks, newer])?.id == asks.id)
        #expect(WorkSessions.workingSession(on: issue, in: [stopped, other, pr]) == nil)
        #expect(WorkSessions.workingSession(on: Node(kind: "pr", ref: "github:alexec/Agents#5453"), in: [old, pr])?.id == pr.id)
        let linear = agent(["ENG-5"], state: .running)
        #expect(WorkSessions.workingSession(on: Node(kind: "issue", ref: "linear:ENG-5"), in: [linear])?.id == linear.id)
        // The list's index by label (#9469) finds the same session for each item, in one pass.
        let all = [stopped, old, newer, asks, other, pr, linear]
        let byLabel = WorkSessions.working(all)
        for node in [issue, Node(kind: "pr", ref: "github:alexec/Agents#5453"), Node(kind: "issue", ref: "github:alexec/Agents#5454"),
                     Node(kind: "issue", ref: "linear:ENG-5"), Node(kind: "issue", ref: "github:alexec/Agents#1")] {
            #expect(byLabel[WorkSessions.itemLabel(node)]?.id == WorkSessions.workingSession(on: node, in: all)?.id)
        }
        #expect(byLabel["#5453"]?.id == asks.id)
        #expect(WorkSessions.itemLabel(Node(kind: "pr", ref: "gitlab:a/b!7")) == "P!7")
        #expect(WorkSessions.workingWords(.running) == "Working")
        #expect(WorkSessions.workingWords(.waitingOnUser) == "Needs you")
        #expect(WorkSessions.rowWords(.waitingOnUser) == "Waits for you")
        #expect(WorkSessions.rowWords(.running) == "Working")
    }
}
