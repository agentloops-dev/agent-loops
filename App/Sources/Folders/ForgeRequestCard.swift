import AgentsKitCore
import SwiftUI

/// A forge item that needs the person (#3865, #10725), as its Needs you card: a GitHub issue's
/// checklist as toggles, sent as a checklist answer; a pull request's screenshots with Approve
/// and Request changes (with a note), sent as an approval answer; and Open on GitHub. An outside
/// forge's item shows Open only, as agentsd answers only a GitHub item.
struct ForgeRequestCard: View {
    let request: NeedRequest
    let forge: NeedRequest.Forge
    /// Tick these checklist lines, by index; nil when it went, else why not.
    let tick: ([Int]) async -> String?
    /// Send the review; nil when it went, else why not.
    let review: (DaemonAPI.RequestsAnswer.Answer.Approval.Action, String?) async -> String?

    @Environment(\.openURL) private var openURL
    /// The lines the person ticked here that the forge does not say are done yet.
    @State private var ticking: Set<Int> = []
    @State private var note = ""
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        AskCard(icon: request.symbol, title: request.title(asker: nil)) {
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                Text(forge.place)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .textSelection(.enabled)
                if forge.isAnswerable {
                    if forge.isPullRequest {
                        pullRequest
                    } else {
                        checklist
                    }
                } else {
                    Text("Answer it on \(forge.provider): Agent Loops answers only a GitHub item.")
                        .appText(.supporting).foregroundStyle(Paper.secondary)
                }
                if let problem {
                    Text(problem)
                        .appText(.supporting)
                        .foregroundStyle(StateTint.warning.color ?? Paper.ink)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        } decline: {
            if forge.isAnswerable, forge.isPullRequest {
                AskDecline(ForgeRequestWords.requestChanges) { send(.changes) }
                    .disabled(busy || note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .help(ForgeRequestWords.changesHelp)
            }
        } buttons: {
            Group {
                if forge.isAnswerable, forge.isPullRequest {
                    Button(forge.openWord) { openURL(forge.url) }
                        .buttonStyle(.paper)
                    Button(ForgeRequestWords.approve) { send(.approve) }
                        .buttonStyle(.paperProminent)
                        .disabled(busy)
                } else {
                    Button(forge.openWord) { openURL(forge.url) }
                        .buttonStyle(.paperProminent)
                }
            }
        }
    }

    // MARK: Issue

    @ViewBuilder
    private var checklist: some View {
        if forge.checklist.isEmpty {
            Text(ForgeRequestWords.noChecklist)
                .appText(.supporting).foregroundStyle(Paper.secondary)
        } else {
            VStack(alignment: .leading, spacing: Paper.Space.xs) {
                ForEach(Array(forge.checklist.enumerated()), id: \.offset) { index, line in
                    Toggle(isOn: Binding(get: { line.done || ticking.contains(index) },
                                         set: { if $0 { tickLine(index) } })) {
                        Text(line.text).fixedSize(horizontal: false, vertical: true)
                    }
                    .toggleStyle(.checkbox) // design-token-ignore toggle-style: The steps of an issue checklist are items in a list, which the Switch row gives a checkbox (#10725).
                    // agentsd only ticks a step (a tick taken back is done on the forge).
                    .disabled(busy || line.done || ticking.contains(index))
                }
                if let progress = forge.progress {
                    Text(progress).appText(.fine).foregroundStyle(Paper.tertiary)
                }
            }
        }
    }

    private func tickLine(_ index: Int) {
        guard !busy else { return }
        ticking.insert(index)
        let done = forge.checklist.indices.filter { forge.checklist[$0].done || ticking.contains($0) }
        busy = true
        problem = nil
        Task {
            if let said = await tick(done) {
                problem = said
                ticking.remove(index)
            }
            busy = false
        }
    }

    // MARK: Pull request

    @ViewBuilder
    private var pullRequest: some View {
        if let author = forge.author {
            Text("Opened by \(author)").appText(.supporting).foregroundStyle(Paper.secondary)
        }
        if let shots = forge.screenshots, !shots.isEmpty {
            ScrollView(.horizontal) {
                HStack(spacing: Paper.Space.s) {
                    ForEach(shots, id: \.self) { shot in
                        Button { openURL(shot) } label: {
                            AsyncImage(url: shot) { image in
                                image.resizable().scaledToFit()
                            } placeholder: {
                                Rectangle().fill(Paper.raised).frame(width: 160, height: 120)
                            }
                            .frame(maxHeight: 200)
                            .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.card))
                        }
                        .buttonStyle(.paperCard)
                        .help(shot.absoluteString)
                        .accessibilityLabel("Screenshot")
                    }
                }
            }
        }
        TextField(ForgeRequestWords.notePrompt, text: $note, axis: .vertical)
            .textFieldStyle(.roundedBorder)
            .lineLimit(1...4)
    }

    private func send(_ action: DaemonAPI.RequestsAnswer.Answer.Approval.Action) {
        guard !busy else { return }
        busy = true
        problem = nil
        Task {
            problem = await review(action, note)
            busy = false
        }
    }
}

/// The card's words (#10725).
enum ForgeRequestWords {
    static let approve = "Approve"
    static let requestChanges = "Request Changes"
    static let changesHelp = "Say what to change in the note first."
    static let notePrompt = "Note for the review (needed for Request Changes)"
    static let noChecklist = "It has no \u{201C}What you do\u{201D} checklist. Open it to do the step."
}
