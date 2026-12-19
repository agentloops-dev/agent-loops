import Foundation

/// A session's open pull requests, for its quiet sidebar row (#9943, flag `dot-rows`): the row
/// shows one pull request icon between the title and the dot while one of its pull request work
/// refs is open. From the session's work refs and the forge items the client keeps (Work's cache).
public enum SessionPulls {
    /// The session's pull request work refs.
    public static func refs(of agent: Agent) -> [SessionRefInput] {
        (agent.worksOn ?? []).map(\.ref).filter { $0.key.itemKind == "pullRequest" }
    }

    /// When the row reads its pull requests again: a change of refs or of the session's state
    /// (a turn that ends can merge one). Nil for a session with no pull request ref.
    public static func turn(_ agent: Agent) -> String? {
        let refs = refs(of: agent)
        guard !refs.isEmpty else { return nil }
        return ([agent.state.rawValue] + refs.map { "\($0.key.provider)/\($0.key.scopeID)/\($0.key.itemID)" })
            .joined(separator: " ")
    }

    /// The refs to read from the forge: one the client never read, or one it last saw open. A
    /// closed or merged copy does not open again on its own, so it is not read again.
    public static func toRead(_ refs: [SessionRefInput], kept: [SessionRefKey: DaemonAPI.ForgeItem]) -> [SessionRefInput] {
        refs.filter { kept[$0.key].map(isOpen) ?? true }
    }

    /// The refs whose item is open, in the session's order. A ref with no item is not shown.
    public static func open(_ refs: [SessionRefInput], items: [SessionRefKey: DaemonAPI.ForgeItem]) -> [SessionRefInput] {
        refs.filter { items[$0.key].map(isOpen) ?? false }
    }

    /// Whether a forge item is an open pull request (a draft too).
    public static func isOpen(_ item: DaemonAPI.ForgeItem) -> Bool {
        item.node.kind == "pr" && item.state == "open"
    }

    /// What the icon says, in the row's help tag and to VoiceOver: "Open pull request PR #12",
    /// "Open pull requests PR #12, PR #14". Nil for none.
    public static func words(_ open: [SessionRefInput]) -> String? {
        guard !open.isEmpty else { return nil }
        let items = open.map { SessionWorkRefs.item($0) }.joined(separator: ", ")
        return (open.count == 1 ? "Open pull request " : "Open pull requests ") + items
    }
}
