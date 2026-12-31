import Foundation

/// The guided Coder set-up's wire types (#7801, epic #7791): the carrier's discover and stage
/// (#9829), New Machine's options and create (#9830), and the set-up operation that Cancel and
/// Re-run name (#9831). Written by hand from Packages/Wire/schema/machines.schema.json; the
/// carrier keeps every credential, so none of these holds a token after `ProviderStage`.
public extension DaemonAPI {
    /// A guided Coder connection on a provider's summary (#9829): never a token.
    struct ProviderCoder: Codable, Sendable, Hashable {
        /// The deployment's normalized address: scheme and host.
        public var deployment: String
        public var userId: String
        public var username: String?
        /// The Coder user's display name.
        public var name: String?
        /// `oauth`, `token`, `session` or `cli`.
        public var method: String
        public var scopes: [String]?
        /// What Coder's authcheck said the account may do: list, start, stop, ssh, create.
        public var capabilities: [String]?
        /// unconnected, awaiting_consent, checking, connected, carrier_offline, unreachable,
        /// expired, disconnected or needs_permission.
        public var state: String
        public var checkedAt: Date?
        public var expiresAt: Date?

        public init(deployment: String, userId: String, username: String? = nil, name: String? = nil,
                    method: String, scopes: [String]? = nil, capabilities: [String]? = nil, state: String,
                    checkedAt: Date? = nil, expiresAt: Date? = nil) {
            self.deployment = deployment
            self.userId = userId
            self.username = username
            self.name = name
            self.method = method
            self.scopes = scopes
            self.capabilities = capabilities
            self.state = state
            self.checkedAt = checkedAt
            self.expiresAt = expiresAt
        }

        /// The account may make workspaces from templates with this credential.
        public var canCreate: Bool { capabilities?.contains("create") == true }
    }

    /// `providers/discover` (#9829): the carrier reads a deployment's ways to connect, or
    /// (gcp-compute-api, #9932) whether it has an attached Google identity; with `provider` and
    /// `read` (#10602), a Google provider's projects or its project check.
    struct ProviderDiscover: Codable, Sendable, Hashable {
        public var preset: String
        /// coder-api's deployment; gcp-compute-api takes none.
        public var deployment: String?
        public var create: Bool?
        public var machine: MachineRef?
        public var provider: ProviderID?
        /// With `provider`: `projects` or `check`.
        public var read: String?
        /// With read `projects`: the next page, as `nextCursor` gave it.
        public var cursor: String?
        public init(preset: String = "coder-api", deployment: String?, create: Bool? = nil, machine: MachineRef? = nil,
                    provider: ProviderID? = nil, read: String? = nil, cursor: String? = nil) {
            self.preset = preset
            self.deployment = deployment
            self.create = create
            self.machine = machine
            self.provider = provider
            self.read = read
            self.cursor = cursor
        }
    }

    /// One way to connect a deployment, as discovery found it.
    struct ProviderConnectMethod: Codable, Sendable, Hashable {
        /// `oauth`, `token`, `session` or `cli`; gcp-compute-api's `attached`, `oauth`,
        /// `federation` and `serviceAccountKey` (#9932, #9935).
        public var method: String
        public var available: Bool
        /// attached: the email of the service account attached to the carrier.
        public var account: String?
        /// attached: the carrier's own Google Cloud project, to suggest.
        public var project: String?
        /// Why not, or what an admin does first, in words for the person.
        public var reason: String?
        public var scopes: [String]?
        /// The deployment's page to open: its OAuth apps page, or its token page.
        public var page: String?
        /// token: the Coder CLI command that makes the token.
        public var command: String?
        /// oauth: the callback an admin registers.
        public var callback: String?
        public init(method: String, available: Bool, reason: String? = nil, scopes: [String]? = nil,
                    page: String? = nil, command: String? = nil, callback: String? = nil,
                    account: String? = nil, project: String? = nil) {
            self.account = account
            self.project = project
            self.method = method
            self.available = available
            self.reason = reason
            self.scopes = scopes
            self.page = page
            self.command = command
            self.callback = callback
        }
    }

    /// `providers/discover`'s result: the deployment, its version and each way in, in order.
    struct ProviderDiscovered: Codable, Sendable, Hashable {
        public var deployment: String
        public var version: String?
        public var methods: [ProviderConnectMethod]
        public var machine: MachineRef?
        public var machineName: String?
        /// A provider's read (#10602): that provider, one page of its projects, and its check.
        public var provider: ProviderID?
        public var projects: [ProviderGoogleProject]?
        public var nextCursor: String?
        /// Google has more than the 200 projects listed: type the project's ID.
        public var more: Bool?
        public var check: ProviderGoogleCheck?
        public init(deployment: String, version: String? = nil, methods: [ProviderConnectMethod],
                    machine: MachineRef? = nil, machineName: String? = nil, provider: ProviderID? = nil,
                    projects: [ProviderGoogleProject]? = nil, nextCursor: String? = nil, more: Bool? = nil,
                    check: ProviderGoogleCheck? = nil) {
            self.provider = provider
            self.projects = projects
            self.nextCursor = nextCursor
            self.more = more
            self.check = check
            self.deployment = deployment
            self.version = version
            self.methods = methods
            self.machine = machine
            self.machineName = machineName
        }

        public func method(_ name: String) -> ProviderConnectMethod? { methods.first { $0.method == name } }
    }

    /// `providers/stage` (#9829): a token for the carrier to check and keep for 10 minutes.
    struct ProviderStage: Codable, Sendable, Hashable {
        public var preset: String
        public var deployment: String
        /// `token`, `session` or `cli`.
        public var method: String
        public var token: String?
        public var create: Bool?
        public var machine: MachineRef?
        public var id: ProviderID?
        public init(preset: String = "coder-api", deployment: String, method: String, token: String? = nil,
                    create: Bool? = nil, machine: MachineRef? = nil, id: ProviderID? = nil) {
            self.preset = preset
            self.deployment = deployment
            self.method = method
            self.token = token
            self.create = create
            self.machine = machine
            self.id = id
        }
    }

    /// `providers/stage`'s result: the opaque ID that `ProviderAdd.staged` names.
    struct ProviderStaged: Codable, Sendable, Hashable {
        public var staged: String
        public var machine: MachineRef
        public var machineName: String?
        public var coder: ProviderCoder
        public init(staged: String, machine: MachineRef, machineName: String? = nil, coder: ProviderCoder) {
            self.staged = staged
            self.machine = machine
            self.machineName = machineName
            self.coder = coder
        }
    }

    /// `providers/remove`'s result (#10586): when the provider's Coder key or grant was not
    /// revoked in Coder, words that name it and say how to revoke it. Nil when it was, or
    /// there was none, and from an older control plane, which answers `{}`.
    struct ProviderRemoved: Codable, Sendable, Hashable {
        public var notRevoked: String?
        public init(notRevoked: String? = nil) { self.notRevoked = notRevoked }
    }

    /// A Coder workspace in New Machine's list (#9830).
    struct CoderWorkspace: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var name: String
        public var ownerId: String
        public var ownerName: String?
        public var organizationId: String
        public var templateId: String?
        public var templateName: String?
        public var templateDisplayName: String?
        /// pending, starting, running, stopping, stopped, failed, canceling, canceled, deleting, deleted.
        public var status: String?
        public var transition: String?
        public var outdated: Bool?
        public var lastUsedAt: Date?
        public var updatedAt: Date?
        public init(id: String, name: String, ownerId: String = "", ownerName: String? = nil, organizationId: String = "",
                    templateId: String? = nil, templateName: String? = nil, templateDisplayName: String? = nil,
                    status: String? = nil, transition: String? = nil, outdated: Bool? = nil,
                    lastUsedAt: Date? = nil, updatedAt: Date? = nil) {
            self.id = id
            self.name = name
            self.ownerId = ownerId
            self.ownerName = ownerName
            self.organizationId = organizationId
            self.templateId = templateId
            self.templateName = templateName
            self.templateDisplayName = templateDisplayName
            self.status = status
            self.transition = transition
            self.outdated = outdated
            self.lastUsedAt = lastUsedAt
            self.updatedAt = updatedAt
        }
    }

    /// Whether the account may make a workspace, and the quota (#9830).
    struct CoderCreateAccess: Codable, Sendable, Hashable {
        public var allowed: Bool
        /// no_permission, quota, no_organization, too_many_templates or templates_unread.
        public var reason: String?
        public var quotaConsumed: Int?
        public var quotaBudget: Int?
        public init(allowed: Bool, reason: String? = nil, quotaConsumed: Int? = nil, quotaBudget: Int? = nil) {
            self.allowed = allowed
            self.reason = reason
            self.quotaConsumed = quotaConsumed
            self.quotaBudget = quotaBudget
        }
    }

    /// A template the account may use (#9830).
    struct CoderTemplate: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var name: String
        public var displayName: String?
        public var organizationId: String
        public var activeVersionId: String
        public var description: String?
        public var deprecated: Bool?
        public init(id: String, name: String, displayName: String? = nil, organizationId: String = "",
                    activeVersionId: String = "", description: String? = nil, deprecated: Bool? = nil) {
            self.id = id
            self.name = name
            self.displayName = displayName
            self.organizationId = organizationId
            self.activeVersionId = activeVersionId
            self.description = description
            self.deprecated = deprecated
        }
    }

    struct CoderParameterOption: Codable, Sendable, Hashable {
        public var name: String
        public var value: String
        public init(name: String, value: String) {
            self.name = name
            self.value = value
        }
    }

    /// One input of a template's active version.
    struct CoderParameter: Codable, Sendable, Hashable, Identifiable {
        public var name: String
        public var displayName: String?
        public var description: String?
        /// string, number, bool or list(string).
        public var type: String
        public var formType: String?
        public var required: Bool
        public var defaultValue: String?
        public var mutable: Bool?
        public var ephemeral: Bool?
        public var options: [CoderParameterOption]?
        /// New Machine can ask for it.
        public var supported: Bool
        public var id: String { name }
        public init(name: String, displayName: String? = nil, description: String? = nil, type: String = "string",
                    formType: String? = nil, required: Bool = false, defaultValue: String? = nil, mutable: Bool? = nil,
                    ephemeral: Bool? = nil, options: [CoderParameterOption]? = nil, supported: Bool = true) {
            self.name = name
            self.displayName = displayName
            self.description = description
            self.type = type
            self.formType = formType
            self.required = required
            self.defaultValue = defaultValue
            self.mutable = mutable
            self.ephemeral = ephemeral
            self.options = options
            self.supported = supported
        }
    }

    struct CoderExternalAuth: Codable, Sendable, Hashable {
        public var id: String
        public var displayName: String?
        public var authenticated: Bool
        public init(id: String, displayName: String? = nil, authenticated: Bool) {
            self.id = id
            self.displayName = displayName
            self.authenticated = authenticated
        }
    }

    /// The inputs of a template's active version (#9830).
    struct CoderTemplateInputs: Codable, Sendable, Hashable {
        public var templateId: String
        public var versionId: String
        public var parameters: [CoderParameter]
        public var externalAuth: [CoderExternalAuth]?
        /// Where to make the workspace in Coder instead, when New Machine cannot fill an input.
        public var openInCoder: String?
        public init(templateId: String, versionId: String, parameters: [CoderParameter] = [],
                    externalAuth: [CoderExternalAuth]? = nil, openInCoder: String? = nil) {
            self.templateId = templateId
            self.versionId = versionId
            self.parameters = parameters
            self.externalAuth = externalAuth
            self.openInCoder = openInCoder
        }
    }

    /// One guided Coder set-up (#9830): one provider and at most one workspace.
    struct CoderOperation: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var provider: ProviderID
        /// `existing` or `template`.
        public var choice: String
        /// The workspace name reserved for it.
        public var name: String
        public var organizationId: String?
        public var ownerId: String?
        public var templateId: String?
        public var templateVersionId: String?
        public var workspaceId: String?
        public var buildId: String?
        /// The machine set-up that takes its workspace the rest of the way (#9831).
        public var setupId: String?
        /// The steps of setupId while no machine joined from it, also once one failed or the
        /// set-up was cancelled (#10584).
        public var setup: MachineSetup?
        /// reserved, dispatched, unknown, created, adopted, selected, failed, mismatch,
        /// cancelled or abandoned.
        public var state: String
        public var cancelRequested: Bool?
        public var reason: String?
        /// needs_permission, quota, unreachable, disconnected, expired or unknown.
        public var code: String?
        public var startedAt: Date
        public var updatedAt: Date
        public init(id: String, provider: ProviderID, choice: String, name: String, organizationId: String? = nil,
                    ownerId: String? = nil, templateId: String? = nil, templateVersionId: String? = nil,
                    workspaceId: String? = nil, buildId: String? = nil, setupId: String? = nil,
                    setup: MachineSetup? = nil, state: String,
                    cancelRequested: Bool? = nil, reason: String? = nil, code: String? = nil,
                    startedAt: Date = Date(), updatedAt: Date = Date()) {
            self.id = id
            self.provider = provider
            self.choice = choice
            self.name = name
            self.organizationId = organizationId
            self.ownerId = ownerId
            self.templateId = templateId
            self.templateVersionId = templateVersionId
            self.workspaceId = workspaceId
            self.buildId = buildId
            self.setupId = setupId
            self.setup = setup
            self.state = state
            self.cancelRequested = cancelRequested
            self.reason = reason
            self.code = code
            self.startedAt = startedAt
            self.updatedAt = updatedAt
        }
    }

    /// A guided Coder provider's choices for New Machine (#9830).
    struct CoderOptions: Codable, Sendable, Hashable {
        public var workspaces: [CoderWorkspace]
        public var nextCursor: String?
        public var organization: String?
        public var organizations: [String]?
        public var create: CoderCreateAccess
        public var templates: [CoderTemplate]?
        public var nextTemplateCursor: String?
        public var template: CoderTemplateInputs?
        public var operations: [CoderOperation]?
        public var fetchedAt: Date
        public init(workspaces: [CoderWorkspace] = [], nextCursor: String? = nil, organization: String? = nil,
                    organizations: [String]? = nil, create: CoderCreateAccess = CoderCreateAccess(allowed: false),
                    templates: [CoderTemplate]? = nil, nextTemplateCursor: String? = nil,
                    template: CoderTemplateInputs? = nil, operations: [CoderOperation]? = nil, fetchedAt: Date = Date()) {
            self.workspaces = workspaces
            self.nextCursor = nextCursor
            self.organization = organization
            self.organizations = organizations
            self.create = create
            self.templates = templates
            self.nextTemplateCursor = nextTemplateCursor
            self.template = template
            self.operations = operations
            self.fetchedAt = fetchedAt
        }
    }

    struct CoderParameterValue: Codable, Sendable, Hashable {
        public var name: String
        public var value: String
        public init(name: String, value: String) {
            self.name = name
            self.value = value
        }
    }

    /// What a guided Coder provider's New Machine chose (#9830).
    struct CoderChoice: Codable, Sendable, Hashable {
        /// `existing` or `template`.
        public var choice: String
        public var workspaceId: String?
        public var organizationId: String?
        public var templateId: String?
        public var templateVersionId: String?
        /// Sent with the one create and never kept.
        public var parameters: [CoderParameterValue]?
        public init(choice: String, workspaceId: String? = nil, organizationId: String? = nil, templateId: String? = nil,
                    templateVersionId: String? = nil, parameters: [CoderParameterValue]? = nil) {
            self.choice = choice
            self.workspaceId = workspaceId
            self.organizationId = organizationId
            self.templateId = templateId
            self.templateVersionId = templateVersionId
            self.parameters = parameters
        }

        public static func existing(_ workspace: String) -> CoderChoice { CoderChoice(choice: "existing", workspaceId: workspace) }
    }

    /// `providers/cancelCreate` (#9830).
    struct CoderCancel: Codable, Sendable, Hashable {
        public var operation: String
        /// Give up an unknown outcome: the person checks Coder for the workspace.
        public var abandon: Bool?
        public init(operation: String, abandon: Bool? = nil) {
            self.operation = operation
            self.abandon = abandon
        }
    }
}
