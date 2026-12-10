import Foundation

/// The search of App Settings' rail (#8751, the approved #8585 spec): it filters the rail's
/// rows by their names and their group's, and a search with no match names the other places
/// that have settings, as the section rail's search does (#8739).
public enum SettingsSearch {
    /// The words in the empty field.
    public static let prompt = "Search Settings"

    /// Whether a rail row shows for `words`: its own name matches, or its group's does, so
    /// "machines" keeps every row of Machines.
    public static func shows(title: String, group: String, keywords: [String] = [], for words: String) -> Bool {
        ([title, group] + keywords).contains { SectionSearch.matches($0, words) }
    }

    /// The empty state's title.
    public static func noMatchTitle(_ words: String) -> String {
        "No Settings Match “\(SectionSearch.words(words))”"
    }

    /// The other places with settings, which App Settings does not hold: one window has one
    /// project, so a project's and a folder's settings are on its window (#8585, section 7).
    public static let elsewhere = [
        "Project Settings (⌥⌘,) on a project's window: its tools, sessions, Autopilot and policy.",
        "Folder Settings (⌃⌥⌘,), from a folder's ⋯ menu: its disk space, changes not committed and Move….",
    ]

    /// The empty state's words under the title.
    public static let noMatchDetail = "App Settings has what is the same in every window. Look also in:"
}
