import Foundation
import Testing
@testable import AgentsKitCore

/// The lane board's leads, read by the Mac's lane lead card (#9991).
struct WorkLaneLeadDecodeTests {
    @Test func aLaneColumnReadsItsLeadAndFolder() throws {
        let json = """
        {"lanes":[{"ref":"github:lane:o/r#a","title":"A","issues":[],"incomplete":false,
        "lead":{"target":{"kind":"lane","ref":"github:lane:o/r#a"},"session":"6F0C1B4E-0000-4000-8000-000000000001",
        "machine":"m1","state":"queued","version":2,"updatedAt":"2026-12-20T10:00:00Z"},
        "folder":"file:///tmp/shop/"}],"resolving":false,"leadsUnavailable":false}
        """
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let board = try decoder.decode(DaemonAPI.WorkLaneBoard.self, from: Data(json.utf8))
        let lane = try #require(board.lanes.first)
        #expect(lane.lead?.state == "queued")
        #expect(lane.folder?.path.hasPrefix("/tmp/shop") == true)
        #expect(lane.host == nil)
    }

    @Test func theRequestAsksForLeadsOnlyWhenTold() throws {
        let plain = try JSONEncoder().encode(DaemonAPI.WorkLaneBoardRequest(project: "p"))
        #expect(!String(decoding: plain, as: UTF8.self).contains("leads"))
        let asked = try JSONEncoder().encode(DaemonAPI.WorkLaneBoardRequest(project: "p", leads: true))
        #expect(String(decoding: asked, as: UTF8.self).contains("\"leads\":true"))
    }
}
