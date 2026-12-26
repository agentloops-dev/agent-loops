import AgentsKitCore
import SwiftUI

// Velocity, Cycle time, Follow-on commits and Achievements in Reports (#8773, epic #8769; the #8588
// wireframes): the toolbar filter's project, or All projects. Each read sends the project, and
// the host answers with the PRs in the repos of that project's folders, so the Repo filter lists
// only the project's repos; All projects sends none, and the host counts every repo. A click on a
// bar picks it (an accent outline), and the tiles show it. The pages show the figures the web's
// VelocityCharts, CycleTimeCharts and FollowOnCharts showed (#10650), from the same reads.

/// The project a window's reports count: its name, and the id the host knows it by. A window of
/// a folder with no project has no id, and the host answers for that folder's Mac as before.
struct ReportProject: Equatable {
    let id: String?
    let name: String
    /// With no id, the window's folders on this Mac (#9501): Velocity and Cycle time count their
    /// repos alone, not every repo.
    var folders: [String]? = nil
}

/// What starts a read: a merge in the window's project (#9493: its count in `MergeCount`, not
/// every merge on the host nor a baseline change), or Try Again.
private struct Reading: Equatable {
    let project: ReportProject
    let merges: Int
    let attempt: Int

    @MainActor init(_ model: AppModel, project: ReportProject, attempt: Int) {
        self.project = project
        merges = model.work.merges.of(project: project.id)
        self.attempt = attempt
    }

    /// How long a read that a merge started waits for the next one (#9493), so a wave of
    /// merges is one read, not one a merge.
    static let settle: Duration = .seconds(2)

    /// Waits `settle` when a merge, not the page's opening or Try Again, started this read
    /// after `last`. False when a later merge or the page's closing cancelled the wait.
    func waitForMerges(after last: Reading?) async -> Bool {
        guard let last, last.project == project, last.attempt == attempt else { return true }
        try? await Task.sleep(for: Self.settle)
        return !Task.isCancelled
    }
}

/// A raised card with a rule around a page's chart, as the tiles have.
private extension View {
    func reportCard() -> some View {
        padding(Paper.Space.l)
            .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
    }
}

/// The filter bar: the locked project, the Repo filter, and the range on the right.
private struct ReportFilters: View {
    let project: ReportProject
    @Binding var repo: String
    let repos: [String]
    @Binding var range: UsageChart.Range

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            ReportProjectChip(name: project.name)
            RepositoryPicker(repo: $repo, options: RepositoryOption.options(repos))
                .fixedSize()
            Spacer(minLength: Paper.Space.s)
            Picker("Range", selection: $range) {
                ForEach(UsageChart.Range.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
        }
    }
}

/// The page's frame: the head, the filters, then the figures, or the progress wheel, or the
/// failure with Try Again; Last update at the head's trailing end (#9500).
private struct ReportPage<Content: View>: View {
    let title: String
    let scope: String
    let read: Date?
    let failed: Bool
    let hasHistory: Bool
    let couldNotRead: String
    let retry: () -> Void
    let filters: AnyView?
    let content: Content

    init(title: String, scope: String, read: Date?, failed: Bool, hasHistory: Bool, couldNotRead: String,
         retry: @escaping () -> Void, filters: AnyView? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.scope = scope
        self.read = read
        self.failed = failed
        self.hasHistory = hasHistory
        self.couldNotRead = couldNotRead
        self.retry = retry
        self.filters = filters
        self.content = content()
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.l) {
                ReportHead(title: title, scope: scope, read: failed ? nil : read)
                if let filters { filters }
                if failed, hasHistory, let read {
                    ChartReadFailureBanner(read: read, message: couldNotRead, retry: retry)
                }
                ChartLoadingOrFailure(failed: failed, hasHistory: hasHistory, message: couldNotRead, retry: retry) {
                    content
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(24)
        }
        .navigationTitle(title)
    }
}

// MARK: Velocity

struct ProjectVelocityPage: View {
    @Environment(AppModel.self) private var model
    let project: ReportProject

    /// What the page says when the read failed (#5972).
    static let couldNotRead = "Could not read velocity"

    @State private var history: VelocityHistory?
    @State private var read: Date?
    @State private var failed = false
    @State private var attempt = 0
    @State private var lastReading: Reading?
    @State private var range = ProjectReports.defaultRange
    @State private var repo = ""
    @State private var picked: String?
    /// Each repo's chart, for the tile's PRs by repo: made once per read and range (#9501), not in `body`.
    @State private var repoCharts: [(name: String, chart: VelocityChart)] = []

    private var repos: [String] { history.map(VelocityChart.repositories(in:)) ?? [] }

    /// What the repo charts are made from: a new read or another range makes them again.
    private struct RepoChartsAsk: Equatable {
        let read: Date?
        let range: UsageChart.Range
    }

    var body: some View {
        ReportPage(title: "Velocity",
                   scope: ProjectReports.scope(project: project.name, repos: repos.count, what: "pull requests merged"),
                   read: read, failed: failed, hasHistory: history != nil,
                   couldNotRead: Self.couldNotRead, retry: { attempt += 1 },
                   filters: AnyView(ReportFilters(project: project, repo: $repo, repos: repos, range: $range))) {
            if let history {
                figures(VelocityChart(history, range: range, repo: repo.isEmpty ? nil : repo))
            }
        }
        .onChange(of: range) { picked = nil }
        .onChange(of: repo) { picked = nil }
        .onChange(of: RepoChartsAsk(read: read, range: range), initial: true) {
            repoCharts = history.map { history in
                VelocityChart.repositories(in: history).map { key in
                    (name: VelocityChart.repoName(key), chart: VelocityChart(history, range: range, repo: key))
                }
            } ?? []
        }
        .task(id: Reading(model, project: project, attempt: attempt)) {
            let reading = Reading(model, project: project, attempt: attempt)
            guard await reading.waitForMerges(after: lastReading) else { return }
            lastReading = reading
            switch await readChart({ await model.velocityHistory(project: project.id, folders: project.folders) }) {
            case let .read(loaded, at):
                history = loaded
                read = at
                failed = false
            case .failed: failed = true
            case .cancelled: break
            }
        }
    }

    @ViewBuilder
    private func figures(_ chart: VelocityChart) -> some View {
        let bar = ProjectReports.picked(chart, picked)
        StatTileGrid {
            ForEach(ProjectReports.velocityTiles(chart, picked: bar, byRepo: byRepo(bar ?? chart.bars.last)),
                    id: \.key) { StatTile($0) }
        }
        if chart.isEmpty {
            ChartEmpty()
        } else {
            BarChart(ProjectReports.series(chart), selection: $picked, format: ProjectReports.figure)
                .reportCard()
            ReportShares(title: "PRs by repository",
                         rows: chart.shares.map { (name: $0.name, value: $0.merged.formatted(), count: nil) })
                .reportCard()
            Text(chart.revertsLine).appText(.fine).foregroundStyle(Paper.secondary)
        }
    }

    /// The bar's PRs in each repo, for its tile; none with a Repo picked.
    private func byRepo(_ bar: VelocityChart.Bar?) -> [(name: String, merged: Int)] {
        guard let bar, repo.isEmpty else { return [] }
        return repoCharts.map { repo in
            (name: repo.name, merged: repo.chart.bars.first { $0.stamp == bar.stamp }?.merged ?? 0)
        }
    }
}

// MARK: Cycle time and Follow-on commits

/// A report page of one chart that a merge or Try Again reads again (#9493): Cycle time and
/// Follow-on commits. The chart and the Repo filter's list are built once a read, range or
/// repo, not in each draw: a bar pick draws again and builds nothing.
private struct ChartReportPage<History: Sendable, Chart, Figures: View>: View {
    @Environment(AppModel.self) private var model
    let project: ReportProject
    let title: String
    /// What the page counts, for the scope line: "first commit to merge".
    let what: String
    let couldNotRead: String
    let load: @MainActor (AppModel, ReportProject) async -> History?
    let repositories: (History) -> [String]
    let makeChart: (History, UsageChart.Range, String?) -> Chart
    /// What else the chart is made from, such as Cycle time's breakdown: a new one builds it again.
    var options: AnyHashable = 0
    @ViewBuilder let figures: (Chart, Binding<String?>) -> Figures

    @State private var history: History?
    @State private var chart: Chart?
    @State private var repos: [String] = []
    @State private var read: Date?
    @State private var failed = false
    @State private var attempt = 0
    @State private var lastReading: Reading?
    @State private var range = ProjectReports.defaultRange
    @State private var repo = ""
    @State private var picked: String?

    var body: some View {
        ReportPage(title: title,
                   scope: ProjectReports.scope(project: project.name, repos: repos.count, what: what),
                   read: read, failed: failed, hasHistory: history != nil,
                   couldNotRead: couldNotRead, retry: { attempt += 1 },
                   filters: AnyView(ReportFilters(project: project, repo: $repo, repos: repos, range: $range))) {
            if let chart {
                figures(chart, $picked)
            }
        }
        .onChange(of: range) {
            picked = nil
            build()
        }
        .onChange(of: repo) {
            picked = nil
            build()
        }
        .onChange(of: options) { build() }
        .task(id: Reading(model, project: project, attempt: attempt)) {
            let reading = Reading(model, project: project, attempt: attempt)
            guard await reading.waitForMerges(after: lastReading) else { return }
            lastReading = reading
            switch await readChart({ await load(model, project) }) {
            case let .read(loaded, at):
                history = loaded
                repos = repositories(loaded)
                build()
                read = at
                failed = false
            case .failed: failed = true
            case .cancelled: break
            }
        }
    }

    /// The chart of the history read, for the range and repo picked.
    private func build() {
        chart = history.map { makeChart($0, range, repo.isEmpty ? nil : repo) }
    }
}

struct ProjectCycleTimePage: View {
    let project: ReportProject

    static let couldNotRead = "Could not read cycle time"

    /// The shares by level or by repository, as the web's By choice (#10650).
    @State private var breakdown: CycleTimeChart.Breakdown = .level

    var body: some View {
        ChartReportPage(project: project, title: "Cycle time", what: "first commit to merge",
                        couldNotRead: Self.couldNotRead,
                        load: { await $0.cycleTimeHistory(project: $1.id, folders: $1.folders) },
                        repositories: CycleTimeChart.repositories(in:),
                        makeChart: { [breakdown] in CycleTimeChart($0, range: $1, breakdown: breakdown, repo: $2) },
                        options: breakdown) { chart, picked in
            StatTileGrid {
                ForEach(ProjectReports.cycleTiles(chart, picked: ProjectReports.picked(chart, picked.wrappedValue)),
                        id: \.key) { StatTile($0) }
            }
            if chart.isEmpty {
                ChartEmpty()
            } else {
                BarChart(ProjectReports.series(chart), selection: picked, format: CycleTimeChart.words)
                    .reportCard()
                ReportShares(title: "Median cycle time", rows: chart.shares.map {
                    (name: $0.name, value: CycleTimeChart.words($0.value), count: ProjectReports.prs($0.count))
                }) {
                    Picker("By", selection: $breakdown) {
                        ForEach(CycleTimeChart.Breakdown.allCases) { Text($0.rawValue).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .fixedSize()
                }
                .reportCard()
                ForEach([chart.splitLine ?? CycleTimeChart.noSplitLine, chart.noStartLine ?? CycleTimeChart.noNoStartLine],
                        id: \.self) { line in
                    Text(line).appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
        }
    }
}

/// A card of rows under a chart: a name, its figure, and its PRs; the web's shares (#10650).
private struct ReportShares<Accessory: View>: View {
    let title: String
    let rows: [(name: String, value: String, count: String?)]
    @ViewBuilder let accessory: () -> Accessory

    init(title: String, rows: [(name: String, value: String, count: String?)],
         @ViewBuilder accessory: @escaping () -> Accessory = { EmptyView() }) {
        self.title = title
        self.rows = rows
        self.accessory = accessory
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            HStack {
                Text(title).appText(.fine).foregroundStyle(Paper.secondary)
                Spacer(minLength: Paper.Space.s)
                accessory()
            }
            ForEach(rows, id: \.name) { row in
                HStack(alignment: .firstTextBaseline) {
                    Text(row.name)
                    Spacer(minLength: Paper.Space.l)
                    Text(row.value).monospacedDigit()
                    if let count = row.count {
                        Text(count).monospacedDigit().foregroundStyle(Paper.secondary)
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

/// Reports ▸ Follow-on commits (#10448; the web's Activity page, #10090): the commits added to a
/// merged PR after it opened, a mean a bar, with P50, P85 and P95, and the PRs by how many they
/// had. All projects is a project with no id and no folders: the host counts every repo.
struct FollowOnPage: View {
    let project: ReportProject

    static let couldNotRead = "Could not read follow-on commits"

    var body: some View {
        ChartReportPage(project: project, title: "Follow-on commits", what: "commits added after a PR opened",
                        couldNotRead: Self.couldNotRead,
                        load: { await $0.followOnHistory(project: $1.id, folders: $1.folders) },
                        repositories: FollowOnChart.repositories(in:),
                        makeChart: { FollowOnChart($0, range: $1, repo: $2) }) { chart, picked in
            StatTileGrid {
                ForEach(ProjectReports.followOnTiles(chart, picked: ProjectReports.picked(chart, picked.wrappedValue)),
                        id: \.key) { StatTile($0) }
            }
            if chart.isEmpty {
                ChartEmpty()
            } else {
                BarChart(ProjectReports.series(chart), selection: picked, format: FollowOnChart.words)
                    .reportCard()
                Self.split(chart).reportCard()
                Text("Follow-on commits are the commits added to a PR after it opened. A PR that needed none has 0.")
                    .appText(.fine).foregroundStyle(Paper.secondary)
            }
        }
    }

    /// The PRs by how many follow-on commits they had: 0, 1, 2, 3, 4 or more.
    private static func split(_ chart: FollowOnChart) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            Text("PRs by follow-on commits").appText(.fine).foregroundStyle(Paper.secondary)
            ForEach(chart.split) { split in
                HStack(alignment: .firstTextBaseline) {
                    Text(split.name)
                    Spacer(minLength: Paper.Space.l)
                    Text(chart.shareWords(split)).monospacedDigit().foregroundStyle(Paper.secondary)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

// MARK: Achievements

/// Achievements in a project's window: the project's figures for the last 7 days, then each
/// achievement as a card, earned ones with the accent icon and the day, the rest with a dashed
/// edge and how to earn it. Achievements are the person's first steps, earned once.
struct ProjectAchievementsPage: View {
    @Environment(AppModel.self) private var model
    let project: ReportProject

    @State private var projectMultiplier: DaemonAPI.Multiplier?
    @State private var projectRead: Date?
    @State private var failed = false
    @State private var attempt = 0
    @State private var lastReading: Reading?

    /// A folder's own window shows the Mac's figures, as the app-wide page does, as they are
    /// heard; a project's window its project's, read.
    private var multiplier: DaemonAPI.Multiplier? { project.id == nil ? model.work.multiplier : projectMultiplier }
    private var read: Date? { project.id == nil ? model.work.multiplierReadAt : projectRead }

    private let columns = [GridItem(.flexible(), spacing: Paper.Space.m), GridItem(.flexible(), spacing: Paper.Space.m)]

    var body: some View {
        ReportPage(title: "Achievements",
                   scope: "\(project.name) · \(ProjectReports.earnedWords(model.work.achievements))",
                   read: read, failed: project.id == nil ? multiplier == nil : failed, hasHistory: multiplier != nil,
                   couldNotRead: "Could not read this project’s figures", retry: { attempt += 1 }) {
            StatTileGrid {
                ForEach(ProjectReports.achievementTiles(multiplier), id: \.key) { StatTile($0) }
            }
            LazyVGrid(columns: columns, alignment: .leading, spacing: Paper.Space.m) {
                let achievements = model.work.achievements ?? Achievements()
                ForEach(achievements.ordered.map { $0.achievement }) { achievement in
                    ProjectAchievementCard(achievement: achievement, at: achievements.at(achievement))
                }
            }
            Text("Achievements are yours: each is earned once, in any project.")
                .appText(.fine).foregroundStyle(Paper.secondary)
        }
        .task(id: Reading(model, project: project, attempt: attempt)) {
            guard let id = project.id else {
                // A folder's own window shows the Mac's figures as they are heard; Try Again asks.
                if attempt > 0 { await model.refreshMultiplier() }
                return
            }
            let reading = Reading(model, project: project, attempt: attempt)
            guard await reading.waitForMerges(after: lastReading) else { return }
            lastReading = reading
            switch await readChart({ await model.projectMultiplier(project: id) }) {
            case let .read(loaded, at):
                projectMultiplier = loaded
                projectRead = at
                failed = false
            case .failed: failed = true
            case .cancelled: break
            }
        }
    }
}
