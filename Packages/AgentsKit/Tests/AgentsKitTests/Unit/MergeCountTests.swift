import Foundation
import Testing
@testable import AgentsKitCore

/// The merges a window counts to read its reports again (#9493, #10724).
@Suite("Merge count")
struct MergeCountTests {
    @Test func readsWhatTheHostSends() throws {
        let m = try JSONDecoder().decode(DaemonAPI.MergesChanged.self, from: Data("""
        {"changedBy":{"kind":"pr","ref":"github:alexec/agents#1234"},"projects":["p-one"]}
        """.utf8))
        #expect(m.changedBy.ref == "github:alexec/agents#1234")
        #expect(m.projects == ["p-one"])
    }

    /// A merge moves only its projects' windows; a host that does not say the projects moves
    /// every window.
    @Test func aMergeMovesOnlyItsProjectsCount() {
        let pr = DaemonAPI.LineageNode(kind: "pr", ref: "github:pull:a/ours#1")
        var count = MergeCount()
        count.heard(DaemonAPI.MergesChanged(changedBy: pr, projects: ["p-one"]))
        #expect(count.of(project: "p-one") == 1)
        #expect(count.of(project: "p-two") == 0)
        #expect(count.of(project: nil) == 1)
        count.heard(DaemonAPI.MergesChanged(changedBy: pr))
        #expect(count.of(project: "p-one") == 2)
        #expect(count.of(project: "p-two") == 1)
        #expect(count.of(project: nil) == 2)
    }
}
