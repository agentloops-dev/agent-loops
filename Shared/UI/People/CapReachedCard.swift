import AgentsKitCore
import SwiftUI

/// A bot stopped at its cap (#1761, #2073): what it spent of which cap, with Group and Cap…
/// and OK. In the sidebar beside the join cards on the Mac and the Remote, so an admin sees
/// it without opening People; the web page's is in Console ▸ Requests.
struct CapReachedCard: View {
    let reached: DaemonAPI.CapReached
    /// The control plane, or nil while it cannot be reached.
    let control: DaemonClient?
    let people: PeopleState

    @State private var isChanging = false

    private var bot: DaemonAPI.PersonRow? { people.list?.people.first { $0.id == reached.user } }

    var body: some View {
        // An Ask (#5031, #8611): Dismiss on the left, Set Cap… last.
        AskCard(icon: "dollarsign.circle", title: BotWords.capReachedTitle(reached), size: .sidebar) {
            Text(BotWords.capReached(reached))
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } decline: {
            AskDecline(AskDecline.dismiss) { people.dismissCap(reached) }
        } buttons: {
            Button(BotWords.setCap) { isChanging = true }
                .buttonStyle(.paperProminent)
                .disabled(bot == nil || control == nil)
        }
        .accessibilityLabel(BotWords.capReachedTitle(reached))
        .sheet(isPresented: $isChanging) {
            if let bot {
                // A change is told as control/peopleChanged, which takes the card away.
                BotSheet(control: control, bot: bot, groups: people.groups) {}
                    .paperSheet()
            }
        }
    }
}
