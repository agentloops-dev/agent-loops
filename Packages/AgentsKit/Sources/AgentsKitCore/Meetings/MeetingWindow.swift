import Foundation

/// The part of a long transcript a Mac window holds (#8536): at most `kept` of the last lines
/// while the person follows the meeting, and at most `held` while they read earlier pages.
/// Reading earlier past `held` drops the newest lines, so the window comes loose from the end
/// (`isAtEnd` false) and new words wait until the person reads later pages back to the end.
public struct MeetingWindow: Hashable, Sendable {
    /// The most lines held while the window follows the end of the meeting.
    public static let kept = 400
    /// The most lines held while the person reads earlier pages.
    public static let held = 1_000
    /// The lines one Show Earlier or Show Later reads.
    public static let page = 200

    /// The lines held, oldest first, each `seq` once.
    public private(set) var segments: [DaemonAPI.MeetingSegment] = []
    /// The person read an earlier page, and has not come back to the end since.
    public private(set) var isBrowsing = false
    /// The newest line held is the newest line read: new words go on the end.
    public private(set) var isAtEnd = true

    public init(_ segments: [DaemonAPI.MeetingSegment] = []) {
        self.segments = segments
    }

    public var first: Int64? { segments.first?.seq }
    public var last: Int64? { segments.last?.seq }

    /// The lines before the first one held.
    public func earlier(lastSeq: Int64) -> Int64 {
        max(0, (first ?? lastSeq + 1) - 1)
    }

    /// The lines after the last one held, while the window is loose from the end.
    public func later(lastSeq: Int64) -> Int64 {
        guard !isAtEnd, let last else { return 0 }
        return max(0, lastSeq - last)
    }

    /// The read for the page before the first line held: its cursor and limit, or nil at line 1.
    public var earlierRead: (after: Int64, limit: Int)? {
        guard let first, first > 1 else { return nil }
        let after = max(0, first - 1 - Int64(Self.page))
        return (after, Int(first - 1 - after))
    }

    /// New or corrected lines from a read after a cursor. A window loose from the end takes
    /// only corrections of lines it holds.
    public mutating func mergeRead(_ new: [DaemonAPI.MeetingSegment]) {
        if isAtEnd {
            put(new)
            trim(keepingNewest: !isBrowsing)
        } else if let first, let last {
            put(new.filter { $0.seq >= first && $0.seq <= last })
        }
    }

    /// A page before the first line held: the window may come loose from the end.
    public mutating func mergeEarlier(_ new: [DaemonAPI.MeetingSegment]) {
        guard !new.isEmpty else { return }
        isBrowsing = true
        put(new)
        trim(keepingNewest: false)
    }

    /// A page after the last line held, on a window loose from the end. `more` false: the
    /// window holds the end again, and follows it.
    public mutating func mergeLater(_ new: [DaemonAPI.MeetingSegment], more: Bool) {
        put(new)
        if !more {
            isAtEnd = true
            isBrowsing = false
        }
        trim(keepingNewest: true)
    }

    private mutating func put(_ new: [DaemonAPI.MeetingSegment]) {
        guard !new.isEmpty else { return }
        var bySeq = Dictionary(segments.map { ($0.seq, $0) }, uniquingKeysWith: { _, later in later })
        for segment in new { bySeq[segment.seq] = segment }
        segments = bySeq.values.sorted { $0.seq < $1.seq }
    }

    private mutating func trim(keepingNewest: Bool) {
        let most = isBrowsing ? Self.held : Self.kept
        guard segments.count > most else { return }
        if keepingNewest {
            segments.removeFirst(segments.count - most)
        } else {
            segments.removeLast(segments.count - most)
            isAtEnd = false
        }
    }
}
