import Foundation
import Testing
@testable import AgentsKitCore

/// Reports ▸ Cost of a project's window (#8772): one project, from each machine's usage/project.
@Suite("Project cost")
struct ProjectCostTests {
    /// 2026-12-10 15:30 UTC.
    private let now = ISO8601DateFormatter().date(from: "2026-12-10T15:30:00Z") ?? Date()

    private var today: String { ProjectCost.stamps(.week, now: now).last ?? "" }

    private func usage(_ periods: [DaemonAPI.ProjectUsagePeriod], folders: [String], byFolder: [(String, Decimal)],
                       byFeature: [(String, Decimal)] = [], todayCost: Decimal = 0) -> DaemonAPI.ProjectUsage {
        DaemonAPI.ProjectUsage(range: .week, periods: periods,
                               byFolder: byFolder.map { .init(key: $0.0, cost: ["USD": $0.1]) },
                               byRuntime: [.init(key: "claude", cost: ["USD": byFolder.reduce(0) { $0 + $1.1 }])],
                               byFeature: byFeature.map { .init(key: $0.0, cost: ["USD": $0.1]) },
                               today: .init(at: "", cost: ["USD": todayCost], inputTokens: 10),
                               allTime: ["USD": byFolder.reduce(0) { $0 + $1.1 } + 100], since: "2026-08-12",
                               folders: folders, runtimes: ["claude"])
    }

    private var cost: ProjectCost {
        let mac = usage([.init(at: today, cost: ["USD": 12], inputTokens: 2000, outputTokens: 500, thoughtTokens: 100,
                               cachedReadTokens: 9000, cachedWriteTokens: 400, turns: 3, unpricedTurns: 1, workingSeconds: 7200)],
                        folders: ["web"], byFolder: [("web", 12)], byFeature: [(":overhead", 2), ("design", 10)], todayCost: 12)
        let build = usage([.init(at: today, cost: ["USD": 8], inputTokens: 1000, turns: 1, workingSeconds: 3600)],
                          folders: ["api"], byFolder: [("api", 8)], todayCost: 8)
        return ProjectCost(range: .week, machines: [("This Mac", mac), ("build-01", build)], now: now)
    }

    @Test func eachRequestNamesTheProjectAndStandaloneFoldersStayOnTheirMachine() throws {
        let other = MachineRef(rawValue: "build-01")
        let named = try #require(ProjectCost.request(project: .project("harbor"), on: other, range: .month))
        let encoded = try JSONValue.encoding(named)
        #expect(encoded["project"]?.stringValue == "harbor")
        #expect(named.folders == nil)
        #expect(named.range == .month)

        let folder = FolderKey(host: .mac, folder: URL(filePath: "/work/harbor"))
        let standalone = try #require(ProjectCost.request(project: .folder(folder), on: .mac, range: .week))
        #expect(standalone.project == "folder:\(folder.stored)")
        #expect(standalone.folders == ["harbor"])
        #expect(ProjectCost.request(project: .folder(folder), on: other, range: .month) == nil)
    }

    @Test func theRangeHasEveryDayAndAddsUpTheMachines() {
        let cost = cost
        #expect(cost.periods.count == 7)
        #expect(cost.periods.last?.at == "2026-12-10")
        #expect(cost.periods.last?.cost["USD"] == 20)
        #expect(cost.periods.first?.cost.isEmpty == true)
        #expect(cost.spent == 20)
        #expect(cost.tokens == 4000)
        #expect(cost.cacheReads == 9000)
        #expect(cost.today.cost["USD"] == 20)
        #expect(cost.allTime["USD"] == 220)
        #expect(cost.since == "2026-08-12")
        #expect(cost.currency == "USD")
        #expect(!cost.isEmpty)
    }

    @Test("The rail's Cost line says the project's today, as the Today tiles do (#9496)")
    func railWordsSayTheProjectsToday() {
        #expect(cost.railWords == "\(Decimal(20).money(in: "USD")) today. 20 tokens today")
    }

    @Test func eachFolderNamesItsMachine() {
        let cost = cost
        #expect(cost.folders.map(\.title) == ["api · build-01", "web · This Mac"])
        let shares = cost.shares(by: .folder)
        #expect(shares.map(\.name) == ["web · This Mac", "api · build-01"])
        #expect(shares.first?.part == 0.6)
        #expect(shares.first?.accessibilityLabel(in: "USD") == "web · This Mac, $\(shares[0].amount), 60%")
        #expect(cost.shares(by: .feature).map(\.name) == ["design", "Overhead"])
        #expect(cost.shares(by: .runtime).first?.amount == 20)
    }

    @Test func theTilesSayTheProjectAndPointToStatusForTheLimit() {
        let words = ProjectCost.allProjectsWords(today: ["USD": 34], daily: Cost(amount: 40, currency: "USD"))
        #expect(words == "all projects: $34 of the $40 daily limit, on Status")
        #expect(ProjectCost.allProjectsWords(today: [:], daily: nil) == nil)
        // Under the limit's card in the main window (#10016), they point nowhere.
        #expect(ProjectCost.allProjectsWords(today: ["USD": 34], daily: Cost(amount: 40, currency: "USD"), onStatus: false)
            == "all projects: $34 of the $40 daily limit")
        let tiles = cost.spendTiles(project: "shop", allProjects: words)
        #expect(tiles.map(\.key) == ["Last 7 days", "Daily average", "Today in shop", "All time"])
        #expect(tiles.map(\.value) == ["$20", "$3", "$20", "$220"])
        #expect(tiles.map(\.detail).contains(words))
        let tokens = cost.tokenTiles(project: "shop", allProjects: nil)
        #expect(tokens.map(\.key) == ["Last 7 days", "Daily average", "Cache reads", "Today in shop"])
        #expect(tokens.map(\.detail).contains("not drawn · 69 % of all tokens read"))
        #expect(cost.timeTiles(project: "shop").first?.value == "3 h")
        #expect(cost.unpricedWords == "At least this much: 1 turn ran on a runtime that reported no price.")
    }

    @Test func theChartsRuleIsTheTilesAverage() throws {
        // The tile and the rule say one figure (#9500), with all bars or the last 14.
        let spend = cost.spendTiles(project: "shop", allProjects: nil)
        try #require(spend.count > 1)
        let tile = spend[1].value
        #expect(cost.spendSeries(narrow: false).ruleWords(cost.moneyWords) == "Average \(tile)")
        #expect(cost.spendSeries(narrow: true).ruleWords(cost.moneyWords) == "Average \(tile)")
        let time = cost.timeTiles(project: "shop")
        try #require(time.count > 1)
        let hours = time[1].value
        #expect(cost.timeSeries(narrow: false).ruleWords { ProjectCost.hoursWords($0 * 3600) } == "Average \(hours)")
    }

    @Test func aNarrowWindowShowsTheLast14Days() {
        let month = ProjectCost(range: .month, machines: [], now: now)
        #expect(month.periods.count == 30)
        #expect(month.shown(narrow: true).count == 14)
        #expect(month.spendSeries(narrow: true).bars.count == 14)
        #expect(month.spendSeries(narrow: false).bars.count == 30)
        #expect(month.isEmpty)
        let day = ProjectCost(range: .day, machines: [], now: now)
        #expect(day.periods.count == 24)
        #expect(day.periods.last?.at.hasSuffix("T15") == true)
        #expect(day.shown(narrow: true).count == 24)
    }

    @Test func theTokensChartStacksInputOutputAndCacheWrites() throws {
        let series = cost.tokenSeries(narrow: false)
        #expect(series.parts == ["Input", "Output", "Cache writes"])
        let last = try #require(series.bars.last)
        #expect(last.values == [3000, 600, 400])
        #expect(last.total == 4000)
        #expect(series.partsWords(last) == "Input 3K · Output 600 · Cache writes 400")
        #expect(series.summary().hasPrefix("Tokens a day, 7 bars"))
        #expect(series.summary().hasSuffix("in Input, Output and Cache writes. Highest \(last.id), 4K."))
        #expect(series.step(from: nil, by: 1) == series.bars.first?.id)
    }

    @Test func aStampReadsAsADayOrAnHour() {
        let december = Date(timeIntervalSince1970: 1_796_083_200) // 2026-12-01 UTC
        #expect(ProjectCost.label("2026-12-05", now: december) == "Dec 5")
        // A day in another year says its year, so All time's "since" does not read as this year's (#9497).
        #expect(ProjectCost.label("2025-11-11", now: december) == "Nov 11, 2025")
        let utc = TimeZone(identifier: "UTC") ?? .gmt
        #expect(ProjectCost.label("2026-12-05T15", timeZone: utc).contains("3"))
        #expect(ProjectCost.hoursWords(0) == "0 h")
        #expect(ProjectCost.hoursWords(120) == "2 min")
        #expect(ProjectCost.hoursWords(5400) == "1.5 h")
    }
}
