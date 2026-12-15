import Foundation
import Testing
@testable import Agents

@Suite("Ask answer attempts")
struct AskAnswerAttemptTests {
    @Test func aFailedAnswerCanBeSentAgain() {
        var answer = AskAnswerAttempt()
        let began = answer.begin("allow", verb: "Approving…")
        #expect(began)
        #expect(answer.isSending)
        let second = answer.begin("deny", verb: "Denying…")
        #expect(!second)

        answer.finish("The host is offline.")
        #expect(answer.card == .failed("The host is offline."))
        #expect(answer.title("Allow", id: "allow") == "Allow Again")
        #expect(answer.title("Deny", id: "deny") == "Deny")
        let retried = answer.begin("allow", verb: "Approving…")
        #expect(retried)
        #expect(answer.title("Allow", id: "allow") == "Allow")
    }

    @Test func aSuccessfulAnswerStaysHeldUntilTheCardCloses() {
        var answer = AskAnswerAttempt()
        let began = answer.begin("submit", verb: "Sending…")
        #expect(began)
        answer.finish(nil)
        #expect(answer.card == .answering(verb: "Sending…"))
        let second = answer.begin("submit", verb: "Sending…")
        #expect(!second)
    }
}

@Suite("Settled asks")
struct AskSettlementsTests {
    @Test func aCloseElsewhereLeavesALine() {
        let id = UUID()
        var asks = AskSettlements()
        asks.update(from: [:], to: [id: "Choose an option"])
        #expect(asks.lines.isEmpty)

        asks.update(from: [id: "Choose an option"], to: [:])
        #expect(asks.lines[id] == "Choose an option")
        asks.dismiss(id)
        #expect(asks.lines.isEmpty)
    }

    @Test func aCloseDuringALocalSendOnlyLeavesALineIfThatSendFails() {
        let id = UUID()
        var asks = AskSettlements()
        asks.began(id)
        asks.update(from: [id: "Choose an option"], to: [:])
        #expect(asks.lines.isEmpty)

        asks.failed(id, title: "Choose an option", pending: false)
        #expect(asks.lines[id] == "Choose an option")
        asks.update(from: [:], to: [id: "Choose an option"])
        #expect(asks.lines.isEmpty)
    }

    @Test func aFailedSendWithAnOpenAskLeavesItOpen() {
        let id = UUID()
        var asks = AskSettlements()
        asks.began(id)
        asks.failed(id, title: "Choose an option", pending: true)
        #expect(asks.lines.isEmpty)

        asks.update(from: [id: "Choose an option"], to: [:])
        #expect(asks.lines[id] == "Choose an option")
    }
}
