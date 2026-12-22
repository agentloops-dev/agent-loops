import Foundation

/// Where a session is put in the tree (#7538, spec 7535): under the lead `id`, or at the top
/// when `id` is absent. Absent on the record, the tree follows the starter, as before.
public struct SessionParent: Codable, Hashable, Sendable {
    public enum SetBy: String, Codable, Hashable, Sendable {
        case person, agent
    }

    /// The lead; nil puts the session at the top, its starter ignored.
    public var id: UUID?
    public var setAt: Date
    public var setBy: SetBy

    public init(id: UUID?, setAt: Date = Date(), setBy: SetBy = .person) {
        self.id = id
        self.setAt = setAt
        self.setBy = setBy
    }
}
