import Foundation

/// Status (#8774, epic #8769): a project's window has the project's group (Autopilot,
/// Connectors, Events); Welcome has the App-wide group (Runtimes and allowances, Secrets,
/// Accounts, Environment, Your connectors), with the daily limit for all projects as the first
/// card of Runtimes and allowances. The Status dot is on Welcome: a runtime that does not work,
/// a low allowance, or the daily limit, with its reason on a row in words.
public enum StatusSection {
    /// The project group's rows, in order.
    public static let autopilot = "Autopilot"
    public static let connectors = "Connectors"
    public static let events = "Events"
    public static let projectPages = [autopilot, connectors, events]

    /// The App-wide group's first row and its page's title.
    public static let runtimes = "Runtimes and allowances"

    /// The Autopilot row's grey line: "On", "High priority and above", "Off"; nil until read.
    public static func autopilotWords(_ mode: DaemonAPI.AutopilotMode?) -> String? {
        mode.map {
            switch $0 {
            case .off: "Off"
            case .lowest: "On"
            case .high: "High priority and above"
            default: AutopilotWords.title(of: mode)
            }
        }
    }

    /// The Connectors row's grey line: "3 connectors, 1 not answering", or "No connectors yet".
    public static func connectorWords(_ tally: String?) -> String { tally ?? "No connectors yet" }
}

/// The daily limit for all projects (#8774): the first card of Runtimes and allowances,
/// "$34 of $40 · shop $14 · ops $20". The limit is the person's, across every project: a
/// project's window never shows it as the project's own.
public struct DailyLimitWords: Hashable, Sendable {
    /// One project's spend today.
    public struct Share: Hashable, Sendable {
        public var name: String
        public var spent: Decimal

        public init(name: String, spent: Decimal) {
            self.name = name
            self.spent = spent
        }
    }

    public var spent: Decimal
    public var limit: Decimal
    public var currency: String
    /// The projects that spent today, most first; work in no project is left out.
    public var shares: [Share]

    public init(spent: Decimal, limit: Decimal, currency: String, shares: [Share] = []) {
        self.spent = spent
        self.limit = limit
        self.currency = currency
        self.shares = shares
    }

    /// From the day's cost and its limit, with each project's spend today (`byProject`, its
    /// key the project's id, empty for none). Nil with no daily money limit.
    public init?(_ cost: DaemonAPI.CostState?, byProject: [DaemonAPI.SpendTotal] = [],
                 projectName: (String) -> String? = { _ in nil }) {
        guard let cost, let daily = cost.limits.daily, daily.amount > 0 else { return nil }
        var spent: [String: Decimal] = [:]
        for total in byProject where !total.key.isEmpty {
            guard let amount = total.cost[daily.currency], amount > 0 else { continue }
            spent[total.key, default: 0] += amount
        }
        let shares = spent.map { Share(name: projectName($0.key) ?? $0.key, spent: $0.value) }
            .sorted { $0.spent != $1.spent ? $0.spent > $1.spent : $0.name < $1.name }
        self.init(spent: cost.today[daily.currency] ?? 0, limit: daily.amount, currency: daily.currency, shares: shares)
    }

    /// The card's title.
    public static let title = "Daily limit for all projects"

    /// "$34 of $40".
    public var value: String { "\(spent.money(in: currency)) of \(limit.money(in: currency))" }

    /// "shop $14 · ops $20"; nil when no project spent today.
    public var detail: String? {
        shares.isEmpty ? nil : shares.map { "\($0.name) \($0.spent.money(in: currency))" }.joined(separator: " · ")
    }

    /// The card's one line: "$34 of $40 · shop $14 · ops $20".
    public var line: String { ([value] + (detail.map { [$0] } ?? [])).joined(separator: " · ") }

    /// How much is used, 0 and up.
    public var used: Double {
        limit > 0 ? NSDecimalNumber(decimal: spent / limit).doubleValue : 0
    }

    /// The meter's words: "$6 left of $40", or "Reached: no new turn starts today".
    public var meter: AllowanceMeterWords {
        let left = max(limit - spent, 0)
        let words = left > 0 ? "\(left.money(in: currency)) left of \(limit.money(in: currency))"
            : "Reached: no new turn starts until tomorrow"
        return AllowanceMeterWords(title: Self.title, used: used, left: words)
    }

    /// Normal, nearly out (80 % or more) or out, as the meter's colour says.
    public var level: AllowanceMeterWords.Level { meter.level }

    /// The dot's reason and the row's grey line: "Daily limit reached: $40 of $40",
    /// "Daily limit: $34 of $40".
    public var reason: String {
        level == .out ? "Daily limit reached: \(value)" : "Daily limit: \(value)"
    }
}
