import AgentsKitCore
import SwiftUI

/// A permission question at the end of the chat.
struct PermissionSheet: View {
    @Environment(RemoteModel.self) private var model
    let request: PermissionRequest
    var optionKeys = false
    var sendingChanged: (Bool, Bool) -> Void = { _, _ in }

    @State private var answerState = AskAnswerAttempt()
    private var allowing: [PermissionOption] { request.options.filter(\.kind.allows) }
    private var rejects: [PermissionOption] { request.options.filter { !$0.kind.allows } }

    /// How tall the question wants to be, measured, so a short one is not padded out
    /// to the cap and a long one scrolls rather than pushing the buttons off screen.
    @State private var questionHeight: CGFloat = 0

    /// As tall as the question may get before it scrolls: enough for a command and a
    /// short diff, and short enough to leave the answers and the conversation above.
    private static let questionCap: CGFloat = 380

    var body: some View {
        AskCard(icon: request.toolCall.isPlanApproval ? "list.number" : "terminal",
                title: request.toolCall.title,
                asker: model.work.askerLine(request.agentID, subagent: request.subagent)) {
            question
            if allowing.count > 2 {
                VStack(spacing: Paper.Space.s) {
                    ForEach(allowing.reversed()) { optionButton($0) }
                }
                .environment(\.askButtonsFillWidth, true)
            }
        } decline: {
            ForEach(rejects) { option in
                AskDecline(answerState.title(option.name, id: option.id)) { answer(option) }
                    .disabled(isStale || answerState.isSending)
            }
            RemoteAskLater(id: request.id)
                .disabled(isStale || answerState.isSending)
        } buttons: {
            if allowing.count <= 2 {
                ForEach(allowing.reversed()) { optionButton($0) }
            }
        }
        .askAnswer(answerState.card)
        .modifier(RemotePadOptionKeys(titles: request.options.map(\.name),
                                     enabled: optionKeys && !isStale && !answerState.isSending) {
            answer(request.options[$0])
        })
        .chatColumn()
    }

    /// Title, kind and what it wants to do — everything above the answers. Scrolls
    /// when tall so the buttons stay reachable.
    private var question: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    if let kind = request.toolCall.kind, !request.toolCall.isPlanApproval {
                        Text(kind).appText(.fine).foregroundStyle(Paper.secondary)
                    }
                }
                detail
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { questionHeight = $0 }
        }
        .scrollBounceBehavior(.basedOnSize)
        .frame(height: questionHeight > 0 ? min(questionHeight, Self.questionCap) : nil)
    }

    /// What it actually wants to do: the command, or the change. Shown, not summarised
    /// — the point of being asked is to see what is being asked.
    ///
    /// Except a plan the runtime wrote to a file: that is a page, opened as one, and a
    /// whole plan in this card would push the answers off the screen. A plan it only
    /// sent as text is shown here, as the window does (#243); the question's own
    /// scroll keeps the answers in reach.
    @ViewBuilder
    private var detail: some View {
        if let plan = request.toolCall.planFile {
            Button("Show plan") { model.openPlan(plan) }
                .buttonStyle(.paper)
        } else if let text = request.toolCall.planText {
            Text((try? AttributedString(markdown: text, options: .init(
                interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text))
                .appText(.reading)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        } else if !request.toolCall.content.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(Array(request.toolCall.content.enumerated()), id: \.offset) { _, piece in
                    switch piece {
                    case .diff(let diff):
                        DiffView(diff: diff)
                    case .content(let block):
                        BlocksView(blocks: [block])
                            .appText(.reading)
                    case .terminal, .unknown:
                        EmptyView()
                    }
                }
            }
        }
    }

    @ViewBuilder private func optionButton(_ option: PermissionOption) -> some View {
        let title = answerState.title(option.name, id: option.id)
        if option.id == allowing.first?.id {
            Button { answer(option) } label: { AnswerLabel(fillsWidth: false, title: title, note: nil) }
                .buttonStyle(.paperProminentCard)
                .disabled(isStale || answerState.isSending)
        } else {
            Button { answer(option) } label: { AnswerLabel(fillsWidth: false, title: title, note: nil) }
                .buttonStyle(.paperCard)
                .disabled(isStale || answerState.isSending)
        }
    }

    private var isStale: Bool {
        model.isStale(on: model.work.agent(request.agentID)?.host ?? .mac)
    }

    private func answer(_ option: PermissionOption) {
        guard !isStale, answerState.begin(option.id, verb: option.kind.allows ? "Approving…" : "Denying…") else { return }
        sendingChanged(true, false)
        Task {
            let failure = await model.answerInCard(request, optionID: option.optionID)
            answerState.finish(failure)
            sendingChanged(false, failure == nil)
        }
    }
}

/// The existing Later action, after the decline links on a chat ask.
struct RemoteAskLater: View {
    @Environment(RemoteModel.self) private var model
    @State private var showsTimes = false
    let id: UUID

    var body: some View {
        if let request = model.work.requests.first(where: { $0.id == id && $0.state == .open }) {
            if request.isDeferred {
                AskDecline("Bring Back Now") { Task { await model.undeferRequest(request) } }
            } else {
                AskDecline("Later") { showsTimes = true }
                    .heldAlert("Later", isPresented: $showsTimes) {
                        ForEach(NeedRequest.Later.allCases, id: \.self) { later in
                            Button(later.word) { Task { await model.deferRequest(request, later) } }
                        }
                        Button("Cancel", role: .cancel) {}
                    } message: {
                        Text("Out of Needs you until then. It still waits for your answer.")
                    }
            }
        }
    }
}
