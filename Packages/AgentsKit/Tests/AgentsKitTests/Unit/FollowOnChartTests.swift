import Foundation
import Testing
@testable import AgentsKitCore

@Suite("Follow-on commits chart")
struct FollowOnChartTests {
    private let pacific: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "America/Los_Angeles")!
        return calendar
    }()

    private let agents = "github:alexec/agents"
    private let site = "github:alexec/agents-site"

    private var history: FollowOnHistory {
        let today = FollowOnBucket(samples: [
            FollowOnSample(commits: 0, repo: agents),
            FollowOnSample(commits: 3, repo: agents),
            FollowOnSample(commits: 6, repo: site),
        ])
        return FollowOnHistory(
            hours: ["2026-11-09T14": today],
            days: ["2026-11-09": today,
                   "2026-11-08": FollowOnBucket(samples: [FollowOnSample(commits: 1, repo: agents)])],
            now: "2026-11-09T20", timeZone: "America/Los_Angeles")
    }

    @Test("W: a mean a day, the range's mean and percentiles, and the split with 4 or more")
    func week() throws {
        let chart = FollowOnChart(history, range: .week, calendar: pacific)
        #expect(chart.bars.count == 7)
        #expect(chart.bars.last?.value == 3)
        #expect(chart.bars.last?.count == 3)
        #expect(chart.bars.dropLast().last?.value == 1)
        #expect(chart.count == 4)
        #expect(chart.mean == 2.5)
        // 0, 1, 3 and 6, linear between ranks as the web's percentile is (#10650).
        #expect(chart.p50 == 2)
        #expect(abs(chart.p85 - 4.65) < 0.000_001)
        #expect(abs(chart.p95 - 5.55) < 0.000_001)
        #expect(chart.split.map(\.count) == [1, 1, 0, 1, 1])
        #expect(chart.split.map(\.name) == ["No follow-on commits", "1 follow-on commit", "2 follow-on commits",
                                            "3 follow-on commits", "4 or more"])
        let none = try #require(chart.split.first)
        #expect(chart.shareWords(none) == "25% (1 PR)")
        #expect(chart.meanWords == FollowOnChart.words(2.5))
    }

    @Test("A repo counts only its PRs")
    func repo() {
        let chart = FollowOnChart(history, range: .week, repo: site, calendar: pacific)
        #expect(chart.count == 1)
        #expect(chart.mean == 6)
        #expect(FollowOnChart.repositories(in: history) == [agents, site])
    }

    @Test("Nothing merged: no figure and no percentiles")
    func empty() {
        let chart = FollowOnChart(FollowOnHistory(now: "2026-11-09T20"), range: .week, calendar: pacific)
        #expect(chart.isEmpty)
        #expect(chart.meanWords == "—")
        #expect(chart.percentilesWords == nil)
        #expect(ProjectReports.followOnTiles(chart, picked: nil).map(\.value) == ["—", "—", "—", "—"])
    }

    @Test("A host in another zone moves into the viewer's days, as the web's followOnHere does (#10650)")
    func merged() {
        let bucket = FollowOnBucket(samples: [FollowOnSample(commits: 2, repo: agents)])
        let utc = FollowOnHistory(hours: ["2026-11-10T02": bucket], days: ["2026-11-10": bucket],
                                  now: "2026-11-10T04", timeZone: "UTC")
        let here = FollowOnHistory.merged([utc], calendar: pacific)
        #expect(here.days["2026-11-09"]?.samples.map(\.commits) == [2])
        #expect(here.days["2026-11-10"] == nil)
        #expect(here.hours["2026-11-09T18"]?.samples.count == 1)
    }
}
