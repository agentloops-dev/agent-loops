import Foundation
import Testing
import AgentsKitCore

/// Allow, Ask or Off for each tool of a connector (#4099).
@Suite("Connector tool levels")
struct ConnectorToolWordsTests {
    @Test func aToolsDefaultIsAskWhenItWritesAndAllowWhenItReads() {
        let writes = DaemonAPI.MCPToolRow(name: "create_issue", writes: true, level: .ask)
        let reads = DaemonAPI.MCPToolRow(name: "get_issue", writes: false, level: .allow)
        #expect(ConnectorToolWords.defaultLevel(writes, writes: nil) == .ask)
        #expect(ConnectorToolWords.defaultLevel(writes, writes: .off) == .off)
        #expect(ConnectorToolWords.defaultLevel(reads, writes: .off) == .allow)
        let capped = DaemonAPI.MCPToolRow(name: "get_issue", writes: false, level: .ask, cap: .ask)
        #expect(ConnectorToolWords.defaultLevel(capped, writes: nil) == .ask)
        #expect(ConnectorToolWords.byDefault(.ask) == "Default (Ask)")
    }

    @Test func aLayerKeepsItsConnectorToolsThroughASave() throws {
        let json = #"{"connectorTools":{"github":{"writes":"ask","tools":{"delete_repo":"off"}}},"sandbox":"on"}"#
        let rules = try JSONDecoder().decode(DaemonAPI.PolicyRules.self, from: Data(json.utf8))
        #expect(rules.connectorTools?["github"]?.tools?["delete_repo"] == .off)
        let again = try JSONDecoder().decode(DaemonAPI.PolicyRules.self, from: JSONEncoder().encode(rules))
        #expect(again == rules)
    }

    @Test func anUnknownLevelReadsAsAsk() throws {
        let level = try JSONDecoder().decode([DaemonAPI.ConnectorToolLevel].self, from: Data(#"["never","off"]"#.utf8))
        #expect(level == [.ask, .off])
        #expect(PolicyLayersWords.ruleTitle("connectorTools") == "Connector tools")
    }

    @Test func aUserGrantSaysWhyItIsRefusedNow() throws {
        let grant = try JSONDecoder().decode(DaemonAPI.UserConnectorGrant.self, from: Data(
            #"{"id":"g","connector":"notes","callers":["ann"],"operations":["read"],"leader":{"machine":"m1"}}"#.utf8))
        #expect(ConnectorToolWords.userGrantLine(grant) == "Callers: ann · Tools: read")
        let shared = try JSONDecoder().decode(DaemonAPI.UserConnectorGrant.self, from: Data(
            #"{"id":"g","connector":"notes","owner":"me","callers":["me","ann"],"operations":["read"],"leader":{"machine":"m1"},"members":[{"person":"ann","machine":"a1"},{"person":"ann","machine":"a2"}]}"#.utf8))
        #expect(ConnectorToolWords.userGrantLine(shared, names: ["ann": "Ann"]) == "Callers: You, Ann (2 machines) · Tools: read")
        func answer(_ leader: String?) throws -> DaemonAPI.UserConnectorGrants {
            let body = leader.map { #","leader":{"machine":"\#($0)","generation":1}"# } ?? ""
            return try JSONDecoder().decode(DaemonAPI.UserConnectorGrants.self, from: Data(
                #"{"revision":1,"grants":[]\#(body)}"#.utf8))
        }
        #expect(ConnectorToolWords.userGrantRefusal(grant, in: try answer("m1")) == nil)
        #expect(ConnectorToolWords.userGrantRefusal(grant, in: try answer(nil))?.contains("no leader machine") == true)
        #expect(ConnectorToolWords.userGrantRefusal(grant, in: try answer("m2"))?.contains("another machine leads") == true)
    }

    @Test func aRefusedCallSaysWhyInPlainWords() throws {
        let answer = try JSONDecoder().decode(DaemonAPI.UserConnectorGrants.self, from: Data(
            #"{"revision":1,"grants":[],"refusals":[{"at":1800000000,"connector":"notes","tool":"read","reason":"ended"},{"at":1800000000,"connector":"notes","reason":"other"},{"at":1800000000,"connector":"notes","reason":"leader-offline"}]}"#.utf8))
        let lines = (answer.refusals ?? []).map(ConnectorToolWords.userRefusalLine)
        try #require(lines.count == 3)
        #expect(lines[0].hasSuffix("notes · read · The grant had ended."))
        #expect(lines[1].contains("not from a chat session"))
        #expect(lines[2].hasSuffix("The leader machine was offline."))
    }

    @Test func aCallRefusedForThePinSaysHowToPin() throws {
        let answer = try JSONDecoder().decode(DaemonAPI.OwnerLockPins.self, from: Data(
            #"{"pins":[],"refusals":[{"at":1800000000,"person":"ola","connector":"mail","reason":"no-pin"},{"at":1800000000,"person":"ola","connector":"mail","reason":"wrong-pin"}]}"#.utf8))
        let lines = (answer.refusals ?? []).map { ConnectorToolWords.lockPinRefusalLine($0, owner: "Ola") }
        try #require(lines.count == 2)
        #expect(lines[0].hasSuffix("mail · you have not pinned Ola's fingerprint. Ask Ola for it and pin it above."))
        #expect(lines[1].contains("has another fingerprint than the one you pinned"))
    }

    @Test func aCallApprovalNamesTheIdentityToolAndDestination() throws {
        let approval = try JSONDecoder().decode(DaemonAPI.UserConnectorCallApproval.self, from: Data(
            #"{"id":"a","connector":"mail","caller":"ann","operation":"send","destination":"bob@example.com","status":"pending","requested":788000000}"#.utf8))
        #expect(ConnectorToolWords.callApprovalLine(approval) == "ann · send · bob@example.com · Waiting for your approval")
    }

    @Test func typedToolNamesSplitAtCommasAndSpacesWithoutRepeats() {
        #expect(ConnectorToolWords.userGrantTools("send, read  send,\nlist") == ["send", "read", "list"])
        #expect(ConnectorToolWords.userGrantTools(" , ").isEmpty)
    }

    @Test func leaderChoicesAreAnsweringMachinesWithAFolderThisOneFirst() throws {
        func machine(_ id: String, _ name: String, _ state: String) throws -> DaemonAPI.ControlMachine {
            let json = #"{"id":"\#(id)","name":"\#(name)","platform":"darwin","version":"1","state":"\#(state)","reach":"direct"}"#
            return try JSONDecoder().decode(DaemonAPI.ControlMachine.self, from: Data(json.utf8))
        }
        func folder(_ id: String) throws -> DaemonAPI.ProjectFolder {
            let json = #"{"machine":"\#(id)","folder":"file:///x","name":"x"}"#
            return try JSONDecoder().decode(DaemonAPI.ProjectFolder.self, from: Data(json.utf8))
        }
        let machines = [try machine("a", "Air", "online"), try machine("b", "Build box", "online"),
                        try machine("c", "Cloud", "offline"), try machine("d", "Desk", "online")]
        let folders = [try folder("a"), try folder("b"), try folder("c")]
        let choices = ConnectorToolWords.leaderChoices(folders: folders, machines: machines, first: MachineRef(rawValue: "b"))
        #expect(choices.map(\.name) == ["Build box", "Air"])
    }

    @Test func anEndDateIsTheLastSecondOfTheDay() {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        let day = Date(timeIntervalSinceReferenceDate: 86_400 * 100)
        let end = ConnectorToolWords.grantEnd(day, calendar: calendar)
        #expect(end.timeIntervalSince(day) == 86_399)
    }

    @Test func aMemberMachineShowsItsNameAndFingerprintInGroupsOfFour() throws {
        let machine = try JSONDecoder().decode(DaemonAPI.UserConnectorMemberMachine.self, from: Data(
            #"{"id":"h-2","name":"Sam's Mac","fingerprint":"0123456789abcdef0123456789abcdef"}"#.utf8))
        #expect(ConnectorToolWords.memberMachineLine(machine) == "Sam's Mac · 0123 4567 89ab cdef 0123 4567 89ab cdef")
        let unnamed = try JSONDecoder().decode(DaemonAPI.UserConnectorMemberMachine.self, from: Data(
            #"{"id":"h-3","name":"","fingerprint":"abcd"}"#.utf8))
        #expect(ConnectorToolWords.memberMachineLine(unnamed) == "h-3 · abcd")
    }

    @Test func aPinnedFingerprintReadsInGroupsAndOnlyFullHexIsTaken() {
        let root = String(repeating: "ab12", count: 16)
        #expect(ConnectorToolWords.fingerprintGroups(root).split(separator: " ").count == 16)
        #expect(ConnectorToolWords.lockRootInput(ConnectorToolWords.fingerprintGroups(root).uppercased()) == root)
        #expect(ConnectorToolWords.lockRootInput(String(repeating: "ab:", count: 32)) == String(repeating: "ab", count: 32))
        #expect(ConnectorToolWords.lockRootInput("abcd") == nil)
        #expect(ConnectorToolWords.lockRootInput(String(repeating: "zz", count: 32)) == nil)
    }
}
