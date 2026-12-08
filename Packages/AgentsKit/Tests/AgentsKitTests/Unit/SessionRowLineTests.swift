import Testing
@testable import AgentsKitCore

/// A session row in the sidebar always has two lines (#8914).
@Suite("Session row line")
struct SessionRowLineTests {
    /// No line from the agent: the en dash holds the row's height, and VoiceOver skips it.
    @Test func noLineShowsThePlaceholder() {
        for report in [nil, "", "  \n"] as [String?] {
            let line = SessionRowLine(report)
            #expect(line == .placeholder)
            #expect(line.text == "–")
            #expect(!line.isSpoken)
        }
    }

    /// A line from the agent is drawn as it is, and read.
    @Test func aLineIsShownAsWritten() {
        let line = SessionRowLine("Fixed the build")
        #expect(line == .said("Fixed the build"))
        #expect(line.text == "Fixed the build")
        #expect(line.isSpoken)
    }
}
