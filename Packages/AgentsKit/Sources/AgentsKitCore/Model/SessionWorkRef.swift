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
}

public struct UnresolvedSessionRef: Codable, Hashable, Sendable {
    public var label: String
    public var reason: String
}
