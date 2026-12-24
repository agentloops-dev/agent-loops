import Foundation

/// Work in the new main window (#10012, epic #10005): one sidebar row that opens a page with a tab
/// bar and the toolbar's project filter. Next has the Autopilot card at its top (Autopilot is not a
/// tab); Issues, Pull requests, Releases (#10013) and Deploys have the Find field in the toolbar.
public enum MainWindowWork {
    /// The sidebar row and the window's title.
    public static let title = "Work"
    /// The row's help tag.
    public static let help = "Next, issues, pull requests, releases and deploys of the projects the filter shows"

    /// The tabs, in order (#10012, #10013).
    public static let tabs: [WorkList.Kind] = [.next, .issue, .pr, .release, .deploy]

    /// The lists drawn in the Mail layout (#10399); Next and Deploys keep their own pages.
    public static let mail: [WorkList.Kind] = [.issue, .pr, .release]

    /// A tab's words: Next is the list Autopilot works on, not Autopilot.
    public static func tabTitle(_ kind: WorkList.Kind) -> String {
        kind == .next ? "Next" : kind.title
    }

    /// The tab a place is under: its kind, when that is a tab; a release's page is under Releases.
    public static func tab(of place: WorkPlace) -> WorkList.Kind? {
        tabs.contains(place.kind) ? place.kind : nil
    }

    /// Whether the toolbar has the Find field: on every tab's list but Next's, not on an item's page.
    public static func findsInToolbar(_ place: WorkPlace) -> Bool {
        place.ref == nil && !place.files && place.kind != .next && tabs.contains(place.kind)
    }

    /// The Find field's prompt: "Find issues", "Find pull requests", "Find releases", "Find deploys".
    public static func findPrompt(_ kind: WorkList.Kind) -> String { "Find \(kind.title.lowercased())" }
}
