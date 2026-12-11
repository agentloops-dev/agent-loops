import Foundation

/// Needs you at the top of Sessions (#8566, epic #8559): the request
/// cards (join, cap reached, channel link, secret offer, sign-in, lock, achievement, in #8557's
/// order), then the rows that wait, then Later. At most 3 cards show (2 in a window under 900 pt);
/// the rest fold under "N more requests" (#8581 card spec, #9332). During a search they show only
/// their title lines (#9332).
public enum NeedsYouCards {
    /// The most cards that show before the rest fold: 7 cards would push the rows off the list.
    public static let limit = 3

    /// Under this window height (pt) the cards would leave too few rows (#9332): at 800 pt a
    /// machine card and an achievement took 300 pt and left 7 rows.
    public static let shortHeight = 900.0

    /// The most cards that show in a window under `shortHeight`.
    public static let shortLimit = 2

    /// Whether a window this tall is short. 0 is not measured yet, so not short.
    public static func isShort(windowHeight: Double) -> Bool {
        windowHeight > 0 && windowHeight < shortHeight
    }

    /// The most cards that show before the rest fold, for a short window or not.
    public static func most(short: Bool) -> Int {
        short ? shortLimit : limit
    }

    /// While a search is on, the cards fold to their title lines (#9332), so the matches show
    /// near the top and not under the cards.
    public static func showsTitlesOnly(search: String) -> Bool {
        !search.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// The line in place of the group when nothing needs the person: quiet, not yellow, so the
    /// list does not move.
    public static let empty = "Nothing needs you now"

    /// The line that folds the cards again.
    public static let fewer = "Show fewer requests"

    /// `cards` split into the ones that show and how many fold. `showsAll`: the person opened
    /// "N more requests". `short`: the window is under `shortHeight`, so at most `shortLimit` show.
    public static func split<Card>(_ cards: [Card], showsAll: Bool, short: Bool = false) -> (shown: [Card], folded: Int) {
        let shows = most(short: short)
        guard !showsAll, cards.count > shows else { return (cards, 0) }
        return (Array(cards.prefix(shows)), cards.count - shows)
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
