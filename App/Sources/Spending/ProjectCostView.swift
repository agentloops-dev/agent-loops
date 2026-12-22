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
    /// What the page counts: a project window's project, or the main window's project filter.
    let scope: Scope

    /// A project window's, whose pick is the tab; or the main window's filter (#10016), whose
    /// Reports page keeps the tab and draws the daily limit above, so the Today tile does not point to Status.
    enum Scope {
        case window(FolderWindowState)
        case filter(ProjectWindowKey, tab: Binding<CostTab>)
    }

    init(window: FolderWindowState) { scope = .window(window) }

    init(filter: ProjectWindowKey, tab: Binding<CostTab>) { scope = .filter(filter, tab: tab) }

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

    private var project: WorkList.Project {
        switch scope {
        case .window(let window): model.workProject(of: window)
        case .filter(let filter, _): model.workProject(of: filter)
        }
    }

    private var keys: [FolderKey] {
        switch scope {
        case .window(let window): window.project.map(model.folders(of:)) ?? [window.key]
        case .filter(let filter, _): model.folders(of: filter)
        }
    }

    /// The tab on show.
    private var shown: CostTab { tab.wrappedValue }

    /// What a read depends on: a change reads again.
    private struct Ask: Equatable {
        let project: String
        let folders: [String]
        let range: DaemonAPI.ReportRange
        let folder: String?
        let runtime: String?
    }

    /// What each machine last said it spent: a change reads again.
    private struct Spent: Equatable {
        let mac: DaemonAPI.CostState?
        let servers: [MachineRef: DaemonAPI.CostState]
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

    private var tab: Binding<CostTab> {
        switch scope {
        case .window(let window):
            Binding(get: { model.costTab ?? .spend }, set: { model.sidebarItem = $0.item; window.pick = $0.item })
        case .filter(_, let tab): tab
        }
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
        // Last update at the head's trailing end, as Velocity and Cycle time have it (#9500).
        return ReportHead(title: shown.title, scope: "\(project.name) · \(folders) · \(on)",
                          read: read, updating: loading && cost != nil)
    }

    /// The project, locked; Folder and Runtime (in More when narrow); the range.
    private var filterBar: some View {
        HStack(spacing: Paper.Space.s) {
            ReportProjectChip(name: project.name)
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
    /// The main window draws the limit's card above the page (#10016), so the words point nowhere.
    private var allProjects: String? {
        guard let state = model.costState else { return nil }
        let onStatus = if case .window = scope { true } else { false }
        return ProjectCost.allProjectsWords(today: state.today, daily: state.limits.daily, onStatus: onStatus)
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
                        // A GridRow is no view of its own: a modifier on it goes to each cell, so
                        // VoiceOver read the line once per cell (#9499). The name cell reads the
                        // whole line, and the figures are hidden from it.
                        GridRow {
                            Text(share.name).lineLimit(1).foregroundStyle(Paper.ink)
                                .accessibilityElement(children: .ignore)
                                .accessibilityLabel(share.accessibilityLabel(in: cost.currency))
                            Text(share.partWords)
                                .monospacedDigit().foregroundStyle(Paper.secondary)
                                .gridColumnAlignment(.trailing)
                                .accessibilityHidden(true)
                            Text(share.amount.money(in: cost.currency))
                                .monospacedDigit().foregroundStyle(Paper.ink)
                                .gridColumnAlignment(.trailing)
                                .accessibilityHidden(true)
                        }
                        .appText(.supporting)
                    }
                }
                .textSelection(.enabled)
            }
        }
    }
}
