import Foundation

/// **Manage lane lead in Browser ↗** on a selected lane in Work ▸ Lanes, and **Manage issue lead in
/// Browser ↗** on an issue's Work page (#7949, approved UX of #7946). The web page owns the lane and
/// issue lead controls; the Mac draws this link and nothing more (Web + Mac link, #4937), only when
/// this Mac can open the web page (`BrowserOpening.linkPage`) and the person's "Lane and issue leads"
/// flag is on. The Remote gets none and keeps its own Work.
public enum LeadControlsLink {
    public enum Target: Sendable {
        case lane
        case issue
    }

    public static func title(_ target: Target) -> String {
        switch target {
        case .lane: "Manage lane lead in Browser"
        case .issue: "Manage issue lead in Browser"
        }
    }

    public static func help(_ target: Target) -> String {
        switch target {
        case .lane: "Start or open this lane’s lead, and see its issues’ leads, on the web page."
        case .issue: "Start or open this issue’s lead on the web page."
        }
    }

    public static let cannotOpen = "Agents can’t open the web page"

    /// The page's place, after its `#`: `/work/lanes/<ref>?project=<id>` for a lane, so the web page
    /// opens the window's project (#9433), and `/work/issue/<ref>` for an issue; each part escaped as
    /// the page's own address escapes it (`encodeURIComponent`). Nil for no ref. No code or token.
    public static func place(_ target: Target, ref: String, project: String? = nil) -> String? {
        guard !ref.isEmpty, let escaped = escape(ref) else { return nil }
        switch target {
        case .issue:
            return "/work/issue/\(escaped)"
        case .lane:
            guard let project, !project.isEmpty, let id = escape(project) else { return "/work/lanes/\(escaped)" }
            return "/work/lanes/\(escaped)?project=\(id)"
        }
    }

    private static func escape(_ text: String) -> String? {
        text.addingPercentEncoding(withAllowedCharacters: component)
    }

    /// What `encodeURIComponent` leaves as it is.
    private static let component = CharacterSet(charactersIn:
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()")
}
