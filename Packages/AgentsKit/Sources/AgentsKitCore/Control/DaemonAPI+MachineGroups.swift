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
        /// Every member's install state, counted by the control plane (#8128); nil from one
        /// that does not count them.
        public var installCounts: MachineGroupInstallCounts?
        /// How many members the page's filter matched, of all pages (#8128).
        public var matched: Int?

        public init(members: [MachineGroupMember], next: String? = nil,
                    installCounts: MachineGroupInstallCounts? = nil, matched: Int? = nil) {
            self.members = members
            self.next = next
            self.installCounts = installCounts
            self.matched = matched
        }
    }

    /// A member's install state, as a group's page counts and filters it (#8128).
    enum MachineGroupInstallState: String, Codable, Sendable, CaseIterable {
        case installed, installing, queued, failed, waiting
    }

    struct MachineGroupInstallCounts: Codable, Sendable, Hashable {
        public var installed: Int
        public var installing: Int
        public var queued: Int
        public var failed: Int
        public var waiting: Int

        public init(installed: Int = 0, installing: Int = 0, queued: Int = 0, failed: Int = 0, waiting: Int = 0) {
            self.installed = installed
            self.installing = installing
            self.queued = queued
            self.failed = failed
            self.waiting = waiting
        }

        public subscript(state: MachineGroupInstallState) -> Int {
            switch state {
            case .installed: installed
            case .installing: installing
            case .queued: queued
            case .failed: failed
            case .waiting: waiting
            }
        }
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
        /// Only the members in this install state (#8128).
        public var install: MachineGroupInstallState?
        /// Only the members whose name has this, in any case (#8128).
        public var search: String?

        public init(id: String, cursor: String? = nil, limit: Int? = nil,
                    install: MachineGroupInstallState? = nil, search: String? = nil) {
            self.id = id
            self.cursor = cursor
            self.limit = limit
            self.install = install
            self.search = search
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
