import Testing
@testable import AgentsKitCore

/// A host's runtime reads keep the newest answer (#8012): a read asked while an install
/// was going, and answered after the read asked when it ended, does not put "Installing" back.
@Suite("The order of a host's runtime reads")
struct RuntimeListReadsTests {
    @Test("A read answered in the order it was asked is kept")
    func inOrder() {
        var reads = RuntimeListReads<String>()
        let first = reads.ask("mac")
        let kept1 = reads.keeps(first, for: "mac")
        #expect(kept1)
        let second = reads.ask("mac")
        let kept2 = reads.keeps(second, for: "mac")
        #expect(kept2)
    }

    @Test("An older read answered after a newer one is dropped")
    func olderAnsweredLate() {
        var reads = RuntimeListReads<String>()
        let installing = reads.ask("mac")
        let installed = reads.ask("mac")
        let kept3 = reads.keeps(installed, for: "mac")
        #expect(kept3)
        let kept4 = reads.keeps(installing, for: "mac")
        #expect(!kept4)
    }

    @Test("Each host has its own order")
    func perHost() {
        var reads = RuntimeListReads<String>()
        let mac = reads.ask("mac")
        let server = reads.ask("server")
        let macAgain = reads.ask("mac")
        let kept5 = reads.keeps(macAgain, for: "mac")
        #expect(kept5)
        let kept6 = reads.keeps(mac, for: "mac")
        #expect(!kept6)
        let kept7 = reads.keeps(server, for: "server")
        #expect(kept7)
    }
}
