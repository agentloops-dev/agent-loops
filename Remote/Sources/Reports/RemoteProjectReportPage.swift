import AgentsKitCore
import SwiftUI
import UIKit

struct RemoteProjectReportPage: View {
    @Environment(RemoteModel.self) private var model

    let item: SidebarItem
    let project: String
    let name: String

    var body: some View {
        switch item {
        case .velocity:
            ProjectReportReadPage(title: "Velocity", name: name, project: project, chart: true,
                                  load: { await model.velocityHistory(project: project) }) { history in
                ProjectPullRequestFigures(repos: VelocityChart.repositories(in: history)) { range, days, repo, picked in
                    let chart = VelocityChart(history, range: range, repo: repo, monthDays: days)
                    let bar = ProjectReports.picked(chart, picked.wrappedValue)
                    ProjectReportTiles(values: ProjectReports.velocityTiles(chart, picked: bar, byRepo: []))
                    if chart.isEmpty {
                        noPullRequests
                    } else {
                        BarChart(ProjectReports.series(chart), selection: picked, format: ProjectReports.figure)
                    }
                }
            }
        case .cycletime:
            ProjectReportReadPage(title: "Cycle time", name: name, project: project, chart: true,
                                  load: { await model.cycleTimeHistory(project: project) }) { history in
                ProjectPullRequestFigures(repos: CycleTimeChart.repositories(in: history)) { range, days, repo, picked in
                    let chart = CycleTimeChart(history, range: range, repo: repo, monthDays: days)
                    ProjectReportTiles(values: ProjectReports.cycleTiles(chart, picked: ProjectReports.picked(chart, picked.wrappedValue)))
                    if chart.isEmpty {
                        noPullRequests
                    } else {
                        BarChart(ProjectReports.series(chart), selection: picked, format: CycleTimeChart.words)
                    }
                    if repo != nil, chart.noStart > 0 {
                        Text("The no-start count includes every repository in \(name).")
                            .appText(.fine).foregroundStyle(Paper.secondary)
                    }
                }
            }
        case .achievements:
            ProjectReportReadPage(title: "Achievements", name: name, project: project, chart: false,
                                  load: {
                await model.readProjectReport(DaemonAPI.Method.multiplierState, project: project,
                                              returning: DaemonAPI.Multiplier.self)
            }) { multiplier in
                ProjectReportTiles(values: ProjectReports.achievementTiles(multiplier))
                if multiplier.prsMerged == 0 {
                    PageEmpty("No pull requests merged", icon: "chart-column",
                              line: "No pull requests merged in \(name) in the last 7 days.")
                }
                if let achievements = model.work.achievements {
                    Text(ProjectReports.earnedWords(achievements)).appText(.supporting)
                        .accessibilityAddTraits(.isHeader)
                    ProjectAchievementCards(achievements: achievements)
                    Text("You earn each achievement once, in any project.")
                        .appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
        default:
            EmptyView()
        }
    }

    private var noPullRequests: some View {
        PageEmpty("Nothing merged", icon: "chart-column",
                  line: "No pull request data for this selection in \(name).")
    }
}

private struct ProjectReportReadPage<Report, Content: View>: View {
    @Environment(RemoteModel.self) private var model

    let title: String
    let name: String
    let project: String
    let chart: Bool
    let load: () async -> Report?
    @ViewBuilder let content: (Report) -> Content

    private struct Request: Equatable {
        let merges: Int
        let offline: Bool
        let attempt: Int
    }

    @State private var report: Report?
    @State private var read: Date?
    @State private var failed = false
    @State private var updating = false
    @State private var attempt = 0

    private var request: Request {
        Request(merges: model.work.merges.of(project: project), offline: model.isStale, attempt: attempt)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.l) {
                ReportProjectChip(name: name)
                status
                if let report {
                    content(report)
                } else if !failed, !request.offline {
                    PageFirstLoad(.tiles(4), reading: "Reading \(title.lowercased()) for \(name)…")
                    if chart { PageFirstLoad(.bars) }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .paperPageEdge(.all)
        }
        .navigationTitle(title)
        .toolbarTitleDisplayMode(.inline)
        .paperGround()
        .task(id: request) { await readReport(request) }
    }

    @ViewBuilder
    private var status: some View {
        let message = "Could not read \(title.lowercased()) for \(name)"
        if request.offline {
            PaneBanner(tone: .neutral, symbol: "icloud.slash", "Offline. Connect to read this report.")
            if let read { LastUpdateText(read: read) }
        } else if failed, report == nil {
            PaneBanner(tone: .failure, symbol: "xmark.circle", message + ".") {
                Button(WorkLook.tryAgain) { attempt += 1 }
            }
        } else {
            ChartReadHead(read: read, failed: failed, updating: updating, hasHistory: report != nil,
                          message: message) { attempt += 1 }
        }
    }

    private func readReport(_ asked: Request) async {
        updating = !asked.offline
        failed = false
        guard !asked.offline else { return }
        let result = await readChart(load)
        guard !Task.isCancelled, asked == request else { return }
        updating = false
        applyChartRead(result, history: &report, read: &read, failed: &failed)
    }
}

/// The phone uses daily bars over 14 days. The iPad can show the longer ranges.
private struct ProjectPullRequestFigures<Content: View>: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let repos: [String]
    @ViewBuilder let content: (UsageChart.Range, Int, String?, Binding<String?>) -> Content

    @State private var range: UsageChart.Range = ProjectReports.defaultRange
    @State private var repo: String?
    @State private var picked: String?

    private var phone: Bool { UIDevice.current.userInterfaceIdiom == .phone }
    private var selectedRepo: String? { repo.flatMap { repos.contains($0) ? $0 : nil } ?? repos.first }

    var body: some View {
        let layout = typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
            : AnyLayout(HStackLayout(spacing: Paper.Space.s))
        layout {
            if let selectedRepo {
                Menu {
                    Picker("Repository", selection: Binding(get: { selectedRepo }, set: { repo = $0 })) {
                        ForEach(RepositoryOption.options(repos)) { option in
                            Text(option.name).tag(option.key)
                        }
                    }
                } label: {
                    PaperMenuLabel("Repo: \(VelocityChart.repoName(selectedRepo))")
                        .appText(.supporting)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(minHeight: Paper.Size.hit)
                }
            }
            if phone {
                Text("Last 14 days").appText(.fine).foregroundStyle(Paper.secondary)
            } else {
                Menu {
                    Picker("Range", selection: $range) {
                        Text("Today").tag(UsageChart.Range.day)
                        Text("Last 7 days").tag(UsageChart.Range.week)
                        Text("Last 30 days").tag(UsageChart.Range.month)
                        Text("Last 13 weeks").tag(UsageChart.Range.threeMonths)
                    }
                } label: {
                    PaperMenuLabel(range.rawValue).appText(.supporting).frame(minHeight: Paper.Size.hit)
                }
                .accessibilityLabel("Range, \(range.rawValue)")
            }
        }
        content(phone ? .month : range, phone ? 14 : 30, selectedRepo, $picked)
            .onChange(of: selectedRepo) { picked = nil }
            .onChange(of: range) { picked = nil }
    }
}

private struct ProjectAchievementCards: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.horizontalSizeClass) private var sizeClass
    let achievements: Achievements

    var body: some View {
        let count = typeSize.isAccessibilitySize || sizeClass == .compact ? 1 : 2
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: Paper.Space.m), count: count),
                  alignment: .leading, spacing: Paper.Space.m) {
            ForEach(achievements.ordered.map(\.achievement)) { achievement in
                ProjectAchievementCard(achievement: achievement, at: achievements.at(achievement))
            }
        }
    }
}

private struct ProjectReportTiles: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let values: [StatTileWords]

    var body: some View {
        if typeSize.isAccessibilitySize {
            VStack(spacing: Paper.Space.s) { tiles }
        } else {
            StatTileGrid { tiles }
        }
    }

    private var tiles: some View {
        ForEach(values, id: \.key) { StatTile($0) }
    }
}
