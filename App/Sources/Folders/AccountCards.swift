import AgentsKitCore
import SwiftUI

/// The machine and account cards (join, cap reached, channel link, secret offer, sign-in,
/// machine lock and recovery key): what the person answers for their machines and account,
/// not for one project. The main window lists them at its top, a group each. A project's
/// window (#8731) lists them in one group marked "Same in every window", with a settled line
/// for 4 s when a card leaves while another window is in front.
struct AccountCards: View {
    @Environment(AppModel.self) private var model
    @Environment(\.appearsActive) private var appearsActive
    /// Which secret offers show here; every one in the main window.
    var showsOffer: (DaemonAPI.SecretOffer) -> Bool = { _ in true }
    /// A project's window: one group, marked, with settled lines.
    var inProjectWindow = false
    @State private var settled = SettledCards()

    var body: some View {
        if inProjectWindow {
            let cards = model.accountCards(showsOffer: showsOffer)
            let lines = settled.shown(at: .now)
            Group {
                if !cards.isEmpty || !lines.isEmpty {
                    Section {
                        ForEach(AccountCardKind.allCases, id: \.self) { kind in rows(kind) }
                        ForEach(lines) { line in
                            SettledCardLine(line: line)
                        }
                    } header: {
                        Text(ProjectWindowCards.scope).appText(.supporting)
                    }
                }
            }
            .onChange(of: cards, initial: true) { _, cards in
                settled.update(cards, at: .now, inFront: appearsActive)
            }
            // Let the line go once its 4 s are over.
            .task(id: settled.nextChange) {
                guard let next = settled.nextChange else { return }
                try? await Task.sleep(for: .seconds(max(0, next.timeIntervalSinceNow)))
                guard !Task.isCancelled else { return }
                settled.update(model.accountCards(showsOffer: showsOffer), at: .now, inFront: appearsActive)
            }
        } else {
            ForEach(AccountCardKind.allCases, id: \.self) { kind in
                if model.shows(kind, showsOffer: showsOffer) {
                    Section { rows(kind) }
                }
            }
        }
    }

    private func rows(_ kind: AccountCardKind) -> some View {
        ForEach(model.accountCardItems(kind, showsOffer: showsOffer)) { item in
            AccountCardView(item: item)
        }
    }
}

/// A card answered in another window (#8731): what it was about and "Answered in another
/// window", for 4 s.
struct SettledCardLine: View {
    let line: SettledCards.Line

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(line.what)
            Text(ProjectWindowCards.settled).foregroundStyle(Paper.secondary)
        }
        .fixedSize(horizontal: false, vertical: true)
        .activityIcon("checkmark.circle")
        .appText(.supporting)
        .selectionDisabled()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(line.what). \(ProjectWindowCards.settled).")
    }
}

/// One machine or account card (#8566): Needs you lists them one by one, at most 3 at a time.
enum AccountCardItem: Identifiable {
    case join(DaemonAPI.JoinRequest)
    case capReached(DaemonAPI.CapReached)
    case channelLink(DaemonAPI.ChannelLinkRequest)
    case secretOffer(DaemonAPI.SecretOffer)
    case signIn(DaemonAPI.SignInRequest)
    case thisDevice
    case recoveryKey
    case lockJoin(DaemonAPI.LockJoinRequest)

    var id: String {
        switch self {
        case .join(let request): "join:\(request.request)"
        case .capReached(let reached): "cap:\(reached.user)"
        case .channelLink(let request): "link:\(request.request)"
        case .secretOffer(let offer): "offer:\(offer.offer)"
        case .signIn(let request): "signin:\(request.request)"
        case .thisDevice: "lock:this"
        case .recoveryKey: "lock:recovery"
        case .lockJoin(let request): "lockjoin:\(request.request)"
        }
    }

    var kind: AccountCardKind {
        switch self {
        case .join: .join
        case .capReached: .capReached
        case .channelLink: .channelLink
        case .secretOffer: .secretOffer
        case .signIn: .signIn
        case .thisDevice, .recoveryKey, .lockJoin: .lock
        }
    }
}

/// One machine or account card, drawn as a row of the sidebar's list.
struct AccountCardView: View {
    @Environment(AppModel.self) private var model
    let item: AccountCardItem
    /// Needs you in a project window (#8951): the card is an item of the list, picked with
    /// ↑ ↓, and a Dismiss offers Undo there. Nil elsewhere: a card is not picked.
    var window: FolderWindowState?

    var body: some View {
        if window != nil {
            card
                .listRowSeparator(.hidden)
                .pickableCard(item.id)
        } else {
            card
                .listRowSeparator(.hidden)
                .selectionDisabled()
        }
    }

    @ViewBuilder
    private var card: some View {
        switch item {
        case .join(let request):
            // A machine asking to join as this person (#994): above everything, as it
            // waits on an answer and its code lasts ten minutes.
            JoinRequestCard(request: request, you: model.people.you?.id,
                            isAnswering: model.people.answering.contains(request.request),
                            answer: { approve in Task { await model.answerJoin(request, approve: approve) } })
        case .capReached(let reached):
            // A bot stopped at its cap (#2073), for an admin, beside the machines.
            CapReachedCard(reached: reached, control: model.controlRequests, people: model.people,
                           dismiss: window.map { window in { model.dismissCard(.capReached(reached), in: window) } },
                           pressed: window?.pressedCard == item.id,
                           pressHandled: { window?.pressedCard = nil })
        case .channelLink(let request):
            // A channel identity asking to act as this person (#1762), beside the machines.
            ChannelLinkCard(request: request, people: model.people.linkPeople,
                            isAnswering: model.people.answering.contains(request.request),
                            answer: { approve, to in Task { await model.answerLink(request, approve: approve, to: to) } })
        case .secretOffer(let offer):
            // A secret an agent saved on a machine of the person's, until it is theirs (#5308).
            SecretOfferCard(offer: offer, isAnswering: model.userScope.offerAnswers.isAnswering(offer),
                            failure: model.userScope.offerAnswers.failure(offer),
                            choose: { use in Task { await model.chooseSecretOffer(offer, useTheAgents: use) } })
        case .signIn(let request):
            // A new client that signed in with GitHub as this person (#995), beside them.
            SignInRequestCard(request: request, isAnswering: model.signIn.answering.contains(request.request),
                              answer: { approve, code in Task { await model.answerSignIn(request, approve: approve, code: code) } })
        case .thisDevice:
            // This window, not in the person's machine lock yet (#3490).
            ThisDeviceLockCard(place: model.lock.place, isBusy: model.lock.recoveryBusy,
                               askAgain: { Task { await model.askLockAgain() } },
                               useRecovery: { await model.useLockRecovery($0) },
                               startNewLock: { Task { await model.startNewLock() } })
        case .recoveryKey:
            RecoveryKeyCard(card: model.lock.recoveryCard, isBusy: model.lock.recoveryBusy,
                            make: { Task { await model.makeLockRecovery() } },
                            dismiss: { model.dismissLockRecovery() })
        case .lockJoin(let request):
            // A client asking to join the person's machine lock (#3490).
            LockJoinCard(request: request, step: model.lock.step(request),
                         isAnswering: model.lock.answering.contains(request.request),
                         failure: model.lock.failures[request.request],
                         compare: { Task { await model.compareLock(request) } },
                         approve: { Task { await model.approveLock(request) } },
                         deny: { Task { await model.denyLock(request) } })
        }
    }
}

/// The kinds of machine and account card, in the order the sidebar lists them.
enum AccountCardKind: CaseIterable {
    case join, capReached, channelLink, secretOffer, signIn, lock

    /// What a card of the kind is about, for its settled line.
    var what: String {
        switch self {
        case .join: "Machine join"
        case .capReached: "Cap reached"
        case .channelLink: "Channel link"
        case .secretOffer: "Secret offer"
        case .signIn: "Sign-in"
        case .lock: "Machine lock"
        }
    }

    /// A Notice, not an Ask (#8581): cap reached tells, it waits on nobody, so no badge counts it.
    var isNotice: Bool { self == .capReached }
}

extension AppModel {
    /// Whether the sidebar shows cards of `kind`.
    func shows(_ kind: AccountCardKind, showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> Bool {
        accountCardIDs(kind, showsOffer: showsOffer).isEmpty == false
    }

    /// Every machine and account card on show, by id, with what it is about (#8731).
    func accountCards(showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> [String: String] {
        var cards: [String: String] = [:]
        for kind in AccountCardKind.allCases {
            for id in accountCardIDs(kind, showsOffer: showsOffer) { cards[id] = kind.what }
        }
        return cards
    }

    /// The machine and account cards that ask the person something (#8565): what each
    /// project window's Sessions badge counts besides its own project's.
    func askingAccountCards(showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> Int {
        AccountCardKind.allCases.filter { !$0.isNotice }.reduce(0) { $0 + accountCardIDs($1, showsOffer: showsOffer).count }
    }

    private func accountCardIDs(_ kind: AccountCardKind, showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> [String] {
        accountCardItems(kind, showsOffer: showsOffer).map(\.id)
    }

    /// The cards of `kind` on show, in the order the sidebar lists them.
    func accountCardItems(_ kind: AccountCardKind, showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> [AccountCardItem] {
        switch kind {
        case .join: people.open().map(AccountCardItem.join)
        case .capReached: people.list?.admin == true ? people.capped.map(AccountCardItem.capReached) : []
        case .channelLink: people.openLinks().map(AccountCardItem.channelLink)
        case .secretOffer: userScope.offers.filter(showsOffer).map(AccountCardItem.secretOffer)
        case .signIn: signIn.open().map(AccountCardItem.signIn)
        case .lock:
            (lock.showsThisDevice ? [.thisDevice] : []) + (lock.recoveryCard != .none ? [.recoveryKey] : [])
                + lock.open().map(AccountCardItem.lockJoin)
        }
    }

    /// Every machine and account card on show, in the sidebar's order (#8566).
    func accountCardItems(showsOffer: (DaemonAPI.SecretOffer) -> Bool) -> [AccountCardItem] {
        AccountCardKind.allCases.flatMap { accountCardItems($0, showsOffer: showsOffer) }
    }

    /// The machine ids that `folders` are on (#8731): which secret offers a project's window shows.
    func machineIDs(of folders: [DaemonAPI.FolderSummary]) -> Set<String> {
        Set(folders.compactMap { workflowMachineID(on: $0.host) })
    }
}
