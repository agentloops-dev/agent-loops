import Foundation
import Synchronization

/// A connection to the control plane as this device, at its address (T077). Nothing to
/// start when it does not answer, only the reconnect loop to try again.
public struct ControlPlaneLink: DaemonLink {
    public let dial: @Sendable () async throws -> any LineTransport

    public init(dial: @escaping @Sendable () async throws -> any LineTransport) {
        self.dial = dial
    }

    /// How long a dial gives the address, in seconds, for the dial to read.
    public static let patience: TimeInterval = 10

    public func transport() async throws -> any LineTransport {
        do {
            return try await dial()
        } catch let refusal as ControlAuth.Refusal {
            // `DaemonClient` keeps only "could not connect"; the model asks what was said.
            ControlPlaneLink.refused.set(refusal.reason)
            throw refusal
        } catch let refusal as ControlRefusal {
            // The address itself refused (suspended, over a plan's limit, #2235).
            ControlPlaneLink.hostedRefusal.set(refusal)
            throw refusal
        }
    }

    public func start() async throws {}

    /// The last refusal the control plane gave this device, taken once.
    public static let refused = Refused()

    public final class Refused: Sendable {
        private let reason = Mutex<ControlAuth.Reason?>(nil)
        func set(_ reason: ControlAuth.Reason) { self.reason.withLock { $0 = reason } }
        public func take() -> ControlAuth.Reason? { reason.withLock { state in defer { state = nil }; return state } }
    }

    /// The last line the address itself answered with, refusing the connection outright
    /// (suspended, over a plan's limit, #2235), taken once.
    public static let hostedRefusal = HostedRefusal()

    public final class HostedRefusal: Sendable {
        private let refusal = Mutex<ControlRefusal?>(nil)
        func set(_ refusal: ControlRefusal) { self.refusal.withLock { $0 = refusal } }
        public func take() -> ControlRefusal? { refusal.withLock { state in defer { state = nil }; return state } }
    }
}
