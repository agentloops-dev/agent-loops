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

    @ViewBuilder
    private func rows(_ kind: AccountCardKind) -> some View {
        switch kind {
        case .join:
            // A machine asking to join as this person (#994): above everything, as it
            // waits on an answer and its code lasts ten minutes.
            ForEach(model.people.open()) { request in
                JoinRequestCard(request: request, you: model.people.you?.id,
                                isAnswering: model.people.answering.contains(request.request),
                                answer: { approve in Task { await model.answerJoin(request, approve: approve) } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
        case .capReached:
            // A bot stopped at its cap (#2073), for an admin, beside the machines.
            if model.people.list?.admin == true {
                ForEach(model.people.capped, id: \.user) { reached in
                    CapReachedCard(reached: reached, control: model.controlRequests, people: model.people)
                        .listRowSeparator(.hidden)
                        .selectionDisabled()
                }
            }
        case .channelLink:
            // A channel identity asking to act as this person (#1762), beside the machines.
            ForEach(model.people.openLinks()) { request in
                ChannelLinkCard(request: request, people: model.people.linkPeople,
                                isAnswering: model.people.answering.contains(request.request),
                                answer: { approve, to in Task { await model.answerLink(request, approve: approve, to: to) } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
        case .secretOffer:
            // A secret an agent saved on a machine of the person's, until it is theirs (#5308).
            ForEach(model.userScope.offers.filter(showsOffer)) { offer in
                SecretOfferCard(offer: offer, isAnswering: model.userScope.offerAnswers.isAnswering(offer),
                                failure: model.userScope.offerAnswers.failure(offer),
                                choose: { use in Task { await model.chooseSecretOffer(offer, useTheAgents: use) } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
        case .signIn:
            // A new client that signed in with GitHub as this person (#995), beside them.
            ForEach(model.signIn.open()) { request in
                SignInRequestCard(request: request, isAnswering: model.signIn.answering.contains(request.request),
                                  answer: { approve, code in Task { await model.answerSignIn(request, approve: approve, code: code) } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
        case .lock:
            // This window, not in the person's machine lock yet, and the clients asking to join it (#3490).
            if model.lock.showsThisDevice {
                ThisDeviceLockCard(place: model.lock.place, isBusy: model.lock.recoveryBusy,
                                   askAgain: { Task { await model.askLockAgain() } },
                                   useRecovery: { await model.useLockRecovery($0) },
                                   startNewLock: { Task { await model.startNewLock() } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
            if model.lock.recoveryCard != .none {
                RecoveryKeyCard(card: model.lock.recoveryCard, isBusy: model.lock.recoveryBusy,
                                make: { Task { await model.makeLockRecovery() } },
                                dismiss: { model.dismissLockRecovery() })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
            ForEach(model.lock.open()) { request in
                LockJoinCard(request: request, step: model.lock.step(request),
                             isAnswering: model.lock.answering.contains(request.request),
                             failure: model.lock.failures[request.request],
                             compare: { Task { await model.compareLock(request) } },
                             approve: { Task { await model.approveLock(request) } },
                             deny: { Task { await model.denyLock(request) } })
                    .listRowSeparator(.hidden)
                    .selectionDisabled()
            }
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
        switch kind {
        case .join: people.open().map { "join:\($0.request)" }
        case .capReached: people.list?.admin == true ? people.capped.map { "cap:\($0.user)" } : []
        case .channelLink: people.openLinks().map { "link:\($0.request)" }
        case .secretOffer: userScope.offers.filter(showsOffer).map { "offer:\($0.offer)" }
        case .signIn: signIn.open().map { "signin:\($0.request)" }
        case .lock:
            (lock.showsThisDevice ? ["lock:this"] : []) + (lock.recoveryCard != .none ? ["lock:recovery"] : [])
                + lock.open().map { "lockjoin:\($0.request)" }
        }
    }

    /// The machine ids that `folders` are on (#8731): which secret offers a project's window shows.
    func machineIDs(of folders: [DaemonAPI.FolderSummary]) -> Set<String> {
        Set(folders.compactMap { workflowMachineID(on: $0.host) })
    }
}
