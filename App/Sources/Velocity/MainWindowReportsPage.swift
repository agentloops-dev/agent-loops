import AgentsKitCore
import SwiftUI

/// The Reports page of the new main window (#10016, #10403): the report picked under Reports in the
/// sidebar (Cost, Velocity, Cycle time, Follow-on commits or Achievements), under the toolbar's project filter, the server's
/// report scope (#8952). All projects is the app-wide pages; a project is its project window's
/// pages (#8772, #8773). Cost has the daily limit at its top, app-wide, with either.
struct MainWindowReportsPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.mailRefreshes) private var refreshes
    /// The toolbar's project filter: nil is All projects.
    let filter: ProjectWindowKey?
    /// The report picked in the sidebar, kept by the window across filters.
    let tab: MainWindowReports.Tab
    /// Cost's own tab, Spend, Tokens or Time, kept across filters.
    @State private var costTab: CostTab = .spend
    /// Each project's spend over the last day (#8774), for the daily limit's card.
    @State private var byProject: [DaemonAPI.SpendTotal] = []

    /// The daily limit for all projects, nil with none set.
    private var daily: DailyLimitWords? {
        DailyLimitWords(model.costState, byProject: byProject) { model.projectNames.name(of: $0) }
    }

    private struct PageKey: Hashable {
        let filter: ProjectWindowKey?
        let refreshes: Int
    }

    var body: some View {
        page
            // A new filter is a new page, as Work's is; the toolbar's Refresh (⌘R) reads the report again (#10469).
            .id(PageKey(filter: filter, refreshes: refreshes))
            .navigationTitle(MainWindowReports.title)
    }

    @ViewBuilder
    private var page: some View {
        switch tab {
        case .cost:
            VStack(spacing: 0) {
                if let daily {
                    DailyLimitCard(daily: daily)
                        .padding(.horizontal, 24)
                        .padding(.top, Paper.Space.s)
                }
                if let filter {
                    ProjectCostView(filter: filter, tab: $costTab)
                } else {
                    CostView(picked: $costTab)
                }
            }
            // What each project spent today moves with what the machines spent (cost/changed);
            // a burst is one read.
            .task(id: model.costState) {
                if !byProject.isEmpty {
                    try? await Task.sleep(for: .seconds(2))
                    guard !Task.isCancelled else { return }
                }
                let spent = await model.usageSpend(.day).flatMap(\.byProject)
                guard !Task.isCancelled else { return }
                byProject = spent
            }
        case .velocity:
            ProjectVelocityPage(project: project ?? Self.allProjects)
        case .cycleTime:
            ProjectCycleTimePage(project: project ?? Self.allProjects)
        case .followOn:
            FollowOnPage(project: project ?? Self.allProjects)
        case .achievements:
            if let project {
                ProjectAchievementsPage(project: project)
            } else {
                AchievementsPage(multiplier: model.work.multiplier, read: model.work.multiplierReadAt,
                                 achievements: model.work.achievements,
                                 agentsWorking: model.agents.count { $0.state == .starting || $0.state == .running },
                                 hints: "⌘N new session · ↑↓ move · ⌘K find",
                                 refresh: { await model.refreshMultiplier() })
            }
        }
    }

    /// All projects: no id and no folders, so the host counts every repo, as the web's page did (#10650).
    static let allProjects = ReportProject(id: nil, name: "All projects")

    /// The filter's project as the report pages count it, as a project window's (#8773): a project
    /// by its id; a folder in no project by its folders on this Mac, whose lineage the pages read (#9501).
    private var project: ReportProject? {
        guard let filter else { return nil }
        let name = model.workProject(of: filter).name
        switch filter {
        case .project(let id):
            return ReportProject(id: id, name: name)
        case .folder:
            let here = model.folders(of: filter).filter { $0.host == .mac || model.isOnThisMac($0.host) }
            return ReportProject(id: nil, name: name, folders: here.map(\.folder.path))
        }
    }
}
