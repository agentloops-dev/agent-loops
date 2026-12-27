import Foundation
import Testing
@testable import AgentsKitCore

/// The outer loop's line on a Work page (#3588): the health signal an issue reports. Releases and
/// deploys were removed (#10661).
@Suite("Pipeline")
struct PipelineTests {
    typealias Node = DaemonAPI.LineageNode
    let at = Date(timeIntervalSince1970: 1_793_000_000)

    let issue = Node(kind: "issue", ref: "github:alexec/Agents#10")
    let pr = Node(kind: "pr", ref: "github:alexec/Agents#12")
    let crash = Node(kind: "health", ref: "sentry:acme/4321")
    let bug = Node(kind: "issue", ref: "github:alexec/Agents#20")

    func link(_ from: Node, _ rel: String, _ to: Node) -> DaemonAPI.LineageLink {
        .init(from: from, to: to, rel: rel, source: "forge", at: at)
    }

    func words(_ steps: [Pipeline.Step]) -> [String] { steps.map(\.words) }

    @Test func aBugFromSentrySaysWhereItCameFrom() {
        let g = DaemonAPI.LineageGraph(nodes: [bug, crash, pr], links: [link(bug, "reports", crash), link(pr, "fixes", bug)])
        let steps = Pipeline.steps(of: bug, in: g)
        #expect(words(steps) == ["From Sentry issue 4321"])
        #expect(steps.map(\.url?.absoluteString) == ["https://sentry.io/organizations/acme/issues/4321/"])
        #expect(Pipeline.steps(of: pr, in: g).isEmpty)
    }

    @Test func nothingInReachIsNoLine() {
        #expect(Pipeline.steps(of: issue, in: .init(nodes: [issue])).isEmpty)
    }

    @Test func manyOfAKindNameTheFirstThreeAndCountTheRest() {
        let crashes = (1...5).map { Node(kind: "health", ref: "sentry:acme/\($0)") }
        let steps = Pipeline.steps(of: bug, in: DaemonAPI.LineageGraph(links: crashes.map { link(bug, "reports", $0) }))
        #expect(words(steps) == ["From Sentry issue 1", "From Sentry issue 2", "From Sentry issue 3", "2 more"])
        #expect(steps.last?.url == nil)
    }
}
