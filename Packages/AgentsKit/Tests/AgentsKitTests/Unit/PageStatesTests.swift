import Testing
@testable import AgentsKitCore

/// The states of every page (#8775): refreshing, an offline machine.
@Suite("Page states")
struct PageStatesTests {
    @Test func readingCountsTheMachinesThatAnswered() {
        #expect(PageStateWords.reading(7, of: 12) == "Reading 7 of 12 machines…")
        #expect(PageStateWords.reading(0, of: 1) == "Reading 0 of 1 machine…")
        #expect(PageStateWords.reading(15, of: 12) == "Reading 12 of 12 machines…")
        #expect(PageStateWords.reading(-1, of: 3) == "Reading 0 of 3 machines…")
    }

    @Test func theStripSaysWhatIsMissing() {
        #expect(PageStateWords.missing(offline: ["gpu-01"], of: 4)
            == "Without gpu-01: it is offline. The chart has 3 of 4 machines.")
        #expect(PageStateWords.missing(offline: ["build-02", "gpu-01"], of: 4, what: "page")
            == "Without build-02 and gpu-01: they are offline. The page has 2 of 4 machines.")
        #expect(PageStateWords.missing(offline: ["a", "b", "c", "d"], of: 12)
            == "Without a, b and 2 more: they are offline. The chart has 8 of 12 machines.")
        #expect(PageStateWords.missing(offline: [], of: 4) == nil)
        #expect(PageStateWords.missing(offline: [""], of: 4) == nil)
    }
}
