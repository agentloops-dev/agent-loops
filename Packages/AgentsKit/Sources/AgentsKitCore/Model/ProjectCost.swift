import Foundation

/// The Cost report of a project's window (#8772): what one project used, from each machine's
/// `usage/project`, added up by period. Alex (2026-12-09): a project window shows only its
/// project; nothing here is of another project. The daily limit for all projects is on Status.
///
/// Hours and days are UTC, as the machines keep them, so machines in other time zones add up
/// into the same bars. Money is per currency, never added across: the charts and tiles show the
/// project's main currency (the one it spent most in), and the words say when there is more.
public struct ProjectCost: Sendable, Equatable {
    public let range: DaemonAPI.ReportRange
    /// Every period of the range, oldest first, with nothing for one with no use.
    public let periods: [DaemonAPI.ProjectUsagePeriod]
    public let today: DaemonAPI.ProjectUsagePeriod
    public let allTime: [String: Decimal]
    /// The oldest UTC day with any use, on any machine.
    public let since: String?
    /// The currency the charts and tiles show.
    public let currency: String

    /// Named projects use the host's project membership, including archived folders. A
    /// standalone folder has no membership record and is read only on its own machine.
    public static func request(project: ProjectWindowKey, on host: MachineRef,
                               range: DaemonAPI.ReportRange) -> DaemonAPI.ProjectUsageRequest? {
        switch project {
        case .project(let id):
            return .init(project: id, range: range)
        case .folder(let key) where key.host == host:
            return .init(project: "folder:\(key.stored)", folders: [key.folder.lastPathComponent], range: range)
        case .folder:
            return nil
        }
    }

    /// Each machine's answer, with the machine's name ("This Mac", "build-01").
    public init(range: DaemonAPI.ReportRange, machines: [(name: String, usage: DaemonAPI.ProjectUsage)],
                now: Date = Date()) {
        self.range = range
        var periods: [String: DaemonAPI.ProjectUsagePeriod] = [:]
        var today = DaemonAPI.ProjectUsagePeriod(at: "")
        var allTime: [String: Decimal] = [:]
        var since: String?
        for (_, usage) in machines {
            for period in usage.periods { periods[period.at, default: .init(at: period.at)].add(period) }
            today.add(usage.today)
            for (currency, amount) in usage.allTime { allTime[currency, default: 0] += amount }
            if let day = usage.since, since.map({ day < $0 }) ?? true { since = day }
        }
        self.periods = Self.stamps(range, now: now).map { periods[$0] ?? .init(at: $0) }
        self.today = today
        self.allTime = allTime
        self.since = since
        currency = allTime.max { $0.value != $1.value ? $0.value < $1.value : $0.key > $1.key }?.key ?? "USD"
    }

    // MARK: Periods

    private static let utc: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC") ?? .gmt
        return calendar
    }()

    /// The range's UTC stamps, oldest first: the last 24 hours for D, else the last 7, 30 or 90 days.
    public static func stamps(_ range: DaemonAPI.ReportRange, now: Date) -> [String] {
        let utc = utc
        switch range {
        case .day:
            return (0..<24).reversed().compactMap { back in
                utc.date(byAdding: .hour, value: -back, to: now).map { stamp($0, hour: true) }
            }
        case .week, .month, .threeMonths:
            let days = range == .week ? 7 : range == .month ? 30 : 90
            return (0..<days).reversed().compactMap { back in
                utc.date(byAdding: .day, value: -back, to: now).map { stamp($0, hour: false) }
            }
        }
    }

    private static func stamp(_ date: Date, hour: Bool) -> String {
        let parts = utc.dateComponents([.year, .month, .day, .hour], from: date)
        let day = String(format: "%04d-%02d-%02d", parts.year ?? 0, parts.month ?? 0, parts.day ?? 0)
        return hour ? day + String(format: "T%02d", parts.hour ?? 0) : day
    }

    /// A stamp for the eye: a UTC day as "Dec 5" ("Nov 11, 2025" when not in `now`'s year, #9497),
    /// a UTC hour in this Mac's time as "3 PM".
    public static func label(_ stamp: String, timeZone: TimeZone = .current, now: Date = Date()) -> String {
        let numbers = stamp.split(whereSeparator: { $0 == "-" || $0 == "T" }).compactMap { Int($0) }
        guard numbers.count >= 3 else { return stamp }
        var parts = DateComponents(year: numbers[0], month: numbers[1], day: numbers[2])
        if numbers.count > 3 { parts.hour = numbers[3] }
        guard let date = utc.date(from: parts) else { return stamp }
        var style = Date.FormatStyle(timeZone: numbers.count > 3 ? timeZone : .gmt)
        if numbers.count > 3 { return date.formatted(style.hour()) }
        style = style.month(.abbreviated).day()
        return date.formatted(utc.component(.year, from: now) == numbers[0] ? style : style.year())
    }

    /// The periods the charts draw: all of them, or the last 14 in a narrow window (#8588).
    public func shown(narrow: Bool) -> [DaemonAPI.ProjectUsagePeriod] {
        narrow && range != .day ? Array(periods.suffix(14)) : periods
    }

    private var unit: String { range == .day ? "hour" : "day" }

    // MARK: Totals

    private func money(_ period: DaemonAPI.ProjectUsagePeriod) -> Decimal { period.cost[currency] ?? 0 }

    /// What the range spent in the main currency.
    public var spent: Decimal { periods.reduce(0) { $0 + money($1) } }

    /// Input, output and cache writes in the range: cache reads are apart, as most of every total.
    public var tokens: Int { periods.reduce(0) { $0 + Self.drawnTokens($1) } }

    public var cacheReads: Int { periods.reduce(0) { $0 + $1.cachedReadTokens } }

    public var workingSeconds: Double { periods.reduce(0) { $0 + $1.workingSeconds } }

    /// The range's seconds of one kind of time (#10459).
    public func seconds(_ kind: TimeKind) -> Double { periods.reduce(0) { $0 + $1.seconds(kind) } }

    /// The range's seconds of every kind: working, tools, waiting on others and needs you.
    public var timeSeconds: Double { TimeKind.allCases.reduce(0) { $0 + seconds($1) } }

    /// Turns whose runtime reported no price: the spend is at least this much.
    public var unpricedTurns: Int { periods.reduce(0) { $0 + $1.unpricedTurns } }

    /// Whether anything was used in the range.
    public var isEmpty: Bool { periods.allSatisfy { $0.turns == 0 && $0.cost.isEmpty && Self.drawnTokens($0) == 0 && $0.workingSeconds == 0 && ($0.waitingSeconds ?? 0) == 0 } }

    /// Whether the money is in more than one currency: the charts show only `currency`.
    public var hasOtherCurrencies: Bool { allTime.count > 1 }

    static func drawnTokens(_ period: DaemonAPI.ProjectUsagePeriod) -> Int {
        period.inputTokens + period.outputTokens + period.thoughtTokens + period.cachedWriteTokens
    }

    private var count: Double { Double(max(periods.count, 1)) }

    // MARK: Words

    public func moneyWords(_ value: Double) -> String { Decimal(value).money(in: currency) }

    public static func hoursWords(_ seconds: Double) -> String {
        let hours = seconds / 3600
        if hours == 0 { return "0 h" }
        if hours < 0.1 { return "\(max(1, Int((seconds / 60).rounded()))) min" }
        return hours.formatted(.number.precision(.fractionLength(0...1))) + " h"
    }

    /// The range in words: "Last 24 hours", "Last 30 days".
    public var rangeWords: String {
        switch range {
        case .day: "Last 24 hours"
        case .week: "Last 7 days"
        case .month: "Last 30 days"
        case .threeMonths: "Last 90 days"
        }
    }

    private var span: String {
        guard let first = periods.first, let last = periods.last, range != .day else { return "24 hours" }
        return "\(periods.count) days · \(Self.label(first.at)) to \(Self.label(last.at))"
    }

    private var averageKey: String { range == .day ? "Hourly average" : "Daily average" }

    /// The Spend tab's tiles: the range, its average, today in the project, all time.
    /// `allProjects` is the daily limit's words for every project, from Status.
    public func spendTiles(project: String, allProjects: String?) -> [StatTileWords] {
        let spent = NSDecimalNumber(decimal: spent).doubleValue
        var tiles = [
            StatTileWords(key: rangeWords, value: moneyWords(spent), detail: span),
            StatTileWords(key: averageKey, value: moneyWords(spent / count), detail: "a \(unit), \(rangeWords.lowercased())"),
            StatTileWords(key: "Today in \(project)", value: (today.cost[currency] ?? 0).money(in: currency), detail: allProjects),
        ]
        let all = allTime[currency] ?? 0
        tiles.append(StatTileWords(key: "All time", value: all.money(in: currency),
                                   detail: since.map { "since \(Self.label($0))" }))
        return tiles
    }

    /// The Tokens tab's tiles: the range, its average, cache reads (not drawn), today.
    public func tokenTiles(project: String, allProjects: String?) -> [StatTileWords] {
        let read = cacheReads
        let all = read + tokens
        let share = all > 0 ? Int((Double(read) / Double(all) * 100).rounded()) : 0
        return [
            StatTileWords(key: rangeWords, value: UsageChart.tokenWords(Double(tokens)), detail: "input, output and cache writes"),
            StatTileWords(key: averageKey, value: UsageChart.tokenWords(Double(tokens) / count), detail: "a \(unit), \(rangeWords.lowercased())"),
            StatTileWords(key: "Cache reads", value: UsageChart.tokenWords(Double(read)), detail: "not drawn · \(share) % of all tokens read"),
            StatTileWords(key: "Today in \(project)", value: UsageChart.tokenWords(Double(Self.drawnTokens(today))), detail: allProjects),
        ]
    }

    /// The Time tab's tiles (#10459): each kind of time in the range, with its share of all of it.
    public func timeTiles() -> [StatTileWords] {
        let total = timeSeconds
        return TimeKind.allCases.map { kind in
            let part = seconds(kind)
            let share = total > 0 ? Int((part / total * 100).rounded()) : 0
            return StatTileWords(key: kind.title, value: Self.hoursWords(part), detail: "\(share) % of the time, \(rangeWords.lowercased())")
        }
    }

    /// The words under the Tokens chart: cache reads are a tile and words, not a series.
    public var cacheReadWords: String? {
        guard cacheReads > 0 else { return nil }
        return "Plus \(UsageChart.tokenWords(Double(cacheReads))) read from cache, not drawn."
    }

    /// The words under the Spend chart when a runtime reported no price.
    public var unpricedWords: String? {
        guard unpricedTurns > 0 else { return nil }
        let turns = unpricedTurns == 1 ? "1 turn" : "\(unpricedTurns) turns"
        return "At least this much: \(turns) ran on a runtime that reported no price."
    }

    // MARK: Series

    public func spendSeries(narrow: Bool) -> BarSeries {
        BarSeries(title: "Spend a \(unit)", barName: range == .day ? "Hour" : "Day", valueName: "Spend",
                  bars: shown(narrow: narrow).map { period in
                      let value = NSDecimalNumber(decimal: money(period)).doubleValue
                      return .init(Self.label(period.at), value: value, valueText: money(period).money(in: currency))
                  },
                  average: NSDecimalNumber(decimal: spent).doubleValue / count)
    }

    /// Each kind of time, stacked (#10459): working, tools, waiting on others, needs you.
    public func timeSeries(narrow: Bool) -> StackedBarSeries {
        StackedBarSeries(title: "Hours a \(unit)", barName: range == .day ? "Hour" : "Day",
                         parts: TimeKind.allCases.map(\.title),
                         bars: shown(narrow: narrow).map { period in
                             let values = TimeKind.allCases.map { period.seconds($0) }
                             return .init(Self.label(period.at), values: values.map { $0 / 3600 },
                                          valueTexts: values.map(Self.hoursWords))
                         },
                         format: { Self.hoursWords($0 * 3600) })
    }

    /// Input, Output (with thinking) and Cache writes, stacked (#8588).
    public func tokenSeries(narrow: Bool) -> StackedBarSeries {
        StackedBarSeries(title: "Tokens a \(unit)", barName: range == .day ? "Hour" : "Day",
                         parts: ["Input", "Output", "Cache writes"],
                         bars: shown(narrow: narrow).map { period in
                             let values = [period.inputTokens, period.outputTokens + period.thoughtTokens, period.cachedWriteTokens]
                             return .init(Self.label(period.at), values: values.map(Double.init),
                                          valueTexts: values.map { UsageChart.tokenWords(Double($0)) })
                         },
                         format: UsageChart.tokenWords)
    }

    /// The Reports rail's Cost line in a project's window (#9496), from the same answers as the
    /// page's Today tiles: "$62.00 today. 1,204,000 tokens today".
    public var railWords: String {
        "\(money(today).money(in: currency)) today. \(Self.drawnTokens(today).formatted()) tokens today"
    }

    /// The Today tile's words for every project (#8588): "all projects: $34 of the $40 daily limit, on Status".
    /// Under the daily limit's card, as Reports ▸ Cost has it in the main window (#10016), they
    /// point nowhere: "all projects: $34 of the $40 daily limit".
    public static func allProjectsWords(today: [String: Decimal], daily: Cost?, onStatus: Bool = true) -> String? {
        guard let daily else { return nil }
        let spent = (today[daily.currency] ?? 0).money(in: daily.currency)
        let words = "all projects: \(spent) of the \(daily.amount.money(in: daily.currency)) daily limit"
        return onStatus ? words + ", on Status" : words
    }

    /// The Tokens Today tile's words for every project, with a daily token limit.
    public static func allProjectsTokenWords(tokensToday: Int, dailyTokens: Int?) -> String? {
        guard let dailyTokens else { return nil }
        return "all projects: \(UsageChart.tokenWords(Double(tokensToday))) of the \(UsageChart.tokenWords(Double(dailyTokens))) daily limit"
    }
}
