import Testing
@testable import AgentsKitCore

/// The pages' figures (#8770): the stat tile, the bar chart and the allowance meter.
@Suite("Page figures")
struct PageFiguresTests {
    @Test func aTileReadsAsOneSentence() {
        let tile = StatTileWords(key: "This month", value: "$612", detail: "30 days · Nov 6 to Dec 5")
        #expect(tile.spoken == "This month, $612, 30 days, Nov 6 to Dec 5")
        #expect(StatTileWords(key: "Sessions", value: "48").spoken == "Sessions, 48")
    }

    @Test func tilesGoTwoAcrossUnder860() {
        #expect(StatTileWords.columns(count: 4, width: 859) == 2)
        #expect(StatTileWords.columns(count: 4, width: 860) == 4)
        #expect(StatTileWords.columns(count: 1, width: 400) == 1)
        #expect(StatTileWords.columns(count: 0, width: 400) == 1)
    }

    private func series(_ values: [Double], rule: BarSeries.Rule? = .average) -> BarSeries {
        let days = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
        return BarSeries(title: "Spend by day", barName: "Day", valueName: "Spend",
                         bars: zip(days, values).map { BarSeries.Bar($0, value: $1, valueText: dollars($1)) }, rule: rule)
    }

    private func dollars(_ value: Double) -> String { "$\(Int(value))" }

    @Test func theRuleIsTheAverageOrTheP85() {
        let values: [Double] = [1, 2, 3, 4, 5, 6, 20]
        #expect(series(values).ruleValue == 41.0 / 7)
        // Nearest rank: 0.85 × 7 = 5.95, so the 6th of 7.
        #expect(series(values, rule: .p85).ruleValue == 6)
        #expect(series(values, rule: nil).ruleValue == nil)
        #expect(series([]).ruleValue == nil)
        #expect(BarSeries.percentile(85, of: [7]) == 7)
        #expect(series([2, 4, 6], rule: .p85).ruleWords(dollars) == "P85 $6")
    }

    @Test func theRuleSaysTheTilesAverageWhenGiven() {
        // A tile over 30 days and 14 bars on show (#9500): the rule says the tile's figure.
        let days = ["Mon", "Tue", "Wed"]
        let given = BarSeries(title: "Spend by day", barName: "Day", valueName: "Spend",
                              bars: zip(days, [10.0, 20, 30]).map { BarSeries.Bar($0, value: $1, valueText: dollars($1)) },
                              average: 56)
        #expect(given.ruleValue == 56)
        #expect(given.ruleWords(dollars) == "Average $56")
        #expect(series([10, 20, 30]).ruleValue == 20)
    }

    @Test func theAxisNamesOnlyTheBarsThatFit() {
        let ids = (1...30).map { "Nov \($0)" }
        // 30 labels need 1680 pt: all fit there.
        #expect(BarSeries.axisLabels(ids, width: 1680) == ids)
        // 900 pt: 16 fit, so every second, from the last.
        let shown = BarSeries.axisLabels(ids, width: 900)
        #expect(shown.count == 15)
        #expect(shown.last == "Nov 30")
        #expect(shown.first == "Nov 2")
        // A very narrow plot still names the newest bar.
        #expect(BarSeries.axisLabels(ids, width: 10) == ["Nov 30"])
        #expect(BarSeries.axisLabels(ids, width: .infinity) == ids)
        #expect(BarSeries.axisLabels([], width: 900).isEmpty)
    }

    @Test func theSummarySaysTheRangeTheEndsAndTheRule() {
        let summary = series([3, 9, 14, 6, 5, 4, 1]).summary(dollars)
        #expect(summary == "Spend by day, 7 bars, Mon to Sun. Highest Wed, $14. Lowest Sun, $1. Average $6.")
        #expect(series([5]).summary(dollars) == "Spend by day, 1 bar, Mon, $5. Average $5.")
        #expect(series([]).summary(dollars) == "Spend by day, no bars.")
    }

    @Test func eachBarReadsItsDayAndValue() {
        #expect(series([43]).bars.first?.accessibilityLabel == "Mon, $43")
        let bar = StackedBarSeries.Bar("Dec 3", values: [2, 1], valueTexts: ["2.9M", "1.1M"])
        #expect(bar.accessibilityLabel(part: 1, parts: ["Input", "Output"]) == "Dec 3, Output 1.1M")
    }

    @Test func arrowsMoveBetweenBarsAndStopAtTheEnds() {
        let chart = series([1, 2, 3])
        #expect(chart.step(from: nil, by: 1) == "Mon")
        #expect(chart.step(from: nil, by: -1) == "Wed")
        #expect(chart.step(from: "Mon", by: 1) == "Tue")
        #expect(chart.step(from: "Mon", by: -1) == "Mon")
        #expect(chart.step(from: "Wed", by: 1) == "Wed")
        #expect(series([]).step(from: nil, by: 1) == nil)
    }

    @Test func theMeterIsWarningFrom80AndFailureWhenOut() {
        let normal = AllowanceMeterWords(title: "Claude Max", used: 0.62, left: "$38 left of $50")
        #expect(normal.level == .normal)
        #expect(normal.spoken == "62 % used, $38 left of $50")
        #expect(AllowanceMeterWords(title: "", used: 0.8, left: "").level == .nearlyOut)
        let out = AllowanceMeterWords(title: "", used: 1.3, left: "None left, resets at 4:00 PM")
        #expect(out.level == .out)
        #expect(out.fill == 1)
        #expect(out.icon != normal.icon)
        #expect(AllowanceMeterWords(title: "", used: -1, left: "").fill == 0)
    }
}
