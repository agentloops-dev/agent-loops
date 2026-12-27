import AgentsKitCore
import Foundation
import Observation

/// What a client keeps of its person (#994, #10657): the machines waiting for their approval,
/// the channel identities waiting to be linked, and who this client belongs to.
///
/// The window's model and the Remote's each own one, and feed it from the control
/// plane's own connection, which only they read: `connected` when it answers, `heard` for
/// each notification, `went` when it goes.
@MainActor @Observable
final class PeopleState {
    private(set) var queue = JoinRequestQueue()
    /// Channel identities waiting for this person to link them (#1762).
    private(set) var links = ChannelLinkRequestQueue()
    /// Goes up on `control/linksChanged`, so an open Control plane ▸ Channels loads again.
    private(set) var linksRevision = 0
    /// Who this client belongs to, as `control/status` said. Nil from an older control plane.
    private(set) var you: DaemonAPI.ControlPerson?
    /// Requests answered from here and not decided yet: their buttons wait.
    private(set) var answering: Set<String> = []

    /// The approval cards to show now.
    func open(at now: Date = Date()) -> [DaemonAPI.JoinRequest] { queue.open(at: now) }

    /// The control plane answered: who this client is, and what waits for them.
    func connected(_ control: DaemonClient) async {
        await loadYou(control)
        // A control plane before people does not know the method: no cards.
        let listed = try? await control.call(DaemonAPI.Method.hostsJoinRequests, DaemonAPI.Empty(),
                                             returning: [DaemonAPI.JoinRequest].self)
        queue.replace(with: listed ?? [])
        await loadLinks(control)
    }

    /// Reads who this client belongs to again, with their sign-ins: on connect, and after
    /// Settings ▸ Sign-in adds or removes one.
    func loadYou(_ control: DaemonClient) async {
        let status = try? await control.call(DaemonAPI.Method.controlStatus, returning: DaemonAPI.ControlStatus.self)
        you = status?.person
    }

    /// The link requests this person decides.
    private func loadLinks(_ control: DaemonClient) async {
        // A control plane before links does not know the method: no cards.
        let requests = try? await control.call(DaemonAPI.Method.linksRequests, DaemonAPI.Empty(),
                                               returning: [DaemonAPI.ChannelLinkRequest].self)
        links.replace(with: requests ?? [])
    }

    /// The link cards to show now.
    func openLinks(at now: Date = Date()) -> [DaemonAPI.ChannelLinkRequest] { links.open(at: now) }

    /// A notification from the control plane. True when it was one of these.
    func heard(_ method: String, _ params: JSONValue?, on control: DaemonClient) async -> Bool {
        switch method {
        case DaemonAPI.Notification.controlJoinRequested:
            if let request = try? params?.decode(DaemonAPI.JoinRequest.self) { queue.add(request) }
        case DaemonAPI.Notification.controlJoinDecided:
            if let decided = try? params?.decode(DaemonAPI.JoinDecided.self) {
                queue.remove(decided.request)
                answering.remove(decided.request)
            }
        case DaemonAPI.Notification.controlLinkRequested:
            if let request = try? params?.decode(DaemonAPI.ChannelLinkRequest.self) { links.add(request) }
        case DaemonAPI.Notification.controlLinkDecided:
            if let decided = try? params?.decode(DaemonAPI.ChannelLinkDecided.self) {
                links.remove(decided.request)
                answering.remove(decided.request)
            }
        case DaemonAPI.Notification.controlLinksChanged:
            linksRevision += 1
        default:
            return false
        }
        return true
    }

    /// The control plane went: nothing can be approved until it is back.
    func went() {
        queue = JoinRequestQueue()
        links = ChannelLinkRequestQueue()
        answering = []
    }

    /// Approve or Deny on a card. Nil once answered; else why not, in the control plane's
    /// words, and the card stays.
    func answer(_ request: DaemonAPI.JoinRequest, approve: Bool, on control: DaemonClient?) async -> String? {
        guard let control else { return "The control plane cannot be reached, so the machine was not answered." }
        guard answering.insert(request.request).inserted else { return nil }
        defer { answering.remove(request.request) }
        do {
            let decide = DaemonAPI.JoinRequestDecide(request: request.request)
            if approve {
                _ = try await control.call(DaemonAPI.Method.hostsApproveJoin, decide, returning: DaemonAPI.JoinApproved.self)
            } else {
                _ = try await control.call(DaemonAPI.Method.hostsDenyJoin, decide)
            }
            queue.remove(request.request)
            return nil
        } catch {
            return PeopleWords.refusal(error)
        }
    }

    /// Approve or Deny on a link card (#1762). Nil once answered; else why not, and the card
    /// stays.
    func answerLink(_ request: DaemonAPI.ChannelLinkRequest, approve: Bool, on control: DaemonClient?) async -> String? {
        guard let control else { return "The control plane cannot be reached, so the link was not answered." }
        guard answering.insert(request.request).inserted else { return nil }
        defer { answering.remove(request.request) }
        do {
            let decide = DaemonAPI.ChannelLinkDecide(request: request.request)
            _ = try await control.call(approve ? DaemonAPI.Method.linksApprove : DaemonAPI.Method.linksDeny, decide)
            links.remove(request.request)
            return nil
        } catch {
            return PeopleWords.refusal(error)
        }
    }
}
