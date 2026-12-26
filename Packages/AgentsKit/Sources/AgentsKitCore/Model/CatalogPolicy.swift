import Foundation

/// A catalogue refusal by the organisation's policy (#2355): the machine says it after
/// **Set by your organisation** (`PolicyRefusal.line`, the daemon's `orgSetBy`).
public enum CatalogPolicyWords {
    /// Whether a catalogue refusal's words are the organisation's policy.
    public static func refusedByPolicy(_ words: String) -> Bool {
        words.hasPrefix(OrgPolicyWords.setBy)
    }
}

public extension DaemonAPI.CatalogError {
    /// The organisation's words when its policy refused this (#2355), or nil.
    var policyWords: String? {
        if case .failed(let why) = self, CatalogPolicyWords.refusedByPolicy(why) { return why }
        return nil
    }
}

public extension DaemonAPI.MCPCatalogError {
    /// The organisation's words when its policy refused this (#2355), or nil.
    var policyWords: String? {
        if case .failed(let why) = self, CatalogPolicyWords.refusedByPolicy(why) { return why }
        return nil
    }
}
