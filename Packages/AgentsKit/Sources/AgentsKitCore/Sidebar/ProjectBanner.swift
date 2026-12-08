import Foundation

/// A notification with one main window per project (#8735, epic #8728): which window a
/// click opens, the subtitle that says so, and the group in Notification Centre. The title
/// stays the session (`Headline.h2`).
public struct ProjectBanner: Hashable, Sendable {
    /// What the notification is about, and so the window a click opens.
    public enum Owner: Hashable, Sendable {
        /// A session or a folder: its project's window, also when that window is closed.
        case project(ProjectWindowKey)
        /// A machine's card (a volume almost full): the last-used project window.
        case machines
        /// An account's card (a budget reached): the last-used project window.
        case account
    }

    public var owner: Owner
    /// "project · folder", the folder alone when it is in no project, or "Your machines"
    /// / "Your account".
    public var subtitle: String
    /// Notification Centre's group: one per project, one for the machines, one for the account.
    public var thread: String

    /// The subtitle of a machine's card.
    public static let machinesWords = "Your machines"
    /// The subtitle of an account's card.
    public static let accountWords = "Your account"

    /// A need of a folder in `project`: "project · folder". A folder in no project, or one
    /// whose project has no name yet, says the folder alone, as its window's title does.
    public static func project(_ project: ProjectWindowKey, name: String?, folder: String) -> ProjectBanner {
        let name = name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let subtitle = name.isEmpty || name == folder ? folder : "\(name) · \(folder)"
        return ProjectBanner(owner: .project(project), subtitle: subtitle, thread: project.stored)
    }

    /// A machine's or an account's card, by its need's token; nil for any other need.
    public static func notProject(token: String) -> ProjectBanner? {
        if NeedID.isMachineNotice(token: token) {
            return ProjectBanner(owner: .machines, subtitle: machinesWords, thread: "machines")
        }
        if NeedID.reachedBudget(fromToken: token) != nil {
            return ProjectBanner(owner: .account, subtitle: accountWords, thread: "account")
        }
        return nil
    }

    /// Whether a banner of this kind keeps its quick answers: only an agent's question
    /// does (#8589, #8581). A permission or an approval asks the person to read it first.
    public static func keepsAnswers(_ kind: Need.Kind) -> Bool {
        kind == .elicitation
    }
}
