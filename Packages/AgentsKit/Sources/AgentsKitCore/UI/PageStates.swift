import Foundation

/// The words of the states that every page has (#8775; `docs/reference/design-system.md`,
/// "Pages (Approved, #8584, #8587, #8588)"): Machines, Reports and Status. Refreshing keeps
/// the rows or bars and says "Updating…" and "Reading 7 of 12 machines…"; an offline machine
/// is a warning strip that says what is missing. The views in `Shared/UI/PageStates.swift`
/// draw them.
public enum PageStateWords {
    /// The foot of a page that reads again, while its old values stay.
    public static let updating = "Updating…"

    /// A first load or a refresh that reads several machines: "Reading 7 of 12 machines…".
    /// `done` is how many answered so far.
    public static func reading(_ done: Int, of total: Int) -> String {
        let total = max(total, 0)
        let done = min(max(done, 0), total)
        return "Reading \(done) of \(total) \(total == 1 ? "machine" : "machines")…"
    }

    /// The warning strip when machines are offline: what the page leaves out, never a failure.
    /// "Without build-02: it is offline. The chart has 3 of 4 machines." `what` names the part
    /// ("chart", "page"); nil when no machine is offline.
    public static func missing(offline: [String], of total: Int, what: String = "chart") -> String? {
        let names = offline.filter { !$0.isEmpty }
        guard !names.isEmpty else { return nil }
        let shown = max(total - names.count, 0)
        let pronoun = names.count == 1 ? "it is" : "they are"
        return "Without \(list(names)): \(pronoun) offline. The \(what) has \(shown) of \(max(total, names.count)) "
            + "\(total == 1 ? "machine" : "machines")."
    }

    /// "a", "a and b", "a, b and c"; more than 3 names become "a, b and 2 more".
    static func list(_ names: [String]) -> String {
        switch names.count {
        case 0: ""
        case 1: names[0]
        case 2, 3: names.dropLast().joined(separator: ", ") + " and " + names[names.count - 1]
        default: names.prefix(2).joined(separator: ", ") + " and \(names.count - 2) more"
        }
    }

    /// How many placeholder rows, tiles or bars a first load shows (the shape of 6 rows).
    public static let shapeRows = 6
    /// The size of an empty page's icon.
    public static let emptyIconSize: Double = 28
}
