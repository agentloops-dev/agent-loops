import Foundation

/// How a session's column and its inspector share the room beside the sidebar (#8903).
///
/// Alex (2026-12-07): the inspector opens on half the room, and the person can drag it
/// until the session or the inspector has a third. The rule is the same in the main
/// window, a project's window and a session's own window, because each measures the
/// same room: the session and the inspector together, not the window.
public enum InspectorSplit {
    /// The share of the room the inspector opens on.
    public static let openingShare = 0.5
    /// The least share of the room the session or the inspector may have.
    public static let leastShare = 1.0 / 3.0
    /// The narrowest the session can be drawn, whatever its share: its prompt keeps its
    /// folder, labels and runtime in one row, about 307 points with the padding. Only in a
    /// room narrower than three of these does it hold the inspector below two-thirds.
    public static let leastSession: Double = 320
    /// The narrowest that a column at its least share can be. In a room narrower than
    /// three of these, the inspector does not open and its control says why.
    public static let leastColumn: Double = 200

    /// A project overlay can cover the chat's prompt. Give it the same sizing limits
    /// as the smallest split, even when the docked sidebar leaves less room (#10133).
    /// Ignore transient measurements too small for that overlay and its handle.
    public static func projectRoom(detailWidth: Double, overChat: Bool) -> Double {
        let minimum = leastColumn / leastShare
        guard overChat, detailWidth >= most(inRoomOf: minimum) + 8 else { return detailWidth }
        return max(detailWidth, minimum)
    }

    /// The inspector's width when it opens.
    public static func opening(inRoomOf total: Double) -> Double {
        clamp(total * openingShare, inRoomOf: total)
    }

    /// The narrowest the inspector may be.
    public static func least(inRoomOf total: Double) -> Double {
        max(0, total) * leastShare
    }

    /// The widest the inspector may be: what leaves the session its third, and never
    /// less than the session can be drawn in.
    public static func most(inRoomOf total: Double) -> Double {
        let room = max(0, total)
        return max(least(inRoomOf: room), min(room - least(inRoomOf: room), room - leastSession))
    }

    /// A width the person dragged to, or one kept from before, inside the limits.
    public static func clamp(_ width: Double, inRoomOf total: Double) -> Double {
        min(max(width, least(inRoomOf: total)), most(inRoomOf: total))
    }

    /// Whether there is room for the inspector at all.
    public static func fits(inRoomOf total: Double) -> Bool {
        total * leastShare >= leastColumn
    }
}
