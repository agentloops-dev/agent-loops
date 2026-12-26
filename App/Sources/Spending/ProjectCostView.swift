import AgentsKitCore
import AppKit
import SwiftUI

/// Reports ▸ Cost of one project (#8772, wireframes #8588; #10016): Spend, Tokens and Time of
/// this project only. Alex (2026-12-09): a project's Cost never adds up across projects, so the
/// filter bar is the project as a locked chip and the range. Alex (2026-12-24, #10459): no
/// Folder or Runtime filter and no "By" list; Time is by kind. All projects is the app-wide Cost
/// (`CostView`).
///
/// Read-only. Under 860 pt the charts show 14 days.
struct ProjectCostView: View {
    @Environment(AppModel.self) private var model
    /// The window's project filter (#10016). Its Reports page keeps the tab and draws the daily
    /// limit above, so the Today tile does not point elsewhere.
    let filter: ProjectWindowKey
    /// The tab on show, kept by the Reports page.
    let tab: Binding<CostTab>

    init(filter: ProjectWindowKey, tab: Binding<CostTab>) {
        self.filter = filter
        self.tab = tab
    }

    /// The range every report keeps (#10522).
    @AppStorage(ReportRangeChoice.key, store: WindowDefaults.store) private var range = ReportRangeChoice.standard
    @State private var cost: ProjectCost?
    /// The last update failed: the last values stay, with their age.
    @State private var failed = false
    @State private var loading = false
    @State private var read: Date?
    @State private var narrow = false
    @State private var exportProblem: String?

    private var project: WorkList.Project { model.workProject(of: filter) }

    private var keys: [FolderKey] { model.folders(of: filter) }

    /// The tab on show.
    private var shown: CostTab { tab.wrappedValue }

    /// What a read depends on: a change reads again.
    private struct Ask: Equatable {
        let project: String
        let folders: [String]
        let range: DaemonAPI.ReportRange
    }

    /// What each machine last said it spent: a change reads again.
    private struct Spent: Equatable {
        let mac: DaemonAPI.CostState?
        let servers: [MachineRef: DaemonAPI.CostState]
    }

    private var ask: Ask {
        Ask(project: project.id, folders: keys.map(\.stored).sorted(), range: range)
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
        // What a machine spent moved (cost/changed, #9501): read again, so Today and the newest
        // bar do not go stale while the page is open. A burst is one read.
        .task(id: Spent(mac: model.costState, servers: model.serverCosts)) {
            guard cost != nil else { return }
            try? await Task.sleep(for: .seconds(2))
            guard !Task.isCancelled else { return }
            await load()
        }
        .heldProblem("Dragon Rider cannot export cost", problem: { exportProblem }, dismiss: { exportProblem = nil })
    }

    private func load() async {
        loading = true
        defer { loading = false }
        let asked = ask
        let answers = await model.projectUsage(project, keys: keys, range: range)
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
        let answers = await model.projectUsage(project, keys: keys, range: range, exportCSV: true) ?? []
        exportProblem = CostExport.save(answers.compactMap(\.usage.csv), name: "\(project.name) cost.csv")
    }

    // MARK: Head

    private var heading: some View {
        let machines = Set(keys.map(\.host)).count
        let folders = keys.count == 1 ? "1 folder" : "\(keys.count) folders"
        let on = machines == 1 ? "1 machine" : "\(machines) machines"
        // Last update at the head's trailing end, as Velocity and Cycle time have it (#9500).
        return ReportHead(title: shown.title, scope: "\(project.name) · \(folders) · \(on)",
                          read: read, updating: loading && cost != nil)
    }

    /// The project, locked; the range.
    private var filterBar: some View {
        HStack(spacing: Paper.Space.s) {
            ReportProjectChip(name: project.name)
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

    // MARK: Content

    @ViewBuilder
    private var content: some View {
        if let cost {
            if cost.isEmpty {
                ContentUnavailableView("Nothing used in \(project.name)", icon: SettingsPane.spending.symbol,
                                       description: Text("What \(project.name)’s sessions cost shows here. Nothing was used in the \(cost.rangeWords.lowercased())."))
                    .frame(maxWidth: .infinity, minHeight: 240)
            } else {
                switch shown {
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
            tiles(cost.timeTiles())
            card { StackedBarChart(cost.timeSeries(narrow: narrow), colours: TimeKind.allCases.map(\.style)) }
        }
    }

    /// The daily limit for every project (#8588): words, never a meter here. The Reports page draws
    /// the limit's card above the page (#10016), so the words point nowhere.
    private var allProjects: String? {
        guard let state = model.costState else { return nil }
        return ProjectCost.allProjectsWords(today: state.today, daily: state.limits.daily, onStatus: false)
    }
}
