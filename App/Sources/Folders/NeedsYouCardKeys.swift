import AgentsKitCore
import SwiftUI

/// One card of Needs you: a machine or account card, or an achievement.
enum NeedsYouCard: Identifiable {
    case account(AccountCardItem)
    case achievement(Achievement)

    var id: String {
        switch self {
        case .account(let item): item.id
        case .achievement(let achievement): "achievement:\(achievement.rawValue)"
        }
    }

    /// What the keys do to it when it is picked (#8951).
    var kind: NeedsYouCards.Kind {
        switch self {
        case .account(let item): item.kind.key
        case .achievement: .achievement
        }
    }

    /// Every card on show, in #8557's order: the machine and account cards, then an achievement.
    @MainActor static func all(in model: AppModel, showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> [NeedsYouCard] {
        model.accountCardItems(showsOffer: showsOffer).map(NeedsYouCard.account)
            + (model.achievementCard.map { [NeedsYouCard.achievement($0)] } ?? [])
    }
}

extension AccountCardKind {
    /// The kind the keys go by (#8951): a lock card of any sort is a lock.
    var key: NeedsYouCards.Kind {
        switch self {
        case .join: .join
        case .capReached: .capReached
        case .channelLink: .channelLink
        case .secretOffer: .secretOffer
        case .signIn: .signIn
        case .lock: .lock
        }
    }
}

/// A Notice dismissed in a project window (#8951), while its toast offers Undo for
/// `ToastTime.undo`. Dismissed is per client, so Undo only puts it back here.
struct CardUndo: Identifiable, Equatable {
    enum Card: Equatable {
        case capReached(DaemonAPI.CapReached)
        case achievement(Achievement)
    }

    let id = UUID()
    let card: Card
}

extension AppModel {
    /// Dismiss on a Notice, or Delete on a picked one (#8951): it goes, and the window offers Undo.
    func dismissCard(_ card: CardUndo.Card, in window: FolderWindowState) {
        switch card {
        case .capReached(let reached): people.dismissCap(reached)
        case .achievement(let achievement): dismissAchievement(achievement)
        }
        window.cardUndo = CardUndo(card: card)
    }

    /// Undo on the toast: the card back.
    func undoCardDismiss(_ undo: CardUndo, in window: FolderWindowState) {
        if window.cardUndo?.id == undo.id { window.cardUndo = nil }
        switch undo.card {
        case .capReached(let reached): people.restoreCap(reached)
        case .achievement(let achievement): restoreAchievement(achievement)
        }
    }

    /// ⌘↩ on a picked card (#8951): its primary, as a click would. Only the kinds that take it.
    func pressPrimary(of card: NeedsYouCard, in window: FolderWindowState) {
        guard card.kind.takesCommandReturn else { return }
        switch card {
        case .achievement(let achievement):
            // Open, as the card's own press does.
            dismissAchievement(achievement)
            window.pick = .achievements
        case .account(.secretOffer(let offer)):
            // Use the Agent's, the primary, when it can be chosen.
            guard offer.waitsForYou, offer.mine != nil, !userScope.offerAnswers.isAnswering(offer) else { return }
            Task { await chooseSecretOffer(offer, useTheAgents: true) }
        case .account(.capReached):
            // Set Cap…: a sheet the card holds, so the card opens it.
            window.pressedCard = card.id
        case .account:
            break
        }
    }

    /// Delete on a picked card (#8951): a Notice is dismissed; any other card stays.
    func dismissPicked(_ card: NeedsYouCard, in window: FolderWindowState) {
        guard card.kind.deleteDismisses else { return }
        switch card {
        case .account(.capReached(let reached)): dismissCard(.capReached(reached), in: window)
        case .achievement(let achievement): dismissCard(.achievement(achievement), in: window)
        case .account: break
        }
    }
}

/// "Dismissed." with Undo (#8951), at the bottom centre of a project window's page, for
/// `ToastTime.undo`; `Toast` holds the seconds while the pointer, the focus or VoiceOver is on it.
struct CardUndoToast: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    /// The prompt bar's height under it, if any (`ToastLiftKey`).
    var lift: CGFloat = 0

    var body: some View {
        if let undo = window.cardUndo {
            Toast(tone: .success, text: NeedsYouCards.dismissed, id: undo.id, undo: true,
                  announcement: NeedsYouCards.dismissedAnnouncement,
                  dismiss: { if window.cardUndo?.id == undo.id { window.cardUndo = nil } }) {
                Button(ArchiveUndo.undoLabel) { model.undoCardDismiss(undo, in: window) }
            }
            .accessibilityAction(named: ArchiveUndo.undoLabel) { model.undoCardDismiss(undo, in: window) }
            .padding(.horizontal, 16)
            .padding(.bottom, lift + 12)
            .id(undo.id)
        }
    }
}

extension View {
    /// A Needs you card as an item of the list (#8951): picked with ↑ ↓ as a row is, and the
    /// 2 pt accent ring round it while it is picked (#8581, Keyboard).
    func pickableCard(_ id: String) -> some View {
        modifier(PickableCard(id: id))
    }
}

private struct PickableCard: ViewModifier {
    let id: String
    @Environment(\.sidebarPicks) private var picks
    @Environment(\.paperRowDots) private var dotRows

    func body(content: Content) -> some View {
        let picked = picks.items.contains(.card(id))
        content
            .paperRowSelected(dotRows && picked)
            .overlay {
                if !dotRows, picked {
                    RoundedRectangle(cornerRadius: Paper.Radius.card)
                        .strokeBorder(Paper.accent, lineWidth: 2)
                        .allowsHitTesting(false)
                }
            }
            .tag(SidebarItem.card(id))
    }
}
