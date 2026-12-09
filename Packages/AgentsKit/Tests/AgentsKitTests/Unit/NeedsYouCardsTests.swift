import AgentsKitCore
import Testing

/// Needs you at the top of Sessions (#8566): at most 3 cards, the rest folded.
struct NeedsYouCardsTests {
    @Test func threeOrFewerAllShow() {
        let split = NeedsYouCards.split(["join", "cap", "offer"], showsAll: false)
        #expect(split.shown == ["join", "cap", "offer"])
        #expect(split.folded == 0)
    }

    @Test func moreThanThreeFoldInOrder() {
        let split = NeedsYouCards.split(["join", "cap", "link", "offer", "signin"], showsAll: false)
        #expect(split.shown == ["join", "cap", "link"])
        #expect(split.folded == 2)
        #expect(NeedsYouCards.more(split.folded) == "2 more requests")
        #expect(NeedsYouCards.more(1) == "1 more request")
    }

    @Test func openedShowsEvery() {
        let split = NeedsYouCards.split(["join", "cap", "link", "offer"], showsAll: true)
        #expect(split.shown.count == 4)
        #expect(split.folded == 0)
    }

    @Test func emptyOnlyWhenNothingWaits() {
        #expect(NeedsYouCards.isEmpty(cards: 0, settled: 0, rowsWait: false))
        #expect(!NeedsYouCards.isEmpty(cards: 1, settled: 0, rowsWait: false))
        #expect(!NeedsYouCards.isEmpty(cards: 0, settled: 1, rowsWait: false))
        #expect(!NeedsYouCards.isEmpty(cards: 0, settled: 0, rowsWait: true))
        #expect(NeedsYouCards.empty == "Nothing needs you now")
    }

    /// ⌘↩ never approves a join, a sign-in, a lock or a channel link (#8951).
    @Test func commandReturnSkipsWhatNeedsACodeCompared() {
        let pressed = NeedsYouCards.Kind.allCases.filter(\.takesCommandReturn)
        #expect(pressed == [.capReached, .secretOffer, .achievement])
    }

    /// Delete dismisses only a Notice (#8951).
    @Test func deleteDismissesOnlyNotices() {
        let dismissed = NeedsYouCards.Kind.allCases.filter(\.deleteDismisses)
        #expect(dismissed == [.capReached, .achievement])
        #expect(NeedsYouCards.dismissed == "Dismissed.")
        #expect(NeedsYouCards.dismissedAnnouncement == "Dismissed. Undo")
    }
}
