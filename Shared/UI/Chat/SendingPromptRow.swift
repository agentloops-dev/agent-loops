import AgentsKitCore
import SwiftUI

/// A prompt sent from here that its host has not yet written in the transcript (#4814):
/// the person's bubble, drawn as the prompt bar empties, so a send shows at once. Dimmed
/// until the host's own entry takes its place; a send that fails takes it away and gives
/// the words back to the prompt bar.
///
/// On the approved design (#8742) it is `ChatMessage`: dashed with "Sending…", and a send
/// that fails with a reason stays as **Not sent**, with Try Again and Edit.
struct SendingPromptRow: View {
    @Environment(\.chatActions) private var actions
    @Environment(\.chatSharpened) private var sharpened
    let prompt: AgentsModel.SendingPrompt
    let agentID: UUID

    var body: some View {
        if sharpened {
            let message = ChatMessage(state: prompt.failure.map(ChatMessageState.notSent) ?? .sending, words: {
                Text(prompt.text).textSelection(.enabled)
            }, buttons: prompt.failure == nil ? nil : AnyView(HStack(spacing: Paper.Space.s) {
                ChatMessageButton("Try Again", help: "Send these words again") {
                    Task { await actions.retrySending(prompt, agentID) }
                }
                ChatMessageButton("Edit", help: "Put these words back in the prompt bar") {
                    actions.editSending(prompt, agentID)
                }
            }))
            #if os(macOS)
            // One element, so the label never sits over a child's (stacked labels crash AppKit).
            message
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(prompt.failure.map { "Not sent: \(prompt.text). \($0)" } ?? "Sending: \(prompt.text)")
                .accessibilityAction(named: "Try Again") {
                    guard prompt.failure != nil else { return }
                    Task { await actions.retrySending(prompt, agentID) }
                }
                .accessibilityAction(named: "Edit") {
                    guard prompt.failure != nil else { return }
                    actions.editSending(prompt, agentID)
                }
            #else
            message.accessibilityElement(children: .contain)
            #endif
        } else {
            Text(prompt.text)
                .appText(.reading)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
                .padding(12)
                .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                .padding(.leading, 60)
                .frame(maxWidth: .infinity, alignment: .trailing)
                // One element, so the label never sits over a child's (stacked labels crash AppKit).
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("Sending: \(prompt.text)")
        }
    }
}
