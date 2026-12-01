import Foundation
import Testing
@testable import AgentsKitCore

struct MeetingChangedNotificationTests {
    @Test func transcriptUpdateOmitsActionItems() throws {
        let id = UUID()
        let notification = Data("""
            {"meetingID":"\(id)","lastSeq":7}
            """.utf8)
        let change = try JSONDecoder().decode(DaemonAPI.MeetingChangedNotification.self, from: notification)

        #expect(change.meetingID == id)
        #expect(change.lastSeq == 7)
        #expect(change.actionItems.isEmpty)
    }

    @Test func agentActionItemOmitsPersonEdits() throws {
        let id = UUID()
        let notification = Data("""
            {
                "meetingID": "\(id)", "lastSeq": 7,
                "actionItems": [{
                    "id": "\(UUID())", "meetingID": "\(id)", "text": "Send the tickets",
                    "quote": "I will send the tickets", "segmentSeqs": [7],
                    "state": "proposed", "updatedAt": 812345678.5
                }]
            }
            """.utf8)
        let change = try JSONDecoder().decode(DaemonAPI.MeetingChangedNotification.self, from: notification)
        let item = try #require(change.actionItems.first)

        #expect(item.text == "Send the tickets")
        #expect(item.state == .proposed)
        #expect(item.editedByPerson.isEmpty)
    }
}
