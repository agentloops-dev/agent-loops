import Foundation

/// The grey second line of a session's row in the sidebar (#8914), once for the Mac and
/// the Remote.
///
/// Every row has two lines: the title, then this one. When the agent has written no line,
/// the row shows a placeholder in the same style, so the row keeps its height and the list
/// does not reflow when a line arrives, changes or goes. The placeholder only holds the
/// height: VoiceOver reads the title only.
public enum SessionRowLine: Equatable, Sendable {
    /// What the agent wrote.
    case said(String)
    /// The agent has written nothing: an en dash holds the line.
    case placeholder

    /// The placeholder's text, an en dash in the grey line's style.
    public static let placeholderText = "–"

    /// The line for a report: what it says, or the placeholder when it is nil or blank.
    public init(_ report: String?) {
        if let report, !report.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            self = .said(report)
        } else {
            self = .placeholder
        }
    }

    /// The text to draw.
    public var text: String {
        switch self {
        case .said(let line): line
        case .placeholder: Self.placeholderText
        }
    }

    /// True when VoiceOver reads it: the placeholder is hidden.
    public var isSpoken: Bool { self != .placeholder }

    /// The line led by the session's folder (#9131), in the rail's list of a project with more
    /// than one: "api · Fixed the build", or the folder alone in place of the placeholder.
    public func led(by folder: String?) -> SessionRowLine {
        guard let folder, !folder.isEmpty else { return self }
        switch self {
        case .said(let line): return .said("\(folder) \u{00B7} \(line)")
        case .placeholder: return .said(folder)
        }
    }
}
