@testable import AgentsKitCore
import Foundation
import Testing

/// The one person and the approval card's words (#994, #10657), and answers as the Go
/// control plane writes them.
struct PeopleTests {
    /// control/status's person carries their sign-ins (#10657): Settings ▸ Sign-in lists them.
    @Test func youCarriesYourSignIns() throws {
        let line = #"{"id":"owner","name":"Alex","localOwner":true,"signIns":[{"provider":"google","account":"a1","email":"a@example.com"}]}"#
        let you = try JSONDecoder().decode(DaemonAPI.ControlPerson.self, from: Data(line.utf8))
        #expect(you.localOwner == true)
        #expect(you.signIns?.map(\.provider) == ["google"])
        let older = try JSONDecoder().decode(DaemonAPI.ControlPerson.self, from: Data(#"{"id":"owner","name":"Alex","role":"admin"}"#.utf8))
        #expect(older.signIns == nil)
    }

    /// machines/deletePreview's work not pushed reads as one line.
    @Test func workNotPushedSaysWhatIsLost() throws {
        let line = #"{"folder":"file:///p","worktree":"file:///p-fix","branch":"agents/fix","ahead":2,"uncommitted":3}"#
        let work = try JSONDecoder().decode(DaemonAPI.UnpushedWork.self, from: Data(line.utf8))
        #expect(PeopleWords.unpushedWords(work) == "agents/fix (2 commits not pushed, changes not committed)")
    }

    @Test func theCardSaysWhoTheMachineIsFor() throws {
        let line = #"{"request":"r1","name":"studio","platform":"linux","code":"4F7-2KQ","expires":782654400,"for":"owner"}"#
        var request = try JSONDecoder().decode(DaemonAPI.JoinRequest.self, from: Data(line.utf8))
        #expect(request.forUser == "owner")
        #expect(PeopleWords.joinTitle(request, you: "owner") == "studio wants to join as you")
        request.forUser = "sam"
        request.forName = "Sam"
        #expect(PeopleWords.joinTitle(request, you: "owner") == "studio wants to join as Sam")
        request.forUser = ""
        #expect(PeopleWords.joinTitle(request, you: "owner") == "studio wants to join. It names no person.")
        #expect(PeopleWords.joinCode(request) == "Check that the machine shows 4F7-2KQ.")
        #expect(PeopleWords.platform("linux") == "Linux machine")
        let written = try JSONValue.encoding(request)
        #expect(written["for"]?.stringValue == "" && written["forUser"] == nil)
    }

    @Test func theQueueKeepsOneCardEachAndNoneOutOfTime() {
        let now = Date(timeIntervalSinceReferenceDate: 782_654_400)
        func request(_ id: String, _ minutes: Double) -> DaemonAPI.JoinRequest {
            .init(request: id, name: id, platform: "linux", code: "c", expires: now.addingTimeInterval(minutes * 60), forUser: "u")
        }
        var queue = JoinRequestQueue([request("a", 5), request("b", -1)])
        queue.add(request("a", 9))
        queue.add(request("c", 5))
        #expect(queue.requests.map(\.request) == ["a", "b", "c"])
        #expect(queue.open(at: now).map(\.request) == ["a", "c"])
        queue.remove("a")
        #expect(queue.open(at: now).map(\.request) == ["c"])
    }
}

/// The link card's and Control plane ▸ Channels' words (#1762).
@Suite("Channel link words")
struct ChannelLinkWordsTests {
    private let expires = Date(timeIntervalSinceReferenceDate: 812_345_678)

    @Test func askNamesTheIdentity() {
        let slack = DaemonAPI.ChannelLinkRequest(request: "r", channel: "slack", identity: "T1/U42", name: "@sam",
                                                 email: "sam@example.com", forUser: "sam", expires: expires)
        #expect(ChannelLinkWords.ask(slack) == "Link Slack user @sam to you?")
        #expect(ChannelLinkWords.detail(slack) == "T1/U42 · sam@example.com")
        let email = DaemonAPI.ChannelLinkRequest(request: "r", channel: "email", identity: "sam@example.com",
                                                 email: "sam@example.com", forUser: "sam", expires: expires)
        #expect(ChannelLinkWords.ask(email) == "Link the email address sam@example.com to you?")
        #expect(ChannelLinkWords.detail(email) == nil)
        let nobody = DaemonAPI.ChannelLinkRequest(request: "r", channel: "discord", identity: "1234", expires: expires)
        #expect(ChannelLinkWords.ask(nobody) == "Link Discord user 1234 to you?")
        #expect(ChannelLinkWords.explanation(nobody).hasPrefix("Approve lets"))
    }

    @Test func channelsHaveTheirOwnNames() {
        #expect(ChannelLinkWords.channel("googlechat") == "Google Chat")
        #expect(ChannelLinkWords.channel("whatsapp") == "WhatsApp")
        #expect(ChannelLinkWords.channel("matrix") == "Matrix")
    }

    @Test func aLinkSaysWhoseItIs() {
        let link = DaemonAPI.ChannelLink(channel: "slack", identity: "T1/U42", name: "@sam", user: "sam", userName: "Sam",
                                         approvedBy: "sam", approvedAt: expires)
        #expect(ChannelLinkWords.linkTitle(link) == "Slack user @sam")
        #expect(ChannelLinkWords.linkDetail(link, you: "sam") == "T1/U42 · linked to you")
        #expect(ChannelLinkWords.linkDetail(link, you: "alex") == "T1/U42 · linked to Sam")
        #expect(ChannelLinkWords.removeTitle(link) == "Unlink Slack user @sam?")
    }

    @Test func aQueueKeepsOneCardEach() {
        var queue = ChannelLinkRequestQueue()
        let request = DaemonAPI.ChannelLinkRequest(request: "r", channel: "slack", identity: "U1", expires: .distantFuture)
        queue.add(request)
        queue.add(request)
        #expect(queue.open().count == 1)
        queue.add(DaemonAPI.ChannelLinkRequest(request: "old", channel: "slack", identity: "U2", expires: .distantPast))
        #expect(queue.open().count == 1)
        queue.remove("r")
        #expect(queue.open().isEmpty)
    }

}
