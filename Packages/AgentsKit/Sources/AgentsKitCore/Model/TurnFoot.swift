import Foundation

/// The quiet line at the foot of a finished turn (#8742, behind `chat-sharpened`; the chat
/// spec #8582): how it ended, the time it took, its steps and its changes. No cost: the
/// cost of a turn is shown where money is looked for. The live turn has no foot, because
/// the Now card says what happens.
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
    /// From the person's message to the turn's last entry; nil under a second.
    public var took: TimeInterval?
    public var steps: Int
    /// How many files the turn changed, the ones not listed counted too.
    public var files: Int

    public init(ending: Ending, took: TimeInterval?, steps: Int, files: Int) {
        self.ending = ending
        self.took = took
        self.steps = steps
        self.files = files
    }

    /// The foot of a turn that is over, from what is in hand of it: its items, or, for a
    /// stored turn not fetched, its outcome. `steps` is the count the turn draws.
    public static func of(_ turn: ChatTurn, steps: Int) -> TurnFoot {
        let items = turn.items.isEmpty ? (turn.storedOutcome ?? []) : turn.items
        let entries = items.compactMap { item -> TranscriptEntry? in
            if case .entry(let entry) = item { return entry }
            return nil
        }
        var ending = Ending.finished
        var files = 0
        for entry in entries {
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
        var took: TimeInterval?
        // Under a second says nothing: a reply's entry is stamped when it starts.
        if case .entry(let ask)? = turn.ask, let last = entries.last?.at, last.timeIntervalSince(ask.at) >= 1 {
            took = last.timeIntervalSince(ask.at)
        }
        return TurnFoot(ending: ending, took: took, steps: steps, files: files)
    }

    /// A crash, and a cost or allowance limit that stopped the work: the design system says a
    /// limit that stopped the work is a failure (#8618). The transcript's state line agrees.
    public static func isFailure(_ reason: EndedReason?) -> Bool {
        switch reason {
        case .processDied, .daemonGone, .allowanceSpent, .costLimit: true
        default: false
        }
    }

    /// The parts after the ending, in order: "4 min", "12 steps", "Changed 2 files". A part
    /// with nothing to say is left out.
    public var details: [String] {
        var parts: [String] = []
        if let took { parts.append(Self.duration(took)) }
        if steps > 0 { parts.append(steps == 1 ? "1 step" : "\(steps) steps") }
        if files > 0 { parts.append(files == 1 ? "Changed 1 file" : "Changed \(files) files") }
        return parts
    }

    /// "38 s", "4 min", "1 h 5 min": the time taken, in the largest two units that say it.
    public static func duration(_ seconds: TimeInterval) -> String {
        let whole = max(0, Int(seconds.rounded()))
        if whole < 60 { return "\(whole) s" }
        let minutes = whole / 60
        if minutes < 60 { return "\(minutes) min" }
        let hours = minutes / 60, rest = minutes % 60
        return rest == 0 ? "\(hours) h" : "\(hours) h \(rest) min"
    }
}
