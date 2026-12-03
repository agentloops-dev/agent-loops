import Foundation

public extension DaemonAPI.Method {
    static let machineGroupsApproveInstall = "machineGroups/approveInstall"
    static let machineGroupsDiscover = "machineGroups/discover"
    static let machineGroupsGet = "machineGroups/get"
    static let machineGroupsHistory = "machineGroups/history"
    static let machineGroupsInstallAgain = "machineGroups/installAgain"
    static let machineGroupsLinkMember = "machineGroups/linkMember"
    static let machineGroupsList = "machineGroups/list"
    static let machineGroupsRefresh = "machineGroups/refresh"
    static let machineGroupsRegister = "machineGroups/register"
    static let machineGroupsRemove = "machineGroups/remove"
    static let machineGroupsSet = "machineGroups/set"
    static let machineGroupsStopInstall = "machineGroups/stopInstall"
}

public extension DaemonAPI.Notification {
    static let controlMachineGroupChanged = "control/machineGroupChanged"
}

public extension DaemonAPI {
    typealias MachineGroup = MachineGroupResponse<MachineGroupPage>
    typealias MachineGroupSummary = MachineGroupResponse<MachineGroupCounts>

    struct MachineGroupFields: Codable, Sendable, Hashable {
        public var id: String
        public var name: String
        public var provider: ProviderID
        public var providerGroup: String
        public var environment: MachineEnvironment
        public var owner: String
        public var install: MachineGroupInstallApproval?
        public var listedAt: Date?
        public var listProblem: String?
        public var desired: Int?
        public var min: Int?
        public var max: Int?
        public var rev: Int
        public var forgotten: Bool?
        public var forgottenAt: Date?
    }

    struct MachineGroupPage: Codable, Sendable, Hashable {
        public var members: [MachineGroupMember]
        public var next: String?
    }

    struct MachineGroupCounts: Codable, Sendable, Hashable {
        public var memberCount: Int
        public var machineCount: Int
    }

    @dynamicMemberLookup
    struct MachineGroupResponse<Details: Codable & Sendable & Hashable>: Codable, Sendable, Hashable {
        public var group: MachineGroupFields
        public var details: Details

        public subscript<Value>(dynamicMember keyPath: WritableKeyPath<MachineGroupFields, Value>) -> Value {
            get { group[keyPath: keyPath] }
            set { group[keyPath: keyPath] = newValue }
        }

        public subscript<Value>(dynamicMember keyPath: WritableKeyPath<Details, Value>) -> Value {
            get { details[keyPath: keyPath] }
            set { details[keyPath: keyPath] = newValue }
        }

        public init(group: MachineGroupFields, details: Details) {
            self.group = group
            self.details = details
        }

        // Both sets of fields are at the top level of the wire object.
        public init(from decoder: any Decoder) throws {
            group = try MachineGroupFields(from: decoder)
            details = try Details(from: decoder)
        }

        public func encode(to encoder: any Encoder) throws {
            try group.encode(to: encoder)
            try details.encode(to: encoder)
        }
    }

    struct MachineGroupApproveInstall: Codable, Sendable, Hashable {
        public var id: String
        public var newMembers: Bool
        public var ssh: MachineGroupSSH
        public var rev: Int

        public init(id: String, newMembers: Bool, ssh: MachineGroupSSH, rev: Int) {
            self.id = id
            self.newMembers = newMembers
            self.ssh = ssh
            self.rev = rev
        }
    }

    struct MachineGroupDiscover: Codable, Sendable, Hashable {
        public var provider: ProviderID

        public init(provider: ProviderID) {
            self.provider = provider
        }
    }

    struct MachineGroupDiscovered: Codable, Sendable, Hashable {
        public var id: String
        public var name: String
        public var state: String
        public var desired: Int?
        public var min: Int?
        public var max: Int?
        public var registered: Bool
    }

    struct MachineGroupDiscovery: Codable, Sendable, Hashable {
        public var groups: [MachineGroupDiscovered]
        public var more: Int?
    }

    struct MachineGroupGet: Codable, Sendable, Hashable {
        public var id: String
        public var cursor: String?
        public var limit: Int?

        public init(id: String, cursor: String? = nil, limit: Int? = nil) {
            self.id = id
            self.cursor = cursor
            self.limit = limit
        }
    }

    struct MachineGroupHistory: Codable, Sendable, Hashable {
        public var events: [MachineGroupHistoryEvent]
        public var next: String?
    }

    struct MachineGroupHistoryEvent: Codable, Sendable, Hashable {
        public var id: String?
        public var at: Date
        public var state: String
        public var description: String?
    }

    struct MachineGroupHistoryQuery: Codable, Sendable, Hashable {
        public var id: String
        public var cursor: String?

        public init(id: String, cursor: String? = nil) {
            self.id = id
            self.cursor = cursor
        }
    }

    struct MachineGroupInstallAgain: Codable, Sendable, Hashable {
        public var id: String
        public var member: String

        public init(id: String, member: String) {
            self.id = id
            self.member = member
        }
    }

    struct MachineGroupInstallApproval: Codable, Sendable, Hashable {
        public var approvedBy: String
        public var approvedAt: Date
        public var newMembers: Bool
        public var ssh: MachineGroupSSH
    }

    struct MachineGroupLinkMember: Codable, Sendable, Hashable {
        public var id: String
        public var member: String
        public var machine: MachineRef

        public init(id: String, member: String, machine: MachineRef) {
            self.id = id
            self.member = member
            self.machine = machine
        }
    }

    struct MachineGroupListQuery: Codable, Sendable, Hashable {
        public var provider: ProviderID?
        public var environment: MachineEnvironment?

        public init(provider: ProviderID? = nil, environment: MachineEnvironment? = nil) {
            self.provider = provider
            self.environment = environment
        }
    }

    struct MachineGroupMember: Codable, Sendable, Hashable {
        public var providerID: String
        public var name: String
        public var state: String
        public var address: String?
        public var machine: MachineRef?
        public var seenAt: Date
        public var missingSince: Date?
        public var install: MachineGroupMemberInstall?

        private enum CodingKeys: String, CodingKey {
            case providerID = "providerId"
            case name
            case state
            case address
            case machine
            case seenAt
            case missingSince
            case install
        }
    }

    struct MachineGroupMemberInstall: Codable, Sendable, Hashable {
        public var state: String
        public var at: Date
        public var failure: String?
    }

    struct MachineGroupRegister: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var providerGroup: String
        public var environment: MachineEnvironment
        public var name: String?

        public init(provider: ProviderID, providerGroup: String, environment: MachineEnvironment,
                    name: String? = nil) {
            self.provider = provider
            self.providerGroup = providerGroup
            self.environment = environment
            self.name = name
        }
    }

    struct MachineGroupRemove: Codable, Sendable, Hashable {
        public var id: String
        public var removeMachines: Bool
        public var rev: Int

        public init(id: String, removeMachines: Bool, rev: Int) {
            self.id = id
            self.removeMachines = removeMachines
            self.rev = rev
        }
    }

    struct MachineGroupRequest: Codable, Sendable, Hashable {
        public var id: String

        public init(id: String) {
            self.id = id
        }
    }

    struct MachineGroupRevision: Codable, Sendable, Hashable {
        public var id: String
        public var rev: Int

        public init(id: String, rev: Int) {
            self.id = id
            self.rev = rev
        }
    }

    struct MachineGroupSSH: Codable, Sendable, Hashable {
        public var user: String
        public var port: Int?

        public init(user: String, port: Int? = nil) {
            self.user = user
            self.port = port
        }
    }

    struct MachineGroupSet: Codable, Sendable, Hashable {
        public var id: String
        public var name: String?
        public var environment: MachineEnvironment?
        public var rev: Int

        public var confirmRunning: Bool?

        public init(id: String, name: String? = nil, environment: MachineEnvironment? = nil,
                    rev: Int, confirmRunning: Bool? = nil) {
            self.confirmRunning = confirmRunning
            self.id = id
            self.name = name
            self.environment = environment
            self.rev = rev
        }
    }
}
