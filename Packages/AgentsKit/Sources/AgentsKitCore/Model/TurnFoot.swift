import Foundation

/// The quiet line at the foot of a turn that did not simply finish (#8742, #10200): how it
/// ended and its changes. A turn that handed itself back has no foot (#10200): "Finished"
/// with the time it took and its steps said nothing the person wanted. No cost: the cost of
/// a turn is shown where money is looked for. The live turn has no foot, because the Now
/// card says what happens.
public struct TurnFoot: Hashable, Sendable {
    public enum Ending: Hashable, Sendable {
        /// The turn handed itself back.
        case finished
        /// Stopped: by the person, by its lead, by an admin, or for a reason that is not a
        /// failure. The reason says which.
        case stopped(EndedReason?)
        /// Stopped by a failure: a crash, or a cost or allowance limit (#8618).
        case failed(EndedReason?)
        /// It ended on a question for the person.
        case waiting
        /// Its changes were undone.
        case undone
    }

    public var ending: Ending
    /// How many files the turn changed, the ones not listed counted too.
    public var files: Int

    public init(ending: Ending, files: Int) {
        self.ending = ending
        self.files = files
    }

    /// The foot of a turn that is over, from what is in hand of it: its items, or, for a
    /// stored turn not fetched, its outcome.
    public static func of(_ turn: ChatTurn) -> TurnFoot {
        let items = turn.items.isEmpty ? (turn.storedOutcome ?? []) : turn.items
        var ending = Ending.finished
        var files = 0
        for item in items {
            guard case .entry(let entry) = item else { continue }
            switch entry.kind {
            case .stateChanged(.stopped, let reason):
                ending = isFailure(reason) ? .failed(reason) : .stopped(reason)
            case .stateChanged(.waitingOnUser, _):
                ending = .waiting
            case .stateChanged(.running, _), .stateChanged(.starting, _):
                ending = .finished
            case .turnChanged(let changes):
                files = changes.count
                if changes.undone != nil { ending = .undone }
            default:
                break
            }
        }
        return TurnFoot(ending: ending, files: files)
    }

    /// Whether the turn draws its foot: only when it did not simply finish (#10200).
    public var isShown: Bool { ending != .finished }

    /// A crash, and a cost or allowance limit that stopped the work: the design system says a
    /// limit that stopped the work is a failure (#8618). The transcript's state line agrees.
    public static func isFailure(_ reason: EndedReason?) -> Bool {
        switch reason {
        case .processDied, .daemonGone, .allowanceSpent, .costLimit: true
        default: false
        }
    }

    /// The parts after the ending: "Changed 2 files", or nothing.
    public var details: [String] {
        files > 0 ? [files == 1 ? "Changed 1 file" : "Changed \(files) files"] : []
    }
}
