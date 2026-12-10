import AgentsKitCore
import AppKit
import SwiftUI

/// Reports ▸ Cost in a project's window (#8772, wireframes #8588): Spend, Tokens and Time of
/// this project only. Alex (2026-12-09): a project window never adds up across projects, so the
/// filter bar starts with the project as a locked chip, "By" is Folder · Runtime · Feature ·
/// Epic, and the Today tile says the daily limit for all projects is on Status. Welcome keeps
/// the app-wide Cost (`CostView`).
///
/// Read-only. Under 860 pt, Folder and Runtime go into More and the charts show 14 days.
struct ProjectCostView: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    @State private var range: DaemonAPI.ReportRange = .month
    @State private var folder: String?
    @State private var runtime: String?
    @State private var by: ProjectCost.By = .folder
    @State private var cost: ProjectCost?
    /// The last update failed: the last values stay, with their age.
    @State private var failed = false
    @State private var loading = false
    @State private var read: Date?
    @State private var narrow = false
    @State private var exportProblem: String?

    private var project: WorkList.Project { model.workProject(of: window) }
    private var keys: [FolderKey] { window.project.map(model.folders(of:)) ?? [window.key] }

    /// What a read depends on: a change reads again.
    private struct Ask: Equatable {
        let project: String
        let folders: [String]
        let range: DaemonAPI.ReportRange
        let folder: String?
        let runtime: String?
    }

    private var ask: Ask {
        Ask(project: project.id, folders: keys.map(\.stored).sorted(), range: range, folder: folder, runtime: runtime)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: Paper.Space.m) {
                Picker("Show", selection: tab) {
                    ForEach(CostTab.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
                Spacer(minLength: 0)
                if loading, cost != nil {
                    Text("Updating…").appText(.fine).foregroundStyle(Paper.secondary)
                } else if let read {
                    LastUpdateText(read: read)
                }
            }
            .padding([.horizontal, .top], 24)
            ScrollView {
                VStack(alignment: .leading, spacing: Paper.Space.l) {
                    heading
                    filterBar
                    if failed {
                        PaneBanner(tone: .failure, symbol: "xmark.circle",
                                   "Couldn’t read this project’s cost. The figures below are from the last update.") {
                            Button("Try Again") { Task { await load() } }
                        }
                    }
                    content
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(24)
            }
        }
        .onGeometryChange(for: Bool.self) { $0.size.width < CGFloat(StatTileWords.narrowWidth) } action: { narrow = $0 }
        .navigationTitle("Cost")
        .toolbar {
            ToolbarItem {
                Button("Export CSV", icon: "square.and.arrow.up") { Task { await export() } }
                    .help("Export CSV")
                    .paperToolbarButton()
            }
            .paperToolbarBackground()
        }
        .task(id: ask) { await load() }
        .heldProblem("Dragon Rider cannot export cost", problem: { exportProblem }, dismiss: { exportProblem = nil })
    }

    private var tab: Binding<CostTab> {
        Binding(get: { model.costTab ?? .spend }, set: { model.sidebarItem = $0.item; window.pick = $0.item })
    }

    private func load() async {
        loading = true
        defer { loading = false }
        let asked = ask
        let answers = await model.projectUsage(project, keys: keys, range: range, folder: folder, runtime: runtime)
        guard !Task.isCancelled, asked == ask else { return }
        if let answers {
            cost = ProjectCost(range: range, machines: answers)
            failed = false
            read = Date()
        } else {
            failed = true
        }
    }

    private func export() async {
        let answers = await model.projectUsage(project, keys: keys, range: range, folder: folder, runtime: runtime,
                                               exportCSV: true) ?? []
        exportProblem = CostExport.save(answers.compactMap(\.usage.csv), name: "\(project.name) cost.csv")
    }

    // MARK: Head

    private var heading: some View {
        let machines = Set(keys.map(\.host)).count
        let folders = keys.count == 1 ? "1 folder" : "\(keys.count) folders"
        let on = machines == 1 ? "1 machine" : "\(machines) machines"
        return HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Text((model.costTab ?? .spend).title).appText(.title).fontWeight(.semibold).foregroundStyle(Paper.ink)
            Text("\(project.name) · \(folders) · \(on)").appText(.fine).foregroundStyle(Paper.secondary)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    /// The project, locked; Folder and Runtime (in More when narrow); the range.
    private var filterBar: some View {
        HStack(spacing: Paper.Space.s) {
            projectChip
            if narrow {
                Menu {
                    folderItems
                    Divider()
                    runtimeItems
                } label: {
                    PaperMenuLabel(folder == nil && runtime == nil ? "More" : "More (filtered)")
                }
                .paperMenu()
            } else {
                Menu { folderItems } label: { PaperMenuLabel(folderTitle) }.paperMenu()
                Menu { runtimeItems } label: { PaperMenuLabel(runtimeTitle) }.paperMenu()
            }
            Spacer(minLength: 0)
            Picker("Range", selection: $range) {
                Text("D").tag(DaemonAPI.ReportRange.day).help("Last 24 hours")
                Text("W").tag(DaemonAPI.ReportRange.week).help("Last 7 days")
                Text("M").tag(DaemonAPI.ReportRange.month).help("Last 30 days")
                Text("3M").tag(DaemonAPI.ReportRange.threeMonths).help("Last 90 days")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
        }
    }

    private var projectChip: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "folder").glyph(size: 12)
            Text(project.name)
            Image(icon: "lock").glyph(size: 11)
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .paperPill()
        .helpTag("Only \(project.name). Another project’s reports are in its own window.")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Project \(project.name), locked. Another project’s reports are in its own window.")
    }

    private var folderTitle: String {
        guard let folder else { return "All folders" }
        return cost?.folders.first { $0.name == folder }?.title ?? folder
    }

    private var runtimeTitle: String { runtime.map(UsageChart.runtimeName) ?? "All runtimes" }

    @ViewBuilder
    private var folderItems: some View {
        Picker("Folder", selection: $folder) {
            Text("All folders").tag(String?.none)
            ForEach(cost?.folders ?? []) { Text($0.title).tag(Optional($0.name)) }
        }
        .pickerStyle(.inline)
    }

    @ViewBuilder
    private var runtimeItems: some View {
        Picker("Runtime", selection: $runtime) {
            Text("All runtimes").tag(String?.none)
            ForEach(cost?.runtimes ?? [], id: \.self) { Text(UsageChart.runtimeName($0)).tag(Optional($0)) }
        }
        .pickerStyle(.inline)
    }

    // MARK: Content

    @ViewBuilder
    private var content: some View {
        if let cost {
            if cost.isEmpty, folder == nil, runtime == nil {
                ContentUnavailableView("Nothing used in \(project.name)", icon: SettingsPane.spending.symbol,
                                       description: Text("What \(project.name)’s sessions cost shows here. Nothing was used in the \(cost.rangeWords.lowercased())."))
                    .frame(maxWidth: .infinity, minHeight: 240)
            } else {
                switch model.costTab ?? .spend {
                case .spend: spend(cost)
                case .tokens: tokens(cost)
                case .time: time(cost)
                }
            }
        } else if failed {
            EmptyView()
        } else {
            placeholder
        }
    }

    /// First load: the shape of the tiles and the chart.
    private var placeholder: some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            StatTileGrid {
                ForEach(0..<4, id: \.self) { _ in StatTile(key: "Reading…", value: "—") }
            }
            card { Color.clear.frame(height: 200) }
        }
        .redacted(reason: .placeholder)
        .accessibilityLabel("Reading this project’s cost")
    }

    private func tiles(_ words: [StatTileWords]) -> some View {
        StatTileGrid {
            ForEach(words, id: \.key) { StatTile($0) }
        }
    }

    private func card<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        content()
            .padding(Paper.Space.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
    }

    private func note(_ words: String?) -> some View {
        Group {
            if let words { Text(words).appText(.fine).foregroundStyle(Paper.secondary) }
        }
    }

    private func spend(_ cost: ProjectCost) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            tiles(cost.spendTiles(project: project.name, allProjects: allProjects))
            card {
                VStack(alignment: .leading, spacing: Paper.Space.s) {
                    BarChart(cost.spendSeries(narrow: narrow), format: cost.moneyWords)
                    note(cost.unpricedWords)
                    if cost.hasOtherCurrencies {
                        note("In \(cost.currency) only: \(project.name) also spent in other currencies, not added in.")
                    }
                }
            }
            card { byList(cost) }
        }
    }

    private func tokens(_ cost: ProjectCost) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            tiles(cost.tokenTiles(project: project.name, allProjects: model.costState.flatMap {
                ProjectCost.allProjectsTokenWords(tokensToday: $0.tokensToday, dailyTokens: $0.limits.dailyTokens)
            }))
            card {
                VStack(alignment: .leading, spacing: Paper.Space.s) {
                    StackedBarChart(cost.tokenSeries(narrow: narrow))
                    note(cost.cacheReadWords)
                }
            }
        }
    }

    private func time(_ cost: ProjectCost) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            tiles(cost.timeTiles(project: project.name))
            card { BarChart(cost.timeSeries(narrow: narrow), format: { ProjectCost.hoursWords($0 * 3600) }) }
        }
    }

    /// The daily limit for every project, which is on Status (#8588): words, never a meter here.
    private var allProjects: String? {
        guard let state = model.costState else { return nil }
        return ProjectCost.allProjectsWords(today: state.today, daily: state.limits.daily)
    }

    /// "By": Folder · Runtime · Feature · Epic, each line with its share of the range.
    private func byList(_ cost: ProjectCost) -> some View {
        let shares = cost.shares(by: by)
        return VStack(alignment: .leading, spacing: Paper.Space.s) {
            HStack {
                Text("By").appText(.label).foregroundStyle(Paper.ink)
                Spacer(minLength: 0)
                Picker("By", selection: $by) {
                    ForEach(ProjectCost.By.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
            }
            if shares.isEmpty {
                Text("Nothing spent in the \(cost.rangeWords.lowercased()).").appText(.fine).foregroundStyle(Paper.secondary)
            } else {
                Grid(alignment: .leading, horizontalSpacing: Paper.Space.m, verticalSpacing: Paper.Space.xs) {
                    ForEach(shares) { share in
                        GridRow {
                            Text(share.name).lineLimit(1).foregroundStyle(Paper.ink)
                            Text(share.part.formatted(.percent.precision(.fractionLength(0))))
                                .monospacedDigit().foregroundStyle(Paper.secondary)
                                .gridColumnAlignment(.trailing)
                            Text(share.amount.money(in: cost.currency))
                                .monospacedDigit().foregroundStyle(Paper.ink)
                                .gridColumnAlignment(.trailing)
                        }
                        .appText(.supporting)
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel("\(share.name), \(share.amount.money(in: cost.currency)), "
                            + share.part.formatted(.percent.precision(.fractionLength(0))))
                    }
                }
                .textSelection(.enabled)
            }
        }
    }
}
