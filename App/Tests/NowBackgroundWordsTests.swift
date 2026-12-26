import Testing

@testable import Agents

/// The working line's count of background work (#10518): none says nothing, one is singular.
@Suite struct NowBackgroundWordsTests {
    @Test func none() { #expect(NowWords.backgroundDetail(0) == nil) }
    @Test func one() { #expect(NowWords.backgroundDetail(1) == "1 background task") }
    @Test func two() { #expect(NowWords.backgroundDetail(2) == "2 background tasks") }
}
