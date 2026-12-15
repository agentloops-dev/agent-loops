import AgentsKitCore
import Foundation
import Testing

/// Each turn's "#n" counts the person's asks from the session's start, not from the first
/// turn in hand (#9202).
struct ChatTurnNumbersTests {
    private func turn(_ text: String, from: PromptOrigin = .person) -> ChatTurn {
        let ask = TranscriptEntry(kind: .userMessage(text, from: from))
        return ChatTurn(id: ask.id, ask: .entry(ask), items: [])
    }

    @Test func aPagedChatNumbersOnFromThePromptsBefore() {
        let turns = [turn("Fix the build"), turn("Now the tests")]
        let numbers = SessionPrompts.numbers(of: turns, earlier: 26)
        #expect(turns.map { numbers[$0.id] } == [27, 28])
    }

    @Test func onlyThePersonsAsksAreNumbered() {
        let turns = [turn("Fix the build"), turn("Resumed", from: .app), turn("Now the tests")]
        let numbers = SessionPrompts.numbers(of: turns, earlier: 0)
        #expect(turns.map { numbers[$0.id] } == [1, nil, 2])
    }
}
