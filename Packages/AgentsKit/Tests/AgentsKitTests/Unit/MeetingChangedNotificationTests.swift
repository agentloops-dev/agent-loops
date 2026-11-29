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
}
