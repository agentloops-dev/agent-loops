import Foundation

/// The sessions that work on Work's items (#5453), and the lead of an epic (#3265), of those
/// this app knows, as the web page's `model/workSessions.ts`.
public enum WorkSessions {
    /// The session that leads an epic, of those this app knows: labelled lead and the epic's short
    /// ref (#3265, or ENG-5 on Linear), as Start lead labels it; not archived; a live one first,
    /// then the newest.
    public static func lead(of epic: DaemonAPI.LineageNode, in agents: [Agent]) -> Agent? {
        let ref = WorkList.shortRef(epic.ref)
        return agents.filter { a in
            a.state != .archived && a.labels.contains { $0.value == "lead" } && a.labels.contains { $0.value == ref }
        }.max { a, b in
            a.state.holdsRuntime != b.state.holdsRuntime ? b.state.holdsRuntime : a.createdAt < b.createdAt
        }
    }

    /// The label a session that works on an item has (#5453): "#12" for an issue (ENG-5 on
    /// Linear), "P#12" for a pull request, as set_session_labels and Start Agent label it.
    public static func itemLabel(_ node: DaemonAPI.LineageNode) -> String {
        (node.kind == "pr" ? "P" : "") + WorkList.shortRef(node.ref)
    }

    /// The session that works on a row's item now (#5453), of those this app knows: labelled
    /// with the item's label and starting, running or waiting on a person. One that needs you
    /// first, then the newest; nil with none.
    public static func workingSession(on node: DaemonAPI.LineageNode, in agents: [Agent]) -> Agent? {
        let label = itemLabel(node)
        return agents.filter { a in a.state.holdsRuntime && a.labels.contains { $0.value == label } }.max(by: before)
    }

    /// The session that works on each item now, by the item's label (#9469): one pass over the sessions, so a list
    /// finds each row's by `itemLabel` and does not read every session a row. The same session `workingSession` finds.
    public static func working(_ agents: [Agent]) -> [String: Agent] {
        var out: [String: Agent] = [:]
        for a in agents where a.state.holdsRuntime {
            for label in Set(a.labels.map(\.value)) {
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
