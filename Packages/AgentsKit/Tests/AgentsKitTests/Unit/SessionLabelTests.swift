import Foundation
import Testing
@testable import AgentsKitCore

/// Session labels went in #9848; what a word such as `#12` names is still read from its text.
@Suite("Session labels")
struct SessionLabelTests {
    @Test func kindComesFromTheTextAlone() {
        #expect(SessionLabel.kind(of: "#2958") == .issue)
        #expect(SessionLabel.kind(of: "ENG-4") == .issue)
        #expect(SessionLabel.kind(of: "P#2955") == .pullRequest)
        #expect(SessionLabel.kind(of: "Merged") == .finished)
        #expect(SessionLabel.kind(of: "archived") == .finished)
        #expect(SessionLabel.kind(of: "#12a") == .plain)
        #expect(SessionLabel.kind(of: "eng-4") == .plain)
        #expect(SessionLabel.kind(of: "bug") == .plain)
    }
}
