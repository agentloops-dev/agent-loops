import Foundation

/// What the Catalog sheets say about where an add goes, for one project's window (#8759,
/// behind `settings-sharpened`; the #8589 wireframes, section 11). **Add to** names the scope
/// in words: "shop (this project)", a folder of the window's project, or "You (every
/// project)", the person's own `~/.agents`. There is no project picker. The field note under
/// it gives the path. It replaces "Add to folder" and "Add to ~/.agents".
public enum CatalogAddToWords {
    /// What the sheet adds.
    public enum Kind: Sendable {
        case connector, skill, persona

        /// The noun in the sheet's search states: "connectors", "skills", "personas".
        public var plural: String {
            switch self {
            case .connector: "connectors"
            case .skill: "skills"
            case .persona: "personas"
            }
        }

        /// The primary on a preview: "Add", "Add Skill", "Add Persona".
        public var addButton: String {
            switch self {
            case .connector: "Add"
            case .skill: "Add Skill"
            case .persona: "Add Persona"
            }
        }

        /// The path under a folder, and under the person's home: `.agents/mcp.json`,
        /// `.agents/skills`, `.agents/personas`.
        var path: String {
            switch self {
            case .connector: ".agents/mcp.json"
            case .skill: ".agents/skills"
            case .persona: ".agents/personas"
            }
        }
    }

    public static let label = "Add to"

    /// The project's choice: "shop (this project)".
    public static func project(_ name: String) -> String { "\(name) (this project)" }
    /// The person's own: every project's sessions get it.
    public static let you = "You (every project)"

    /// The field note under Add to: where it is written, and whose sessions get it.
    /// `folder` is the folder's name, for the project's choice; nil for You.
    public static func note(_ kind: Kind, project: String?, folder: String?) -> String {
        guard let project, let folder else {
            return switch kind {
            case .connector: "Written to ~/\(kind.path). It starts in every project's sessions."
            case .skill, .persona: "Written to ~/\(kind.path). Every project's sessions can use it."
            }
        }
        return switch kind {
        case .connector: "Written to \(kind.path) of \(folder). It starts in \(project)'s sessions only."
        case .skill, .persona: "Written to \(kind.path) of \(folder). Only \(project)'s sessions can use it."
        }
    }

    // MARK: The search's states

    public static let beforeSearchTitle = "Search the registry"
    public static let beforeSearchLine = "Type two letters or more."

    /// No match: "No connectors match “zendesk-v2”".
    public static func noMatch(_ kind: Kind, query: String) -> String {
        "No \(kind.plural) match “\(query.trimmingCharacters(in: .whitespacesAndNewlines))”"
    }

    /// The line under no match: a connector can be added by hand.
    public static func noMatchLine(_ kind: Kind) -> String {
        kind == .connector ? "Try another registry, or Add by Hand…" : "Try another marketplace."
    }

    /// The registry cannot be reached: "Cannot reach modelcontextprotocol.io".
    public static func unreachable(_ host: String) -> String { "Cannot reach \(host)" }

    /// The line under it.
    public static func unreachableLine(_ kind: Kind) -> String {
        kind == .connector ? "Check the network, or add one by hand." : "Check the network. The \(kind.plural) you have are unaffected."
    }

    public static let addByHand = "Add by Hand…"
    public static let back = "Back"
    public static let tryAgain = "Try Again"
    public static let verifyAgain = "Verify Again"
    public static let adding = "Adding…"
    public static let verifying = "Verifying…"
    public static let showScripts = "Show Scripts"
    public static let hideScripts = "Show All Files"

    /// The skill preview's script warning, with the scripts' paths: "This skill runs 2 scripts
    /// on your machines: scripts/collect.sh and scripts/post.py."
    public static func scriptWarning(_ paths: [String]) -> String {
        let count = paths.count == 1 ? "a script" : "\(paths.count) scripts"
        let list = paths.count <= 3 ? ": " + ListFormatter.localizedString(byJoining: paths) : ""
        return "This skill runs \(count) on your machines\(list)."
    }
}
