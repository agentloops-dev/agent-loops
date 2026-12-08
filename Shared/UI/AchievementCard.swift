import AgentsKitCore
import SwiftUI

/// The one-time card when an achievement is earned (#984), on the Mac and the iPad; the page
/// draws `AchievementCard` in AchievementCard.tsx. Small, and it goes when closed or opened.
/// On the Mac, See Achievements opens the Multiplier page, where the badges are (#3987). No
/// notification is ever sent for one.
struct AchievementCard: View {
    let achievement: Achievement
    let open: () -> Void
    let dismiss: () -> Void

    var body: some View {
        // An Ask (#5031, #8611): Dismiss on the left, See Achievements last.
        AskCard(icon: "checkmark.seal.fill", title: achievement.title, asker: "Achievement", size: .sidebar) {
            EmptyView()
        } decline: {
            AskDecline(AskDecline.dismiss, action: dismiss)
                .accessibilityLabel("Dismiss achievement")
        } buttons: {
            Button("See Achievements", action: open)
                .buttonStyle(.paperProminent)
        }
        .accessibilityLabel("Achievement earned: \(achievement.title)")
    }
}
