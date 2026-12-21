import Foundation

/// A session under a lead (#7539, spec 7535): the tree a client draws and the words, the same
/// on each client. Agents set a session's parent; no client offers a control for it (#10092).
/// The daemon checks each placement (`Go/internal/agentsd/parents.go`).
public enum SessionParents {
    /// A live lead: the Lead persona or a lead target (#9860).
    public static func isLead(_ agent: Agent) -> Bool {
        agent.state != .archived && LeadProgress.isLead(agent)
    }

    /// The session this one is under in the tree: its parent when one is set (none when the
    /// parent says the top), else its starter.
    public static func effectiveParent(of agent: Agent) -> UUID? {
        if let parent = agent.parent { return parent.id }
        return agent.startedByAgent
    }

    /// The held sessions of one host, each under its effective parent.
    public struct Index: Sendable {
        public let byID: [UUID: Agent]
        private let under: [UUID: [UUID]]

        public init(_ agents: [Agent]) {
            byID = Dictionary(agents.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            var under: [UUID: [UUID]] = [:]
            var seen: Set<UUID> = []
            for agent in agents where seen.insert(agent.id).inserted {
                if let parent = SessionParents.effectiveParent(of: agent), parent != agent.id {
                    under[parent, default: []].append(agent.id)
                }
            }
            self.under = under
        }

        /// The sessions right under this one, any state: O(children), with no walk (#7978).
        public func children(of id: UUID) -> [Agent] { (under[id] ?? []).compactMap { byID[$0] } }

        public func parent(of id: UUID) -> UUID? { byID[id].flatMap(SessionParents.effectiveParent) }

        /// The sessions under this one, at every level, any state; each once.
        public func descendants(of id: UUID) -> [Agent] {
            var found: [Agent] = []
            var seen: Set<UUID> = [id]
            var next = under[id] ?? []
            while let child = next.popLast() {
                guard seen.insert(child).inserted else { continue }
                if let agent = byID[child] { found.append(agent) }
                next.append(contentsOf: under[child] ?? [])
            }
            return found.sorted { $0.createdAt < $1.createdAt }
        }
    }

    /// A session's title as the words name it.
    public static func title(_ agent: Agent) -> String {
        let trimmed = agent.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? "Untitled" : trimmed
    }

    // MARK: Words (the wireframes' part 7)

    /// A session's lead, said under its row: "Under Billing page".
    public static func under(_ lead: String) -> String { "Under \(lead)" }

    /// VoiceOver on a row: ", under Billing page, level 3".
    public static func accessibilityPlace(lead: String?, level: Int) -> String {
        [lead.map { "under \($0)" }, "level \(level)"].compactMap { $0 }.joined(separator: ", ")
    }

    /// A row's help when its parent is not its starter.
    public static func help(lead: String?, starter: String?) -> String? {
        guard let lead else { return nil }
        return [under(lead), starter.map { "started by \($0)" }].compactMap { $0 }.joined(separator: " · ")
    }
}
