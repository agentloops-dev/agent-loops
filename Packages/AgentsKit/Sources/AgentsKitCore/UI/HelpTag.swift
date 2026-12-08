import Foundation

/// The words of a help tag (#8585, #8724; docs/reference/design-system.md, "Controls"): the
/// system's tool tip. Every icon-only control and every off control has one: its name, its
/// key, and why it is off.
///
///     HelpTag.text("Archive", key: "⌘⌫")                          // "Archive (⌘⌫)"
///     HelpTag.text("Archive", off: "Open a project first.")       // "Archive\nOpen a project first."
public enum HelpTag {
    /// The name and its key on the first line; why it is off, when it is, on the second.
    public static func text(_ name: String, key: String? = nil, off reason: String? = nil) -> String {
        var first = name
        if let key = key?.trimmingCharacters(in: .whitespaces), !key.isEmpty {
            first += " (\(key))"
        }
        guard let reason = reason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty else {
            return first
        }
        return first + "\n" + reason
    }
}
