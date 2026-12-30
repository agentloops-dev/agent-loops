import AgentsKitCore
import Charts
import SwiftUI

/// What the work used over time, as Health draws it (#823): D / W / M / 3M, the daily
/// average above the bars, and a bar picked to read its own figure.
///
/// Drawn in cost on Cost and in tokens on Tokens (#956), by the window and the Remote; the page draws `UsageCharts` in
/// UsageCharts.tsx. The bars are worked out in `UsageChart`, where they are tested; this
/// only draws them. It fetches through `load`, again whenever `refresh` changes.
struct UsageChartsSection<Refresh: Equatable>: View {
    let metric: UsageChart.Metric
    let load: () async -> UsageHistory?
    let refresh: Refresh
    /// The range, when the page beside the charts needs it too (Cost's Open Reports, #4938);
    /// else the charts keep their own.
    var shown: Binding<UsageChart.Range>?
    /// When the page's other part was read (Cost's and Tokens' day, #5144): the line says the older.
    var alsoRead: Date?
    /// The page already explains why its totals are empty.
    var showsEmptyRange = true
    /// Each machine's spend by runtime in the range, for the list under the bars.
    var loadSpend: ((DaemonAPI.ReportRange) async -> [DaemonAPI.SpendBreakdown])?

    @State private var spend: [DaemonAPI.SpendBreakdown] = []
    @State private var spendRange: UsageChart.Range?

    @State private var history: UsageHistory?
    /// When `history` was read (#5144).
    @State private var read: Date?
    @State private var own: UsageChart.Range = .week
    @State private var picked: Date?

    private var rangeBinding: Binding<UsageChart.Range> { shown ?? $own }
    private var range: UsageChart.Range { rangeBinding.wrappedValue }
    private var pageRead: Date? { [read, alsoRead].compactMap { $0 }.min() }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Picker("Range", selection: rangeBinding) {
                ForEach(UsageChart.Range.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            if let history {
                UsageChartBody(chart: UsageChart(history, range: range, metric: metric),
                               showsEmptyRange: showsEmptyRange, picked: $picked,
                               showsRuntimeShares: loadSpend == nil || !spend.contains { $0.byRuntime != nil })
            } else {
                ProgressView().frame(maxWidth: .infinity, minHeight: 200)
            }
            if loadSpend != nil {
                breakdown
            }
        }
        .task(id: SpendRead(range: range, refresh: refresh)) {
            guard let loadSpend else { return }
            let requested = range
            let loaded = await loadSpend(requested.reportRange)
            guard !Task.isCancelled else { return }
            if !loaded.isEmpty || spendRange != requested {
                spend = loaded
                spendRange = requested
            }
        }
        // How old what the page shows is (#5144): the oldest of its reads, said once at the trailing end of
        // the page's header (#8616).
        .lastUpdateRead(pageRead)
        .onChange(of: range) { picked = nil }
        .task(id: refresh) {
            if let loaded = await load() {
                history = loaded
                read = Date()
            }
        }
    }
    private struct SpendRead: Equatable {
        let range: UsageChart.Range
        let refresh: Refresh
    }

    /// The range's spend by runtime, from every machine, by name.
    private var breakdown: some View {
        var groups: [String: [String: Decimal]] = [:]
        for source in spend where spendRange == range {
            for row in source.byRuntime ?? [] {
                for (currency, amount) in row.cost {
                    groups[row.key, default: [:]][currency, default: 0] += amount
                }
            }
        }
        let keys = groups.keys.sorted { spendName($0).localizedStandardCompare(spendName($1)) == .orderedAscending }
        return VStack(alignment: .leading, spacing: 8) {
            ForEach(keys, id: \.self) { key in
                let cost = groups[key, default: [:]]
                if cost.values.contains(where: { $0 != 0 }) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(spendName(key))
                        Spacer(minLength: 16)
                        Text(Cost.total(of: cost) ?? "").monospacedDigit()
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private func spendName(_ key: String) -> String {
        switch key {
        case "other": "Other"
        case "": "Earlier"
        default: UsageChart.runtimeName(key)
        }
    }
}

private struct UsageChartBody: View {
    let chart: UsageChart
    let showsEmptyRange: Bool
    @Binding var picked: Date?
    let showsRuntimeShares: Bool

    private var pickedBar: UsageChart.Bar? {
        guard let picked else { return nil }
        return chart.bars.last { $0.start <= picked }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if chart.isEmpty {
                if showsEmptyRange {
                    ContentUnavailableView(chart.metric == .cost ? "Nothing was spent in this range." : "No tokens were used in this range.",
                                           icon: chart.metric == .cost ? "dollarsign.circle" : "chart.bar")
                        .frame(maxWidth: .infinity, minHeight: 160)
                }
            } else {
                headline
                bars
                if showsRuntimeShares { shares }
            }
            notes
        }
    }

    private var headline: some View {
        ChartHeadline(
            title: pickedBar == nil ? chart.headline : "Total",
            value: chart.words(pickedBar?.value ?? chart.average),
            when: ChartRangeParts.when(range: chart.range, picked: pickedBar?.start,
                                       first: chart.bars.first?.start, last: chart.bars.last?.start))
    }

    private var bars: some View {
        Chart {
            ForEach(chart.bars) { bar in
                BarMark(x: .value("When", bar.start, unit: ChartRangeParts.unit(chart.range)), y: .value(chart.metric.rawValue, bar.value))
                    .foregroundStyle(Paper.accent.opacity(pickedBar == nil || pickedBar == bar ? 1 : 0.35))
                    .cornerRadius(Paper.Radius.bar)
            }
            if chart.range != .day, pickedBar == nil, chart.average > 0 {
                RuleMark(y: .value("Average", perBar(chart.average)))
                    .foregroundStyle(.secondary)
                    .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 3]))
            }
        }
        .chartSelectionAndAxes(range: chart.range, selected: $picked, yLabel: chart.metric.rawValue) { number in
            Text(chart.words(number))
        }
    }

    /// 3M's bars are weeks, so its daily average is drawn as a week's worth.
    private func perBar(_ daily: Double) -> Double { chart.range == .threeMonths ? daily * 7 : daily }

    /// Where the range went, by runtime, largest first.
    private var shares: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(chart.shares) { share in
                HStack(alignment: .firstTextBaseline) {
                    Text(UsageChart.runtimeName(share.runtime))
                    Spacer(minLength: 24)
                    Text(chart.words(share.value)).monospacedDigit()
                }
                .accessibilityElement(children: .combine)
            }
        }
    }

    @ViewBuilder
    private var notes: some View {
        VStack(alignment: .leading, spacing: 4) {
            if chart.metric == .tokens, chart.cachedReadTokens > 0 {
                Text("Plus \(UsageChart.tokenWords(Double(chart.cachedReadTokens))) read from cache, not drawn.")
            }
            if chart.metric == .cost, chart.unpricedTurns > 0 {
                Text("At least this much: \(chart.unpricedTurns == 1 ? "1 turn" : "\(chart.unpricedTurns) turns") ran on a runtime that reported no price.")
            }
            if !chart.otherCurrencies.isEmpty {
                Text("Also spent in \(chart.otherCurrencies.formatted(.list(type: .and))), not drawn.")
            }
        }
        .appText(.fine)
        .foregroundStyle(.secondary)
    }
}
