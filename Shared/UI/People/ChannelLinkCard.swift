import AgentsKitCore
import SwiftUI

/// A channel identity waiting to be linked (#1762, spec 736 US7): "Link Slack user @sam
/// to you?" with Approve / Deny. For an admin, a request that names nobody has a person to
/// send it on to instead: only that person approves it. At the top of the sidebar on the
/// Mac and the Remote, beside the join card, and in Control plane ▸ Channels; the web
/// page's is `Web/src/views/ChannelLinks.tsx`.
struct ChannelLinkCard: View {
    let request: DaemonAPI.ChannelLinkRequest
    /// Whom an admin may send a request that names nobody on to.
    let people: [DaemonAPI.PersonRow]
    /// Answered from here and not decided yet.
    let isAnswering: Bool
    /// Approve (true) or Deny; with a person, Send to them.
    let answer: (_ approve: Bool, _ to: String?) -> Void

    @State private var sendTo = ""

    var body: some View {
        // An Ask (#5031, #8611): Deny on the left, Approve (or Send) last.
        AskCard(icon: request.channel == "email" ? "envelope" : "bubble.left", title: ChannelLinkWords.ask(request),
                asker: ChannelLinkWords.detail(request), size: .sidebar) {
            if request.forUser == nil {
                Picker("Person", selection: $sendTo) {
                    Text("Choose…").tag("")
                    ForEach(people) { person in Text(person.name).tag(person.id) }
                }
                .pickerStyle(.menu)
                .controlSize(.small)
            }
            Text(ChannelLinkWords.explanation(request))
                .appText(.fine)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } decline: {
            AskDecline("Deny") { answer(false, nil) }
                .disabled(isAnswering)
        } buttons: {
            if isAnswering { ProgressView().controlSize(.small) }
            Group {
                if request.forUser == nil {
                    Button("Send") { answer(true, sendTo) }
                        .buttonStyle(.paperProminent)
                        .disabled(sendTo.isEmpty)
                } else {
                    Button("Approve") { answer(true, nil) }
                        .buttonStyle(.paperProminent)
                }
            }
            .disabled(isAnswering)
        }
        .reviewingFromRow(request.forUser == nil ? "Choose Person and Send…" : nil)
        .accessibilityLabel(ChannelLinkWords.ask(request))
    }
}
