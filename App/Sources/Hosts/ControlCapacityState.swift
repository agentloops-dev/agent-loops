import AgentsKitCore
import Foundation
import Observation

/// The control plane's copies, for an admin (#6591): the latest look of each live copy, from
/// `control/capacity` (#6590) when the window connects, and each move from
/// `control/capacityChanged`. Each copy names the machine that runs it, so Make This the Control
/// Plane… is not offered there (#7393). A member reads nothing: the control plane answers admins only.
@MainActor
@Observable
final class ControlCapacityState {
    /// The latest look of each copy, by copy id.
    private(set) var copies: [String: DaemonAPI.ControlCapacityCopy] = [:]
    /// When the last read worked; nil before the first.
    private(set) var readAt: Date?

    var looks: [DaemonAPI.ControlCapacityCopy] { Array(copies.values) }

    /// The copies once a read has worked; nil before (#7393): which machine runs the control plane
    /// then falls back to the role.
    var readLooks: [DaemonAPI.ControlCapacityCopy]? { readAt == nil ? nil : looks }

    /// A read that fails keeps the last copies: the role or the last read says it until one works.
    func read(_ control: DaemonClient) async {
        guard let board = try? await control.call(DaemonAPI.Method.controlCapacity, DaemonAPI.Empty(),
                                                  returning: DaemonAPI.ControlCapacityBoard.self) else { return }
        copies = Dictionary(board.copies.map { ($0.copy, $0) }, uniquingKeysWith: { $0.at > $1.at ? $0 : $1 })
        readAt = Date()
    }

    /// `control/capacityChanged`: one copy's level moved. True when it was that notice.
    func heard(_ method: String, _ params: JSONValue?) -> Bool {
        guard method == DaemonAPI.Notification.controlCapacityChanged else { return false }
        if let look = try? params?.decode(DaemonAPI.ControlCapacityCopy.self) { copies[look.copy] = look }
        return true
    }
}
