import AgentsKitCore
import SwiftUI

/// The locked project chip, first in a report's filter bar (#8588): the report counts only the
/// window's project, and it cannot change in that window. Its help tag says where another
/// project's reports are.
struct ReportProjectChip: View {
    let name: String

    static let help = "Another project’s reports are in its own window."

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
/// requests merged").
struct ReportHead: View {
    let title: String
    let scope: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Text(title).appText(.title).fontWeight(.semibold).foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            Text(scope).appText(.fine).foregroundStyle(Paper.secondary)
            Spacer(minLength: 0)
        }
    }
}
