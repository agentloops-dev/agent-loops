import Foundation

/// The sessions that work on Work's items (#5453), of those this app knows, as the web page's
/// `model/workSessions.ts`.
public enum WorkSessions {
    /// The word of a session's work ref on an item (#5453, #9848): "#12" for an issue (ENG-5 on
    /// Linear), "P#12" for a pull request.
    public static func itemLabel(_ node: DaemonAPI.LineageNode) -> String {
        (node.kind == "pr" ? "P" : "") + WorkList.shortRef(node.ref)
    }

    /// The session that works on a row's item now (#5453), of those this app knows: with a
    /// work ref on the item and starting, running or waiting on a person. One that needs you
    /// first, then the newest; nil with none.
    public static func workingSession(on node: DaemonAPI.LineageNode, in agents: [Agent]) -> Agent? {
        let label = itemLabel(node)
        return agents.filter { a in a.state.holdsRuntime && a.workRefWords().contains(label) }.max(by: before)
    }

    /// A start uses the full forge identity, including the repository and forge instance.
    public static func hasActiveSession(on refs: [SessionRefInput], in agents: [Agent]) -> Bool {
        let keys = Set(refs.map(\.key))
        return !keys.isEmpty && agents.contains { agent in
            agent.state.holdsRuntime && (agent.worksOn ?? []).contains { keys.contains($0.ref.key) }
        }
    }

    /// The session that works on each item now, by the item's label (#9469): one pass over the sessions, so a list
    /// finds each row's by `itemLabel` and does not read every session a row. The same session `workingSession` finds.
    public static func working(_ agents: [Agent]) -> [String: Agent] {
        var out: [String: Agent] = [:]
        for a in agents where a.state.holdsRuntime {
            for label in Set(a.workRefWords()) {
                if let had = out[label], !before(had, a) { continue }
                out[label] = a
            }
        }
        return out
    }

    /// Whether `a` comes before `b`: one that needs you last, then the newest last.
    private static func before(_ a: Agent, _ b: Agent) -> Bool {
        let asks = (a.state == .waitingOnUser, b.state == .waitingOnUser)
        return asks.0 != asks.1 ? asks.1 : a.createdAt < b.createdAt
    }

    /// A row's session in words (#5453): "Working", or "Needs you" when it waits on a person.
    public static func workingWords(_ state: AgentState) -> String {
        state == .waitingOnUser ? "Needs you" : "Working"
    }

    /// The same mark on a work item row (#8584, #8762): "Waits for you", the row's only yellow, or "Working".
    public static func rowWords(_ state: AgentState) -> String {
        state == .waitingOnUser ? "Waits for you" : "Working"
    }
}
