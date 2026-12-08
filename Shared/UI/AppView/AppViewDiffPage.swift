import AgentsKitCore
import CodeText
import SwiftUI

/// A view's `agents/open-diff` (#1341): a pull request's files, drawn with the Files changed
/// page's `DiffFilesView` (#5474), not in the view. Shown over the view, on the Mac, the iPad
/// and the iPhone alike.
struct AppViewDiffPage: View {
    let diff: AppViewDiff
    var openLink: (URL) -> Void = { _ in }

    @Environment(\.dismiss) private var dismiss

    var body: some View {
        #if os(macOS)
        PaperSheet(title: diff.title) {
            DiffFilesView(diff: diff, openLink: openLink).paperGround()
        } actions: {
            Button("Done") { dismiss() }.keyboardShortcut(.cancelAction).buttonStyle(.paperProminent)
        }
        .frame(minWidth: Paper.SheetWidth.wide, idealWidth: 1100, minHeight: 560, idealHeight: 760)
        #else
        NavigationStack {
            DiffFilesView(diff: diff, openLink: openLink)
                .paperGround()
                .navigationTitle(diff.title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
                    }
                }
        }
        #endif
    }

    /// The file's hunks as the diff's rows.
    static func rows(_ file: AppViewDiff.File) -> [DiffRow] {
        LineDiff.rows(hunks: file.hunks.map { hunk in
            LineDiff.Hunk(oldStart: hunk.oldStart, newStart: hunk.newStart, lines: hunk.lines.map { line in
                let kind: DiffRow.Kind = switch line.kind {
                case .added: .added
                case .removed: .removed
                case .context: .context
                }
                return (kind: kind, text: line.text)
            })
        })
    }
}
