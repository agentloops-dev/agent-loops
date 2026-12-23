import AgentsKitCore
import SwiftUI

/// The Mac New Session form, in the project pane or the background window.
struct NewSessionForm<Notice: View>: View {
    let summary: DaemonAPI.FolderSummary
    let move: ((FolderKey) -> Void)?
    @ViewBuilder let notice: () -> Notice


    var body: some View {
        VStack(spacing: 0) {
            OfflineStrip(host: summary.host)
            FolderGuardedChanges(folder: summary.key)
            notice()
            Spacer(minLength: Paper.Space.xxl)
            Huddle()
                .padding(.bottom, Paper.Space.l)
            NewSessionHeading(summary: summary)
            Spacer(minLength: Paper.Space.xxl)
            KeptStarts(folder: summary.key)
            PromptBar(folderIsFixed: true, newSessionControls: NewSessionControls(summary: summary, move: move))
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A part of a page.
struct SectionHeading: View {
    let title: String

    var body: some View {
        Text(title)
            .appText(.reading).fontWeight(.semibold)
            .padding(.top, 22)
            .padding(.bottom, 2)
            .padding(.leading, 2)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityAddTraits(.isHeader)
    }
}
