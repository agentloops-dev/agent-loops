import Foundation

/// The bars of the Follow-on commits page (#10090, Mac #10448): the commits added to a merged PR
/// after it opened, worked out here as `CycleTimeChart` is for Cycle time and as the web's
/// `followOnChart` is. Each bar is the mean of the PRs that merged in it; the tiles give the
/// range's mean with P50, P85 and P95, and the split counts PRs by how many they had.
public struct FollowOnChart: Sendable, Hashable {
    public typealias Range = UsageChart.Range

    public struct Bar: Sendable, Hashable, Identifiable {
        /// The first stamp the bar covers: an hour, a day, or a week's first day.
        public let stamp: String
        public let start: Date
        /// The mean follow-on commits of the PRs that merged in it.
        public let value: Double
        /// The PRs that merged in it.
        public let count: Int
        public var id: String { stamp }
    }

    /// The PRs with this many follow-on commits; `commits` `splitTop` is "4 or more".
    public struct Split: Sendable, Hashable, Identifiable {
        public let commits: Int
        public let count: Int
        public var id: Int { commits }

        public var name: String {
            if commits == 0 { return "No follow-on commits" }
            if commits >= FollowOnChart.splitTop { return "\(FollowOnChart.splitTop) or more" }
            return commits == 1 ? "1 follow-on commit" : "\(commits) follow-on commits"
        }
    }

    /// The split's last row takes this many commits or more.
    public static let splitTop = 4

    public let range: Range
    public let repo: String?
    public let bars: [Bar]
    public let split: [Split]
    public let mean: Double
    public let p50: Double
    public let p85: Double
    public let p95: Double
    /// The PRs that merged in the range.
    public let count: Int
    /// No PR merged in the range.
    public let isEmpty: Bool

    public init(_ history: FollowOnHistory, range: Range, repo: String? = nil,
                calendar: Calendar = .current, monthDays: Int = 30) {
        self.range = range
        self.repo = repo
        let now = UsageChart.date(history.now, calendar: calendar) ?? Date()
        let slots = UsageChart.slots(range, today: calendar.startOfDay(for: now), calendar: calendar)
        let visibleSlots = range == .month ? Array(slots.suffix(max(0, monthDays))) : slots
        let tier = range == .day ? history.hours : history.days

        var bars: [Bar] = []
        var all: [Int] = []
        for slot in visibleSlots {
            var commits: [Int] = []
            for key in slot.keys {
                guard let bucket = tier[key] else { continue }
                commits.append(contentsOf: bucket.samples.filter { repo == nil || $0.repo == repo }.map(\.commits))
            }
            all.append(contentsOf: commits)
            bars.append(Bar(stamp: slot.stamp, start: slot.start, value: Self.mean(commits), count: commits.count))
        }
        self.bars = bars
        count = all.count
        isEmpty = all.isEmpty
        mean = Self.mean(all)
        let sorted = all.map(Double.init).sorted()
        p50 = CycleTimeChart.percentile(0.5, sorted: sorted) ?? 0
        p85 = CycleTimeChart.percentile(0.85, sorted: sorted) ?? 0
        p95 = CycleTimeChart.percentile(0.95, sorted: sorted) ?? 0
        split = (0...Self.splitTop).map { commits in
            Split(commits: commits,
                  count: all.count { commits == Self.splitTop ? $0 >= commits : $0 == commits })
        }
    }


    /// The figure above the bars: the whole range's mean.
    public static let headline = "Follow-on commits per PR"

    /// The range's mean for the eye, or "—" with nothing merged.
    public var meanWords: String { isEmpty ? "—" : Self.words(mean) }

    /// "P50 0 · P85 2 · P95 4", or nil with nothing merged.
    public var percentilesWords: String? {
        isEmpty ? nil : "P50 \(Self.words(p50)) · P85 \(Self.words(p85)) · P95 \(Self.words(p95))"
    }

    /// A count of commits to two places at most: "0.92", "2".
    public static func words(_ value: Double) -> String {
        (value.isFinite ? value : 0).formatted(.number.precision(.fractionLength(0...2)))
    }

    /// A split row's share of the range: "55% (328 PRs)".
    public func shareWords(_ split: Split) -> String {
        let percent = isEmpty ? 0 : Int((Double(split.count) / Double(count) * 100).rounded())
        return "\(percent)% (\(ProjectReports.prs(split.count)))"
    }

    private static func mean(_ values: [Int]) -> Double {
        values.isEmpty ? 0 : Double(values.reduce(0, +)) / Double(values.count)
    }

    public static func repositories(in history: FollowOnHistory) -> [String] {
        let keys = Set(history.hours.values.flatMap { $0.samples.map(\.repo) })
            .union(history.days.values.flatMap { $0.samples.map(\.repo) })
        return keys.sorted { VelocityChart.repoName($0) < VelocityChart.repoName($1) }
    }
}
