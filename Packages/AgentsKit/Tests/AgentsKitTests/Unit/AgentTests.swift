import Foundation
import Testing
@testable import AgentsKitCore

@Suite("Agent record")
struct AgentTests {
    /// A host from before #9848 still sends labels: the record reads, and they are kept only as
    /// a field this build does not know, as any other is.
    @Test func labelsFromAnOldHostStillRead() throws {
        let agent = Agent(runtimeID: "claude", cwd: URL(filePath: "/tmp/folder"))
        var record = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(agent))
            as? [String: Any])
        record["labels"] = [["value": "perf", "owner": "person", "addedAt": 0]]
        let read = try JSONDecoder().decode(Agent.self, from: JSONSerialization.data(withJSONObject: record))
        #expect(read.runtimeID == "claude")
    }

    @Test func aFutureFieldIsKept() throws {
        let agent = Agent(runtimeID: "claude", cwd: URL(filePath: "/tmp/folder"))
        var record = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(agent))
            as? [String: Any])
        record["aFutureField"] = "still here"
        let read = try JSONDecoder().decode(Agent.self,
                                             from: JSONSerialization.data(withJSONObject: record))
        let written = try #require(JSONSerialization.jsonObject(with: JSONEncoder().encode(read))
            as? [String: Any])
        #expect(written["aFutureField"] as? String == "still here")
    }
}
