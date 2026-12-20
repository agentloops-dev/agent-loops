import AgentsKitCore
import SwiftUI

/// A form at the end of the chat. Forms with several fields keep their pages.
struct ElicitationSheet: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.supportsMultipleWindows) private var supportsMultipleWindows
    @Environment(\.openWindow) private var openWindow
    @Environment(\.inTakeOver) private var inTakeOver
    let request: ElicitationRequest
    var optionKeys = false

    var sendingChanged: (Bool, Bool) -> Void = { _, _ in }
    @State private var answerState = AskAnswerAttempt()

    private var headTitle: String { Self.title(of: request) }

    static func title(of request: ElicitationRequest) -> String {
        request.handOff?.step ?? request.secret?.name ?? request.title
    }

    private var glyph: String {
        if request.handOff != nil { return "hand.raised" }
        if request.secret != nil { return "key" }
        if case .url = request.mode { return "globe" }
        return "questionmark.circle"
    }

    private var schema: ElicitationSchema? {
        guard request.secret == nil, request.handOff == nil, case .form(let schema) = request.mode else { return nil }
        return schema
    }

    var body: some View {
        let single = schema.flatMap(Self.oneTapChoice)
        let choices = single?.choices ?? []
        let noAnswer = single?.property.isRequired == false
        let stacks = choices.count + (noAnswer ? 1 : 0) > 2
        AskCard(icon: glyph, title: headTitle, asker: model.work.askerLine(request.agentID),
                hasFoot: single != nil || pageLink != nil) {
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                if request.secret == nil, request.handOff == nil,
                   let message = request.message, message != request.title {
                    MarkdownText(markdown: message)
                        .appText(.reading)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if request.secret == nil, request.handOff == nil, let image = request.imagePath {
                    AskImage(path: image)
                }
                if let single {
                    if let description = schema?.description {
                        Text(description).appText(.reading).foregroundStyle(Paper.secondary)
                    }
                    if stacks {
                        VStack(spacing: Paper.Space.s) {
                            choiceButtons(single.property, choices, noAnswer: noAnswer)
                        }
                        .environment(\.askButtonsFillWidth, true)
                    }
                } else {
                    form
                }
            }
            .disabled(answerState.isSending)
        } decline: {
            AskDecline(retryTitle(pageLink == nil ? AskDecline.noThanks : "Gave up", action: .decline)) {
                send("Declining…", action: .decline)
            }
            if pageLink == nil {
                AskDecline(retryTitle(AskDecline.dismiss, action: .cancel), action: dismiss)
            }
            RemoteAskLater(id: request.id)
        } buttons: {
            if let single, !stacks {
                choiceButtons(single.property, choices, noAnswer: noAnswer)
            } else if let link = pageLink {
                Button { send("Sending…", action: .accept) } label: {
                    AnswerLabel(fillsWidth: false, title: retryTitle("Done", action: .accept), note: nil)
                }
                .buttonStyle(.paperCard)
                if let url = URL(string: link) {
                    Link(destination: url) {
                        AnswerLabel(fillsWidth: false, title: "Open", note: link)
                    }
                    .buttonStyle(.paperProminentCard)
                }
            }
        }
        .askAnswer(answerState.card)
        .disabled(isStale)
        .modifier(RemotePadOptionKeys(titles: choices.map(\.title),
                                     enabled: single != nil && optionKeys && !isStale && !answerState.isSending) {
            if let single { choose(choices[$0], property: single.property) }
        })
        .chatColumn()
    }

    private var pageLink: String? {
        guard request.secret == nil, request.handOff == nil, case .url(let link) = request.mode else { return nil }
        return link
    }

    @ViewBuilder private var form: some View {
        if let handOff = request.handOff {
            HandOffCard(handOff: handOff, open: inTakeOver || handOff.window != nil || !model.agent(request.agentID, has: Capability.browser1) ? nil : openAgentBrowser,
                        elsewhere: handOff.window.map { HandOffCard.inWindow($0, on: model.answerRecipient(request.agentID)) }
                            ?? (inTakeOver ? nil : "This machine’s Agent Loops is too old to show its browser here. Update it, then open the page."),
                        host: model.answerRecipient(request.agentID), sending: answerState.isSending) { done, note in
                send("Sending…", action: .accept, content: ElicitationRequest.handOffAnswer(done: done, note: note))
            }
        } else if let secret = request.secret {
            SecretAskCard(secret: secret, reason: request.secretReason,
                          host: model.answerRecipient(request.agentID), sending: answerState.isSending,
                          dismiss: dismiss) { answer in
                if let answer {
                    send("Saving…", action: .accept, content: answer.content)
                } else {
                    send("Declining…", action: .decline)
                }
            }
        } else if let schema {
            FormPages(schema: schema, send: { _, action, content in
                send("Sending…", action: action, content: content)
            }, dismiss: dismiss, optionKeys: optionKeys && !isStale && !answerState.isSending,
                requestID: request.id, answerTitle: { retryTitle($0, action: $1) })
        }
    }

    private func openAgentBrowser() {
        OpenTakeOver(supportsMultipleWindows: supportsMultipleWindows, openWindow: openWindow, model: model)(
            TakeOverKey(agentID: request.agentID, source: .browser))
    }

    /// The one question this form is really asking, when it is only asking one.
    ///
    /// Deliberately more generous than `ElicitationSchema.singleChoice`, which wants a
    /// schema of exactly one property. The elicitation that actually arrives here is
    /// this app's own question tool's, and it sends *two*: `question_0` for the choices
    /// and an optional `question_0_custom` for a free-text "Other". Held to one property,
    /// the commonest question in the app would fall through to "this wants your Mac",
    /// which is the opposite of the point.
    ///
    /// So: one page — `pages` is what groups a note with the question it belongs to —
    /// a first property offering choices, and nothing else on the form that has to be
    /// filled in. The free text is what gets given up by answering from a phone, and
    /// giving up an optional box to answer in one tap is the trade this screen is for.
    static func oneTapChoice(in schema: ElicitationSchema)
        -> (property: ElicitationSchema.Property, choices: [ElicitationSchema.Property.Choice])? {
        guard schema.pages.count == 1, let asked = schema.pages[0].first,
              case .string(_, _, _, let choices) = asked.kind,
              let choices, !choices.isEmpty,
              // Anything else that must be answered cannot be, from here.
              !schema.properties.contains(where: { $0.name != asked.name && $0.isRequired })
        else { return nil }
        return (asked, choices)
    }

    @ViewBuilder private func choiceButtons(_ property: ElicitationSchema.Property,
                                            _ choices: [ElicitationSchema.Property.Choice],
                                            noAnswer: Bool) -> some View {
        if noAnswer {
            Button {
                send("Sending…", action: .accept, content: [property.name: .string("")])
            } label: {
                AnswerLabel(fillsWidth: false, title: retryTitle("No answer", action: .accept), note: nil)
            }
            .buttonStyle(.paperCard)
        }
        ForEach(choices.reversed()) { choice in
            let title = answerState.title(choice.title, id: "choice:" + choice.value)
            let label = AnswerLabel(fillsWidth: false, title: title, note: choice.description)
            if choice.id == choices.first?.id {
                Button { choose(choice, property: property) } label: { label }
                    .buttonStyle(.paperProminentCard)
            } else {
                Button { choose(choice, property: property) } label: { label }
                    .buttonStyle(.paperCard)
            }
        }
    }

    private func choose(_ choice: ElicitationSchema.Property.Choice, property: ElicitationSchema.Property) {
        send("Sending…", action: .accept, content: [property.name: .string(choice.value)], id: "choice:" + choice.value)
    }

    private var isStale: Bool {
        model.isStale(on: model.work.agent(request.agentID)?.host ?? .mac)
    }

    private func retryTitle(_ title: String, action: DaemonAPI.AnswerElicitationRequest.Action) -> String {
        answerState.title(title, id: action.rawValue)
    }

    private func dismiss() {
        send("Dismissing…", action: .cancel)
    }

    private func send(_ verb: String, action: DaemonAPI.AnswerElicitationRequest.Action,
                      content: [String: JSONValue] = [:], id: String? = nil) {
        guard !isStale, answerState.begin(id ?? action.rawValue, verb: verb) else { return }
        sendingChanged(true, false)
        Task {
            let failure = await model.answerInCard(request, action: action, content: content, reason: nil)
            answerState.finish(failure)
            sendingChanged(false, failure == nil)
        }
    }
}
