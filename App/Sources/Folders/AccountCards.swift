import AgentsKitCore
import SwiftUI

/// The machine and account cards (join, cap reached, channel link, secret offer, sign-in,
/// machine lock and recovery key): what the person answers for their machines and account,
/// not for one project. The Needs you page of the main window lists them (#10430).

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
    var body: some View {
        card
            .listRowSeparator(.hidden)
            .selectionDisabled()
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
                           dismiss: nil, pressed: false, pressHandled: {})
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
}

extension AppModel {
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
}
