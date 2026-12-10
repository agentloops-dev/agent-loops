import Foundation

/// When Settings reads the control plane again (#9172): a read that is still fresh, or that
/// would only tell the pane what it knows already, is not made.
public enum SettingsReads {
    /// How long a `providers/refresh` of every provider stays fresh (finding 22 of #8750).
    public static let providersFreshFor: TimeInterval = 30

    /// Whether opening Providers asks every provider for its machines again: not when the
    /// last ask is newer than ``providersFreshFor``.
    public static func providersRefreshDue(last: Date?, now: Date) -> Bool {
        guard let last else { return true }
        return now.timeIntervalSince(last) >= providersFreshFor || now < last
    }

    /// Whether a pool names a project that has no known name yet, so `projects/list` is read
    /// again (finding 7 of #8750). The names already read are kept.
    public static func poolProjectNamesNeeded(_ pools: [DaemonAPI.WarmPool], known: [String: String]) -> Bool {
        pools.contains { pool in (pool.projects ?? []).contains { known[$0] == nil } }
    }
}
