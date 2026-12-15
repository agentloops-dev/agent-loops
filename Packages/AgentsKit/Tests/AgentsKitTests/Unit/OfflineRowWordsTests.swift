import Testing
@testable import AgentsKitCore

/// An offline row says it in words and `cloud-off`, never faded or red (#8620, #9236).
@Suite("An offline row, in words")
struct OfflineRowWordsTests {
    @Test func aSessionRowNamesTheMachineInTheTimesPlace() {
        #expect(OfflineRowWords.time(machine: "build-01") == "build-01 offline")
        #expect(OfflineRowWords.spoken(machine: "build-01") == "machine build-01 offline")
        #expect(OfflineRowWords.icon == "icloud.slash")
    }

    @Test func aMachineRowIsCloudOffOnlyWhileOffline() throws {
        let offline = try #require(OfflineRowWords.machineRow(MachineSetupWords.status(nil, online: false)))
        #expect(offline.icon == OfflineRowWords.icon)
        #expect(offline.words == "Offline")
        #expect(OfflineRowWords.machineRow(MachineSetupWords.status(nil, online: true)) == nil)
    }
}
