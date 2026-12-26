import Foundation

public extension DaemonAPI {
    /// `machines/lastHeard`'s answer (#962): what a host last listed, for a client that starts
    /// while it is offline. Each is missing when the host has never listed it here.
    struct MachineLastHeard: Codable, Sendable {
        public var host: MachineRef
        public var folders: [FolderSummary]?
        public var agents: [Agent]?
        public var heardAt: Date?
    }

    /// `machines/lastHeardAll`'s answer (#7368): every offline machine's last list, in one call.
    /// `notAsked` counts machines that did not fit. Ask `machines/lastHeard` for one of those.
    struct MachineLastHeardAll: Codable, Sendable {
        public var heard: [MachineLastHeard]
        public var notAsked: Int?
    }
}

public extension DaemonAPI.Method {
    /// `MachineRequest` → `MachineLastHeard`.
    static let hostsLastHeard = "machines/lastHeard"
    /// `Empty` → `MachineLastHeardAll`. One call for every offline machine (#7368).
    static let hostsLastHeardAll = "machines/lastHeardAll"
}
