import Foundation

/// New Session forms the Mac keeps for a short time, one per folder (#8888).
///
/// The Mac has one draft form for all its windows, and it follows the window in front.
/// Without this, each switch to a project window asked its host for the folder's options,
/// worktrees and personas again (about 4 calls). Now the form that goes to the back is
/// parked under its folder, and a switch back takes it again with no call.
///
/// A parked form is kept for `keptFor` and at most `limit` are kept. A form that is
/// replaced, too old or over the limit is given back as dropped, so the caller can let
/// its draft go on the host.
public struct ParkedForms<Key: Hashable, Form> {
    public let limit: Int
    public let keptFor: TimeInterval
    private var entries: [(key: Key, form: Form, at: Date)] = []

    public init(limit: Int = 8, keptFor: TimeInterval = 5 * 60) {
        self.limit = max(1, limit)
        self.keptFor = keptFor
    }

    public var count: Int { entries.count }
    public var isEmpty: Bool { entries.isEmpty }

    /// Park `form` under `key`. Returns the forms this drops.
    public mutating func park(_ form: Form, under key: Key, at now: Date = Date()) -> [Form] {
        var dropped = dropOld(at: now)
        if let index = entries.firstIndex(where: { $0.key == key }) {
            dropped.append(entries.remove(at: index).form)
        }
        entries.append((key, form, now))
        while entries.count > limit {
            dropped.append(entries.removeFirst().form)
        }
        return dropped
    }

    /// Take the form parked under `key`, when it is not too old. The form is no longer
    /// parked. `dropped` has the forms that were too old, that one too.
    public mutating func take(_ key: Key, at now: Date = Date()) -> (form: Form?, dropped: [Form]) {
        let dropped = dropOld(at: now)
        guard let index = entries.firstIndex(where: { $0.key == key }) else { return (nil, dropped) }
        return (entries.remove(at: index).form, dropped)
    }

    /// Change each parked form that `matches`. The time it was parked does not change.
    public mutating func update(where matches: (Form) -> Bool, _ change: (inout Form) -> Void) {
        for index in entries.indices where matches(entries[index].form) {
            change(&entries[index].form)
        }
    }

    /// Drop every parked form. Returns them.
    public mutating func removeAll() -> [Form] {
        defer { entries = [] }
        return entries.map(\.form)
    }

    private mutating func dropOld(at now: Date) -> [Form] {
        let old = entries.filter { now.timeIntervalSince($0.at) >= keptFor }.map(\.form)
        entries.removeAll { now.timeIntervalSince($0.at) >= keptFor }
        return old
    }
}
