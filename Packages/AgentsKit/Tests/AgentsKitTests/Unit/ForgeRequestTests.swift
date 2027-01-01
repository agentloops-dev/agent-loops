import Foundation
import Testing
@testable import AgentsKitCore

/// A forge item in Needs you (#10725): the wire's `forge` decodes, the row's grey line says
/// repo#number and how far the checklist is, and its answers go as `requests/answer`'s.
@Suite("A forge item in Needs you")
struct ForgeRequestTests {
    private func decode(_ json: String) throws -> NeedRequest {
        try JSONValue.parse(Data(json.utf8)).decode(NeedRequest.self)
    }

    private let issue = #"""
    {"id":"6F9619FF-8B86-D011-B42D-00C04FC964FF","kind":"step","source":"forge","state":"open",
     "title":"Turn on the bot","detail":{},"folder":"file:///tmp/work/api","waiters":[],
     "askedAt":820317600,
     "forge":{"provider":"github","repo":"acme/api","item":"issue","number":42,
              "url":"https://github.com/acme/api/issues/42","label":"needs-human",
              "checklist":[{"text":"Install the app","done":true},{"text":"Approve it","done":false}],
              "seenAt":820317900}}
    """#

    @Test func anIssueDecodesWithItsChecklist() throws {
        let request = try decode(issue)
        let forge = try #require(request.forge)
        #expect(forge.place == "acme/api#42")
        #expect(forge.isAnswerable && !forge.isPullRequest)
        #expect(forge.openWord == "Open on GitHub")
        #expect(forge.checklist.map(\.done) == [true, false])
        #expect(request.line(asker: nil) == "Step for you · 1 of 2 steps done")
    }

    @Test func aPullRequestAndAnOutsideForge() throws {
        let pr = try decode(issue.replacingOccurrences(of: #""item":"issue""#, with: #""item":"pr""#)
            .replacingOccurrences(of: #""kind":"step""#, with: #""kind":"approve""#))
        #expect(pr.line(asker: nil) == "Approval · review requested")
        let gitlab = try decode(issue.replacingOccurrences(of: #""provider":"github""#, with: #""provider":"gitlab""#))
        #expect(gitlab.forge?.isAnswerable == false)
        #expect(gitlab.forge?.openWord == "Open")
    }

    @Test func itsAnswersGoAsTheWiresAnswers() throws {
        let id = UUID()
        let ticked = try JSONValue.encoding(DaemonAPI.RequestsAnswer(id: id, checklistDone: [1, 0]))
        #expect(ticked["answer"] == .object(["checklist": .object(["done": .array([.int(0), .int(1)])])]))
        let approve = try JSONValue.encoding(DaemonAPI.RequestsAnswer(id: id, review: .approve, note: "  "))
        #expect(approve["answer"] == .object(["approval": .object(["action": .string("approve")])]))
        let changes = try JSONValue.encoding(DaemonAPI.RequestsAnswer(id: id, review: .changes, note: "Fix the title"))
        #expect(changes["answer"]?["approval"]?["note"] == .string("Fix the title"))
    }
}
