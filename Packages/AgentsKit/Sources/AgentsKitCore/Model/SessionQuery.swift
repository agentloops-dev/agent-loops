import Foundation

/// A search by text, issue number or both.
public struct SessionQuery: Hashable, Sendable {
    /// The issue the search names (#3899): `#3465`, `issue:#3465` or `issue:3465`, as a word of its own.
    public var issue: Int?
    public var text: String
    /// The sessions whose prompts or replies hold the words, as their hosts found them
    /// (`agents/said`, #1585): they match as their title would.
    public var said: [UUID: String] = [:]
    /// The sessions a host matched for these words (`SessionSearchFinds.found`, #9212): they
    /// match as their title would.
    public var found: Set<UUID> = []
    /// The sessions Lineage links to the issue, to its sub-issues or to their PRs, as found by their hosts
    /// (`lineage/sessions`, #3899).
    public var onIssue: [UUID: DaemonAPI.LineageNode] = [:]

    public init(_ input: String, said: [UUID: String], found: Set<UUID> = [],
                onIssue: [UUID: DaemonAPI.LineageNode] = [:]) {
        self.init(input)
        self.said = said
        self.found = found
        self.onIssue = onIssue
    }

    public init(_ input: String) {
        var remaining = input
        issue = Self.take(#"(?i)(?:^|\s)(?:issue:#?|#)([0-9]{1,9})(?=\s|$)"#, from: &remaining).flatMap { Int($0) }
        text = remaining.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The first match of `pattern` in `input`, taken out of it: its first capture that matched, or "".
    private static func take(_ pattern: String, from input: inout String) -> String? {
        guard let expression = try? NSRegularExpression(pattern: pattern),
              let match = expression.firstMatch(in: input, range: NSRange(input.startIndex..., in: input)),
              let range = Range(match.range, in: input) else { return nil }
        let value = Range(match.range(at: 1), in: input).map { String(input[$0]) } ?? ""
        input.removeSubrange(range)
        return value
    }

    /// The issue a search names, for `lineage/sessions` (#3899), or nil.
    public static func issue(in input: String) -> Int? { SessionQuery(input).issue }

    public func matches(_ agent: Agent) -> Bool {
        if let issue {
            let mark = "#\(issue)"
            let hasRef = agent.worksOn?.contains {
                $0.ref.key.itemKind == "issue" && $0.ref.key.itemID == String(issue)
            } ?? false
            guard onIssue[agent.id] != nil || hasRef
                    || agent.title.map({ Self.names($0, mark) }) == true else { return false }
        }
        guard !text.isEmpty else { return true }
        return [agent.title, agent.report?.message].compactMap { $0 }
            .contains { $0.localizedCaseInsensitiveContains(text) } || said[agent.id] != nil || found.contains(agent.id)
    }

    /// Whether text holds `#<n>` as a number of its own: `#38` is not in "#3899".
    static func names(_ text: String, _ mark: String) -> Bool {
        var rest = text[...]
        while let found = rest.range(of: mark) {
            if found.upperBound == rest.endIndex || !rest[found.upperBound].isASCII || !rest[found.upperBound].isNumber {
                return true
            }
            rest = rest[found.upperBound...]
        }
        return false
    }

    /// Match a workflow by its name or summary.
    public func matches(_ summary: WorkflowSummary) -> Bool {
        guard issue == nil else { return false }
        guard !text.isEmpty else { return true }
        return [summary.workflow.name, summary.workflow.summary]
            .contains { $0.localizedCaseInsensitiveContains(text) }
    }
}
