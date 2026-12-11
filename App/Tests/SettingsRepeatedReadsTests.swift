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

    @Test("Your machines counts each machine's folders in one pass")
    func folderCounts() {
        let folders = [("/a", MachineRef.mac), ("/b", .mac), ("/c", MachineRef(rawValue: "devbox"))].map { path, host in
            var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: path)), name: path, exists: true,
                                                  lastActivityAt: Date(), counts: [:])
            summary.host = host
            return summary
        }
        let counts = YourMachinesWords.folderCounts(folders)
        #expect(counts[.mac] == 2)
        #expect(counts[MachineRef(rawValue: "devbox")] == 1)
        #expect(counts[MachineRef(rawValue: "other")] == nil)
    }
}
