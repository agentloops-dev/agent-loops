import Foundation

/// The words and numbers of the pages' figures (#8770, `docs/reference/design-system.md`,
/// "Pages (Approved, #8584, #8587, #8588)"): the stat tile, the bar chart and the allowance
/// meter. The views in `Shared/UI` draw them; this says what they say.

/// A stat tile: a key, the value, a detail. "This month", "$612", "30 days · Nov 6 to Dec 5".
public struct StatTileWords: Sendable, Equatable {
    public let key: String
    public let value: String
    public let detail: String?

    public init(key: String, value: String, detail: String? = nil) {
        self.key = key
        self.value = value
        self.detail = detail
    }

    /// What VoiceOver reads, as one sentence: "This month, $612, 30 days, Nov 6 to Dec 5".
    public var spoken: String {
        ([key, value] + (detail.map { $0.components(separatedBy: " · ") } ?? []))
            .filter { !$0.isEmpty }
            .joined(separator: ", ")
    }

    /// Tiles go 2 across under this width (pt), else all in one line.
    public static let narrowWidth: Double = 860

    /// How many tiles go across in `width`.
    public static func columns(count: Int, width: Double) -> Int {
        guard count > 0 else { return 1 }
        return width < narrowWidth ? min(2, count) : count
    }
}

/// The one bar chart shape: bars of one series, and a dashed rule at the average or the P85.
public struct BarSeries: Sendable, Equatable {
    public struct Bar: Sendable, Equatable, Identifiable {
        /// The bar's x value, unique in the series: "Mon", "Dec 5", "#8770".
        public let id: String
        public let value: Double
        /// The value in the series' unit: "$12.40", "3 h 5 min".
        public let valueText: String

        public init(_ id: String, value: Double, valueText: String) {
            self.id = id
            self.value = value
            self.valueText = valueText
        }

        /// What VoiceOver reads for the bar: its x value and its value, "Dec 3, $43" (#9499).
        public var accessibilityLabel: String { "\(id), \(valueText)" }
    }

    /// Which line the dashed rule draws.
    public enum Rule: Sendable, Equatable {
        case average
        /// The 85th percentile, for times: 85 of 100 take this long or less.
        case p85

        public var name: String {
            switch self {
            case .average: "Average"
            case .p85: "P85"
            }
        }
    }

    /// What the chart shows: "Spend by day".
    public let title: String
    /// What the values are, for the table's head: "Spend".
    public let valueName: String
    /// What the bars are, for the table's head: "Day".
    public let barName: String
    public let bars: [Bar]
    public let rule: Rule?
    /// The average the page's tile says, for the rule (#9500): a tile over the whole range and a
    /// rule over the bars on show (14 of 30 in a narrow window, or days with no data) must not
    /// disagree. Nil: the mean of the bars.
    public let average: Double?
    /// The P85 the page says, for the rule (#10650): Cycle time's is over every PR in the range,
    /// as the web draws it, not over the bars' medians. Nil: the P85 of the bars.
    public let p85: Double?

    public init(title: String, barName: String, valueName: String, bars: [Bar], rule: Rule? = .average,
                average: Double? = nil, p85: Double? = nil) {
        self.title = title
        self.barName = barName
        self.valueName = valueName
        self.bars = bars
        self.rule = rule
        self.average = average
        self.p85 = p85
    }

    /// The rule's value, or nil with no rule or no bars.
    public var ruleValue: Double? {
        guard let rule, !bars.isEmpty else { return nil }
        let values = bars.map(\.value)
        switch rule {
        case .average:
            return average ?? values.reduce(0, +) / Double(values.count)
        case .p85:
            return p85 ?? Self.percentile(85, of: values)
        }
    }

    /// The nearest-rank percentile: the smallest value that `p` of 100 are at or under.
    public static func percentile(_ p: Double, of values: [Double]) -> Double? {
        let sorted = values.sorted()
        guard !sorted.isEmpty else { return nil }
        let rank = Int((p / 100 * Double(sorted.count)).rounded(.up))
        return sorted[min(max(rank, 1), sorted.count) - 1]
    }

    /// The words on the rule: "Average $8.20", in the series' unit.
    public func ruleWords(_ format: (Double) -> String) -> String? {
        guard let rule, let value = ruleValue else { return nil }
        return "\(rule.name) \(format(value))"
    }

    /// What VoiceOver reads for the whole chart: "Spend by day, 7 bars, Mon to Sun. Highest
    /// Wed, $14.00. Lowest Sun, $1.00. Average $6.20."
    public func summary(_ format: (Double) -> String) -> String {
        guard let first = bars.first, let last = bars.last,
              let high = bars.max(by: { $0.value < $1.value }),
              let low = bars.min(by: { $0.value < $1.value }) else {
            return "\(title), no bars."
        }
        var words = bars.count == 1
            ? "\(title), 1 bar, \(first.id), \(first.valueText)."
            : "\(title), \(bars.count) bars, \(first.id) to \(last.id). Highest \(high.id), \(high.valueText). Lowest \(low.id), \(low.valueText)."
        if let rule = ruleWords(format) { words += " \(rule)." }
        return words
    }

    /// The room a bar's label takes on the x-axis, with its gap: "Nov 28" at the fine step.
    public static let axisLabelWidth: Double = 56

    /// The bars whose names the x-axis says in `width` points (#9500): every bar when they fit,
    /// else every second, third…, from the last, so the newest is always named and no two run
    /// into each other ("Nov 28Nov 29").
    public func axisLabels(width: Double) -> [String] { Self.axisLabels(bars.map(\.id), width: width) }

    /// `axisLabels(width:)` for any chart's bar names, the stacked one's too.
    public static func axisLabels(_ ids: [String], width: Double) -> [String] {
        guard width.isFinite else { return ids }
        let fits = max(1, Int(width / axisLabelWidth))
        guard ids.count > fits else { return ids }
        let step = Int((Double(ids.count) / Double(fits)).rounded(.up))
        return stride(from: ids.count - 1, through: 0, by: -step).reversed().map { ids[$0] }
    }

    /// The bar after (`by` 1) or before (`by` -1) the one with `id`, for ← and →; the first
    /// with no bar picked.
    public func step(from id: String?, by offset: Int) -> String? {
        guard !bars.isEmpty else { return nil }
        guard let id, let index = bars.firstIndex(where: { $0.id == id }) else {
            return offset < 0 ? bars.last?.id : bars.first?.id
        }
        return bars[min(max(index + offset, 0), bars.count - 1)].id
    }
}

/// The stacked bar chart (#8772, the Tokens chart of #8588): bars of up to 3 parts, stacked
/// in `chart.1`–`chart.3` with a legend, for a total that is the sum of its parts. It has no rule.
public struct StackedBarSeries: Sendable, Equatable {
    public struct Bar: Sendable, Equatable, Identifiable {
        /// The bar's x value, unique in the series: "Dec 5".
        public let id: String
        /// One value per part, in the parts' order.
        public let values: [Double]
        /// The values in the series' unit: "2.9M".
        public let valueTexts: [String]

        public init(_ id: String, values: [Double], valueTexts: [String]) {
            self.id = id
            self.values = values
            self.valueTexts = valueTexts
        }

        public var total: Double { values.reduce(0, +) }

        /// What VoiceOver reads for one part of the bar: "Dec 3, Input 2.9M" (#9499).
        public func accessibilityLabel(part index: Int, parts: [String]) -> String {
            "\(id), \(parts[index]) \(valueTexts[index])"
        }
    }

    /// What the chart shows: "Tokens a day".
    public let title: String
    /// What the bars are, for the table's head: "Day".
    public let barName: String
    /// The parts, bottom first: "Input", "Output", "Cache writes". At most 4: Tokens' 3 in
    /// `chart.1`–`chart.3`, Time's 4 kinds in their own colours (#10459).
    public let parts: [String]
    public let bars: [Bar]
    /// A total in the series' unit, for the tip, the table and VoiceOver.
    public let format: @Sendable (Double) -> String

    public init(title: String, barName: String, parts: [String], bars: [Bar],
                format: @escaping @Sendable (Double) -> String) {
        self.title = title
        self.barName = barName
        self.parts = Array(parts.prefix(4))
        self.bars = bars
        self.format = format
    }

    public static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.title == rhs.title && lhs.barName == rhs.barName && lhs.parts == rhs.parts && lhs.bars == rhs.bars
    }

    /// A bar's parts in words: "Input 2.9M · Output 0.9M · Cache writes 0.5M".
    public func partsWords(_ bar: Bar) -> String {
        zip(parts, bar.valueTexts).map { "\($0) \($1)" }.joined(separator: " · ")
    }

    /// What VoiceOver reads for the whole chart: "Tokens a day, 30 bars, Nov 6 to Dec 5, in
    /// Input, Output and Cache writes. Highest Nov 25, 4.4M."
    public func summary() -> String {
        guard let first = bars.first, let last = bars.last, let high = bars.max(by: { $0.total < $1.total }) else {
            return "\(title), no bars."
        }
        let partNames = parts.count > 1 ? parts.dropLast().joined(separator: ", ") + " and " + (parts.last ?? "") : parts.joined()
        let span = bars.count == 1 ? "1 bar, \(first.id)" : "\(bars.count) bars, \(first.id) to \(last.id)"
        return "\(title), \(span), in \(partNames). Highest \(high.id), \(format(high.total))."
    }

    /// The bar after (`by` 1) or before (`by` -1) the one with `id`, for ← and →.
    public func step(from id: String?, by offset: Int) -> String? {
        guard !bars.isEmpty else { return nil }
        guard let id, let index = bars.firstIndex(where: { $0.id == id }) else {
            return offset < 0 ? bars.last?.id : bars.first?.id
        }
        return bars[min(max(index + offset, 0), bars.count - 1)].id
    }
}

/// An allowance meter: it fills with what is used, and the words say what is left.
public struct AllowanceMeterWords: Sendable, Equatable {
    public enum Level: Sendable, Equatable {
        /// Under 80 % used: the accent.
        case normal
        /// 80 % or more used: `tint.warning`.
        case nearlyOut
        /// All used: `tint.failure`.
        case out
    }

    /// What the allowance is: "Claude Max, 5-hour window".
    public let title: String
    /// How much is used, 0 to 1. More than 1 fills the meter.
    public let used: Double
    /// What is left, in words: "$38 left of $50", "Resets at 4:00 PM".
    public let left: String

    /// The level its owner set, for an allowance whose own lines are not 80 % and 100 %: a
    /// disk is low or almost full by its folder's lines (#8771). Nil: from `used`.
    public let setLevel: Level?

    public init(title: String, used: Double, left: String, level: Level? = nil) {
        self.title = title
        self.used = used
        self.left = left
        setLevel = level
    }

    /// The share of the meter that is filled, 0 to 1.
    public var fill: Double { min(max(used, 0), 1) }

    public var level: Level {
        if let setLevel { return setLevel }
        if used >= 1 { return .out }
        if used >= 0.8 { return .nearlyOut }
        return .normal
    }

    /// The icon beside the words, so colour is never the only mark (SF name; Lucide drawn).
    public var icon: String {
        switch level {
        case .normal: "checkmark.circle"
        case .nearlyOut: "exclamationmark.triangle"
        case .out: "xmark.circle"
        }
    }

    /// What VoiceOver reads after the title: "62 % used, $38 left of $50".
    public var spoken: String {
        "\(Int((fill * 100).rounded())) % used, \(left)"
    }
}
