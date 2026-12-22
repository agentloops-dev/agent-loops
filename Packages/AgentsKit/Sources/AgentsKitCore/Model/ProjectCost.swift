import Foundation

/// The Cost report of a project's window (#8772): what one project used, from each machine's
/// `usage/project`, added up by period. Alex (2026-12-09): a project window shows only its
/// project; nothing here is of another project. The daily limit for all projects is on Status.
///
/// Hours and days are UTC, as the machines keep them, so machines in other time zones add up
/// into the same bars. Money is per currency, never added across: the charts and tiles show the
/// project's main currency (the one it spent most in), and the words say when there is more.
public struct ProjectCost: Sendable, Equatable {
    /// What "By" adds up by (#8588): Folder · Runtime · Feature · Epic.
    public enum By: String, CaseIterable, Identifiable, Sendable {
        case folder, runtime, feature, epic

        public var id: Self { self }

        public var title: String {
            switch self {
            case .folder: "Folder"
            case .runtime: "Runtime"
            case .feature: "Feature"
            case .epic: "Epic"
            }
        }
    }

    /// One line of "By": its name and what it spent in the main currency.
    public struct Share: Sendable, Equatable, Identifiable {
        public let id: String
        public let name: String
        public let amount: Decimal
        /// Of the range's spend, 0 to 1.
        public let part: Double

        /// The share of the range: "35%".
        public var partWords: String { part.formatted(.percent.precision(.fractionLength(0))) }

        /// What VoiceOver reads for the whole line, once (#9499): "shop12 · This Mac, $595, 35%".
        public func accessibilityLabel(in currency: String) -> String {
            "\(name), \(amount.money(in: currency)), \(partWords)"
        }
    }

    /// A folder the Folder filter offers: its name as the machine keeps it, and its machine.
    public struct Folder: Sendable, Equatable, Hashable, Identifiable {
        public let name: String
        public let machine: String
        public var id: String { name }
        /// "web · This Mac".
        public var title: String { "\(name) · \(machine)" }
    }

    public let range: DaemonAPI.ReportRange
    /// Every period of the range, oldest first, with nothing for one with no use.
    public let periods: [DaemonAPI.ProjectUsagePeriod]
    public let today: DaemonAPI.ProjectUsagePeriod
    public let allTime: [String: Decimal]
    /// The oldest UTC day with any use, on any machine.
    public let since: String?
    public let folders: [Folder]
    public let runtimes: [String]
    /// The currency the charts and tiles show.
    public let currency: String
    private let byFolder: [String: [String: Decimal]]
    private let byRuntime: [String: [String: Decimal]]
    private let byFeature: [String: [String: Decimal]]
    private let byEpic: [String: [String: Decimal]]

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
        var folders: Set<Folder> = []
        var runtimes: Set<String> = []
        var byFolder: [String: [String: Decimal]] = [:]
        var byRuntime: [String: [String: Decimal]] = [:]
        var byFeature: [String: [String: Decimal]] = [:]
        var byEpic: [String: [String: Decimal]] = [:]
        func add(_ totals: [DaemonAPI.SpendTotal], into map: inout [String: [String: Decimal]], key: (String) -> String) {
            for total in totals {
                for (currency, amount) in total.cost { map[key(total.key), default: [:]][currency, default: 0] += amount }
            }
        }
        for (name, usage) in machines {
            for period in usage.periods { periods[period.at, default: .init(at: period.at)].add(period) }
            today.add(usage.today)
            for (currency, amount) in usage.allTime { allTime[currency, default: 0] += amount }
            if let day = usage.since, since.map({ day < $0 }) ?? true { since = day }
            folders.formUnion(usage.folders.map { Folder(name: $0, machine: name) })
            runtimes.formUnion(usage.runtimes)
            add(usage.byFolder, into: &byFolder) { Folder(name: $0.isEmpty ? "No folder" : $0, machine: name).title }
            add(usage.byRuntime, into: &byRuntime) { $0 }
            add(usage.byFeature, into: &byFeature) { $0 }
            add(usage.byEpic, into: &byEpic) { $0 }
        }
        self.periods = Self.stamps(range, now: now).map { periods[$0] ?? .init(at: $0) }
        self.today = today
        self.allTime = allTime
        self.since = since
        self.folders = folders.sorted { ($0.name, $0.machine) < ($1.name, $1.machine) }
        self.runtimes = runtimes.sorted()
        self.byFolder = byFolder
        self.byRuntime = byRuntime
        self.byFeature = byFeature
        self.byEpic = byEpic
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

    /// Turns whose runtime reported no price: the spend is at least this much.
    public var unpricedTurns: Int { periods.reduce(0) { $0 + $1.unpricedTurns } }

    /// Whether anything was used in the range.
    public var isEmpty: Bool { periods.allSatisfy { $0.turns == 0 && $0.cost.isEmpty && Self.drawnTokens($0) == 0 && $0.workingSeconds == 0 } }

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

    /// The Time tab's tiles: the agents' hours in the range, the average, today.
    public func timeTiles(project: String) -> [StatTileWords] {
        [
            StatTileWords(key: rangeWords, value: Self.hoursWords(workingSeconds), detail: "agent hours"),
            StatTileWords(key: averageKey, value: Self.hoursWords(workingSeconds / count), detail: "a \(unit), \(rangeWords.lowercased())"),
            StatTileWords(key: "Today in \(project)", value: Self.hoursWords(today.workingSeconds), detail: "agent hours since midnight"),
        ]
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

    public func timeSeries(narrow: Bool) -> BarSeries {
        BarSeries(title: "Agent hours a \(unit)", barName: range == .day ? "Hour" : "Day", valueName: "Agent hours",
                  bars: shown(narrow: narrow).map {
                      .init(Self.label($0.at), value: $0.workingSeconds / 3600, valueText: Self.hoursWords($0.workingSeconds))
                  },
                  average: workingSeconds / 3600 / count)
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

    // MARK: By

    /// "By"'s lines, the largest first, in the main currency.
    public func shares(by: By) -> [Share] {
        let map: [String: [String: Decimal]] = switch by {
        case .folder: byFolder
        case .runtime: byRuntime
        case .feature: byFeature
        case .epic: byEpic
        }
        let lines = map.compactMap { key, cost -> (String, Decimal)? in
            guard let amount = cost[currency], amount != 0 else { return nil }
            return (key, amount)
        }
        let total = lines.reduce(Decimal(0)) { $0 + $1.1 }
        let whole = NSDecimalNumber(decimal: total).doubleValue
        return lines
            .sorted { $0.1 != $1.1 ? $0.1 > $1.1 : $0.0 < $1.0 }
            .map { key, amount in
                Share(id: key, name: Self.name(key, by: by), amount: amount,
                      part: whole > 0 ? NSDecimalNumber(decimal: amount).doubleValue / whole : 0)
            }
    }

    /// A key for the eye: the ledger's marks in words, a runtime by its name.
    static func name(_ key: String, by: By) -> String {
        switch key {
        case "", ":unassigned": return "Unassigned"
        case ":overhead": return "Overhead"
        case "other": return "Other"
        default: return by == .runtime ? UsageChart.runtimeName(key) : key
        }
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
