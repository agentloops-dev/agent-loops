import Foundation
import Testing
@testable import AgentsKitCore

/// Event sources name the project leader and say whether it answers each connector's reads (#10633).
@Suite("Event source leader")
struct EventSourceLeaderTests {
    @Test func theAnswerCarriesTheLeaderAndEachReadState() throws {
        let json = Data("""
        {"connectors": [], "leader": {"machine": "Mac mini", "folder": "file:///work/agent-loops", "online": true},
         "eventSources": [
          {"topicId": "t1", "provider": "slack", "label": "#ops", "level": "platform", "owner": "Org", "state": "available", "read": "ready"},
          {"topicId": "t2", "provider": "whatsapp", "label": "+1", "level": "platform", "owner": "Org", "state": "waitingForLeader", "read": "noHistory"},
          {"topicId": "t3", "provider": "email", "label": "inbox", "level": "project", "owner": "Me", "state": "available"}
         ]}
        """.utf8)
        let answer = try JSONDecoder().decode(DaemonAPI.ProjectConnectors.self, from: json)
        #expect(answer.leader?.words == "Leader: Mac mini · agent-loops")
        let sources = try #require(answer.eventSources)
        #expect(sources.map(\.readWords) == [
            "Reads answered by the leader", "Reads unavailable: the leader holds no history", nil,
        ])
    }

    @Test func anOfflineLeaderSaysSoAndNoLeaderIsNamed() {
        let leader = DaemonAPI.ProjectEventLeader(machine: "Mac mini", folder: nil, online: false)
        #expect(leader.words == "Leader: Mac mini (offline)")
        #expect(DaemonAPI.ProjectEventLeader.noneWords == "No leader machine now")
        for (read, words) in [("noLeader", "Reads unavailable: no leader machine"),
                              ("leaderOffline", "Reads unavailable: the leader machine is offline"),
                              ("noCredential", "Reads unavailable: no credential on the leader")] {
            let source = DaemonAPI.ProjectConnectorEventSource(topicId: "t", provider: "slack", label: "l", level: "platform",
                                                               owner: "o", machine: nil, state: "unavailable", read: read)
            #expect(source.readWords == words)
        }
    }
}
