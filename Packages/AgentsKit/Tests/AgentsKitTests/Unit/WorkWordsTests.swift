import Foundation
import Testing
@testable import AgentsKitCore

/// The words and chips an issue's row and page share (#6090, #9473), as the web page's `model/work.ts`.
@Suite("Work words")
struct WorkWordsTests {
    typealias Node = DaemonAPI.LineageNode
    let day = Date(timeIntervalSince1970: 1_793_000_000)

    func issue(_ n: Int) -> Node { Node(kind: "issue", ref: "github:alexec/Agents#\(n)") }

    func pr(_ n: Int, outcome: String? = nil, failed: Int? = nil, at: TimeInterval = 0, sessions: [UUID] = []) -> DaemonAPI.LineageCostNode {
        .init(node: Node(kind: "pr", ref: "github:alexec/Agents#\(n)"), banked: .init(), fixes: nil, outcome: outcome,
              failedChecks: failed, lastAt: day.addingTimeInterval(at), sessions: sessions.map { "session:\($0.uuidString)" })
    }

    func rollup(_ n: Int, usd: Decimal = 0, parts: [DaemonAPI.LineageCostNode] = []) -> DaemonAPI.LineageCostRollup {
        .init(node: issue(n), total: .init(cost: usd == 0 ? [:] : ["USD": usd]), parts: parts)
    }

    @Test func thePriorityChipReadsTheFieldNotALabel() {
        var item = DaemonAPI.ForgeItem(node: issue(1), title: "One", state: "open", updatedAt: day)
        item.labels = [.init(name: "priority:high")]
        #expect(WorkWords.priorityWords(item) == nil)
        for (value, words) in [("urgent", "Urgent"), ("high", "High"), ("medium", "Medium"),
                               ("low", "Low"), ("lowest", "Lowest")] {
            item.priority = value
            #expect(WorkWords.priorityWords(item) == words)
        }
    }

    @Test func priorityUsesTheForgeNameAndKeepsItThroughRollback() {
        var item = DaemonAPI.ForgeItem(node: issue(1), title: "One", state: "open", updatedAt: day)
        item.priority = "urgent"
        item.priorityName = "Blocker"
        let original = item
        let change = WorkChange.priority("lowest", name: "Trivial")

        #expect(WorkWords.priorityWords(item) == "Blocker")
        change.apply(to: &item)
        #expect(item.priority == "lowest")
        #expect(WorkWords.priorityWords(item) == "Trivial")
        change.restore(from: original, into: &item)
        #expect(item.priority == "urgent")
        #expect(WorkWords.priorityWords(item) == "Blocker")
    }

    /// #6090: the On hold chip reads `ForgeItem.onHold`, and its row does not draw the `on hold` label again.
    @Test func theOnHoldChipReadsTheFieldAndDropsItsLabel() {
        var item = DaemonAPI.ForgeItem(node: issue(1), title: "One", state: "open", updatedAt: day)
        item.labels = [.init(name: "On-Hold"), .init(name: "bug")]
        #expect(!WorkWords.onHold(item))
        #expect(WorkWords.labels(item.labels, onHold: false).map(\.name) == ["On-Hold", "bug"])
        item.onHold = true
        #expect(WorkWords.onHold(item))
        #expect(WorkWords.labels(item.labels, onHold: true).map(\.name) == ["bug"])
        #expect(WorkList.Row(item, on: .mac).onHold)
        #expect(WorkWords.onHoldWords == "On hold")
        #expect(WorkWords.onHoldHelp == "On hold: not picked up next")
    }

    /// #9473: a row with a priority chip does not draw its `priority:<p>` label again; other labels stay.
    @Test func thePriorityChipDropsItsLabel() {
        let labels: [DaemonAPI.ForgeLabel] = [.init(name: "Priority:High"), .init(name: "priority:low"), .init(name: "bug")]
        #expect(WorkWords.labels(labels, onHold: false).map(\.name) == ["Priority:High", "priority:low", "bug"])
        #expect(WorkWords.labels(labels, onHold: false, priority: "high").map(\.name) == ["priority:low", "bug"])
        #expect(WorkWords.labels(labels, onHold: false, priority: "none").map(\.name) == ["Priority:High", "priority:low", "bug"])
    }

    @Test func theSessionsOfAChildAreItsLinksThenItsCostsEachOnce() {
        let a = UUID(), b = UUID(), c = UUID()
        let link = DaemonAPI.LineageLink(from: Node(kind: "session", ref: "session:\(c.uuidString)"), to: issue(2), rel: "works-on",
                                         source: "label", at: day)
        let other = DaemonAPI.LineageLink(from: Node(kind: "session", ref: "session:\(UUID().uuidString)"), to: issue(3),
                                          rel: "works-on", source: "label", at: day)
        #expect(WorkWords.sessions(issue(2), links: [link, other], rollup: rollup(2, parts: [pr(10, sessions: [a, b]), pr(11, sessions: [a])]))
            == [c, a, b])
        #expect(WorkWords.sessions(issue(2), rollup: nil).isEmpty)
    }
}
