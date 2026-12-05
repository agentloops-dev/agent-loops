import Foundation
import Testing
@testable import AgentsKitCore

/// The part of a long transcript the Mac holds (#8536).
@Suite("Meeting window")
struct MeetingWindowTests {
    static func lines(_ seqs: ClosedRange<Int64>, _ text: String = "words") -> [DaemonAPI.MeetingSegment] {
        seqs.map { DaemonAPI.MeetingSegment(seq: $0, source: "mic", audioStart: Double($0), audioEnd: Double($0) + 1,
                                            text: text, speakerIndex: nil, speakerSettled: true) }
    }

    /// Reads every earlier page as the Mac does, as a 6,000-line meeting's store answers them.
    @Test func everyEarlierPageReachesTheFirstLineAndStaysBounded() throws {
        var window = MeetingWindow()
        window.mergeRead(Self.lines(5_601...6_000))
        #expect(window.earlier(lastSeq: 6_000) == 5_600)
        var reads = 0
        while let read = window.earlierRead {
            reads += 1
            #expect(read.limit <= MeetingWindow.page)
            window.mergeEarlier(Self.lines((read.after + 1)...(read.after + Int64(read.limit))))
            #expect(window.segments.count <= MeetingWindow.held)
            let seqs = window.segments.map(\.seq)
            #expect(zip(seqs, seqs.dropFirst()).allSatisfy { $0 + 1 == $1 })
        }
        #expect(reads == 28)
        #expect(window.first == 1)
        #expect(window.earlier(lastSeq: 6_000) == 0)
        #expect(!window.isAtEnd)
        #expect(window.later(lastSeq: 6_000) == 5_000)
    }

    @Test func aLooseWindowTakesCorrectionsButNoNewWords() throws {
        var window = MeetingWindow()
        window.mergeRead(Self.lines(1_001...1_400))
        for _ in 0..<4 {
            let read = try #require(window.earlierRead)
            window.mergeEarlier(Self.lines((read.after + 1)...(read.after + Int64(read.limit))))
        }
        #expect(!window.isAtEnd)
        #expect(window.last == 1_200)
        window.mergeRead(Self.lines(1_150...1_450, "settled"))
        #expect(window.last == 1_200)
        #expect(window.segments.last?.text == "settled")
        #expect(window.segments.first?.text == "words")
    }

    @Test func laterPagesComeBackToTheEndAndFollowIt() {
        var window = MeetingWindow()
        window.mergeRead(Self.lines(1_001...1_400))
        while let read = window.earlierRead {
            window.mergeEarlier(Self.lines((read.after + 1)...(read.after + Int64(read.limit))))
        }
        #expect(window.last == 1_000)
        var last = window.last ?? 0
        while !window.isAtEnd {
            let through = min(last + Int64(MeetingWindow.page), 1_400)
            window.mergeLater(Self.lines((last + 1)...through), more: through < 1_400)
            #expect(window.segments.count <= MeetingWindow.held)
            last = window.last ?? 0
        }
        #expect(!window.isBrowsing)
        #expect(window.last == 1_400)
        #expect(window.segments.count == MeetingWindow.kept)
        window.mergeRead(Self.lines(1_401...1_410))
        #expect(window.last == 1_410)
        #expect(window.segments.count == MeetingWindow.kept)
    }

    @Test func aFollowingWindowKeepsTheLastLines() {
        var window = MeetingWindow()
        window.mergeRead(Self.lines(1...300))
        window.mergeRead(Self.lines(301...700))
        #expect(window.first == 301)
        #expect(window.isAtEnd)
        #expect(window.earlierRead?.after == 100)
        #expect(window.earlierRead?.limit == 200)
    }
}
