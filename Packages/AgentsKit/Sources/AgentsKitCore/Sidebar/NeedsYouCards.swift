import Foundation

/// Needs you at the top of Sessions (#8566, epic #8559), behind `section-rail`: the request
/// cards (join, cap reached, channel link, secret offer, sign-in, lock, achievement, in #8557's
/// order), then the rows that wait, then Later. At most 3 cards show; the rest fold under "N
/// more requests" (#8581 card spec).
public enum NeedsYouCards {
    /// The most cards that show before the rest fold: 7 cards would push the rows off the list.
    public static let limit = 3

    /// The line in place of the group when nothing needs the person: quiet, not yellow, so the
    /// list does not move.
    public static let empty = "Nothing needs you now"

    /// The line that folds the cards again.
    public static let fewer = "Show fewer requests"

    /// `cards` split into the ones that show and how many fold. `showsAll`: the person opened
    /// "N more requests".
    public static func split<Card>(_ cards: [Card], showsAll: Bool) -> (shown: [Card], folded: Int) {
        guard !showsAll, cards.count > limit else { return (cards, 0) }
        return (Array(cards.prefix(limit)), cards.count - limit)
    }

    /// The line that shows the folded cards: "1 more request", "4 more requests".
    public static func more(_ folded: Int) -> String {
        folded == 1 ? "1 more request" : "\(folded) more requests"
    }

    /// Whether the line for "nothing needs you" shows: no card, no settled line and no row waits.
    public static func isEmpty(cards: Int, settled: Int, rowsWait: Bool) -> Bool {
        cards == 0 && settled == 0 && !rowsWait
    }

    /// The toast after a card is dismissed (#8951), with Undo for `ToastTime.undo`.
    public static let dismissed = "Dismissed."

    /// What VoiceOver says when that toast comes: the line, then that Undo is there.
    public static var dismissedAnnouncement: String { "\(dismissed) \(ArchiveUndo.undoLabel)" }

    /// A card's kind, for what a key does to it when it is picked (#8951, the #8581 spec's
    /// Keyboard).
    public enum Kind: Sendable, CaseIterable {
        case join, capReached, channelLink, secretOffer, signIn, lock, achievement

        /// ⌘↩ presses the card's primary, except on join, sign-in, lock and channel link: no key
        /// approves another device or person, or a code that nobody compared.
        public var takesCommandReturn: Bool {
            switch self {
            case .capReached, .secretOffer, .achievement: true
            case .join, .channelLink, .signIn, .lock: false
            }
        }

        /// Delete dismisses it: a Notice (cap reached, an achievement), which waits on nobody.
        public var deleteDismisses: Bool { self == .capReached || self == .achievement }
    }
}
