#if os(macOS)
import AgentsKitCore
import SwiftUI

/// The Commit trailers group of Settings ▸ Agents ▸ Agent Settings and of a folder's Project
/// Settings (#6373, #10659): **Record** and **Spend**, a switch for each trailer with an example
/// value, a failed save's line, and the **Preview** of the block. The value in force is the
/// folder's, else yours, else the default. Mac only (#2796): the Remote has no group for it.
struct CommitTrailersSection: View {
    /// Your settings.
    let yours: DaemonAPI.AgentSettings
    /// The folder's settings where the group is a folder's; nil for yours.
    let folder: DaemonAPI.AgentSettings?
    let editable: Bool
    /// The trailer whose last save failed, and the line that says why.
    let failure: (key: String, line: String)?
    /// When the machine was last read, for "Last update" (#5139).
    let readAt: Date?
    let set: (CommitTrailerWords.Trailer, Bool) -> Void

    var body: some View {
        Section {
            Text(CommitTrailerWords.intro).appText(.fine).foregroundStyle(.secondary)
        } header: {
            Text(CommitTrailerWords.title)
        }
        .paperListRow()
        ForEach(CommitTrailerWords.Kind.allCases, id: \.self) { kind in
            Section {
                ForEach(CommitTrailerWords.trailers(kind)) { trailer in
                    CommitTrailerRow(trailer: trailer, isOn: isOn(trailer), editable: editable,
                                     failure: failure?.key == trailer.key ? failure?.line : nil) { set(trailer, $0) }
                }
            } header: {
                Text("\(Text(kind.title)) \(Text("· \(kind.line)").foregroundStyle(.secondary).fontWeight(.regular))")
            }
            .paperListRow()
        }
        Section {
            Text(CommitTrailerWords.preview(isOn).joined(separator: "\n"))
                .appText(.fine)
                .monospaced()
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        } header: {
            Text("\(Text(CommitTrailerWords.previewTitle)) \(Text("· \(CommitTrailerWords.previewScope)").foregroundStyle(.secondary).fontWeight(.regular))")
        } footer: {
            if let readAt { LastUpdateText(read: readAt) }
        }
        .paperListRow()
    }

    private func isOn(_ trailer: CommitTrailerWords.Trailer) -> Bool {
        CommitTrailerWords.isOn(trailer, yours: yours, folder: folder)
    }
}

/// One trailer: its name, an example value in the mono font, and its switch, which shows the
/// value in force.
private struct CommitTrailerRow: View {
    let trailer: CommitTrailerWords.Trailer
    let isOn: Bool
    let editable: Bool
    let failure: String?
    let set: (Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            LabeledContent {
                Toggle(trailer.key, isOn: Binding(get: { isOn }, set: { set($0) }))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .accessibilityLabel(trailer.key)
                    .disabled(!editable)
            } label: {
                VStack(alignment: .leading, spacing: 1) {
                    Text(trailer.key)
                    Text(trailer.example).appText(.fine).monospaced().foregroundStyle(.secondary).lineLimit(1)
                }
            }
            if let failure {
                Text(failure).appText(.fine).tinted(.failure)
                    .fixedSize(horizontal: false, vertical: true)
                Button(CommitTrailerWords.tryAgain) { set(!isOn) }
                    .paperLink().appText(.fine)
                    .disabled(!editable)
            }
        }
        .accessibilityElement(children: .contain)
    }
}
#endif
