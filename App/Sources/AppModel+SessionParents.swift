import AgentsKitCore
import SwiftUI

/// The row a person drags onto a lead in the sidebar (#7539), and the rows that go with it.
struct ParentDrag: Equatable {
    let id: UUID
    /// The dragged row and every row under it: none of them is a target.
    let subtree: Set<UUID>
    /// How many sessions go with it: the ghost's "+2".
    let carried: Int
    /// How many levels hang under it, worked out once for every lead the drag passes (#7978).
    let height: Int
}

/// One host's session tree and the last picker's leads, kept while the held sessions stay
/// the same (#7978): a picker, a keypress in the Move sheet or a drag over a lead reads them
/// rather than walking every session again. A change to the sessions drops them.
@MainActor
final class ParentTreeCache {
    private struct ChoicesKey: Equatable {
        let child: UUID?
        let host: MachineRef
        let folder: URL?
        let anyRole: Bool
    }

    private var source: [Agent] = []
    private var indexes: [MachineRef: SessionParents.Index] = [:]
    private var lastChoices: (key: ChoicesKey, choices: [SessionParents.Choice])?

    /// The array's own storage is compared first, so an unchanged list costs nothing.
    private func sync(_ agents: [Agent]) {
        guard agents != source else { return }
        source = agents
        indexes = [:]
        lastChoices = nil
    }

    func index(on host: MachineRef, in agents: [Agent]) -> SessionParents.Index {
        sync(agents)
        if let index = indexes[host] { return index }
        let started = ContinuousClock.now
        let index = SessionParents.Index(agents.filter { $0.host == host })
        indexes[host] = index
        Perf.measured("parentIndex", .now - started, "\(index.byID.count) sessions")
        return index
    }

    func choices(for child: Agent?, on host: MachineRef, folder: URL?, anyRole: Bool,
                 in agents: [Agent]) -> [SessionParents.Choice] {
        let index = index(on: host, in: agents)
        let key = ChoicesKey(child: child?.id, host: host, folder: folder, anyRole: anyRole)
        if let lastChoices, lastChoices.key == key { return lastChoices.choices }
        let started = ContinuousClock.now
        let choices = SessionParents.choices(for: child, folder: folder, in: index, anyRole: anyRole)
        lastChoices = (key, choices)
        Perf.measured("parentChoices", .now - started, "\(choices.count) leads")
        return choices
    }
}

/// A session under a lead or a director (#7539, epic #7535, spec 7535): the picker in New
/// Session, the drag in the sidebar and Move Under Lead…, for everyone (#8900). The daemon makes the checks again and is the one that is true; the Mac
/// refuses what its cache can see first, and moves the row at once.
extension AppModel {
    /// Whether this session can be moved under a lead now: not archived, on a host that says
    /// `agents.parent/1` and answers.
    func canSetParent(_ agent: Agent) -> Bool {
        agent.state != .archived && agent.purpose == nil
            && self.agent(agent.id, has: Capability.agentsParent1) && !hostUnreachable(agent.host)
    }

    /// The held sessions of one host, each under its effective parent.
    func parentIndex(on host: MachineRef) -> SessionParents.Index {
        parentTreeCache.index(on: host, in: agents)
    }

    /// "Move Under Lead…", or "Choose Parent…" when any live session can be one (#7938).
    var parentMenuTitle: String { sessionRefsOn ? SessionParents.chooseParent : SessionParents.moveUnderLead }

    /// The leads a picker lists for `child` (nil in New Session), on `host`, this folder's first.
    func leadChoices(for child: Agent?, on host: MachineRef, folder: URL?) -> [SessionParents.Choice] {
        parentTreeCache.choices(for: child, on: host, folder: folder, anyRole: sessionRefsOn, in: agents)
    }

    /// Why `child` cannot go under `lead`, from the cache: nil when it can.
    /// `childHeight` is the drag's, when it has it.
    func parentRefusal(moving child: Agent, under lead: Agent, childHeight: Int? = nil) -> SessionParents.Refusal? {
        guard lead.host == child.host else { return .notLead(SessionParents.title(lead)) }
        return parentIndex(on: child.host).refusal(moving: child, under: lead, anyRole: sessionRefsOn,
                                                   childHeight: childHeight)
    }

    /// The lead a session sits under now, when its parent names one the list holds.
    func lead(of agent: Agent) -> Agent? {
        agent.parent?.id.flatMap { work.agent($0) }
    }

    /// The lead New Session has chosen, while it is still a live lead on the form's host.
    var draftLead: Agent? {
        guard let id = draftParentID, let lead = work.agent(id),
              sessionRefsOn ? SessionParents.isEligibleParent(lead) : SessionParents.isLead(lead),
              lead.host == draftHost else { return nil }
        return lead
    }

    /// Whether New Session offers the Lead chip: a host that says it, and a lead. Worked out
    /// once for each change, not in each window's prompt bar for each line (#8946).
    var offersDraftLead: Bool { draftLeadOffer.value }

    /// `offersDraftLead`, worked out now.
    var offersDraftLeadNow: Bool {
        host(draftHost, has: Capability.agentsParent1)
            && agents.contains { $0.host == draftHost && (sessionRefsOn ? SessionParents.isEligibleParent($0) : SessionParents.isLead($0)) }
    }

    /// Starts a drag of a row (#7539): the rows that go with it are held until the button is up.
    func beginParentDrag(_ agent: Agent) {
        let index = parentIndex(on: agent.host)
        let under = index.descendants(of: agent.id).filter { $0.state != .archived }
        parentDrag = ParentDrag(id: agent.id, subtree: Set(under.map(\.id)).union([agent.id]), carried: under.count,
                                height: index.height(of: agent.id))
        // A drag that ends outside every target says nothing: the button coming up ends it.
        Task { @MainActor [weak self] in
            while NSEvent.pressedMouseButtons & 1 != 0 { try? await Task.sleep(for: .milliseconds(150)) }
            try? await Task.sleep(for: .milliseconds(150))
            guard let self, parentDrag?.id == agent.id else { return }
            parentDrag = nil
            parentDropTip = nil
        }
    }

    /// Under a lead, at the top or back under the starter: the row moves at once, the host is
    /// asked with the row's revision, and a refusal puts it back with the daemon's reason. A
    /// revision that moved on is read again and tried once more.
    @discardableResult
    func setParent(
        _ id: UUID, _ placement: SessionPlacement, offeringUndo: Bool = true, showProblem: Bool = true
    ) async -> String? {
        guard let agent = work.agent(id), SessionPlacement(of: agent) != placement else { return nil }
        let leadTitle = placement.leadID.flatMap { work.agent($0) }.map(SessionParents.title)
        let undo = offeringUndo ? SessionUndo.parent(agent, to: placement, lead: leadTitle) : nil
        let host = agent.host
        var refusal: String?
        let sent = await work.optimistically(.parent(placement), on: id) {
            for attempt in 0..<2 {
                let revision = attempt == 0 ? agent.revision : work.agent(id)?.revision
                do {
                    _ = try await client(forAgent: id).call(DaemonAPI.Method.agentsSetParent,
                                                            DaemonAPI.SetParentRequest(agentID: id, placement: placement,
                                                                                       expectedRevision: revision),
                                                            returning: Agent.self)
                    return true
                } catch let error as JSONRPCError where error.code == DaemonAPI.Failure.changedElsewhere && attempt == 0 {
                    if host == .mac { await refreshAgents() } else { await refreshServer(host) }
                } catch {
                    refusal = describe(error)
                    return false
                }
            }
            return false
        }
        guard sent else {
            let line = SessionParents.couldNotMove(SessionParents.title(agent), refusal ?? "")
            if let window = sessionWriteFailureWindow(for: agent), showProblem {
                window.sessionWriteFailure = SessionWriteFailure(.parent(placement), agent: agent, reason: refusal ?? "")
            } else {
                if showProblem { problem = line }
                AccessibilityNotification.Announcement(line).post()
            }
            return line
        }
        offer(undo)
        AccessibilityNotification.Announcement(SessionParents.moved(placement, lead: leadTitle) + ".").post()
        return nil
    }
}
