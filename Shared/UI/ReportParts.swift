import AgentsKitCore
import SwiftUI

/// The locked project chip, first in a report's filter bar (#8588): the report counts only the
/// window's project, and it cannot change in that window. Its help tag says where another
/// project's reports are.
struct ReportProjectChip: View {
    let name: String

    #if os(iOS)
    static let help = "Change projects from the project menu."
    #else
    static let help = "Another project’s reports are in its own window."
    #endif

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "folder").glyph(size: 11)
            Text(name).lineLimit(1)
            Image(icon: "lock").glyph(size: 11)
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
        .padding(.horizontal, Paper.Space.s)
        .padding(.vertical, Paper.Space.xs)
        .paperPill()
        .help(Self.help)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Project \(name), locked. \(Self.help)")
    }
}

/// A report page's head (#8588): its title and the scope line beside it ("shop · 2 repos · pull
/// requests merged"), and "Last update" at its trailing end, the one place on every report page
/// (#9500, the design system's "How fresh the data is"). The scope line gives way first, so the
/// line is never cut.
struct ReportHead: View {
    let title: String
    let scope: String
    /// When the page's figures were read; nil before the first read and while a read failed
    /// (the failure banner says the age then).
    var read: Date?
    /// A read is under way over figures already shown: "Updating…" in the line's place.
    var updating = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Text(title).appText(.title).fontWeight(.semibold).foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            Text(scope).appText(.fine).foregroundStyle(Paper.secondary).lineLimit(1)
            Spacer(minLength: Paper.Space.s)
            if updating {
                Text("Updating…").appText(.fine).foregroundStyle(Paper.secondary).fixedSize()
            } else if let read {
                LastUpdateText(read: read).fixedSize()
            }
        }
    }
}
