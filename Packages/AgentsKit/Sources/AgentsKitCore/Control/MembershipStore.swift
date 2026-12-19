import Foundation
import Observation
import Synchronization

/// A client's pairing file, kept in memory (#9818): read from the disk at the first ask,
/// then changed only by the writes and removals made through the store. So a view or a
/// command body that asks for the pairing never reads the disk; a hang report had the
/// main thread in `ControlMembership.read` from the menu bar's body.
///
/// Observable: a body that reads `current` draws again when a pairing is made or goes.
/// Every write and removal of the file goes through here, or the copy goes stale.
public final class MembershipStore: Observable, Sendable {
    public let file: URL
    private let backedUp: Bool
    private let state = Mutex(State())
    private let registrar = ObservationRegistrar()

    private struct State {
        var loaded = false
        var membership: ControlMembership?
        var diskReads = 0
    }

    public init(file: URL, backedUp: Bool = false) {
        self.file = file
        self.backedUp = backedUp
    }

    /// The pairing on disk, as the store last read or wrote it; nil with none.
    public var current: ControlMembership? {
        registrar.access(self, keyPath: \.current)
        return state.withLock { state in
            if !state.loaded {
                state.membership = ControlMembership.load(file)
                state.loaded = true
                state.diskReads += 1
            }
            return state.membership
        }
    }

    /// How many times the store read the file: once, at the first ask.
    public var diskReads: Int { state.withLock { $0.diskReads } }

    /// Keep a pairing: on disk first, then in memory. A write the disk refuses changes neither.
    public func save(_ membership: ControlMembership) throws {
        try membership.save(file, backedUp: backedUp)
        set(membership)
    }

    /// Put a pairing's bytes back as they were (`ControlMembership.write`); bytes that are
    /// not a pairing leave none, as `load` would read them.
    public func write(_ data: Data) throws {
        try ControlMembership.write(data, to: file, backedUp: backedUp)
        set(try? JSONDecoder().decode(ControlMembership.self, from: data))
    }

    /// The pairing goes, from the disk and from memory.
    public func remove() {
        try? FileManager.default.removeItem(at: file)
        set(nil)
    }

    private func set(_ membership: ControlMembership?) {
        registrar.withMutation(of: self, keyPath: \.current) {
            state.withLock {
                $0.membership = membership
                $0.loaded = true
            }
        }
    }
}
