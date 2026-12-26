import Foundation

/// The guided AWS EC2 set-up's wire types (#7802, epic #7792): the carrier's connect (#9950),
/// the instance pages (#9951) and the set-up over SSH (#9952). Written by hand from
/// Packages/Wire/schema/machines.schema.json. The carrier keeps every credential: none of these
/// holds a key or a session, except `ProviderAWSSourceKey`, which goes once to the carrier.
public extension DaemonAPI {
    /// A guided AWS EC2 connection on a provider's summary (#9950): never a key or a session.
    struct ProviderAWS: Codable, Sendable, Hashable {
        public var partition: String
        /// The verified 12-digit account ID.
        public var account: String
        public var roleArn: String
        /// `instance_profile` or `iam_user`.
        public var sourceMode: String
        public var sourcePrincipal: String?
        public var region: String
        public var tagKey: String
        public var tagValue: String?
        public var sshUser: String?
        public var generation: Int
        public var revision: Int?
        /// connected, carrier_offline, unreachable, needs_permission or disconnected.
        public var state: String
        /// valid, renewing, expired or revoked.
        public var credential: String?
        /// list, start, stop.
        public var capabilities: [String]?
        public var checkedAt: Date?

        public init(partition: String = "aws", account: String, roleArn: String, sourceMode: String,
                    sourcePrincipal: String? = nil, region: String, tagKey: String = "agents", tagValue: String? = nil,
                    sshUser: String? = nil, generation: Int = 1, revision: Int? = nil, state: String,
                    credential: String? = nil, capabilities: [String]? = nil, checkedAt: Date? = nil) {
            self.partition = partition
            self.account = account
            self.roleArn = roleArn
            self.sourceMode = sourceMode
            self.sourcePrincipal = sourcePrincipal
            self.region = region
            self.tagKey = tagKey
            self.tagValue = tagValue
            self.sshUser = sshUser
            self.generation = generation
            self.revision = revision
            self.state = state
            self.credential = credential
            self.capabilities = capabilities
            self.checkedAt = checkedAt
        }

        public func can(_ action: String) -> Bool { capabilities?.contains(action) == true }
    }

    /// What the administrator does in IAM (#9950).
    struct ProviderAWSInstructions: Codable, Sendable, Hashable {
        public var roleName: String
        /// Absent for iam_user until the source key is given.
        public var trustPolicy: String?
        public var permissionsPolicy: String
        public var sourcePolicy: String
        public var consoleUrl: String
        public var revokeSessionsUrl: String?

        public init(roleName: String, trustPolicy: String? = nil, permissionsPolicy: String, sourcePolicy: String,
                    consoleUrl: String, revokeSessionsUrl: String? = nil) {
            self.roleName = roleName
            self.trustPolicy = trustPolicy
            self.permissionsPolicy = permissionsPolicy
            self.sourcePolicy = sourcePolicy
            self.consoleUrl = consoleUrl
            self.revokeSessionsUrl = revokeSessionsUrl
        }
    }

    /// One step of the check (#9950): source_identity, assume_role, session_identity, describe,
    /// start_dry_run or stop_dry_run; passed, failed or skipped.
    struct ProviderAWSCheck: Codable, Sendable, Hashable {
        public var name: String
        public var state: String
        public var action: String?
        public var detail: String?

        public init(name: String, state: String, action: String? = nil, detail: String? = nil) {
            self.name = name
            self.state = state
            self.action = action
            self.detail = detail
        }
    }

    /// A guided AWS EC2 connection attempt (#9950): one pending a person and scope, for 30 min.
    struct ProviderAWSAttempt: Codable, Sendable, Hashable {
        public var attempt: String
        public var revision: Int
        /// awaiting_admin, checking, validated, cancelled or expired.
        public var state: String
        public var expiresAt: Date
        public var machine: MachineRef
        public var machineName: String?
        public var partition: String
        public var account: String
        public var region: String
        public var tagKey: String
        public var tagValue: String?
        public var sshUser: String?
        public var sourceMode: String
        public var sourcePrincipal: String?
        public var sourceKeyGiven: Bool?
        public var externalId: String
        public var roleArn: String?
        public var instructions: ProviderAWSInstructions
        public var checks: [ProviderAWSCheck]?
        /// trust_denied, source_invalid, account_mismatch, needs_permission, unreachable,
        /// carrier_offline, duplicate, expired or cancelled.
        public var reason: String?
        public var problem: String?
        public var converts: ProviderID?
        public var provider: ProviderSummary?

        public init(attempt: String, revision: Int = 1, state: String = "awaiting_admin", expiresAt: Date,
                    machine: MachineRef, machineName: String? = nil, partition: String = "aws", account: String,
                    region: String, tagKey: String = "agents", tagValue: String? = nil, sshUser: String? = nil,
                    sourceMode: String, sourcePrincipal: String? = nil, sourceKeyGiven: Bool? = nil, externalId: String,
                    roleArn: String? = nil, instructions: ProviderAWSInstructions, checks: [ProviderAWSCheck]? = nil,
                    reason: String? = nil, problem: String? = nil, converts: ProviderID? = nil,
                    provider: ProviderSummary? = nil) {
            self.attempt = attempt
            self.revision = revision
            self.state = state
            self.expiresAt = expiresAt
            self.machine = machine
            self.machineName = machineName
            self.partition = partition
            self.account = account
            self.region = region
            self.tagKey = tagKey
            self.tagValue = tagValue
            self.sshUser = sshUser
            self.sourceMode = sourceMode
            self.sourcePrincipal = sourcePrincipal
            self.sourceKeyGiven = sourceKeyGiven
            self.externalId = externalId
            self.roleArn = roleArn
            self.instructions = instructions
            self.checks = checks
            self.reason = reason
            self.problem = problem
            self.converts = converts
            self.provider = provider
        }

        /// iam_user: the carrier has no source key yet, so the trust policy is not known.
        public var needsSourceKey: Bool { sourceMode == "iam_user" && sourceKeyGiven != true }
    }

    /// `providers/awsConnectStart` (#9950): no AWS call; the same scope gets the same attempt back.
    struct ProviderAWSConnectStart: Codable, Sendable, Hashable {
        public var machine: MachineRef?
        public var id: ProviderID?
        public var attempt: String?
        public var account: String
        public var region: String
        public var tagKey: String?
        public var tagValue: String?
        public var sshUser: String?
        public var name: String?

        public init(machine: MachineRef? = nil, id: ProviderID? = nil, attempt: String? = nil, account: String,
                    region: String, tagKey: String? = nil, tagValue: String? = nil, sshUser: String? = nil,
                    name: String? = nil) {
            self.machine = machine
            self.id = id
            self.attempt = attempt
            self.account = account
            self.region = region
            self.tagKey = tagKey
            self.tagValue = tagValue
            self.sshUser = sshUser
            self.name = name
        }
    }

    /// An IAM user's access key (#9950), relayed once to the carrier. The sheet clears its fields
    /// after it sends this.
    struct ProviderAWSSourceKey: Codable, Sendable, Hashable {
        public var accessKeyId: String
        public var secretAccessKey: String
        public init(accessKeyId: String, secretAccessKey: String) {
            self.accessKeyId = accessKeyId
            self.secretAccessKey = secretAccessKey
        }
    }

    /// `providers/awsConnectCheck` (#9950): Check Again, with the role ARN or the source key.
    struct ProviderAWSConnectCheck: Codable, Sendable, Hashable {
        public var attempt: String
        public var expectedRevision: Int
        public var roleArn: String?
        public var sourceKey: ProviderAWSSourceKey?
        public init(attempt: String, expectedRevision: Int, roleArn: String? = nil, sourceKey: ProviderAWSSourceKey? = nil) {
            self.attempt = attempt
            self.expectedRevision = expectedRevision
            self.roleArn = roleArn
            self.sourceKey = sourceKey
        }
    }

    /// `providers/awsConnectCancel` (#9950).
    struct ProviderAWSConnectCancel: Codable, Sendable, Hashable {
        public var attempt: String
        public var expectedRevision: Int
        public init(attempt: String, expectedRevision: Int) {
            self.attempt = attempt
            self.expectedRevision = expectedRevision
        }
    }

    /// One EC2 instance with the provider's tag (#9951).
    struct ProviderAWSInstance: Codable, Sendable, Hashable, Identifiable {
        public var instanceId: String
        public var name: String?
        /// pending, running, stopping, stopped, shutting-down or terminated.
        public var state: String
        public var instanceType: String?
        public var tagValue: String?
        public var privateIp: String?
        public var publicIp: String?
        public var privateDnsName: String?
        public var availabilityZone: String?
        /// ebs or instance-store.
        public var rootDeviceType: String?
        /// eligible, transitional, instance_store, linked, enrolled or gone.
        public var eligibility: String
        public var machine: MachineRef?
        public var machineName: String?
        public var id: String { instanceId }

        public init(instanceId: String, name: String? = nil, state: String, instanceType: String? = nil,
                    tagValue: String? = nil, privateIp: String? = nil, publicIp: String? = nil,
                    privateDnsName: String? = nil, availabilityZone: String? = nil, rootDeviceType: String? = nil,
                    eligibility: String, machine: MachineRef? = nil, machineName: String? = nil) {
            self.instanceId = instanceId
            self.name = name
            self.state = state
            self.instanceType = instanceType
            self.tagValue = tagValue
            self.privateIp = privateIp
            self.publicIp = publicIp
            self.privateDnsName = privateDnsName
            self.availabilityZone = availabilityZone
            self.rootDeviceType = rootDeviceType
            self.eligibility = eligibility
            self.machine = machine
            self.machineName = machineName
        }
    }

    /// `providers/awsInstances` (#9951).
    struct ProviderAWSInstancesRequest: Codable, Sendable, Hashable {
        public var id: ProviderID
        public var limit: Int?
        public var cursor: String?
        public init(id: ProviderID, limit: Int? = nil, cursor: String? = nil) {
            self.id = id
            self.limit = limit
            self.cursor = cursor
        }
    }

    /// One page of instances (#9951). With `reason`, AWS did not give the page: keep the cache.
    struct ProviderAWSInstances: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var instances: [ProviderAWSInstance]
        public var nextCursor: String?
        public var limited: Bool?
        public var generation: Int
        public var revision: Int?
        public var fetchedAt: Date
        /// throttled, needs_permission, unreachable, disconnected, carrier_offline or expired.
        public var reason: String?
        public var problem: String?
        public var retryAfterSeconds: Int?

        public init(provider: ProviderID, instances: [ProviderAWSInstance] = [], nextCursor: String? = nil,
                    limited: Bool? = nil, generation: Int = 1, revision: Int? = nil, fetchedAt: Date = Date(),
                    reason: String? = nil, problem: String? = nil, retryAfterSeconds: Int? = nil) {
            self.provider = provider
            self.instances = instances
            self.nextCursor = nextCursor
            self.limited = limited
            self.generation = generation
            self.revision = revision
            self.fetchedAt = fetchedAt
            self.reason = reason
            self.problem = problem
            self.retryAfterSeconds = retryAfterSeconds
        }
    }

    /// providers/options' aws (#9951): the region catalogue, and a provider's selector and rights.
    struct ProviderAWSOptions: Codable, Sendable, Hashable {
        public var regions: [String]
        public var region: String?
        public var tagKey: String?
        public var tagValue: String?
        public var capabilities: [String]?
        public init(regions: [String], region: String? = nil, tagKey: String? = nil, tagValue: String? = nil,
                    capabilities: [String]? = nil) {
            self.regions = regions
            self.region = region
            self.tagKey = tagKey
            self.tagValue = tagValue
            self.capabilities = capabilities
        }
    }

    /// The instance a guided EC2 set-up names (#9952): machines/install, retrySetup, cancelSetup.
    struct MachineAWSSetupRequest: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var instanceId: String
        public var generation: Int
        /// Start a stopped instance first: the person saw the cost.
        public var start: Bool?
        public init(provider: ProviderID, instanceId: String, generation: Int, start: Bool? = nil) {
            self.provider = provider
            self.instanceId = instanceId
            self.generation = generation
            self.start = start
        }
    }

    /// `machines/install` for a guided EC2 instance (#9952): from the carrier, over SSH.
    struct MachineAWSInstall: Codable, Sendable, Hashable {
        /// Required by the wire; the carrier finds the address itself.
        public var destination: String
        public var aws: MachineAWSSetupRequest
        /// The SSH host key fingerprint the person verified.
        public var trust: String?
        public init(aws: MachineAWSSetupRequest, trust: String? = nil) {
            self.destination = aws.instanceId
            self.aws = aws
            self.trust = trust
        }
    }

    /// `machines/cancelSetup` (#9952): later steps stop; the instance stays as it is.
    struct MachineCancelSetup: Codable, Sendable, Hashable {
        public var setupId: String
        public var aws: MachineAWSSetupRequest
        public init(setupId: String, aws: MachineAWSSetupRequest) {
            self.setupId = setupId
            self.aws = aws
        }
    }

    /// How a guided EC2 set-up's Start went (#9952).
    struct MachineAWSSetupStart: Codable, Sendable, Hashable {
        public var state: MachineSetupStep.State
        public var reason: String?
        public var error: String?
        public init(state: MachineSetupStep.State, reason: String? = nil, error: String? = nil) {
            self.state = state
            self.reason = reason
            self.error = error
        }
    }

    /// A guided EC2 set-up on a machine's set-up (#9952): the operation and its instance.
    struct MachineAWSSetup: Codable, Sendable, Hashable {
        public var operationId: String
        public var provider: ProviderID
        public var partition: String
        public var account: String
        public var region: String
        public var instanceId: String
        public var generation: Int
        public var cancelled: Bool?
        /// The SSH host key fingerprint to verify before install goes on.
        public var needsTrust: String?
        public var start: MachineAWSSetupStart?
        public init(operationId: String, provider: ProviderID, partition: String = "aws", account: String,
                    region: String, instanceId: String, generation: Int, cancelled: Bool? = nil,
                    needsTrust: String? = nil, start: MachineAWSSetupStart? = nil) {
            self.operationId = operationId
            self.provider = provider
            self.partition = partition
            self.account = account
            self.region = region
            self.instanceId = instanceId
            self.generation = generation
            self.cancelled = cancelled
            self.needsTrust = needsTrust
            self.start = start
        }
    }
}
