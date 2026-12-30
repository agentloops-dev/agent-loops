import Foundation

/// Where the inspector goes (#8582, #8748, #10366): beside the chat when the chat's column is
/// 800 pt or wider, and over it (level 1) when the column is narrower. 800 is 520 (the
/// transcript) + 280 (the inspector). The limit is for the column, not the window: the rail
/// and the list are not in the column, so a 1240 pt window with its sidebar has the inspector
/// beside the chat, and a popped chat window, which has no sidebar, uses the same limit.
public enum InspectorPlace {
    /// The narrowest chat column that has the inspector beside the chat.
    public static let besideFrom: Double = 800

    /// Whether a chat column this wide opens the inspector over the chat.
    public static func isOver(columnWidth: Double) -> Bool { columnWidth < besideFrom }
}

/// Where the Changes pane's Previous Change and Next Change go (#8582, #8748). Before the first
/// step, Next goes to the first change and Previous is off; on the last change, Next is off.
public struct ChangeSteps: Equatable, Sendable {
    public let count: Int
    /// The change last gone to, from 0; nil before the first step.
    public let current: Int?

    public init(count: Int, current: Int?) {
        self.count = max(count, 0)
        self.current = current.flatMap { (0 ..< max(count, 0)).contains($0) ? $0 : nil }
    }

    public var hasPrevious: Bool { (current ?? 0) > 0 }
    public var hasNext: Bool { count > 0 && (current.map { $0 < count - 1 } ?? true) }
    public var previous: Int { max((current ?? 0) - 1, 0) }
    public var next: Int { current.map { min($0 + 1, count - 1) } ?? 0 }

    /// "Change 2 of 3"; before the first step, how many: "3 changes", "1 change".
    public var words: String {
        if let current { return "Change \(current + 1) of \(count)" }
        return count == 1 ? "1 change" : "\(count) changes"
    }
}
