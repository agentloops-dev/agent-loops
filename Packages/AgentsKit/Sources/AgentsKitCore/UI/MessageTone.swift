import Foundation

/// The tones of a message (#4737, docs/reference/design-system.md, "Messages").
///
/// Each colour has one meaning (#5016): yellow is only for a person who is needed (Needs
/// you), orange is a warning, red is a failure. A cost limit that stopped the work is a
/// failure, not a warning. The approved banner (#8585) has six kinds: these five tones, and
/// busy, which is the neutral tone with a spinner.
public enum MessageTone: String, Sendable, CaseIterable {
    /// A status: offline, stale, in progress, set by the organisation. No tint.
    case neutral
    /// Needs you: a person is needed: pair, sign in, approve, choose the folder again. The
    /// only yellow.
    case attention
    /// Not right, and not a request: a machine that is offline while its changes wait, a
    /// session's place that is not right (#5029, #8585). Orange.
    case warning
    /// Something failed: a read, an action, a limit that stopped the work.
    case failure
    /// An ending the app can vouch for: done, sent, archived.
    case success

    /// The SF Symbol that goes with the words. A message never shows colour alone.
    public var symbol: String {
        switch self {
        case .neutral: "info.circle"
        case .attention: "exclamationmark.circle.fill"
        case .warning: "exclamationmark.triangle.fill"
        case .failure: "xmark.octagon.fill"
        case .success: "checkmark.circle.fill"
        }
    }

    /// The symbol of a neutral banner about a machine that cannot be reached.
    public static let offlineSymbol = "wifi.slash"
}

/// How long a toast stays (#4737): a success 4 seconds, a toast with Undo 8 seconds, and a
/// failure until the person closes it. The time stops while the pointer, the focus or
/// VoiceOver is on the toast; the view does that.
public enum ToastTime {
    public static let success: Double = 4
    public static let undo: Double = 8

    /// The seconds before the toast goes by itself, or nil when it stays until it is closed.
    public static func seconds(tone: MessageTone, undo hasUndo: Bool) -> Double? {
        if tone == .failure { return nil }
        return hasUndo ? undo : success
    }
}
