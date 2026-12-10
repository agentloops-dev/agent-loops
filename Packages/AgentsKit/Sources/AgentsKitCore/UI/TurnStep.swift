import Foundation

/// ⌥↑ and ⌥↓ in the chat (#8582, #8747): the turn head to go to from where the reader is.
public enum TurnStep {
    /// How far over the top of the screen a turn is put when it is gone to.
    public static let lead: Double = 20

    /// Where to go: the head before the screen's top, or the first after it; nil for none.
    /// `tops` are the heads' tops in the transcript's own places, in order; `visibleTop` is
    /// where the screen starts. A head a point or two from where a go put it is the one
    /// already on show, not the next.
    public static func target<ID>(_ tops: [(id: ID, top: Double)], visibleTop: Double, back: Bool) -> ID? {
        let at = visibleTop + lead
        if back { return tops.last(where: { $0.top < at - 2 })?.id }
        return tops.first(where: { $0.top > at + 2 })?.id
    }
}
