import AgentsKitCore
import SwiftUI
import UIKit

struct RemoteProjectCostPage: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dynamicTypeSize) private var typeSize

    let project: ProjectWindowKey
    let name: String

    private enum Metric: String, CaseIterable {
        case spend = "Spend"
        case tokens = "Tokens"
        case time = "Time"
    }

    private struct Read: Equatable {
        let range: DaemonAPI.ReportRange
        let update: Date?
        let offline: Bool
        let attempt: Int
    }

    @State private var range: DaemonAPI.ReportRange = .month
    @State private var metric: Metric = .spend
    @State private var by: ProjectCost.By = .folder
    @State private var picked: String?
    @State private var cost: ProjectCost?
    @State private var read: Date?
    @State private var failed = false
    @State private var loading = false
    @State private var attempt = 0

    private var phone: Bool { UIDevice.current.userInterfaceIdiom == .phone }

    private var request: Read {
        Read(range: range, update: model.work.costStateReadAt, offline: model.isStale, attempt: attempt)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.l) {
                filters
                if typeSize.isAccessibilitySize {
                    metricPicker.pickerStyle(.menu)
                } else {
                    metricPicker.pickerStyle(.segmented)
                }
                status
                if let cost, cost.range != range { note("Showing the previous range, \(cost.rangeWords.lowercased()).") }
                content
            }
            .frame(maxWidth: CGFloat(StatTileWords.narrowWidth), alignment: .leading)
            .padding(Paper.Space.l)
            .frame(maxWidth: .infinity)
        }
        .navigationTitle("Cost")
        .toolbarTitleDisplayMode(.inline)
        .paperGround()
        .environment(\.windowIsNarrow, phone)
        .shows([.costs])
        .task(id: request) { await load(request) }
        .onChange(of: metric) { picked = nil }
    }

    private var metricPicker: some View {
        Picker("Measure", selection: $metric) {
            ForEach(Metric.allCases, id: \.self) { Text($0.rawValue).tag($0) }
        }
    }

    private var filters: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Paper.Space.s) {
                ReportProjectChip(name: name)
                if metric == .spend { grouping }
                rangeMenu
            }
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                ReportProjectChip(name: name)
                if metric == .spend { grouping }
                rangeMenu
            }
        }
    }

    private var grouping: some View {
        Menu {
            Button("Folder") { by = .folder }
            Button("Runtime") { by = .runtime }
            if phone {
                Menu("More") { featureAndEpic }
            } else {
                featureAndEpic
            }
        } label: {
            PaperMenuLabel("By: \(by.title)")
        }
    }

    @ViewBuilder private var featureAndEpic: some View {
        Button("Feature") { by = .feature }
        Button("Epic") { by = .epic }
    }

    private var rangeMenu: some View {
        Menu {
            Picker("Range", selection: $range) {
                Text("Last 7 days").tag(DaemonAPI.ReportRange.week)
                Text("Last 30 days").tag(DaemonAPI.ReportRange.month)
                Text("Last 90 days").tag(DaemonAPI.ReportRange.threeMonths)
            }
        } label: {
            PaperMenuLabel(rangeWords)
        }
    }

    private var rangeWords: String {
        switch range {
        case .day: "Last 24 hours"
        case .week: "Last 7 days"
        case .month: "Last 30 days"
        case .threeMonths: "Last 90 days"
        }
    }

    @ViewBuilder private var status: some View {
        if model.isStale {
            PaneBanner(tone: .neutral, symbol: "icloud.slash", "Offline. Connect to read this project’s cost.")
            if let read { LastUpdateText(read: read) }
        } else {
            ChartReadHead(read: read, failed: failed, updating: loading, hasHistory: cost != nil,
                          message: "Could not read cost for \(name)") { attempt += 1 }
            if failed, cost == nil {
                PaneBanner(tone: .failure, symbol: "xmark.circle", "Could not read cost for \(name).") {
                    Button("Try Again") { attempt += 1 }
                }
            }
        }
    }

    @ViewBuilder private var content: some View {
        if let cost {
            if cost.isEmpty {
                PageEmpty("Nothing used in \(name)", icon: "chart-column",
                          line: "No session usage in the \(cost.rangeWords.lowercased()).")
            } else {
                if phone, cost.range != .week { note("The chart shows the last 14 days.") }
                figures(cost)
            }
        } else if !failed, !model.isStale {
            PageFirstLoad(.tiles(4), reading: "Reading cost for \(name)…")
            PageFirstLoad(.bars, reading: "Reading the chart…")
        }
    }

    @ViewBuilder private func figures(_ cost: ProjectCost) -> some View {
        switch metric {
        case .spend:
            tiles(cost.spendTiles(project: name, allProjects: "Daily limit is on Status"))
            BarChart(cost.spendSeries(narrow: phone), selection: $picked, format: cost.moneyWords)
            if let words = cost.unpricedWords { note(words) }
            if cost.hasOtherCurrencies { note("The chart shows \(cost.currency). \(name) also spent in other currencies.") }
            ForEach(cost.shares(by: by)) { share in
                LabeledContent(share.name, value: "\(share.amount.money(in: cost.currency)) · \(share.partWords)")
                    .appText(.supporting)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(share.accessibilityLabel(in: cost.currency))
            }
        case .tokens:
            tiles(cost.tokenTiles(project: name, allProjects: nil))
            StackedBarChart(cost.tokenSeries(narrow: phone))
        case .time:
            tiles(cost.timeTiles(project: name))
            BarChart(cost.timeSeries(narrow: phone), selection: $picked) { ProjectCost.hoursWords($0 * 3600) }
        }
    }

    private func tiles(_ values: [StatTileWords]) -> some View {
        Group {
            if typeSize.isAccessibilitySize {
                VStack(spacing: Paper.Space.s) {
                    ForEach(values, id: \.key) { StatTile($0) }
                }
            } else {
                StatTileGrid {
                    ForEach(values, id: \.key) { StatTile($0) }
                }
            }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).appText(.fine).foregroundStyle(Paper.secondary)
    }

    private func load(_ asked: Read) async {
        guard !asked.offline else {
            loading = false
            failed = false
            return
        }
        loading = true
        failed = false
        let result = await readChart { await model.projectCost(project, range: asked.range) }
        guard !Task.isCancelled, asked == request else { return }
        loading = false
        applyChartRead(result, history: &cost, read: &read, failed: &failed)
        if case .read = result { picked = nil }
    }
}
