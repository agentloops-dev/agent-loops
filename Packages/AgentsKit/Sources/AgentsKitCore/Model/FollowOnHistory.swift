import Foundation

/// The commits added to each merged PR after it opened, by the hour and the day (#10090):
/// `followon/history`, counted on each ask from the host's lineage store. The web page and the
/// Mac's Reports (#10448) draw it.
public struct FollowOnHistory: Codable, Sendable, Hashable {
    /// `yyyy-MM-ddTHH` in the host's own calendar.
    public var hours: [String: FollowOnBucket]
    /// `yyyy-MM-dd` in the host's own calendar.
    public var days: [String: FollowOnBucket]
    /// The host's hour when this was read.
    public var now: String
    /// The zone those stamps are in, an IANA identifier (#1267).
    public var timeZone: String?

    public init(hours: [String: FollowOnBucket] = [:], days: [String: FollowOnBucket] = [:],
                now: String = "", timeZone: String? = nil) {
        self.hours = hours
        self.days = days
        self.now = now
        self.timeZone = timeZone
    }
}

/// The PRs that merged in one hour or day: one sample each.
public struct FollowOnBucket: Codable, Sendable, Hashable {
    public var samples: [FollowOnSample]

    public init(samples: [FollowOnSample] = []) {
        self.samples = samples
    }
}

/// One merged PR: `commits` were added to it after it opened.
public struct FollowOnSample: Codable, Sendable, Hashable {
    public var commits: Int
    public var repo: String

    public init(commits: Int, repo: String = "") {
        self.commits = commits
        self.repo = repo
    }
}
