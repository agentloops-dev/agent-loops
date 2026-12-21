import AgentsKitCore
import SwiftUI

/// The row a person drags in the sidebar to pin it (#8583), and the rows that go with it.
struct SessionDrag: Equatable {
    let id: UUID
    /// The dragged row and every row under it: they fade while the drag lasts.
    let subtree: Set<UUID>
}

/// One host's session tree, kept while the held sessions stay the same (#7978): a drag reads
/// it rather than walking every session again. A change to the sessions drops it.
@MainActor
final class ParentTreeCache {
    private var source: [Agent] = []
    private var indexes: [MachineRef: SessionParents.Index] = [:]

    func index(on host: MachineRef, in agents: [Agent]) -> SessionParents.Index {
        // The array's own storage is compared first, so an unchanged list costs nothing.
        if agents != source {
            source = agents
            indexes = [:]
        }
        if let index = indexes[host] { return index }
        let started = ContinuousClock.now
        let index = SessionParents.Index(agents.filter { $0.host == host })
        indexes[host] = index
        Perf.measured("parentIndex", .now - started, "\(index.byID.count) sessions")
        return index
    }
}

/// A session under a lead or a director (#7539, spec 7535). Agents set a session's parent;
/// the Mac shows it and offers no control to change it (#10092).
extension AppModel {
    /// The held sessions of one host, each under its effective parent.
    func parentIndex(on host: MachineRef) -> SessionParents.Index {
        parentTreeCache.index(on: host, in: agents)
    }

    /// The lead a session sits under now, when its parent names one the list holds.
    func lead(of agent: Agent) -> Agent? {
        agent.parent?.id.flatMap { work.agent($0) }
    }

    /// Starts a drag of a row: the rows that go with it are held until the button is up.
    func beginSessionDrag(_ agent: Agent) {
        let under = parentIndex(on: agent.host).descendants(of: agent.id).filter { $0.state != .archived }
        sessionDrag = SessionDrag(id: agent.id, subtree: Set(under.map(\.id)).union([agent.id]))
        // A drag that ends outside every target says nothing: the button coming up ends it.
        Task { @MainActor [weak self] in
            while NSEvent.pressedMouseButtons & 1 != 0 { try? await Task.sleep(for: .milliseconds(150)) }
            try? await Task.sleep(for: .milliseconds(150))
            guard let self, sessionDrag?.id == agent.id else { return }
            sessionDrag = nil
            dropTip = nil
        }
    }
}
