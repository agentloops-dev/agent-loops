import AgentsKitCore
import SwiftUI

// Velocity, Cycle time and Achievements in a project's window (#8773, epic #8769; the #8588
// wireframes): only the window's project, never every project. Each read sends the project, and
// the host answers with the PRs in the repos of that project's folders, so the Repo filter lists
// only the project's repos. A click on a bar picks it (an accent outline), and the tiles show it.

/// The project a window's reports count: its name, and the id the host knows it by. A window of
/// a folder with no project has no id, and the host answers for that folder's Mac as before.
struct ReportProject: Equatable {
    let id: String?
    let name: String
    /// With no id, the window's folders on this Mac (#9501): Velocity and Cycle time count their
    /// repos alone, not every repo.
    var folders: [String]? = nil
}

/// What starts a read: a change of `refresh` (a merge moves the Multiplier), or Try Again.
private struct Reading<Refresh: Equatable>: Equatable {
    let refresh: Refresh
    let attempt: Int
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
/// failure with Try Again; Last update at the foot.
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
                ReportHead(title: title, scope: scope)
                if let filters { filters }
                if failed, hasHistory, let read {
                    ChartReadFailureBanner(read: read, message: couldNotRead, retry: retry)
                }
                ChartLoadingOrFailure(failed: failed, hasHistory: hasHistory, message: couldNotRead, retry: retry) {
                    content
                }
                if let read, !failed {
                    LastUpdateText(read: read)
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

    @State private var history: VelocityHistory?
    @State private var read: Date?
    @State private var failed = false
    @State private var attempt = 0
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
                   couldNotRead: VelocityChartsSection<Int>.couldNotRead, retry: { attempt += 1 },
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
        .task(id: Reading(refresh: model.work.multiplier, attempt: attempt)) {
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

// MARK: Cycle time

struct ProjectCycleTimePage: View {
    @Environment(AppModel.self) private var model
    let project: ReportProject

    @State private var history: CycleTimeHistory?
    @State private var read: Date?
    @State private var failed = false
    @State private var attempt = 0
    @State private var range = ProjectReports.defaultRange
    @State private var repo = ""
    @State private var picked: String?

    private var repos: [String] { history.map(CycleTimeChart.repositories(in:)) ?? [] }

    var body: some View {
        ReportPage(title: "Cycle time",
                   scope: ProjectReports.scope(project: project.name, repos: repos.count, what: "first commit to merge"),
                   read: read, failed: failed, hasHistory: history != nil,
                   couldNotRead: CycleTimeChartsSection<Int>.couldNotRead, retry: { attempt += 1 },
                   filters: AnyView(ReportFilters(project: project, repo: $repo, repos: repos, range: $range))) {
            if let history {
                figures(CycleTimeChart(history, range: range, breakdown: .level, repo: repo.isEmpty ? nil : repo))
            }
        }
        .onChange(of: range) { picked = nil }
        .onChange(of: repo) { picked = nil }
        .task(id: Reading(refresh: model.work.multiplier, attempt: attempt)) {
            switch await readChart({ await model.cycleTimeHistory(project: project.id, folders: project.folders) }) {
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
    private func figures(_ chart: CycleTimeChart) -> some View {
        StatTileGrid {
            ForEach(ProjectReports.cycleTiles(chart, picked: ProjectReports.picked(chart, picked)), id: \.key) { StatTile($0) }
        }
        if chart.isEmpty {
            ChartEmpty()
        } else {
            BarChart(ProjectReports.series(chart), selection: $picked, format: CycleTimeChart.words)
                .reportCard()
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

    @State private var multiplier: DaemonAPI.Multiplier?
    @State private var read: Date?
    @State private var failed = false
    @State private var attempt = 0

    private let columns = [GridItem(.flexible(), spacing: Paper.Space.m), GridItem(.flexible(), spacing: Paper.Space.m)]

    var body: some View {
        ReportPage(title: "Achievements",
                   scope: "\(project.name) · \(ProjectReports.earnedWords(model.work.achievements))",
                   read: read, failed: failed, hasHistory: multiplier != nil,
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
        .task(id: Reading(refresh: model.work.multiplier, attempt: attempt)) {
            guard let id = project.id else {
                // A folder's own window: the Mac's figures, as the app-wide page shows them.
                multiplier = model.work.multiplier
                read = model.work.multiplierReadAt
                failed = model.work.multiplier == nil
                return
            }
            switch await readChart({ await model.projectMultiplier(project: id) }) {
            case let .read(loaded, at):
                multiplier = loaded
                read = at
                failed = false
            case .failed: failed = true
            case .cancelled: break
            }
        }
    }
}

/// One achievement on the page: earned, the accent icon and "Earned Nov 2"; not yet, a dashed
/// edge and how to earn it.
private struct ProjectAchievementCard: View {
    let achievement: Achievement
    let at: Date?

    var body: some View {
        HStack(spacing: Paper.Space.m) {
            Image(icon: achievement.symbol)
                .glyph(size: 16)
                .foregroundStyle(at == nil ? Paper.tertiary : Paper.accent)
                .frame(width: 36, height: 36)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                .overlay {
                    RoundedRectangle(cornerRadius: Paper.Radius.control)
                        .strokeBorder(Paper.rule, style: StrokeStyle(lineWidth: 1, dash: at == nil ? [3, 3] : []))
                }
            VStack(alignment: .leading, spacing: 2) {
                Text(achievement.title).appText(.supporting).fontWeight(.semibold).foregroundStyle(Paper.ink)
                Text(at.map { "Earned " + $0.formatted(.dateTime.month(.abbreviated).day()) } ?? achievement.how)
                    .appText(.fine).foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .reportCard()
        .accessibilityElement(children: .combine)
    }
}
