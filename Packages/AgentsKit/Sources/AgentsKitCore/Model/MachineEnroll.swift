import Foundation

public extension DaemonAPI {
    /// `machines/startEnroll`: a code for the caller's own machine.
    struct MachineEnroll: Codable, Sendable, Hashable {
        public var pendingSetup: Bool?

        public init(pendingSetup: Bool? = nil) {
            self.pendingSetup = pendingSetup
        }
    }
}
