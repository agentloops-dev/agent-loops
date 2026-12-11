import AgentsKitCore
import Foundation
import Testing
@testable import Agents

/// Settings reads again only what a switch needs, and works out each value once (#9179;
/// findings 22 and 23 of #8750).
@Suite("Settings repeated reads")
struct SettingsRepeatedReadsTests {
    @Test("Only leaving a pane that edits a part that follows the person sets those parts")
    func followingPartsOnlyFromTheirPanes() {
        #expect(SettingsPane.editsFollowingParts == [.agentConfiguration, .connectors, .runtimes])
        #expect(!SettingsPane.editsFollowingParts.contains(.appearance))
        #expect(!SettingsPane.editsFollowingParts.contains(.machines))
    }

    @Test("Not Committed reads once for a folder while the sheet is open, and again after a failure")
    func notCommittedReadsOnce() {
        let here = FolderKey(host: .mac, folder: URL(filePath: "/p"))
        let there = FolderKey(host: .mac, folder: URL(filePath: "/q"))
        let read = FolderNotCommittedRead(key: here, reading: .init(isRepository: true, paths: [], more: 0))
        #expect(FolderNotCommittedRead.due(nil, for: here))
        #expect(!FolderNotCommittedRead.due(read, for: here))
        #expect(FolderNotCommittedRead.due(read, for: there))
        #expect(FolderNotCommittedRead.due(FolderNotCommittedRead(key: here, problem: "offline"), for: here))
    }
}
