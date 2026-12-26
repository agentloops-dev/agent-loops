import Foundation

public extension DaemonAPI {
    /// The params of a read that takes only the project it asks about (#8952): `velocity/history`,
    /// `cycletime/history` and `multiplier/state` in a project's window (#8773). Nil asks for every
    /// project, as an older client does.
    struct ProjectScope: Codable, Sendable, Equatable {
        public let project: String?
        /// With no project, the folders (paths on the host) whose repos `velocity/history` and
        /// `cycletime/history` count (#9501): a window of folders in no project. Nil counts every repo.
        public let folders: [String]?

        public init(project: String?, folders: [String]? = nil) {
            self.project = project
            self.folders = folders
        }
    }
}

/// The words of Velocity and Cycle time in a project's window (#8773, the #8588 wireframes): the
/// bars as one `BarSeries`, the tiles, and the scope line. A picked bar (a click, the accent
/// outline) puts that bar's figures in the tiles.
public enum ProjectReports {
    /// The ranges the pages offer, the weeks first: a click picks a week.
    public static let defaultRange: UsageChart.Range = .threeMonths

    /// The bar's name on the axis and in the table: "9 AM", "Dec 7", "Nov 17" (a week's first day).
    public static func barName(_ start: Date, range: UsageChart.Range) -> String {
        switch range {
        case .day: start.formatted(.dateTime.hour())
        case .week, .month, .threeMonths: start.formatted(.dateTime.month(.abbreviated).day())
        }
    }

    /// What one bar is: "Week of Nov 17", "Mon, Dec 7", "9 AM".
    public static func barWhen(_ start: Date, range: UsageChart.Range) -> String {
        switch range {
        case .day: start.formatted(.dateTime.hour())
        case .week, .month: start.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day())
        case .threeMonths: "Week of " + start.formatted(.dateTime.month(.abbreviated).day())
        }
    }

    /// The range in words, for a tile's detail: "today", "7 days", "30 days", "13 weeks".
    public static func rangeWords(_ range: UsageChart.Range, bars: Int) -> String {
        switch range {
        case .day: "today"
        case .week, .month: bars == 1 ? "1 day" : "\(bars) days"
        case .threeMonths: bars == 1 ? "1 week" : "\(bars) weeks"
        }
    }

    /// The page's scope line: "shop · 2 repos · pull requests merged".
    public static func scope(project: String, repos: Int, what: String) -> String {
        [project, repos == 1 ? "1 repo" : "\(repos) repos", what].joined(separator: " · ")
    }

    /// A count a bar, to one place under 10: "9.8", "12", "0".
    public static func figure(_ value: Double) -> String {
        value >= 10 || value == value.rounded() ? Int(value.rounded()).formatted()
            : value.formatted(.number.precision(.fractionLength(1)))
    }

    /// "1 PR", "4 PRs".
    public static func prs(_ count: Int) -> String { count == 1 ? "1 PR" : "\(count.formatted()) PRs" }

    // MARK: Velocity

    /// Velocity's bars: PRs merged in each.
    public static func series(_ chart: VelocityChart) -> BarSeries {
        BarSeries(title: velocityTitle(chart.range), barName: barKind(chart.range), valueName: "PRs merged",
                  bars: chart.bars.map { BarSeries.Bar(barName($0.start, range: chart.range), value: $0.value,
                                                       valueText: $0.merged.formatted()) },
                  rule: chart.range == .day ? nil : .average, average: perBar(chart))
    }

    static func velocityTitle(_ range: UsageChart.Range) -> String {
        switch range {
        case .day: "Pull requests merged an hour"
        case .week, .month: "Pull requests merged a day"
        case .threeMonths: "Pull requests merged a week"
        }
    }

    static func barKind(_ range: UsageChart.Range) -> String {
        switch range {
        case .day: "Hour"
        case .week, .month: "Day"
        case .threeMonths: "Week"
        }
    }

    /// The bar a pick names, by its name in the series.
    public static func picked(_ chart: VelocityChart, _ name: String?) -> VelocityChart.Bar? {
        guard let name else { return nil }
        return chart.bars.first { barName($0.start, range: chart.range) == name }
    }

    /// The average a bar, as the tile says it and the rule draws it (#9500): 3M's bars are weeks.
    static func perBar(_ chart: VelocityChart) -> Double {
        chart.range == .threeMonths ? chart.average * 7 : chart.average
    }

    /// Velocity's tiles: the average a bar, the picked bar (else the last) with its PRs by repo,
    /// the reverts, and the repos.
    public static func velocityTiles(_ chart: VelocityChart, picked: VelocityChart.Bar?,
                                     byRepo: [(name: String, merged: Int)]) -> [StatTileWords] {
        let span = rangeWords(chart.range, bars: chart.bars.count)
        let perBar = perBar(chart)
        let unit = chart.range == .threeMonths ? "PRs a week" : chart.range == .day ? "PRs today" : "PRs a day"
        var tiles = [StatTileWords(key: unit, value: chart.range == .day ? chart.total.formatted() : figure(perBar),
                                   detail: span)]
        if let bar = picked ?? chart.bars.last {
            let repos = byRepo.filter { $0.merged > 0 }.map { "\($0.merged) \($0.name)" }.joined(separator: ", ")
            let detail = [picked == nil ? "latest" : "picked", repos.isEmpty ? nil : repos]
                .compactMap { $0 }.joined(separator: " · ")
            tiles.append(StatTileWords(key: barWhen(bar.start, range: chart.range), value: bar.merged.formatted(),
                                       detail: detail))
        }
        tiles.append(StatTileWords(key: "Reverts", value: chart.reverted.formatted(), detail: "in \(span)"))
        tiles.append(StatTileWords(key: "Repos", value: chart.shares.count.formatted(),
                                   detail: chart.shares.prefix(3).map(\.name).joined(separator: ", ")))
        return tiles
    }

    // MARK: Cycle time

    /// Cycle time's bars: the median in each.
    public static func series(_ chart: CycleTimeChart) -> BarSeries {
        BarSeries(title: cycleTitle(chart.range), barName: barKind(chart.range), valueName: "Median",
                  bars: chart.bars.map { BarSeries.Bar(barName($0.start, range: chart.range), value: $0.value,
                                                       valueText: CycleTimeChart.words($0.value)) },
                  rule: chart.isEmpty ? nil : .p85, p85: chart.p85)
    }

    static func cycleTitle(_ range: UsageChart.Range) -> String {
        switch range {
        case .day: "Median cycle time an hour"
        case .week, .month: "Median cycle time a day"
        case .threeMonths: "Median cycle time a week"
        }
    }

    public static func picked(_ chart: CycleTimeChart, _ name: String?) -> CycleTimeChart.Bar? {
        guard let name else { return nil }
        return chart.bars.first { barName($0.start, range: chart.range) == name }
    }

    /// Cycle time's tiles: the median (of the picked bar, else of the range), the P85, the
    /// coding and PR time, and the PRs with no start.
    public static func cycleTiles(_ chart: CycleTimeChart, picked: CycleTimeChart.Bar?) -> [StatTileWords] {
        let span = rangeWords(chart.range, bars: chart.bars.count)
        var tiles: [StatTileWords] = []
        if let picked {
            tiles.append(StatTileWords(key: barWhen(picked.start, range: chart.range),
                                       value: CycleTimeChart.words(picked.value),
                                       detail: "picked · median of \(prs(picked.count))"))
        } else {
            tiles.append(StatTileWords(key: "Median", value: chart.medianWords,
                                       detail: "\(prs(chart.count)) · \(span)"))
        }
        tiles.append(StatTileWords(key: "P85", value: chart.p85Words,
                                   detail: chart.isEmpty ? "nothing landed" : "85 of 100 land in this or less"))
        tiles.append(StatTileWords(key: "Coding", value: chart.coding.map(CycleTimeChart.words) ?? "—",
                                   detail: chart.pr.map { "then \(CycleTimeChart.words($0)) in review" } ?? "start to pull request"))
        tiles.append(StatTileWords(key: "No start", value: chart.noStart.formatted(),
                                   detail: "PRs with no first commit: not drawn"))
        return tiles
    }

    // MARK: Follow-on commits

    /// Follow-on commits' bars: the mean in each, with the range's mean as the rule.
    public static func series(_ chart: FollowOnChart) -> BarSeries {
        BarSeries(title: followOnTitle(chart.range), barName: barKind(chart.range), valueName: "Mean",
                  bars: chart.bars.map { BarSeries.Bar(barName($0.start, range: chart.range), value: $0.value,
                                                       valueText: FollowOnChart.words($0.value)) },
                  rule: chart.isEmpty ? nil : .average, average: chart.mean)
    }

    static func followOnTitle(_ range: UsageChart.Range) -> String {
        switch range {
        case .day: "Follow-on commits per PR an hour"
        case .week, .month: "Follow-on commits per PR a day"
        case .threeMonths: "Follow-on commits per PR a week"
        }
    }

    public static func picked(_ chart: FollowOnChart, _ name: String?) -> FollowOnChart.Bar? {
        guard let name else { return nil }
        return chart.bars.first { barName($0.start, range: chart.range) == name }
    }

    /// Follow-on commits' tiles: the mean (of the picked bar, else of the range), then P50, P85
    /// and P95 of the range.
    public static func followOnTiles(_ chart: FollowOnChart, picked: FollowOnChart.Bar?) -> [StatTileWords] {
        let span = rangeWords(chart.range, bars: chart.bars.count)
        var tiles: [StatTileWords] = []
        if let picked {
            tiles.append(StatTileWords(key: barWhen(picked.start, range: chart.range),
                                       value: FollowOnChart.words(picked.value),
                                       detail: "picked · mean of \(prs(picked.count))"))
        } else {
            tiles.append(StatTileWords(key: "Per PR", value: chart.meanWords,
                                       detail: "mean of \(prs(chart.count)) · \(span)"))
        }
        let percentiles: [(String, Double, String)] = [
            ("P50", chart.p50, "half of PRs had this or fewer"),
            ("P85", chart.p85, "85 of 100 had this or fewer"),
            ("P95", chart.p95, "95 of 100 had this or fewer"),
        ]
        for (key, value, detail) in percentiles {
            tiles.append(StatTileWords(key: key, value: chart.isEmpty ? "—" : FollowOnChart.words(value),
                                       detail: chart.isEmpty ? "nothing merged" : detail))
        }
        return tiles
    }

    // MARK: Achievements

    /// The project's figures over the achievements: the last 7 days in the project.
    public static func achievementTiles(_ multiplier: DaemonAPI.Multiplier?) -> [StatTileWords] {
        guard let multiplier else { return [] }
        return [
            StatTileWords(key: "Multiplier", value: multiplier.multiplier.map { "\($0.formatted(.number.precision(.fractionLength(1))))×" } ?? "—",
                          detail: "last 7 days"),
            StatTileWords(key: "PRs merged", value: multiplier.prsMerged.formatted(), detail: "last 7 days"),
            StatTileWords(key: "Engineer-hours", value: multiplier.engineerHours.map { Int($0.rounded()).formatted() } ?? "—",
                          detail: "last 7 days"),
            StatTileWords(key: "Agents now", value: multiplier.agentsWorking.formatted(),
                          detail: "working in this project"),
        ]
    }

    /// The Reports rail's Velocity line in a project's window (#9496), from the project's
    /// Multiplier as Achievements reads it: "66 PRs in the last 7 days".
    public static func railVelocityWords(_ multiplier: DaemonAPI.Multiplier?) -> String? {
        guard let multiplier else { return nil }
        return "\(prs(multiplier.prsMerged)) in the last 7 days"
    }

    /// "5 of 7 earned".
    public static func earnedWords(_ achievements: Achievements?) -> String {
        let earned = Achievement.allCases.filter { achievements?.has($0) ?? false }.count
        return "\(earned) of \(Achievement.allCases.count) earned"
    }
}
