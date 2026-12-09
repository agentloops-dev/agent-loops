import AgentsKitCore
import SwiftUI

/// An agent's ask to be archived (#584, #649), as an Ask at the end of the transcript, the
/// way a tool's permission question is asked (#827, #5031): why it asks (#6067), and
/// Archive or Keep Session. It was a grey line over the chat, and was
/// missed. The window and the Remote both draw it; the web page's is `ArchiveCard.tsx`.
struct ArchiveRequestCard: View {
    let agent: Agent
    /// Archive the session.
    let approve: () async -> Void
    /// Deny (#773): the ask goes, and the session stays.
    let keep: () async -> Void
    var isDisabled = false

    @State private var busy = false
    /// The answer on its way, for the sharpened chat's spinner and verb (#8744, #8581).
    @State private var verb: String?
    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        // An Ask (#5031): the question as the title, Keep Session and Archive in the foot.
        AskCard(icon: ArchiveRequestWords.symbol, title: ArchiveRequestWords.question) {
            Text(ArchiveRequestWords.body(agent))
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } buttons: {
            Group {
                Button(ArchiveRequestWords.keep) { answer(keep, verb: "Keeping…") }
                    .buttonStyle(.paper)
                Button(ArchiveRequestWords.archive) { answer(approve, verb: "Archiving…") }
                    .buttonStyle(.paperProminent)
                    .askPrimaryKey()
                    .help(ArchiveRequestWords.archiveHelp)
                    .accessibilityHint(ArchiveRequestWords.archiveHelp)
            }
            .disabled(busy || isDisabled)
        }
        .askAnswer(sharpened ? verb.map { AskCardAnswer.answering(verb: $0) } ?? .loaded : .loaded)
        .askVoiceOverActions(sharpened ? [
            AskCardAction(ArchiveRequestWords.keep) { answer(keep, verb: "Keeping…") },
            AskCardAction(ArchiveRequestWords.archive) { answer(approve, verb: "Archiving…") },
        ] : [])
    }

    private func answer(_ action: @escaping () async -> Void, verb: String) {
        guard !busy else { return }
        busy = true
        self.verb = verb
        Task {
            await action()
            busy = false
            self.verb = nil
        }
    }
}
