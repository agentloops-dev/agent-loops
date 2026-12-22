import Foundation

/// Words and chips an issue's row and page share on every client: its priority, the On hold chip,
/// the label chips, and the sessions that work on it. The epic Plan that held them is gone (#10156).
public enum WorkWords {
    /// The sessions that work on a child, by id: those linked to it (`lineage/walk`), at once,
    /// and those that banked a turn on it or its pull requests (`lineage/cost`'s parts).
    public static func sessions(_ child: DaemonAPI.LineageNode, links: [DaemonAPI.LineageLink] = [],
                                rollup: DaemonAPI.LineageCostRollup?) -> [UUID] {
        var refs: [String] = []
        for l in links {
            if l.to == child, l.from.kind == "session" { refs.append(l.from.ref) }
            if l.from == child, l.to.kind == "session" { refs.append(l.to.ref) }
        }
        refs += (rollup?.parts ?? []).flatMap { $0.sessions ?? [] }
        var seen: [UUID] = []
        for ref in refs {
            if let id = WireRef.sessionID(fromRef: ref).flatMap(UUID.init(uuidString:)), !seen.contains(id) { seen.append(id) }
        }
        return seen
    }

    /// The forge's priority name, or the normalized level when the forge gives no name.
    public static func priorityWords(_ item: DaemonAPI.ForgeItem) -> String? { priorityWords(item.priority, name: item.priorityName) }

    /// Nil when neither a name nor a priority level is available.
    public static func priorityWords(_ priority: String?, name: String? = nil) -> String? {
        if let name, !name.isEmpty { return name }
        return switch priority?.lowercased() {
        case "urgent": "Urgent"
        case "high": "High"
        case "medium": "Medium"
        case "low": "Low"
        case "lowest": "Lowest"
        default: nil
        }
    }

    /// The two values shown under an issue title in Work.
    public static func issueValues(labels: [DaemonAPI.ForgeLabel], priority: String?, name: String?) -> String {
        let size = labels.lazy.map { $0.name.lowercased() }.first { $0.hasPrefix("size:") }
            .map { String($0.dropFirst("size:".count)).uppercased() }
        return [size, priorityWords(priority, name: name)].compactMap { $0 }.joined(separator: " · ")
    }

    /// The On hold chip's words and its tooltip (#6090), the same on every client.
    public static let onHoldWords = "On hold"
    public static let onHoldHelp = "On hold: not picked up next"

    /// Whether an item is on hold (#5747): `ForgeItem.onHold`, which the label `on hold` also sets.
    public static func onHold(_ item: DaemonAPI.ForgeItem) -> Bool { item.onHold == true }

    /// The label chips of a row: with the On hold chip the `on hold` label is not drawn again (#6090);
    /// with a priority chip (`priority`, the Mac's) its `priority:<p>` label is not either (#9473).
    public static func labels(_ labels: [DaemonAPI.ForgeLabel], onHold: Bool,
                              priority: String? = nil) -> [DaemonAPI.ForgeLabel] {
        let chip = priorityWords(priority).map { "priority:" + $0.lowercased() }
        return labels.filter { label in
            if onHold, isHoldLabel(label.name) { return false }
            if let chip, label.name.trimmingCharacters(in: .whitespaces).lowercased() == chip { return false }
            return true
        }
    }

    /// The label `on hold`, as the forges spell it.
    static func isHoldLabel(_ name: String) -> Bool {
        let words = name.lowercased().replacingOccurrences(of: "-", with: " ").replacingOccurrences(of: "_", with: " ")
        return words.trimmingCharacters(in: .whitespaces) == "on hold"
    }
}
