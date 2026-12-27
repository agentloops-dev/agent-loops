import AgentsKitCore
import SwiftUI

/// A channel identity waiting to be linked (#1762, spec 736 US7): "Link Slack user @sam
/// to you?" with Approve / Deny. A request that names nobody is the one person's too
/// (#10657). At the top of the sidebar on the Mac and the Remote, beside the join card, and
/// in Control plane ▸ Channels.
struct ChannelLinkCard: View {
    let request: DaemonAPI.ChannelLinkRequest
    /// Answered from here and not decided yet.
    let isAnswering: Bool
    /// Approve (true) or Deny.
    let answer: (_ approve: Bool) -> Void

    var body: some View {
        // An Ask (#5031, #8611): Deny on the left, Approve last.
        AskCard(icon: request.channel == "email" ? "envelope" : "bubble.left", title: ChannelLinkWords.ask(request),
                asker: ChannelLinkWords.detail(request), size: .sidebar) {
            Text(ChannelLinkWords.explanation(request))
                .appText(.fine)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } decline: {
            AskDecline("Deny") { answer(false) }
                .disabled(isAnswering)
        } buttons: {
            if isAnswering { ProgressView().controlSize(.small) }
            Button("Approve") { answer(true) }
                .buttonStyle(.paperProminent)
                .disabled(isAnswering)
        }
        .accessibilityLabel(ChannelLinkWords.ask(request))
    }
}
