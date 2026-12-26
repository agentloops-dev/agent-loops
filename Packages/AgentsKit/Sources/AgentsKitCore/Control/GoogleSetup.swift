import Foundation

/// The guided Google Compute Engine set-up's wire types (#7800; specs/7796-gce-guided-setup §3,
/// §5), as in Packages/Wire/schema/machines.schema.json. The carrier keeps every credential:
/// none of these holds a key, a file or a token.
public extension DaemonAPI {
    /// How a provider is connected (#9932, spec §3.1): the method, whose account, and whether the
    /// connection still works. Never a secret.
    struct ProviderCredential: Codable, Sendable, Hashable {
        /// `oauth`, `attached`, `federation` or `serviceAccountKey`.
        public var method: String
        public var account: String?
        /// oauth: the team chosen on DigitalOcean's consent page.
        public var team: String?
        /// `connected`, `disconnected`, `scope_missing`, `api_disabled`, `permission_denied`,
        /// `billing_disabled` or (codespaces-api, #9739) `not_installed`.
        public var state: String
        public var checkedAt: Date?
        /// scope_missing (#9739, codespaces-api): the GitHub App permissions a call needs, such as
        /// codespaces=write, which the installation's owner must approve.
        public var permissionsMissing: [String]?
        public init(method: String, account: String? = nil, team: String? = nil, state: String, checkedAt: Date? = nil,
                    permissionsMissing: [String]? = nil) {
            self.permissionsMissing = permissionsMissing
            self.method = method
            self.account = account
            self.team = team
            self.state = state
            self.checkedAt = checkedAt
        }
    }

}

public extension DaemonAPI.ProviderCredential {
    /// The card's chip (W6; #7800, #7789): Offline, Connected, Disconnected, else Needs you.
    func chip(machineOffline: Bool) -> String {
        if machineOffline { return "Offline" }
        switch state {
        case "connected": return "Connected"
        case "disconnected": return "Disconnected"
        default: return "Needs you"
        }
    }
}

public extension DaemonAPI {
    /// One Google Cloud project the connection can see (#10602).
    struct ProviderGoogleProject: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var name: String?
        public var number: String?
        public init(id: String, name: String? = nil, number: String? = nil) {
            self.id = id
            self.name = name
            self.number = number
        }
    }

    /// A gcp-compute-api provider's project check (#9933, #10602; spec W-G3): two read calls on
    /// the carrier. Making a VM is proved at the first make.
    struct ProviderGoogleCheck: Codable, Sendable, Hashable {
        public var project: String
        /// `connected`, `not_found`, `api_disabled`, `permission_denied`, `billing_disabled`,
        /// `scope_missing` or `disconnected`.
        public var state: String
        public var createProven: Bool
        public var computeOn: Bool?
        public var canList: Bool?
        public var reason: String?
        public var action: String?
        public var page: String?
        public var message: String?
        public var permission: String?
        public var said: String?
        public init(project: String, state: String, createProven: Bool = false, computeOn: Bool? = nil, canList: Bool? = nil,
                    reason: String? = nil, action: String? = nil, page: String? = nil, message: String? = nil,
                    permission: String? = nil, said: String? = nil) {
            self.project = project
            self.state = state
            self.createProven = createProven
            self.computeOn = computeOn
            self.canList = canList
            self.reason = reason
            self.action = action
            self.page = page
            self.message = message
            self.permission = permission
            self.said = said
        }
    }
}
