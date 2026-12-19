import Foundation

/// The full identity of a session's work item. Coordinates in SessionRefInput can change.
public struct SessionRefKey: Codable, Hashable, Sendable {
    public var provider: String
    public var instance: String
    public var scopeKind: String
    public var scopeID: String
    public var itemKind: String
    public var itemID: String

    public init(provider: String, instance: String, scopeKind: String, scopeID: String, itemKind: String, itemID: String) {
        self.provider = provider
        self.instance = instance
        self.scopeKind = scopeKind
        self.scopeID = scopeID
        self.itemKind = itemKind
        self.itemID = itemID
    }
}

public struct SessionRefInput: Codable, Hashable, Sendable {
    public var key: SessionRefKey
    public var scopePath: String?
    public var itemKey: String?

    public init(key: SessionRefKey, scopePath: String? = nil, itemKey: String? = nil) {
        self.key = key
        self.scopePath = scopePath
        self.itemKey = itemKey
    }
}

public struct SessionWorkRef: Codable, Hashable, Sendable {
    public var ref: SessionRefInput
    public var owner: SessionLabel.Owner
    public var addedAt: Date
    public var legacyLabel: String?

    public init(ref: SessionRefInput, owner: SessionLabel.Owner, addedAt: Date, legacyLabel: String? = nil) {
        self.ref = ref
        self.owner = owner
        self.addedAt = addedAt
        self.legacyLabel = legacyLabel
    }
}

public struct UnresolvedSessionRef: Codable, Hashable, Sendable {
    public var label: String
    public var reason: String
}

public extension SessionWorkRef {
    /// The ref's short word, as its session's label said it before #9848: `#12` for an issue,
    /// `P#12` for a pull request (`P!12` on GitLab), a tracker's key (ENG-4) when it has one.
    var word: String {
        if let key = ref.itemKey, !key.isEmpty { return key }
        let pr = ref.key.itemKind == "pullRequest"
        let mark = pr && ref.key.provider.lowercased() == "gitlab" ? "!" : "#"
        let id = Int(ref.key.itemID) == nil ? ref.key.itemID : mark + ref.key.itemID
        return pr ? "P" + id : id
    }
}

public extension Agent {
    /// The words of the session's work refs of a kind ("issue", "pullRequest"), or of every kind.
    func workRefWords(_ kind: String? = nil) -> [String] {
        (worksOn ?? []).filter { kind == nil || $0.ref.key.itemKind == kind }.map(\.word)
    }
}
