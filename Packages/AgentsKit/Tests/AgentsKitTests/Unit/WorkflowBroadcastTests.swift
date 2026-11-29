import Foundation
import Testing
@testable import AgentsKitCore

@Suite("Labelled workflow status")
struct WorkflowBroadcastTests {
    @Test func readsBroadcastStatusFromTheWire() throws {
        let workflow = Workflow(workflowID: "disk", folder: URL(filePath: "/tmp/work/app"))
        let older = try JSONValue.encoding(WorkflowSummary(workflow: workflow))
        let existing = try older.decode(WorkflowSummary.self)
        #expect(existing.broadcastReachable == nil)
        #expect(existing.broadcasts == nil)

        let active: JSONValue = [
            "id": "A8EC064C-A4E9-4E41-8DEF-592E76707092",
            "startedAt": 900,
            "endsAt": 1800,
            "reachable": 6,
            "read": 4
        ]
        var next = try #require(older.objectValue)
        next["broadcasts"] = [active]
        next["broadcastReachable"] = 6
        next["broadcastsReadAt"] = 1000
        let ended = try #require(active.objectValue).merging([
            "endedAt": 950, "endedBy": "person", "endTold": 2
        ]) { _, newer in newer }
        next["lastEndedBroadcast"] = .object(ended)

        let read = try JSONValue.object(next).decode(WorkflowSummary.self)
        #expect(read.broadcastReachable == 6)
        #expect(read.broadcastsReadAt == Date(timeIntervalSinceReferenceDate: 1000))
        #expect(read.broadcasts?.first?.read == 4)
        #expect(read.lastEndedBroadcast?.endedBy == "person")
        #expect(read.lastEndedBroadcast?.endTold == 2)
    }
}
