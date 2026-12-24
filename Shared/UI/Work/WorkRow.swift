import AgentsKitCore
import SwiftUI

/// Work's one row (#10393), for Autopilot, Issues, Pull requests, Releases and Deploys.
///
/// - Column 1: a number (Autopilot's place, `WorkRowPlace`) or an icon (an issue's or a pull
///   request's state, a release's tag, a deploy's state). Never words such as "PR".
/// - Column 2: the title, then its number in grey; under it, the info line.
/// - No third column, and never a cost or an age.
///
/// The commands of a row (open a session, a fix, a priority) are in its context menu, its swipes
/// and its VoiceOver actions, not on the row.
///
///     WorkRow(title: "Checkout v2", number: "#812", info: "S · Medium") {
///         WorkStateIcon(kind: "issue", state: "open")
///     }
struct WorkRow<Lead: View>: View {
    let title: String
    var number: String?
    var info: String?
    /// What VoiceOver says after the title: the state ("Open issue", "Waits for you").
    var state: String?
    /// VoiceOver says the info line first: the row waits on the person.
    var startsWithState = false
    /// Column 1 holds a number: wider than an icon's, so titles line up.
    var numbered = false
    @ViewBuilder let lead: () -> Lead

    /// Column 1's width for a number: three digits at `supporting`.
    static var numberWidth: CGFloat { 28 }

    var body: some View {
        let parts = WorkRowWords.titleAndNumber(ForgeMarkdown.titleParts(title).map(\.text).joined(), number: number)
        PaperRow(parts.title, place: parts.number, detail: info, size: .reading, state: state,
                 startsWithState: startsWithState, titleLines: 2,
                 leadWidth: numbered ? Self.numberWidth : Paper.SidebarRow.mark) {
            lead()
        } trailing: {
            EmptyView()
        } footer: {
            EmptyView()
        }
    }
}

/// Column 1 of an Autopilot row: the place where Autopilot takes the issue.
struct WorkRowPlace: View {
    let place: Int

    var body: some View {
        Text(verbatim: "\(place)")
            .appText(.supporting)
            .monospacedDigit()
            .foregroundStyle(Paper.secondary)
            .frame(width: WorkRow<EmptyView>.numberWidth, alignment: .trailing)
            .help(WorkNext.placeHelp)
            .accessibilityLabel("Place \(place)")
    }
}

extension View {
    /// A Work row in a `List`: the insets of Work's lists and no separator, as Issues draws them (#10393).
    func workRowInsets() -> some View {
        #if os(macOS)
        listRowInsets(EdgeInsets(top: 1, leading: 6, bottom: 1, trailing: 6))
            .listRowSeparator(.hidden)
        #else
        self
        #endif
    }
}
