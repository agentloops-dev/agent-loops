import Foundation
import Observation

/// How often a window takes its sessions' changes (#8946). The window in front is live: it
/// reads the model and draws each line a session writes. A window that is not in front
/// reads copies that it takes at most once an `interval`, all of a burst at once, as the
/// Huddle rests in a window that is not active (#8883): each session a row shows, and the
/// project's group, whose folders' summaries change with each line. With a working session
/// in each of 12 project windows, the 11 at the back no longer each lay out and draw for
/// every line their sessions write.
///
/// One per window. A view asks `agent(_:)` or `value(_:read:)` while the window is not
/// live: that ties it to that value's own paced cell, so a change to one session draws
/// one row, once.
@MainActor
@Observable
public final class SessionPace {
    /// The most often a window that is not in front takes a change: once a second (Alex,
    /// 2026-12-08), then once every 3 s, so a session that starts is one burst (Alex,
    /// 2026-12-09, #8991).
    nonisolated public static let backInterval: Duration = .seconds(3)

    /// The window is in front: its views read the model, not this.
    public var isLive: Bool {
        didSet {
            guard isLive != oldValue else { return }
            // Behind again: each copy that changed while in front as the model is now, so a
            // view that comes back to it draws nothing older than the window in front just did.
            if !isLive { flush() }
        }
    }

    @ObservationIgnored private let interval: Duration
    @ObservationIgnored private let readAgent: @MainActor (UUID) -> Agent?
    @ObservationIgnored private let sleep: @Sendable (Duration) async -> Void
    @ObservationIgnored private var cells: [AnyHashable: Cell] = [:]
    @ObservationIgnored private var changed: Set<AnyHashable> = []
    @ObservationIgnored private var waiting: Task<Void, Never>?

    public convenience init(work: AgentsModel, isLive: Bool = true) {
        self.init(isLive: isLive) { [weak work] in work?.agent($0) }
    }

    /// `read` is the live session, observed; `sleep` is the wait before a burst is taken.
    public init(isLive: Bool = true, interval: Duration = SessionPace.backInterval,
                sleep: @escaping @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) },
                read: @escaping @MainActor (UUID) -> Agent?) {
        self.isLive = isLive
        self.interval = interval
        self.sleep = sleep
        readAgent = read
    }

    /// The session as this window shows it while the window is not in front: taken at
    /// most once an `interval`. Reading it observes this session's copy and no other.
    public func agent(_ id: UUID) -> Agent? {
        value(id, read: { [readAgent] in readAgent(id) }, isGone: { ($0 as? Agent) == nil })
    }

    /// Any other value the window shows, by a key of its own, paced as the sessions are:
    /// `read` is called now and again after each change in what it observes.
    public func value<Value: Equatable>(_ key: some Hashable, read: @escaping @MainActor () -> Value) -> Value {
        value(key, read: read, isGone: { _ in false })
    }

    /// How many values this window holds a copy of, for a test.
    var held: Int { cells.count }

    private func value<Value: Equatable>(_ key: some Hashable, read: @escaping @MainActor () -> Value,
                                         isGone: @escaping (Any) -> Bool) -> Value {
        let key = AnyHashable(key)
        if let cell = cells[key], let value = cell.value as? Value { return value }
        let first = watched(key, read)
        cells[key] = Cell(first, read: read, same: { ($0 as? Value) == ($1 as? Value) }, isGone: isGone)
        return first
    }

    /// `read`'s value now, and the next change to it in the model noted, once.
    private func watched<Value>(_ key: AnyHashable, _ read: @MainActor () -> Value) -> Value {
        // Only handed back to the main actor: keys are ids and project keys, all values.
        nonisolated(unsafe) let key = key
        return withObservationTracking {
            read()
        } onChange: { [weak self] in
            // Called before the change is made, from whichever thread made it.
            Task { @MainActor [weak self] in self?.note(key) }
        }
    }

    /// A change to `key`'s value. It is not read, nor watched, again until the burst is
    /// taken (#8991): a smart group's list is long to read, and the changes after the
    /// first in a burst change nothing that the take does not read.
    private func note(_ key: AnyHashable) {
        guard cells[key] != nil else { return }
        changed.insert(key)
        guard !isLive, waiting == nil else { return }
        let interval = interval, sleep = sleep
        waiting = Task { [weak self] in
            await sleep(interval)
            guard !Task.isCancelled else { return }
            self?.waiting = nil
            self?.flush()
        }
    }

    /// Takes every noted change at once, each read once, and watched again by that read.
    private func flush() {
        waiting?.cancel()
        waiting = nil
        let keys = changed
        changed = []
        for key in keys {
            guard let cell = cells[key] else { continue }
            let now = watched(key, cell.read)
            if cell.isGone(now) {
                // Gone from the model: no view asks for it again, so the copy goes.
                cells[key] = nil
                continue
            }
            if !cell.same(cell.value, now) { cell.value = now }
        }
    }

    @MainActor
    @Observable
    final class Cell {
        var value: Any
        @ObservationIgnored let read: @MainActor () -> Any
        @ObservationIgnored let same: (Any, Any) -> Bool
        @ObservationIgnored let isGone: (Any) -> Bool

        init(_ value: Any, read: @escaping @MainActor () -> Any, same: @escaping (Any, Any) -> Bool,
             isGone: @escaping (Any) -> Bool) {
            self.value = value
            self.read = read
            self.same = same
            self.isGone = isGone
        }
    }
}

public extension AgentsModel {
    /// One session as a row of a window with `pace` shows it (#8946): live in the window
    /// in front, or with none; the paced copy in a window that is not.
    func agent(_ id: UUID, pace: SessionPace?) -> Agent? {
        if let pace, !pace.isLive, let paced = pace.agent(id) { return paced }
        return agent(id)
    }
}
