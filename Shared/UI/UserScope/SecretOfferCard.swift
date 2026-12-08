import AgentsKitCore
import SwiftUI

/// A secret an agent saved on one of the person's machines (#5308), at the top of the sidebar
/// beside the machines that ask to join. A name the person has already waits for Keep Yours or
/// Use the Agent's; any other is taken by the Mac window at once, so it shows here only until
/// then. The Remote does not seal (`choose` is nil): its card says where to choose. The web
/// page's is `Web/src/views/SecretOffers.tsx`.
struct SecretOfferCard: View {
    let offer: DaemonAPI.SecretOffer
    let isAnswering: Bool
    let failure: String?
    /// Keep Yours (false) or Use the Agent's (true); nil on a client that does not seal.
    let choose: ((_ useTheAgents: Bool) -> Void)?

    var body: some View {
        // An Ask (#5031, #8611): Keep Yours, then Use the Agent's last. An offer that does not
        // wait for the person, or a client that does not seal, has no foot.
        // The name in the code face, as markdown code.
        AskCard(icon: "key", title: "`\(offer.name)`", hasFoot: offer.waitsForYou && choose != nil, size: .sidebar) {
            Text(SecretOfferWords.line(offer))
                .appText(.supporting)
                .fixedSize(horizontal: false, vertical: true)
            if offer.waitsForYou, choose == nil {
                Text(SecretOfferWords.chooseElsewhere)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let failure { FieldNote(text: failure) }
        } decline: {
            EmptyView()
        } buttons: {
            if offer.waitsForYou, let choose {
                if isAnswering { ProgressView().controlSize(.small) }
                Group {
                    Button(SecretOfferWords.keepYours) { choose(false) }
                        .buttonStyle(.paper)
                    Button(SecretOfferWords.useTheAgents) { choose(true) }
                        .buttonStyle(.paperProminent)
                        .disabled(offer.mine == nil)
                }
                .disabled(isAnswering)
            }
        }
        .accessibilityLabel("\(offer.name): \(SecretOfferWords.line(offer))")
    }
}
