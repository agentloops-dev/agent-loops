import Foundation

/// The outer loop in reach of an issue (#3588, spec 3579-outer-loop), as one line of links under
/// its title on its Work page, from one `lineage/walk`: the health signal an issue reports, such
/// as the Sentry issue a bug came from. Releases and deploys were removed (#10661). No pipeline
/// screen: the pipeline is in Lineage's data and this line.
public enum Pipeline {
    public typealias Node = DaemonAPI.LineageNode

    /// How far its walk goes: issue to health is 1 link.
    public static let depth = 1
    /// The most of one kind the line names; the rest are "2 more".
    public static let most = 3

    /// One stage on the line: its words, and its address outside Agents; nil for "2 more".
    public struct Step: Hashable, Sendable {
        public var node: Node?
        public var words: String
        public var url: URL?

        public init(node: Node?, words: String, url: URL?) {
            self.node = node
            self.words = words
            self.url = url
        }
    }

    /// The line's stages; empty when the walk reached none.
    public static func steps(of node: Node, in g: DaemonAPI.LineageGraph) -> [Step] {
        guard node.kind == "issue" else { return [] }
        var seen = Set<Node>()
        let reported = g.links.filter { $0.rel == "reports" && $0.to.kind == "health" && $0.from == node }.map(\.to)
            .filter { seen.insert($0).inserted }
        return capped(reported) { "From \(words($0))" }
    }

    /// "Sentry issue 4321": a health signal's name.
    static func words(_ n: Node) -> String {
        let (scheme, id) = split(n.ref)
        let last = id.split(separator: "/").last.map(String.init) ?? id
        return scheme == "sentry" ? "Sentry issue \(last)" : "\(scheme) \(last)"
    }

    /// Where a stage is outside Agents: a Sentry issue on sentry.io, else the forge's page.
    public static func url(_ n: Node) -> URL? {
        let (scheme, id) = split(n.ref)
        guard n.kind == "health", scheme == "sentry" else { return WorkList.url(n) }
        let parts = id.split(separator: "/", maxSplits: 1)
        guard parts.count == 2 else { return nil }
        return URL(string: "https://sentry.io/organizations/\(parts[0])/issues/\(parts[1])/")
    }

    /// A ref's scheme and the rest, in the old form (#4800): the words and addresses are made from it.
    private static func split(_ full: String) -> (scheme: String, id: String) {
        let ref = WireRef.legacy(full)
        let parts = ref.split(separator: ":", maxSplits: 1)
        return parts.count == 2 ? (String(parts[0]), String(parts[1])) : ("", ref)
    }

    private static func capped(_ nodes: [Node], _ words: (Node) -> String) -> [Step] {
        let named = nodes.prefix(most).map { Step(node: $0, words: words($0), url: url($0)) }
        return nodes.count > most ? named + [Step(node: nil, words: "\(nodes.count - most) more", url: nil)] : named
    }
}
