import Foundation

/// The pull request mark for a quiet session row, from its work refs and cached forge items.
public enum SessionPulls {
    public enum State: String, CaseIterable, Sendable {
        // The first state present determines the icon. Ready is an open pull request that can
        // merge now (#10249): green. Open is one that cannot yet: grey, as a draft is, in another grey.
        case ready, open, draft, merged

        fileprivate init?(_ item: DaemonAPI.ForgeItem) {
            guard item.node.kind == "pr" else { return nil }
            switch item.state {
            case "open":
                if item.draft == true { self = .draft } else { self = Self.canMerge(item) ? .ready : .open }
            case "merged": self = .merged
            default: return nil
            }
        }

        /// No conflicts, no check failing or running, and no review still needed (#10249). A forge
        /// that does not say whether it conflicts ("unknown", or nothing) cannot merge yet.
        static func canMerge(_ item: DaemonAPI.ForgeItem) -> Bool {
            guard item.mergeable == "mergeable" else { return false }
            if let checks = item.checks, checks != "passing", checks != "none" { return false }
            if let review = item.review, review == "changes_requested" || review == "review_required" { return false }
            return true
        }

        private var label: String { self == .ready ? "Ready to merge" : rawValue.capitalized }

        fileprivate func words(_ refs: [SessionRefInput]) -> String {
            let noun = refs.count == 1 ? "pull request" : "pull requests"
            let numbers = refs.map { SessionWorkRefs.item($0) }.joined(separator: ", ")
            return "\(label) \(noun) \(numbers)"
        }
    }

    public struct Mark: Equatable, Sendable {
        public let state: State
        public let words: String
    }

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
        refs.filter { kept[$0.key].map { $0.node.kind == "pr" && $0.state == "open" } ?? true }
    }


    /// The highest-priority state sets the icon. Help lists the requests by state.
    public static func mark(_ refs: [SessionRefInput], items: [SessionRefKey: DaemonAPI.ForgeItem]) -> Mark? {
        var groups: [State: [SessionRefInput]] = [:]
        for ref in refs {
            guard let item = items[ref.key], let state = State(item) else { continue }
            groups[state, default: []].append(ref)
        }
        guard let state = State.allCases.first(where: { groups[$0] != nil }) else { return nil }
        let words = State.allCases.compactMap { state in groups[state].map { state.words($0) } }
        return Mark(state: state, words: words.joined(separator: ". "))
    }
}
