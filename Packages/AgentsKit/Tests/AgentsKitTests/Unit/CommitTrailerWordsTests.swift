import Foundation
import Testing
import AgentsKitCore

/// The Commit trailers group of Agents ▸ Agent Settings (#6373, #10659).
@Suite("Commit trailers words")
struct CommitTrailerWordsTests {
    private func trailer(_ key: String) throws -> CommitTrailerWords.Trailer {
        try #require(CommitTrailerWords.trailers.first { $0.key == key })
    }

    @Test func everyTrailerIsOnByDefaultButCost() {
        #expect(CommitTrailerWords.trailers.count == 11)
        #expect(CommitTrailerWords.trailers.filter { !$0.isOnByDefault }.map(\.key) == ["Cost"])
        #expect(CommitTrailerWords.trailers(.spend).map(\.key) == ["Cost", "Tokens", "Duration"])
        #expect(CommitTrailerWords.trailers.prefix(3).map(\.key) == ["Managed-by", "Runtime", "Model"])
    }

    /// #7174: Co-authored-by is the runtime's own line, and Made-by is gone, so neither has a switch.
    @Test func theRuntimesCoAuthorAndMadeByHaveNoSwitch() {
        let keys = CommitTrailerWords.trailers.map(\.key)
        #expect(!keys.contains("Co-authored-by"))
        #expect(!keys.contains("Made-by"))
    }

    @Test func theFolderComesBeforeYoursAndYoursBeforeTheDefault() throws {
        let cost = try trailer("Cost")
        #expect(!CommitTrailerWords.isOn(cost, yours: nil))
        let yours = DaemonAPI.AgentSettings(commitTrailers: ["Cost": .on])
        #expect(CommitTrailerWords.isOn(cost, yours: yours))
        #expect(!CommitTrailerWords.isOn(cost, yours: yours, folder: DaemonAPI.AgentSettings(commitTrailers: ["Cost": .off])))
        #expect(CommitTrailerWords.isOn(cost, yours: yours, folder: DaemonAPI.AgentSettings()))
    }

    @Test func settingATrailerKeepsTheKeysThisBuildDoesNotKnow() throws {
        let json = #"{"commitTrailers":{"Signed-off":"on","Cost":"off"}}"#
        let rules = try JSONDecoder().decode(DaemonAPI.AgentSettings.self, from: Data(json.utf8))
        let next = CommitTrailerWords.setting(rules, try trailer("Cost"), on: true)
        #expect(next.commitTrailers == ["Signed-off": .on, "Cost": .on])
        #expect(CommitTrailerWords.yours(try trailer("Cost"), in: next) == true)
        #expect(CommitTrailerWords.yours(try trailer("Tokens"), in: next) == nil)
    }

    @Test func thePreviewHasTheTrailersThatAreOnInTheBlocksOrder() {
        let lines = CommitTrailerWords.preview { $0.isOnByDefault }
        #expect(lines.count == 10)
        #expect(Array(lines.prefix(3)) == ["Managed-by: Agent Loops <noreply@agentloops.dev>", "Runtime: claude-code", "Model: opus-5-5"])
        #expect(!lines.contains { $0.hasPrefix("Cost:") })
        #expect(lines.last == "Duration: 47m")
    }

    @Test func thePreviewIsTheSquashBlockInTheDaemonsFormat() {
        // A branch commit gets Refs and no Approved-by, so the Preview is the squash's block (#6532).
        #expect(CommitTrailerWords.previewScope.hasPrefix("the squash commit of a pull request"))
        let lines = CommitTrailerWords.preview { _ in true }
        #expect(lines.contains("Fixes: #6334"))
        #expect(lines.contains("Approved-by: alexec"))
        #expect(lines.contains("Cost: $1.84"))
        #expect(lines.contains("Tokens: in=412.0k out=38.0k"))
        #expect(lines.contains("Duration: 47m"))
    }

    @Test func aFailedSaveSaysTheSwitchIsBack() throws {
        #expect(CommitTrailerWords.failed(try trailer("Requested-by"), wasOn: true, reason: "The Mac did not answer.")
            == "Not saved: The Mac did not answer. Requested-by is On again.")
    }
}
