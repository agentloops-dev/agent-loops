import Foundation
import Testing
@testable import AgentsKitCore

@Suite("Session search")
struct SessionQueryTests {
    private func agent(_ title: String, labels: [String]) -> Agent {
        Agent(runtimeID: "claude", cwd: URL(filePath: "/work/api"), title: title,
              labels: labels.map { SessionLabel(value: $0, owner: .person) })
    }

    @Test func workflowsMatchByName() {
        let nightly = WorkflowSummary(workflow: Workflow(workflowID: "nightly", folder: URL(filePath: "/work/api"),
                                                         name: "Nightly build"))
        #expect(SessionQuery("night").matches(nightly))
        #expect(SessionQuery("").matches(nightly))
        #expect(!SessionQuery("parser").matches(nightly))
        #expect(!SessionQuery("label:perf").matches(nightly))
        #expect(!SessionQuery("#12").matches(nightly))
    }

    /// Issue search uses refs, titles and Lineage. It also matches the remaining words.
    @Test func anIssueFindsItsSessions() {
        let onlyLabel = agent("Old parser session", labels: ["#12"])
        var linked = agent("Make parser fast", labels: [])
        let key = SessionRefKey(provider: "github", instance: "github.com", scopeKind: "repository",
                                scopeID: "o/r", itemKind: "issue", itemID: "12")
        linked.worksOn = [SessionWorkRef(ref: SessionRefInput(key: key), owner: .person, addedAt: Date())]
        let titled = agent("#12: Fix the build", labels: [])
        let longer = agent("#123: Another", labels: [])
        let lane = agent("Parser lane", labels: ["P#40"])
        let query = SessionQuery("#12", said: [:], onIssue: [lane.id: DaemonAPI.LineageNode(kind: "issue", ref: "github:o/r#13")])
        #expect(query.issue == 12 && query.text.isEmpty)
        #expect([linked, onlyLabel, titled, longer, lane].filter(query.matches).map(\.id) == [linked.id, titled.id, lane.id])
        #expect(SessionQuery("issue:#12 parser").matches(linked))
        #expect(!SessionQuery("issue:12 build").matches(linked))
        #expect(SessionQuery("P#12").issue == nil)
        #expect(SessionQuery("label:#12").issue == nil)
        #expect(SessionQuery.issue(in: "flaky #7") == 7)
    }

    @Test func legacyLabelSyntaxIsPlainText() {
        #expect(!SessionQuery("label:perf").matches(agent("Parser", labels: ["perf"])))
        #expect(SessionQuery("label:perf").matches(agent("Explain label:perf", labels: [])))
    }

    @Test func twoHundredSessionsStayCheap() {
        let all = (0..<200).map { index in
            agent(index.isMultiple(of: 50) ? "Parser \(index)" : "Session \(index)", labels: [])
        }
        let query = SessionQuery("parser")
        let start = ContinuousClock.now
        let found = all.filter(query.matches)
        #expect(found.count == 4)
        #expect(start.duration(to: .now) < .seconds(1))
    }
}
