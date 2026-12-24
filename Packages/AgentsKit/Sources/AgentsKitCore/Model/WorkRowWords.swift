import Foundation

/// The words of Work's one row (#10393): Autopilot, Issues, Pull requests, Releases and Deploys.
/// Column 1 is a number or an icon; column 2 is the title with its number in grey, then the info
/// line. There is no third column, and a row never says a cost or an age.
public enum WorkRowWords {
    /// The title and the number after it: "Checkout v2" and "#812". A title that ends with its
    /// number loses it; a title that is only its number keeps it, with no number after it.
    public static func titleAndNumber(_ title: String, number: String?) -> (title: String, number: String?) {
        guard let number, !number.isEmpty else { return (title, nil) }
        guard title.hasSuffix(number) else { return (title, number) }
        let rest = String(title.dropLast(number.count)).trimmingCharacters(in: .whitespaces)
        return rest.isEmpty ? (title, nil) : (rest, number)
    }

    /// An issue's info line: its size, then its priority or On hold: "S · Medium", "M · On hold".
    public static func issue(labels: [DaemonAPI.ForgeLabel], priority: String?, name: String?, onHold: Bool) -> String? {
        let size = labels.lazy.map { $0.name.lowercased() }.first { $0.hasPrefix("size:") }
            .map { String($0.dropFirst("size:".count)).uppercased() }
        let rank = onHold ? WorkWords.onHoldWords : WorkWords.priorityWords(priority, name: name)
        let words = [size, rank].compactMap { $0 }.joined(separator: " · ")
        return words.isEmpty ? nil : words
    }

    /// A closed issue's info line: "Done" or "Not planned".
    public static func closedIssue(stateReason: String?) -> String {
        stateReason == "not_planned" ? "Not planned" : "Done"
    }

    /// A pull request's info line: what it is doing now. Open: its checks, then its review
    /// ("Checks running · Review required"), "Draft" first for a draft, "Open" with neither.
    public static func pullRequest(state: String, draft: Bool, checks: String?, review: String?) -> String {
        switch state {
        case "merged": return "Merged"
        case "closed": return "Closed"
        default:
            let parts = [draft ? "Draft" : nil, WorkLook.checks(checks)?.accessibilityLabel, WorkLook.reviewWord(review)]
                .compactMap { $0 }
            return parts.isEmpty ? "Open" : parts.joined(separator: " · ")
        }
    }

    /// A release's info line: "Latest", "Draft" or "Release", then its repo when the list shows several.
    public static func release(latest: Bool, draft: Bool, status: String?, repo: String?) -> String {
        let kind = latest ? "Latest" : draft ? "Draft" : (status?.isEmpty == false ? status! : "Release")
        return [kind, repo].compactMap { $0 }.joined(separator: " · ")
    }

    /// An Autopilot row's info line: the issue's values, then where Autopilot has it:
    /// "S · Medium · Blocked by #812". A running issue: "Running".
    public static func autopilot(values: String?, state: String?) -> String? {
        let words = [values, state].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        return words.isEmpty ? nil : words
    }
}
