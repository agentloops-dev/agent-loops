import Foundation

public extension DaemonAPI.ForgeItem {
    /// Its place in the order of `forge/next` (#5689, epic #6086), the lowest first: not on hold
    /// before on hold, then Urgent, High, Medium, none, Low, Lowest.
    var nextRank: Int {
        (onHold == true ? 6 : 0) + WorkList.priorityRank(priority)
    }
}
