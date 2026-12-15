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

    /// At 800 pt with three cards (#9332), two show and one folds, so the list keeps its rows.
    @Test func shortWindowShowsTwo() {
        #expect(NeedsYouCards.isShort(windowHeight: 800))
        #expect(!NeedsYouCards.isShort(windowHeight: 900))
        #expect(!NeedsYouCards.isShort(windowHeight: 0))
        let short = NeedsYouCards.split(["machine", "account", "achievement"], showsAll: false,
                                        short: NeedsYouCards.isShort(windowHeight: 800))
        #expect(short.shown == ["machine", "account"])
        #expect(short.folded == 1)
        #expect(NeedsYouCards.more(short.folded) == "1 more request")
        let tall = NeedsYouCards.split(["machine", "account", "achievement"], showsAll: false,
                                       short: NeedsYouCards.isShort(windowHeight: 1000))
        #expect(tall.shown.count == 3)
        let opened = NeedsYouCards.split(["machine", "account", "achievement"], showsAll: true, short: true)
        #expect(opened.shown.count == 3)
    }

    /// A search folds the cards to their title lines (#9332), so its matches show near the top.
    @Test func searchShowsTitlesOnly() {
        #expect(NeedsYouCards.showsTitlesOnly(search: "build"))
        #expect(!NeedsYouCards.showsTitlesOnly(search: ""))
        #expect(!NeedsYouCards.showsTitlesOnly(search: "  "))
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
