import Foundation

/// The Console (#1804): the control plane's app for its admins, on the web page. The window
/// and the Remote do not draw it; these types are here so `WebSignatures` names them.
public extension DaemonAPI {
    /// One live control plane copy's most recent capacity look (#6590).
    struct ControlCapacityCopy: Codable, Sendable, Hashable {
        public var copy: String
        /// The id of the machine record that runs it (#6609, #6591); nil from an older copy and a hosted one.
        public var machine: String?
        public var level: CapacityLevel
        public var reason: String
        public var loadPerCore: Double
        public var loadPerCore5: Double
        /// Nil where the kernel has no PSI, as on macOS (#7365): not measured, not 0.
        public var pressureMemoryFullAvg60: Double?
        public var pressureIOFullAvg60: Double?
        public var memoryAvailableBytes: Double
        public var swapUsedPercent: Double
        public var heapInuseBytes: Double
        public var goroutines: Int64
        /// Nil where the platform does not count them, as on macOS (#7365).
        public var openFiles: Int64?
        public var storeFiles: Int64
        public var storeBytes: Int64
        public var at: Date
    }

    /// `control/capacity`'s answer: the latest look of each live copy.
    struct ControlCapacityBoard: Codable, Sendable, Hashable {
        public var copies: [ControlCapacityCopy]
    }

    /// One machine on Console ▸ Machines: its `machines/list` row, whose it is, and how many of
    /// its agents were running when it last listed them. Numbers only.
    struct FleetMachine: Codable, Sendable, Hashable {
        public var host: ControlMachine
        /// Its person's name; empty when nobody owns it.
        public var ownerName: String
        public var running: Int?
        public var heardAt: Date?
    }

    /// `console/fleet`'s answer: every machine on the control plane, for an admin.
    struct FleetBoard: Codable, Sendable, Hashable {
        public var machines: [FleetMachine]
    }
}

public extension DaemonAPI {
    /// One agent on Console ▸ Live Now (#2019, M9): whose machine, which runtime, its state,
    /// since when and its cost so far. No title and nothing it said.
    struct LiveAgent: Codable, Sendable, Hashable {
        public var host: String
        public var hostName: String
        public var owner: String
        public var ownerName: String
        public var agent: UUID
        public var runtime: String
        public var state: AgentState
        /// It waits for an event or another agent, not for its person.
        public var waitsOnOthers: Bool?
        public var workflow: String?
        public var since: Date?
        /// Its cost so far, by currency.
        public var costToDate: [String: Double]?
        /// When the machine last listed its agents.
        public var heardAt: Date?

        public init(host: String, hostName: String, owner: String, ownerName: String, agent: UUID,
                    runtime: String, state: AgentState, waitsOnOthers: Bool? = nil, workflow: String? = nil,
                    since: Date? = nil, costToDate: [String: Double]? = nil, heardAt: Date? = nil) {
            self.host = host
            self.hostName = hostName
            self.owner = owner
            self.ownerName = ownerName
            self.agent = agent
            self.runtime = runtime
            self.state = state
            self.waitsOnOthers = waitsOnOthers
            self.workflow = workflow
            self.since = since
            self.costToDate = costToDate
            self.heardAt = heardAt
        }
    }

    /// `console/live`'s answer (#2019, M9): every agent running now, the most costly first.
    struct LiveBoard: Codable, Sendable, Hashable {
        public var agents: [LiveAgent]

        public init(agents: [LiveAgent]) {
            self.agents = agents
        }
    }

    /// `console/stopAgent` (#2019, M9): an admin stops one agent on any machine.
    struct ConsoleStopAgent: Codable, Sendable, Hashable {
        public var host: MachineRef
        public var agent: UUID

        public init(host: MachineRef, agent: UUID) {
            self.host = host
            self.agent = agent
        }
    }
}

public extension DaemonAPI.Method {
    /// `Empty` → `ControlCapacityBoard` (#6590). Admins only.
    static let controlCapacity = "control/capacity"
    /// `Empty` → `FleetBoard` (#1804, M1). Admins only.
    static let consoleFleet = "console/fleet"
    /// `Empty` → `LiveBoard` (#2019, M9). Admins only.
    static let consoleLive = "console/live"
    /// `ConsoleStopAgent` → `Empty` (#2019, M9). Admins only.
    static let consoleStopAgent = "console/stopAgent"
}
