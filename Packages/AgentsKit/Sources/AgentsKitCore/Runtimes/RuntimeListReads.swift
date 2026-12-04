/// The order of a host's runtime reads (#8012): each `runtimes/list` (or the answer of
/// `runtimes/install`) takes a ticket when it is asked, and its answer is kept only when no
/// read asked after it was kept first. Two reads on their way at once can come back in either
/// order. Without this, a read asked while a runtime was installing, and answered after the
/// read that `runtime/changed` asked for when the install ended, put "Installing" back, and
/// the machine's page said it until it was opened again.
public struct RuntimeListReads<Key: Hashable & Sendable>: Sendable {
    private var asked: [Key: Int] = [:]
    private var kept: [Key: Int] = [:]

    public init() {}

    /// A ticket for a read of `key`'s runtimes, taken before the read is asked.
    public mutating func ask(_ key: Key) -> Int {
        let ticket = asked[key, default: 0] + 1
        asked[key] = ticket
        return ticket
    }

    /// Whether the answer of the read with `ticket` is to be kept: no later read was kept
    /// before it. When it is, it is noted as kept.
    public mutating func keeps(_ ticket: Int, for key: Key) -> Bool {
        guard ticket > kept[key, default: 0] else { return false }
        kept[key] = ticket
        return true
    }
}
