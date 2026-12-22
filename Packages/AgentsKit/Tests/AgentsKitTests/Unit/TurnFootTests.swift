import Foundation
import Testing
@testable import AgentsKitCore

/// The foot line of a turn (#8742, #10200): how it ended and the changes, and none for a
/// turn that simply finished.
@Suite("A turn's foot")
struct TurnFootTests {
    private let start = Date(timeIntervalSince1970: 1_000_000)

    private func turn(_ kinds: [(TimeInterval, TranscriptEntry.Kind)]) -> ChatTurn {
        let ask = TranscriptEntry(at: start, kind: .userMessage("Fix the tests"))
        let items = kinds.map { TranscriptItem.entry(TranscriptEntry(at: start.addingTimeInterval($0), kind: $1)) }
        return ChatTurn(id: ask.id, ask: .entry(ask), items: items)
    }

    private func changes(_ count: Int, undone: Bool = false) -> TranscriptEntry.Kind {
        let id = UUID()
        return .turnChanged(TurnChanges(turn: id, files: (0..<count).map { TurnChangedFile(path: "f\($0)", state: .modified) },
                                        undone: undone ? TurnUndo(turn: id, putBack: []) : nil))
    }

    @Test func aFinishedTurnHasNoFoot() {
        let foot = TurnFoot.of(turn([(20, .agentMessage(messageID: "m", text: "Done.")), (3_540, changes(2))]))
        #expect(foot.ending == .finished)
        #expect(!foot.isShown)
    }

    @Test func aStoppedTurnSaysItsChangesButNotTheTimeOrTheSteps() {
        let foot = TurnFoot.of(turn([(250, changes(2)), (260, .stateChanged(.stopped, reason: .cancelled))]))
        #expect(foot.isShown)
        #expect(foot.details == ["Changed 2 files"])
    }

    @Test func endingsComeFromTheTurnsStateLines() {
        #expect(TurnFoot.of(turn([(5, .stateChanged(.stopped, reason: .cancelled))])).ending == .stopped(.cancelled))
        #expect(TurnFoot.of(turn([(5, .stateChanged(.stopped, reason: .processDied))])).ending == .failed(.processDied))
        #expect(TurnFoot.of(turn([(5, .stateChanged(.waitingOnUser, reason: nil))])).ending == .waiting)
        #expect(TurnFoot.of(turn([(5, changes(1, undone: true))])).ending == .undone)
    }

    @Test func nothingToSayIsLeftOut() {
        #expect(TurnFoot.of(turn([(5, .stateChanged(.waitingOnUser, reason: nil))])).details.isEmpty)
    }
}
