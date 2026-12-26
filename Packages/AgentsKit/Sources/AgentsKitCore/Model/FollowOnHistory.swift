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

    public mutating func add(_ other: FollowOnBucket) {
        samples.append(contentsOf: other.samples)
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

extension FollowOnHistory {
    /// This host's history moved into the viewer's calendar (#1267), as Cycle time's is and as the
    /// web's `followOnHere` does (#10650).
    public static func merged(_ histories: [FollowOnHistory], calendar: Calendar = .current) -> FollowOnHistory {
        let tiers = HistoryMerge.merged(
            histories.enumerated().map { index, history in
                let host = String(index)
                return HistoryMerge.Tiers(
                    hours: history.hours.mapValues { [host: $0] },
                    days: history.days.mapValues { [host: $0] },
                    now: history.now, timeZone: history.timeZone)
            },
            calendar: calendar, empty: FollowOnBucket(), add: { $0.add($1) })
        func flatten(_ tiers: [String: [String: FollowOnBucket]]) -> [String: FollowOnBucket] {
            tiers.mapValues { buckets in
                buckets.values.reduce(into: FollowOnBucket()) { result, bucket in result.add(bucket) }
            }
        }
        return FollowOnHistory(hours: flatten(tiers.hours), days: flatten(tiers.days),
                               now: tiers.now, timeZone: tiers.timeZone)
    }
}
