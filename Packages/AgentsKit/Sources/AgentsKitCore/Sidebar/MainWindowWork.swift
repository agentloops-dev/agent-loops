import Foundation

/// Work in the new main window (#10012, epic #10005): one sidebar row that opens a page with a tab
/// bar and the toolbar's project filter. Next has the Autopilot card at its top (Autopilot is not a
/// tab); Issues and Pull requests have the Find field in the toolbar.
public enum MainWindowWork {
    /// The sidebar row and the window's title.
    public static let title = "Work"
    /// The row's help tag.
    public static let help = "Next, issues and pull requests of the projects the filter shows"

    /// The tabs, in order. Releases and Deploys come in a later slice.
    public static let tabs: [WorkList.Kind] = [.next, .issue, .pr]

    /// A tab's words: Next is the list Autopilot works on, not Autopilot.
    public static func tabTitle(_ kind: WorkList.Kind) -> String {
        kind == .next ? "Next" : kind.title
    }

    /// The tab a place is under: its kind, when that is a tab; nil for a release's or a deploy's page,
    /// which a link can open, so no tab shows as picked.
    public static func tab(of place: WorkPlace) -> WorkList.Kind? {
        tabs.contains(place.kind) ? place.kind : nil
    }

    /// Whether the toolbar has the Find field: on the list of Issues or of Pull requests, not on an
    /// item's page and not on Next.
    public static func findsInToolbar(_ place: WorkPlace) -> Bool {
        place.ref == nil && !place.files && (place.kind == .issue || place.kind == .pr)
    }

    /// The Find field's prompt: "Find issues", "Find pull requests".
    public static func findPrompt(_ kind: WorkList.Kind) -> String { "Find \(kind.title.lowercased())" }
}
