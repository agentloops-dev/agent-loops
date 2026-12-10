import AgentsKitCore
import Foundation

/// The achievements (#984): kept on the host, drawn on the Achievements page (#1067), and a
/// one-time card in the sidebar for each one earned while this window has been looking.
extension AppModel {
    /// As asked on connecting; then heard as it changes.
    func takeAchievements(_ achievements: Achievements) {
        work.replaceAchievements(achievements)
        // The first look on this root: what was earned before is not news.
        if achievementsSeen == nil { keepAchievementsSeen(achievements.unseen(nil).seen) }
    }

    /// The card to show: the first achievement earned and not yet seen in this window.
    var achievementCard: Achievement? {
        guard let achievementsSeen else { return nil }
        return work.achievements?.unseen(achievementsSeen).show.first
    }

    /// Closed or opened: it does not come back.
    func dismissAchievement(_ achievement: Achievement) {
        keepAchievementsSeen((achievementsSeen ?? []).union([achievement.rawValue]))
    }

    /// Undo after Dismiss (#8951): the card back, as not yet seen.
    func restoreAchievement(_ achievement: Achievement) {
        keepAchievementsSeen((achievementsSeen ?? []).subtracting([achievement.rawValue]))
    }

    private func keepAchievementsSeen(_ seen: Set<String>) {
        achievementsSeen = seen
        AchievementsSeenStore.seen = seen
    }
}

/// The achievements this window has shown, in `WindowDefaults`, so a scratch copy keeps its own.
enum AchievementsSeenStore {
    static var seen: Set<String>? {
        get { WindowDefaults.store.stringArray(forKey: "achievements.seen").map { Set(KeyValueBounds.shown.kept($0)) } }
        set {
            guard let newValue else { return WindowDefaults.store.removeObject(forKey: "achievements.seen") }
            // store-bounds: kind=key-value; count=100; age=until-deleted; action=refuse; record=64B; applied=on write
            WindowDefaults.store.putEntry(KeyValueBounds.shown.kept(newValue.sorted()), forKey: "achievements.seen",
                                          most: KeyValueBounds.shown.total)
        }
    }
}
