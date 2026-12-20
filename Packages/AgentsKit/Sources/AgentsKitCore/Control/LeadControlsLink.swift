import Foundation

/// **Manage issue lead in Browser ↗** on an issue's Work page (#7949, approved UX of #7946). The web
/// page owns the issue lead controls; the Mac draws this link and nothing more (Web + Mac link, #4937),
/// only when this Mac can open the web page (`BrowserOpening.linkPage`) and the person's "Lane and
/// issue leads" flag is on. The Remote gets none and keeps its own Work.
public enum LeadControlsLink {
    public enum Target: Sendable {
        case issue
    }

    public static func title(_ target: Target) -> String {
        switch target {
        case .issue: "Manage issue lead in Browser"
        }
    }

    public static func help(_ target: Target) -> String {
        switch target {
        case .issue: "Start or open this issue’s lead on the web page."
        }
    }

    public static let cannotOpen = "Agents can’t open the web page"

    /// The page's place, after its `#`: `/work/issue/<ref>` for an issue, escaped as the page's own
    /// address escapes it (`encodeURIComponent`). Nil for no ref. No code or token.
    public static func place(_ target: Target, ref: String) -> String? {
        guard !ref.isEmpty, let escaped = escape(ref) else { return nil }
        switch target {
        case .issue:
            return "/work/issue/\(escaped)"
        }
    }

    private static func escape(_ text: String) -> String? {
        text.addingPercentEncoding(withAllowedCharacters: component)
    }

    /// What `encodeURIComponent` leaves as it is.
    private static let component = CharacterSet(charactersIn:
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()")
}
