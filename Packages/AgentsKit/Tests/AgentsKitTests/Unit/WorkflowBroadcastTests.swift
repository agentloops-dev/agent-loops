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

/// A labelled workflow's row and deadline say what happens (#7889).
@Suite("Labelled workflow words")
struct WorkflowBroadcastWordsTests {
    @Test func aLabelledWorkflowSaysWhoItMessages() {
        var workflow = Workflow(workflowID: "standup", folder: URL(filePath: "/tmp/work/app"),
                                settings: WorkflowSettings(permissionMode: "plan"))
        #expect(workflow.summary.contains("in a new agent"))
        workflow.to = WorkflowTo(labels: ["ops", "oncall"], notLabels: ["bot"])
        #expect(workflow.summary == "\(Workflow.byHandSummary), to sessions labelled ops and oncall, not labelled bot")
        workflow.to = WorkflowTo(labels: [])
        #expect(workflow.summary == "\(Workflow.byHandSummary), to the sessions it matches")
    }

    @Test func aNextDayDeadlineSaysItsDay() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try #require(TimeZone(identifier: "UTC"))
        let start = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 1, hour: 22)))
        var broadcast = WorkflowBroadcastStatus(id: UUID(), startedAt: start, endsAt: start.addingTimeInterval(3600),
                                                reachable: 1, read: 0)
        let sameDay = broadcast.endsAtWords(calendar: calendar)
        #expect(sameDay == broadcast.endsAt.formatted(date: .omitted, time: .shortened))
        broadcast.endsAt = start.addingTimeInterval(24 * 3600)
        let nextDay = broadcast.endsAtWords(calendar: calendar)
        #expect(nextDay == broadcast.endsAt.formatted(date: .abbreviated, time: .shortened))
        #expect(nextDay != start.formatted(date: .omitted, time: .shortened))
    }
}
