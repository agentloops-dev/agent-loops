import AgentsKitCore
import SwiftUI

/// The cards at the top of Needs you in a project window's Sessions (#8566, epic #8559):
/// the machine and account cards and a new achievement, in #8557's order, as
/// compact `AskCard`s. At most 3 show (2 in a window under 900 pt, #9332); the rest fold under
/// "N more requests". While the rail's search is on, they show only their title lines (#9332). The machine and
/// account cards are the same in every project window, and so marked; one answered while another
/// window is in front leaves a settled line for 4 s (#8731). With no card and no row that
/// waits, one quiet line keeps the group in its place.
struct NeedsYouCardsView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.appearsActive) private var appearsActive
    @Environment(\.paperRowDots) private var dotRows
    let window: FolderWindowState
    /// Which secret offers show in this window (#8731).
    let showsOffer: (DaemonAPI.SecretOffer) -> Bool
    /// A row waits under the cards (a session, a request, an approval): no quiet line then.
    var rowsWait = false
    @State private var settled = SettledCards()

    /// The same cards, told whether a row waits under them.
    func waiting(_ rowsWait: Bool) -> Self {
        var cards = self
        cards.rowsWait = rowsWait
        return cards
    }

    /// The Ask cards, which count in Needs you's heading: cap reached and an achievement are
    /// Notices and do not (#8581).
    @MainActor func asks(in model: AppModel) -> Int {
        model.accountCardItems(showsOffer: showsOffer).filter { $0.kind != .capReached }.count
    }

    var body: some View {
        let accounts = model.accountCardItems(showsOffer: showsOffer)
        let cards = NeedsYouCard.all(in: model, showsOffer: showsOffer)
        let split = NeedsYouCards.split(cards, showsAll: window.showsAllCards, short: window.isShort)
        let lines = settled.shown(at: .now)
        let ids = model.accountCards(showsOffer: showsOffer)
        Group {
            // Quiet rows (#9968): Needs you is not a group, so no line says it is empty.
            if !dotRows, NeedsYouCards.isEmpty(cards: cards.count, settled: lines.count, rowsWait: rowsWait) {
                quietLine
            }
            if !dotRows, !accounts.isEmpty {
                scopeLine
            }
            ForEach(split.shown) { card in
                switch card {
                case .account(let item):
                    // Picked with ↑ ↓, for ⌘↩ and Delete (#8951).
                    AccountCardView(item: item, window: window)
                case .achievement(let achievement):
                    // An achievement just earned (#984): a Notice, once, until dismissed or opened.
                    AchievementCard(achievement: achievement,
                                    open: { model.dismissAchievement(achievement); window.pick = .achievements },
                                    dismiss: { model.dismissCard(.achievement(achievement), in: window) })
                        .listRowSeparator(.hidden)
                        .pickableCard(card.id)
                }
            }
            if split.folded > 0 || window.showsAllCards && cards.count > NeedsYouCards.most(short: window.isShort) {
                foldLine(folded: split.folded)
            }
            ForEach(lines) { line in
                SettledCardLine(line: line)
            }
        }
        .environment(\.askCardAsRow, dotRows)
        .environment(\.askCardTitleOnly, NeedsYouCards.showsTitlesOnly(search: window.search))
        .onChange(of: ids, initial: true) { _, ids in
            settled.update(ids, at: .now, inFront: appearsActive)
        }
        // Let the line go once its 4 s are over.
        .task(id: settled.nextChange) {
            guard let next = settled.nextChange else { return }
            try? await Task.sleep(for: .seconds(max(0, next.timeIntervalSinceNow)))
            guard !Task.isCancelled else { return }
            settled.update(model.accountCards(showsOffer: showsOffer), at: .now, inFront: appearsActive)
        }
    }

    /// "Nothing needs you now": grey, not yellow.
    private var quietLine: some View {
        Text(NeedsYouCards.empty)
            .appText(.supporting)
            .foregroundStyle(Paper.secondary)
            .selectionDisabled()
    }

    /// "Same in every window", over the machine and account cards (#8731).
    private var scopeLine: some View {
        Text(ProjectWindowCards.scope)
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
            .listRowSeparator(.hidden)
            .selectionDisabled()
    }

    /// "N more requests", or "Show fewer requests" once opened.
    private func foldLine(folded: Int) -> some View {
        let open = folded == 0
        let words = open ? NeedsYouCards.fewer : NeedsYouCards.more(folded)
        return HStack(spacing: Paper.SidebarRow.gap) {
            Image(icon: "chevron.right")
                .imageScale(.small)
                .rotationEffect(.degrees(open ? 90 : 0))
                .foregroundStyle(Paper.secondary)
                .frame(width: Paper.SidebarRow.mark)
            Text(words)
                .lineLimit(1)
                .foregroundStyle(Paper.secondary)
            Spacer(minLength: 4)
        }
        .appText(.supporting)
        .contentShape(Rectangle())
        .onTapGesture { withAnimation(Paper.Motion.standard) { window.showsAllCards.toggle() } }
        .selectionDisabled()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(words)
        .accessibilityValue(open ? "unfolded" : "folded")
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { window.showsAllCards.toggle() }
    }
}
