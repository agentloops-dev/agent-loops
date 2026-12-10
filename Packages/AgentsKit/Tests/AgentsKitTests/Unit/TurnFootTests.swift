import Foundation
import Testing
@testable import AgentsKitCore

/// The foot line of a finished turn (#8742): how it ended, the time, the steps and the changes.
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

    @Test func aFinishedTurnSaysTheTimeTheStepsAndTheChanges() {
        let foot = TurnFoot.of(turn([(20, .agentMessage(messageID: "m", text: "Done.")), (250, changes(2))]), steps: 12)
        #expect(foot.ending == .finished)
        #expect(foot.details == ["4 min", "12 steps", "Changed 2 files"])
    }

    @Test func endingsComeFromTheTurnsStateLines() {
        #expect(TurnFoot.of(turn([(5, .stateChanged(.stopped, reason: .cancelled))]), steps: 0).ending
            == .stopped(.cancelled))
        #expect(TurnFoot.of(turn([(5, .stateChanged(.stopped, reason: .processDied))]), steps: 0).ending
            == .failed(.processDied))
        #expect(TurnFoot.of(turn([(5, .stateChanged(.waitingOnUser, reason: nil))]), steps: 0).ending == .waiting)
        #expect(TurnFoot.of(turn([(5, changes(1, undone: true))]), steps: 0).ending == .undone)
    }

    @Test func nothingToSayIsLeftOut() {
        let foot = TurnFoot.of(turn([]), steps: 0)
        #expect(foot.details.isEmpty)
        #expect(TurnFoot.of(turn([(1, .agentMessage(messageID: "m", text: "Hi"))]), steps: 1).details == ["1 s", "1 step"])
        #expect(TurnFoot.of(turn([(0.2, .agentMessage(messageID: "m", text: "Hi"))]), steps: 0).details.isEmpty)
    }

    @Test func durationsUseTheLargestTwoUnits() {
        #expect(TurnFoot.duration(38) == "38 s")
        #expect(TurnFoot.duration(60) == "1 min")
        #expect(TurnFoot.duration(3_600) == "1 h")
        #expect(TurnFoot.duration(3_900) == "1 h 5 min")
    }
}
