import AgentsKitCore
import Charts
import SwiftUI

// The pages' figures (#8770; `docs/reference/design-system.md`, "Pages (Approved, #8584,
// #8587, #8588)"): the stat tile, the bar chart and the allowance meter, for Machines,
// Reports and Status. `AgentsKitCore`'s `PageFigures` says their words and numbers.

/// A stat tile: the key, the value (22, semibold, tabular figures) and a detail. VoiceOver
/// reads it as one sentence. Put tiles in a `StatTileGrid`.
struct StatTile: View {
    let words: StatTileWords
    /// A meter under the value, only for a value with a limit (#8584): a machine's disk.
    var meter: AllowanceMeterWords?

    init(_ words: StatTileWords, meter: AllowanceMeterWords? = nil) {
        self.words = words
        self.meter = meter
    }

    init(key: String, value: String, detail: String? = nil) {
        self.init(StatTileWords(key: key, value: value, detail: detail))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Text(words.key).appText(.fine).foregroundStyle(Paper.secondary)
            Text(words.value)
                .appText(.title)
                .fontWeight(.semibold)
                .monospacedDigit()
                .foregroundStyle(Paper.ink)
                .lineLimit(1)
                .minimumScaleFactor(0.7)
            if let detail = words.detail {
                Text(detail).appText(.fine).foregroundStyle(Paper.tertiary).lineLimit(2)
            }
            if let meter {
                MeterTrack(words: meter, width: nil)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Paper.Space.m)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(meter.map { "\(words.spoken), \($0.left)" } ?? words.spoken)
    }
}

/// Stat tiles in one line, or 2 across in a window under 860 pt (#8775). A window that says
/// whether it is narrow (`windowIsNarrow`) decides it; else the grid's own width does
/// (`StatTileWords.narrowWidth`). Each tile in a line has the same width and the line's height.
struct StatTileGrid<Content: View>: View {
    var spacing: CGFloat = Paper.Space.s
    @ViewBuilder let content: Content
    @Environment(\.windowIsNarrow) private var windowIsNarrow

    var body: some View {
        StatTileLayout(spacing: spacing, narrow: windowIsNarrow) { content }
    }
}

/// The grid's layout: `narrow` true is 2 across, false is one line, nil goes by its width.
struct StatTileLayout: Layout {
    var spacing: CGFloat = Paper.Space.s
    var narrow: Bool?

    private func columns(_ count: Int, _ width: CGFloat) -> Int {
        switch narrow {
        case true?: StatTileWords.columns(count: count, width: 0)
        case false?: max(count, 1)
        case nil: StatTileWords.columns(count: count, width: Double(width))
        }
    }

    private func cellWidth(_ columns: Int, _ width: CGFloat) -> CGFloat {
        max(0, (width - spacing * CGFloat(columns - 1)) / CGFloat(columns))
    }

    private func rowHeights(_ subviews: Subviews, columns: Int, cell: CGFloat) -> [CGFloat] {
        stride(from: 0, to: subviews.count, by: columns).map { start in
            subviews[start..<min(start + columns, subviews.count)]
                .map { $0.sizeThatFits(ProposedViewSize(width: cell, height: nil)).height }
                .max() ?? 0
        }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? StatTileWords.narrowWidth
        let across = columns(subviews.count, width)
        let heights = rowHeights(subviews, columns: across, cell: cellWidth(across, width))
        return CGSize(width: width, height: heights.reduce(0, +) + spacing * CGFloat(max(heights.count - 1, 0)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let across = columns(subviews.count, bounds.width)
        let cell = cellWidth(across, bounds.width)
        let heights = rowHeights(subviews, columns: across, cell: cell)
        var y = bounds.minY
        for (row, height) in heights.enumerated() {
            for column in 0..<across {
                let index = row * across + column
                guard index < subviews.count else { break }
                let x = bounds.minX + CGFloat(column) * (cell + spacing)
                subviews[index].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: cell, height: height))
            }
            y += height + spacing
        }
    }
}

/// The one bar chart shape: `chart.1` bars with a 2 pt gap and `radius.bar`, a dashed
/// average or P85 rule with its value on it, a tip on hover, ← → between bars, and Show as
/// Table (⌥⌘T while the chart has focus). VoiceOver reads one element with a summary; each
/// bar is a child.
struct BarChart: View {
    let series: BarSeries
    /// The value in the series' unit, for the rule: "$8.20".
    let format: (Double) -> String
    var height: CGFloat = 180

    /// Show as Table: the chart's own, so each chart on a page keeps its choice.
    @State private var showsTable: Bool
    @State private var hovered: String?
    @State private var arrowed: String?
    /// The plot's width, for how many x-axis labels fit (#9500).
    @State private var width: Double = 0
    @FocusState private var isFocused: Bool
    /// The bar a click picked (#8773): drawn with an accent outline, and the page's tiles show it.
    /// Nil: a click picks nothing, and ← → only move the tip.
    var selection: Binding<String?>?

    init(_ series: BarSeries, height: CGFloat = 180, showsTable: Bool = false, picked: String? = nil,
         selection: Binding<String?>? = nil, format: @escaping (Double) -> String) {
        self.series = series
        self.height = height
        self.format = format
        self.selection = selection
        _showsTable = State(initialValue: showsTable)
        _arrowed = State(initialValue: picked)
    }

    /// The bar picked by a click or the arrows.
    private var picked: String? {
        get { selection?.wrappedValue ?? arrowed }
        nonmutating set {
            if let selection { selection.wrappedValue = newValue } else { arrowed = newValue }
        }
    }

    static let tableShortcut = KeyboardShortcut("t", modifiers: [.option, .command])

    /// The other bars fade while one has the tip, so it stands out.
    private static func barOpacity(tipped: String?, bar: String) -> Double {
        tipped == nil || tipped == bar ? 1 : 0.55
    }

    /// The bar with the tip: the one under the pointer, else the one the arrows picked.
    private var tipped: String? { hovered ?? picked }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            ChartHead(title: series.title, showsTable: $showsTable, isFocused: isFocused)
            if showsTable {
                table
            } else {
                chart
            }
        }
        .chartKeys(focused: $isFocused) { offset in
            guard !showsTable, !series.bars.isEmpty else { return false }
            picked = series.step(from: picked, by: offset)
            return true
        }
    }

    private var chart: some View {
        Chart {
            ForEach(series.bars) { bar in
                BarMark(x: .value(series.barName, bar.id), y: .value(series.valueName, bar.value), width: .inset(1))
                    .cornerRadius(Paper.Radius.bar)
                    .foregroundStyle(Paper.chart1)
                    .opacity(Self.barOpacity(tipped: tipped, bar: bar.id))
                    .accessibilityLabel(bar.accessibilityLabel)
                    .annotation(position: .top, spacing: Paper.Space.xs,
                                overflowResolution: .init(x: .fit(to: .chart), y: .fit(to: .chart))) {
                        if tipped == bar.id { tip(bar) }
                    }
            }
            if let value = series.ruleValue, let words = series.ruleWords(format) {
                RuleMark(y: .value(words, value))
                    .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 3]))
                    .foregroundStyle(Paper.secondary)
                    .accessibilityHidden(true)
                    .annotation(position: .top, alignment: .leading, spacing: 2) {
                        Text(words).appText(.fine).monospacedDigit().foregroundStyle(Paper.secondary)
                            .padding(.horizontal, Paper.Space.xs)
                            .background(Paper.ground, in: RoundedRectangle(cornerRadius: Paper.Radius.bar))
                    }
            }
        }
        .chartYAxis {
            AxisMarks(position: .leading) { _ in
                AxisGridLine().foregroundStyle(Paper.rule)
                AxisValueLabel().foregroundStyle(Paper.tertiary)
            }
        }
        .chartXAxis {
            // Only the labels that fit, so none run into each other at 900 pt (#9500).
            AxisMarks(values: series.axisLabels(width: width > 0 ? width : .infinity)) { _ in
                AxisValueLabel().foregroundStyle(Paper.tertiary)
            }
        }
        .onGeometryChange(for: Double.self) { Double($0.size.width) } action: { width = $0 }
        .chartOverlay { proxy in
            GeometryReader { geometry in
                if selection != nil, let picked, let plot = proxy.plotFrame, let x = proxy.position(forX: picked) {
                    // The picked bar's column, outlined in the accent (#8588).
                    let frame = geometry[plot]
                    let width = frame.width / CGFloat(max(series.bars.count, 1))
                    RoundedRectangle(cornerRadius: Paper.Radius.bar)
                        .strokeBorder(Paper.accent, lineWidth: 1.5)
                        .frame(width: width, height: frame.height)
                        .position(x: frame.minX + x, y: frame.midY)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
                Rectangle().fill(.clear).contentShape(Rectangle())
                    .onTapGesture { point in
                        guard let selection, let plot = proxy.plotFrame,
                              let bar = proxy.value(atX: point.x - geometry[plot].origin.x, as: String.self) else { return }
                        // A second click on the picked bar puts it down.
                        selection.wrappedValue = selection.wrappedValue == bar ? nil : bar
                    }
                    .onContinuousHover { phase in
                        switch phase {
                        case .active(let point):
                            guard let plot = proxy.plotFrame else { return }
                            hovered = proxy.value(atX: point.x - geometry[plot].origin.x, as: String.self)
                        case .ended:
                            hovered = nil
                        }
                    }
            }
        }
        .frame(height: height)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(series.summary(format))
    }

    private func tip(_ bar: BarSeries.Bar) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(bar.id).appText(.fine).foregroundStyle(Paper.secondary)
            Text(bar.valueText).appText(.supporting).fontWeight(.semibold).monospacedDigit().foregroundStyle(Paper.ink)
        }
        .padding(.horizontal, Paper.Space.s)
        .padding(.vertical, Paper.Space.xs)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule))
    }

    /// Show as Table: the bars as rows, the rule as the last row. It is as tall as its rows,
    /// and never less than the chart, so nothing is cut off and the page does not jump.
    private var table: some View {
        Grid(alignment: .leading, horizontalSpacing: Paper.Space.l, verticalSpacing: Paper.Space.xs) {
            GridRow {
                Text(series.barName)
                Text(series.valueName).gridColumnAlignment(.trailing)
            }
            .appText(.fine)
            .fontWeight(.semibold)
            .foregroundStyle(Paper.secondary)
            Divider().gridCellUnsizedAxes(.horizontal)
            ForEach(series.bars) { bar in
                GridRow {
                    Text(bar.id)
                    Text(bar.valueText).monospacedDigit()
                }
                .appText(.supporting)
                .foregroundStyle(Paper.ink)
            }
            if let rule = series.rule, let value = series.ruleValue {
                GridRow {
                    Text(rule.name)
                    Text(format(value)).monospacedDigit()
                }
                .appText(.supporting)
                .foregroundStyle(Paper.secondary)
            }
        }
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, minHeight: height, alignment: .topLeading)
    }
}

/// A chart's head: its title, and Show as Table (⌥⌘T while the chart has focus).
private struct ChartHead: View {
    let title: String
    @Binding var showsTable: Bool
    let isFocused: Bool

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            Text(title).appText(.label).foregroundStyle(Paper.ink)
            Spacer(minLength: 0)
            #if os(iOS)
            Button(showsTable ? "Show as Chart" : "Show as Table",
                   icon: showsTable ? "chart.bar" : "list.bullet.rectangle") { showsTable.toggle() }
                .buttonStyle(.paper)
            #else
            PaperIconButton(showsTable ? "Show as Chart" : "Show as Table",
                            icon: showsTable ? "chart.bar" : "list.bullet.rectangle",
                            shortcut: isFocused ? BarChart.tableShortcut : nil, isOn: showsTable) {
                showsTable.toggle()
            }
            .controlSize(.small)
            #endif
        }
    }
}

private extension View {
    /// A chart takes the keyboard: ← and → move between bars while `move` says they can.
    func chartKeys(focused: FocusState<Bool>.Binding, move: @escaping (Int) -> Bool) -> some View {
        focusable()
            .focusEffectDisabled()
            .focused(focused)
            .onKeyPress(.leftArrow) { move(-1) ? .handled : .ignored }
            .onKeyPress(.rightArrow) { move(1) ? .handled : .ignored }
    }
}

/// The bar under the pointer, by its x value.
private struct ChartHover: View {
    let proxy: ChartProxy
    @Binding var hovered: String?
    var selection: Binding<String?>?

    var body: some View {
        GeometryReader { geometry in
            Rectangle().fill(.clear).contentShape(Rectangle())
                .onTapGesture { point in
                    guard let selection, let plot = proxy.plotFrame,
                          geometry[plot].contains(point),
                          let bar = proxy.value(atX: point.x - geometry[plot].minX, as: String.self) else { return }
                    selection.wrappedValue = selection.wrappedValue == bar ? nil : bar
                }
                .onContinuousHover { phase in
                    switch phase {
                    case .active(let point):
                        guard let plot = proxy.plotFrame else { return }
                        hovered = proxy.value(atX: point.x - geometry[plot].origin.x, as: String.self)
                    case .ended:
                        hovered = nil
                    }
                }
        }
    }
}

/// The stacked bar chart (#8772, the Tokens chart of #8588): up to 3 parts in `chart.1`–
/// `chart.3`, stacked with a 2 pt gap and `radius.bar`, a legend above, a tip on hover, ← →
/// between bars, and Show as Table (⌥⌘T while it has focus; `chart.3` is under 3:1 on light
/// paper, so the legend and the table carry it). VoiceOver reads one element with a summary.
struct StackedBarChart: View {
    let series: StackedBarSeries
    @Environment(\.dynamicTypeSize) private var typeSize
    var height: CGFloat = 180

    @State private var showsTable: Bool
    @State private var hovered: String?
    @State private var picked: String?
    /// The plot's width, for how many x-axis labels fit (#9500).
    @State private var width: Double = 0
    @FocusState private var isFocused: Bool

    init(_ series: StackedBarSeries, height: CGFloat = 180, showsTable: Bool = false, picked: String? = nil) {
        self.series = series
        self.height = height
        _showsTable = State(initialValue: showsTable)
        _picked = State(initialValue: picked)
    }

    static let colours = [Paper.chart1, Paper.chart2, Paper.chart3]

    private var tipped: String? { hovered ?? picked }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            ChartHead(title: series.title, showsTable: $showsTable, isFocused: isFocused)
            legend
            if showsTable {
                #if os(iOS)
                ScrollView(.horizontal) { table }
                #else
                table
                #endif
            } else {
                chart
            }
        }
        .chartKeys(focused: $isFocused) { offset in
            guard !showsTable, !series.bars.isEmpty else { return false }
            picked = series.step(from: picked, by: offset)
            return true
        }
    }

    private var legend: some View {
        let layout = typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.xs))
            : AnyLayout(HStackLayout(spacing: Paper.Space.m))
        return layout {
            ForEach(Array(series.parts.enumerated()), id: \.offset) { index, part in
                HStack(spacing: Paper.Space.xs) {
                    RoundedRectangle(cornerRadius: Paper.Radius.bar).fill(Self.colours[index]).frame(width: 10, height: 10)
                    Text(part).appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private var chart: some View {
        Chart {
            ForEach(series.bars) { bar in
                ForEach(Array(bar.values.prefix(Self.colours.count).enumerated()), id: \.offset) { index, value in
                    BarMark(x: .value(series.barName, bar.id), y: .value(series.parts[index], value), width: .inset(1),
                            stacking: .standard)
                        .cornerRadius(Paper.Radius.bar)
                        .foregroundStyle(Self.colours[index])
                        .opacity(tipped == nil || tipped == bar.id ? 1 : 0.55)
                        .accessibilityLabel(bar.accessibilityLabel(part: index, parts: series.parts))
                }
            }
            if let tipped, let bar = series.bars.first(where: { $0.id == tipped }) {
                RuleMark(x: .value(series.barName, bar.id))
                    .foregroundStyle(.clear)
                    .accessibilityHidden(true)
                    .annotation(position: .top, spacing: Paper.Space.xs,
                                overflowResolution: .init(x: .fit(to: .chart), y: .fit(to: .chart))) {
                        tip(bar)
                    }
            }
        }
        .chartLegend(.hidden)
        .chartYAxis {
            AxisMarks(position: .leading) { value in
                AxisGridLine().foregroundStyle(Paper.rule)
                AxisValueLabel {
                    if let number = value.as(Double.self) { Text(series.format(number)) }
                }
                .foregroundStyle(Paper.tertiary)
            }
        }
        .chartXAxis {
            // Only the labels that fit (#9500), as the bar chart.
            AxisMarks(values: BarSeries.axisLabels(series.bars.map(\.id), width: width > 0 ? width : .infinity)) { _ in
                AxisValueLabel().foregroundStyle(Paper.tertiary)
            }
        }
        .onGeometryChange(for: Double.self) { Double($0.size.width) } action: { width = $0 }
        .chartOverlay {
            #if os(iOS)
            ChartHover(proxy: $0, hovered: $hovered, selection: $picked)
            #else
            ChartHover(proxy: $0, hovered: $hovered)
            #endif
        }
        .frame(height: height)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(series.summary())
    }

    private func tip(_ bar: StackedBarSeries.Bar) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(bar.id).appText(.fine).foregroundStyle(Paper.secondary)
            Text(series.format(bar.total)).appText(.supporting).fontWeight(.semibold).monospacedDigit().foregroundStyle(Paper.ink)
            Text(series.partsWords(bar)).appText(.fine).monospacedDigit().foregroundStyle(Paper.secondary)
        }
        .padding(.horizontal, Paper.Space.s)
        .padding(.vertical, Paper.Space.xs)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule))
    }

    /// Show as Table: a column per part and the total.
    private var table: some View {
        Grid(alignment: .leading, horizontalSpacing: Paper.Space.l, verticalSpacing: Paper.Space.xs) {
            GridRow {
                Text(series.barName)
                ForEach(series.parts, id: \.self) { Text($0).gridColumnAlignment(.trailing) }
                Text("Total").gridColumnAlignment(.trailing)
            }
            .appText(.fine)
            .fontWeight(.semibold)
            .foregroundStyle(Paper.secondary)
            Divider().gridCellUnsizedAxes(.horizontal)
            ForEach(series.bars) { bar in
                GridRow {
                    Text(bar.id)
                    ForEach(Array(bar.valueTexts.enumerated()), id: \.offset) { Text($0.element).monospacedDigit() }
                    Text(series.format(bar.total)).monospacedDigit()
                }
                .appText(.supporting)
                .foregroundStyle(Paper.ink)
            }
        }
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, minHeight: height, alignment: .topLeading)
    }
}

/// An allowance meter: it fills with what is used, and the words say what is left. The
/// accent, `tint.warning` from 80 %, `tint.failure` when out, always with an icon and words.
struct AllowanceMeter: View {
    let words: AllowanceMeterWords
    var width: CGFloat? = 240

    init(_ words: AllowanceMeterWords, width: CGFloat? = 240) {
        self.words = words
        self.width = width
    }

    /// In a wide window (#8775) the name is beside its meter; under 860 pt, or in a window that
    /// does not say, it is above.
    @Environment(\.windowIsNarrow) private var windowIsNarrow

    var body: some View {
        Group {
            if windowIsNarrow == false {
                HStack(alignment: .center, spacing: Paper.Space.m) {
                    name.frame(maxWidth: .infinity, alignment: .leading)
                    MeterTrack(words: words, width: width)
                }
            } else {
                VStack(alignment: .leading, spacing: Paper.Space.xs) {
                    name
                    MeterTrack(words: words, width: width)
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(words.title)
        .accessibilityValue(words.spoken)
    }

    private var name: some View {
        Text(words.title).appText(.supporting).foregroundStyle(Paper.ink)
    }
}

/// The meter's track, its fill and its icon and words: in an `AllowanceMeter`, and in a
/// `StatTile` with a limit. The accent, `tint.warning` from 80 % (or the level set),
/// `tint.failure` when out.
struct MeterTrack: View {
    let words: AllowanceMeterWords
    var width: CGFloat?

    private var tint: Color {
        switch words.level {
        case .normal: Paper.accent
        case .nearlyOut: StateTint.warning.color ?? Paper.accent
        case .out: StateTint.failure.color ?? Paper.accent
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Capsule()
                .fill(Paper.well)
                .overlay(alignment: .leading) {
                    GeometryReader { geometry in
                        Capsule().fill(tint).frame(width: geometry.size.width * words.fill)
                    }
                }
                .overlay(Capsule().strokeBorder(Paper.rule, lineWidth: 0.5))
                .frame(width: width, height: 6)
                .frame(maxWidth: width == nil ? .infinity : nil, alignment: .leading)
            HStack(spacing: Paper.Space.xs) {
                Image(icon: words.icon).glyph(size: 12).foregroundStyle(words.level == .normal ? Paper.secondary : tint)
                Text(words.left).appText(.fine).monospacedDigit()
                    .foregroundStyle(words.level == .normal ? Paper.secondary : tint)
            }
        }
    }
}
