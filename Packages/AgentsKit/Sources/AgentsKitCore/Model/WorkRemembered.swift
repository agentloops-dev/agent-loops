import Foundation

/// Each Work page opens with the filters, sort and range it had when the person last left it
/// (#5451). What is kept is in the words of the web page's address ("project=agents&label=bug&sort=newest",
/// `workQuery` in `model/work.ts`), each left out while it is its default, so the three clients keep the same.
/// The window and the Remote keep it in defaults, under `key(_:)`; the web page in localStorage, under the same name.
public enum WorkRemembered {
    /// What a page is kept under: `agents.work.filters.issue`, `.pr`, `.release` or `.next`.
    public static func key(_ kind: WorkList.Kind) -> String { prefix + kind.rawValue }
    /// What every page's key starts with.
    public static let prefix = "agents.work.filters."

    /// A list's filters and sort as words; "" when all are the defaults.
    public static func words(_ filter: WorkList.Filter, sort: WorkList.Sort, kind: WorkList.Kind) -> String {
        let pairs: [(String, String)] = [
            ("q", filter.text.trimmingCharacters(in: .whitespaces).isEmpty ? "" : filter.text),
            ("project", filter.project),
            ("state", filter.state == .open ? "" : filter.state.rawValue),
            ("repo", filter.repo),
            ("label", filter.label),
            ("assignee", filter.assignee),
            ("board", filter.board),
            ("sort", sort == kind.defaultSort ? "" : sort.rawValue),
        ]
        return words(pairs)
    }

    /// A list's filters and sort from words; what they leave out, or a word the kind does not have, is the default.
    public static func list(_ words: String?, kind: WorkList.Kind) -> (filter: WorkList.Filter, sort: WorkList.Sort) {
        let q = values(words)
        let state = q["state"].flatMap(WorkList.State.init(rawValue:)).flatMap { kind.states.contains($0) ? $0 : nil } ?? .open
        let sort = q["sort"].flatMap(WorkList.Sort.init(rawValue:)).flatMap { kind.sorts.contains($0) ? $0 : nil } ?? kind.defaultSort
        let filter = WorkList.Filter(state: state, project: q["project"] ?? "", repo: q["repo"] ?? "", label: q["label"] ?? "",
                                     assignee: q["assignee"] ?? "", text: q["q"] ?? "",
                                     board: kind == .issue ? q["board"] ?? "" : "")
        return (filter, sort)
    }

    /// What Goals and Lanes keep their project under. It is Work ▸ Timeline's key, so the project a person picked
    /// before Timeline was removed (#10003) stays picked; the web page keeps it under the same name.
    public static let planningKey = prefix + "timeline"

    /// Goals' and Lanes' project as words: `project=<id>`; "" for none.
    public static func planning(project: String) -> String { words([("project", project)]) }

    /// Goals' and Lanes' project from words; "" for none. Timeline's other words (range, board) are left out.
    public static func planning(_ words: String?) -> String { values(words)["project"] ?? "" }

    private static func words(_ pairs: [(String, String)]) -> String {
        var c = URLComponents()
        c.queryItems = pairs.filter { !$0.1.isEmpty }.map { URLQueryItem(name: $0.0, value: $0.1) }
        // URLComponents leaves "+" as it is, which the web page's URLSearchParams reads as a space.
        return (c.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
    }

    private static func values(_ words: String?) -> [String: String] {
        // As URLSearchParams: "+" is a space. Words that are not a query give nothing.
        guard let words, let c = URLComponents(string: "?" + words.replacingOccurrences(of: "+", with: "%20")) else { return [:] }
        var got: [String: String] = [:]
        for item in c.queryItems ?? [] where got[item.name] == nil { got[item.name] = item.value ?? "" }
        return got
    }
}
