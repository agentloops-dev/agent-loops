import Foundation
import Testing
@testable import AgentsKitCore

/// Velocity, Cycle time and Achievements in a project's window (#8773): the bars, the tiles and
/// the scope line, and the tiles of a picked bar.
@Suite("Project reports")
struct ProjectReportsTests {
    private let pacific: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "America/Los_Angeles")!
        return calendar
    }()

    private let web = "github:repo:#shop/web"
    private let api = "github:repo:#shop/api"

    /// Monday 9 November 2026: 4 web and 6 api PRs this week, one a revert; 2 web PRs on 1 October.
    private var history: VelocityHistory {
        VelocityHistory(
            hours: [:],
            days: ["2026-11-09": [web: VelocityBucket(merged: 4), api: VelocityBucket(merged: 6, reverted: 1)],
                   "2026-10-01": [web: VelocityBucket(merged: 2)]],
            now: "2026-11-09T20", timeZone: "America/Los_Angeles")
    }

    @Test("The phone’s 14 days limit the bars and figures to the same days")
    func phoneWindow() {
        let today = "2026-11-09"
        let firstDay = "2026-10-27"
        let dayBefore = "2026-10-26"
        let velocity = VelocityHistory(days: [
            today: [web: VelocityBucket(merged: 2), api: VelocityBucket(merged: 5)],
            firstDay: [web: VelocityBucket(merged: 1, reverted: 1)],
            dayBefore: [web: VelocityBucket(merged: 9, reverted: 2)]
        ], now: history.now, timeZone: history.timeZone)
        let chart = VelocityChart(velocity, range: .month, repo: web, calendar: pacific, monthDays: 14)
        #expect(chart.bars.count == 14)
        #expect(chart.bars.first?.stamp == firstDay)
        #expect(chart.total == 3)
        #expect(chart.reverted == 1)
        #expect(VelocityChart(velocity, range: .month, repo: web, calendar: pacific).total == 12)

        let cycle = CycleTimeHistory(days: [
            today: CycleTimeBucket(samples: [CycleTimeSample(cycle: 3600, repo: web),
                                               CycleTimeSample(cycle: 9000, repo: api)]),
            firstDay: CycleTimeBucket(noStart: 1),
            dayBefore: CycleTimeBucket(samples: [CycleTimeSample(cycle: 7200, repo: web)], noStart: 2)
        ], now: history.now, timeZone: history.timeZone)
        let cycleChart = CycleTimeChart(cycle, range: .month, repo: web, calendar: pacific, monthDays: 14)
        #expect(cycleChart.bars.count == 14)
        #expect(cycleChart.count == 1)
        #expect(cycleChart.median == 3600)
        #expect(cycleChart.noStart == 1)
    }

    @Test("Velocity's 3M bars are weeks, named by their first day, with the average rule")
    func velocitySeries() {
        let chart = VelocityChart(history, range: .threeMonths, calendar: pacific)
        let series = ProjectReports.series(chart)
        #expect(series.title == "Pull requests merged a week")
        #expect(series.barName == "Week")
        #expect(series.rule == .average)
        #expect(series.bars.count == chart.bars.count)
        #expect(Set(series.bars.map(\.id)).count == series.bars.count)
        #expect(series.bars.last?.value == 10)
    }

    @Test("A picked week's tile says its PRs by repo; with none picked, the last week is the latest")
    func velocityTiles() throws {
        let chart = VelocityChart(history, range: .threeMonths, calendar: pacific)
        let last = try #require(chart.bars.last)
        let name = ProjectReports.barName(last.start, range: .threeMonths)
        let picked = try #require(ProjectReports.picked(chart, name))
        let tiles = ProjectReports.velocityTiles(chart, picked: picked,
                                                 byRepo: [(name: "shop/web", merged: 4), (name: "shop/api", merged: 6)])
        try #require(tiles.map(\.key) == ["PRs a week", ProjectReports.barWhen(last.start, range: .threeMonths), "Reverts", "Repos"])
        #expect(tiles[1].key.hasPrefix("Week of "))
        #expect(tiles[1].value == "10")
        #expect(tiles[1].detail == "picked · 4 shop/web, 6 shop/api")
        #expect(tiles[2].value == "1")
        #expect(tiles[3].value == "2")
        let latest = ProjectReports.velocityTiles(chart, picked: nil, byRepo: [])
        try #require(latest.count == 4)
        #expect(latest[1].detail == "latest")
        #expect(ProjectReports.picked(chart, nil) == nil)
        #expect(ProjectReports.picked(chart, "not a bar") == nil)
    }

    @Test("Velocity's rule says the tile's average, not the mean of every bar (#9500)")
    func velocityRuleIsTheTile() throws {
        for range in [UsageChart.Range.week, .month, .threeMonths] {
            let chart = VelocityChart(history, range: range, calendar: pacific)
            let tile = try #require(ProjectReports.velocityTiles(chart, picked: nil, byRepo: []).first)
            #expect(ProjectReports.series(chart).ruleWords(ProjectReports.figure) == "Average \(tile.value)")
        }
    }

    @Test("A count a bar keeps one place under 10")
    func figure() {
        #expect(ProjectReports.figure(9.84) == "9.8")
        #expect(ProjectReports.figure(12.4) == "12")
        #expect(ProjectReports.figure(3) == "3")
    }

    @Test("The scope line names the project, its repos and what is counted")
    func scope() {
        #expect(ProjectReports.scope(project: "shop", repos: 2, what: "pull requests merged") == "shop · 2 repos · pull requests merged")
        #expect(ProjectReports.scope(project: "shop", repos: 1, what: "first commit to merge") == "shop · 1 repo · first commit to merge")
    }

    @Test("Cycle time's tiles: the median, or the picked bar's, then P85, coding and no start")
    func cycleTiles() throws {
        let hour = 3600.0
        let history = CycleTimeHistory(
            hours: [:],
            days: ["2026-11-09": CycleTimeBucket(samples: [CycleTimeSample(cycle: 4 * hour, level: "story", repo: web),
                                                         CycleTimeSample(cycle: 8 * hour, level: "story", repo: api)],
                                                 noStart: 2)],
            now: "2026-11-09T20", timeZone: "America/Los_Angeles")
        let chart = CycleTimeChart(history, range: .threeMonths, breakdown: .level, calendar: pacific)
        let series = ProjectReports.series(chart)
        #expect(series.rule == .p85)
        // The rule is the P85 of every PR in the range, not of the bars' medians (#10650).
        #expect(series.ruleValue == chart.p85)
        #expect(ProjectReports.series(CycleTimeChart(history, range: .day, calendar: pacific)).rule == nil)
        #expect(series.valueName == "Median")
        let tiles = ProjectReports.cycleTiles(chart, picked: nil)
        try #require(tiles.map(\.key) == ["Median", "P85", "Coding", "No start"])
        #expect(tiles[0].detail?.hasPrefix("2 PRs · ") == true)
        #expect(tiles[3].value == "2")
        let bar = try #require(chart.bars.last { $0.count > 0 })
        let picked = ProjectReports.cycleTiles(chart, picked: bar)
        try #require(picked.count == 4)
        #expect(picked[0].key.hasPrefix("Week of "))
        #expect(picked[0].detail == "picked · median of 2 PRs")
    }

    @Test("With nothing landed, Median and P85 say — and not 0s (#9497)")
    func cycleTilesEmpty() throws {
        let history = CycleTimeHistory(hours: [:], days: [:], now: "2026-11-09T20", timeZone: "America/Los_Angeles")
        let chart = CycleTimeChart(history, range: .month, breakdown: .level, calendar: pacific)
        let tiles = ProjectReports.cycleTiles(chart, picked: nil)
        try #require(tiles.map(\.key) == ["Median", "P85", "Coding", "No start"])
        #expect(tiles[0].value == "—")
        #expect(tiles[1].value == "—")
        #expect(tiles[1].detail == "nothing landed")
        #expect(chart.medianWords == "—")
    }

    @Test("Achievements count the earned ones; the project's tiles say the last 7 days")
    func achievements() {
        var achievements = Achievements()
        achievements.earn(.firstAgent, at: Date(timeIntervalSince1970: 0))
        #expect(ProjectReports.earnedWords(achievements) == "1 of \(Achievement.allCases.count) earned")
        #expect(ProjectReports.earnedWords(nil) == "0 of \(Achievement.allCases.count) earned")
        #expect(ProjectReports.achievementTiles(nil).isEmpty)
        let baseline = DaemonAPI.MultiplierBaseline(prsPerWeek: 2, hoursPerWeek: 40, source: "DX 2025")
        #expect(ProjectReports.railVelocityWords(DaemonAPI.Multiplier(prsMerged: 66, since: Date(), baseline: baseline)) == "66 PRs in the last 7 days")
        #expect(ProjectReports.railVelocityWords(DaemonAPI.Multiplier(prsMerged: 1, since: Date(), baseline: baseline)) == "1 PR in the last 7 days")
        #expect(ProjectReports.railVelocityWords(nil) == nil)
    }

    @Test("The project scope sends the project, and nothing for every project")
    func projectScope() throws {
        let some = try JSONEncoder().encode(DaemonAPI.ProjectScope(project: "p-shop"))
        #expect(String(decoding: some, as: UTF8.self) == #"{"project":"p-shop"}"#)
        let none = try JSONEncoder().encode(DaemonAPI.ProjectScope(project: nil))
        #expect(String(decoding: none, as: UTF8.self) == "{}")
    }
}
