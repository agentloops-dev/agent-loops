import AgentsKitCore
import SwiftUI

extension View {
    /// A tab's pages (#9239): pushed with an inline title and no tab bar.
    func phonePages() -> some View {
        navigationDestination(for: PhoneTabs.Place.self) { place in
            RemotePhonePage(place: place)
                .toolbar(.hidden, for: .tabBar)
        }
    }
}

extension RemoteModel {
    /// The folders of the project in view (#8961), in the sidebar's order.
    var shownFolders: [DaemonAPI.FolderSummary] {
        let every = SidebarOrder.folders(folders, servers: hostSections.map(\.id).filter { $0 != .mac })
        let shown = ProjectPick.shown(SidebarProjects.groups(every), picked: pickedProject)
        return every.filter { shown?.holds($0) ?? true }
    }

    /// Work's list `kind`, from Work's root on an iPhone (#9239): the list itself, not the
    /// place in it that was open last.
    func openWorkList(_ kind: WorkList.Kind) {
        let list = WorkPlace(kind: kind)
        if workHistory.current != list { workHistory.go(list) }
    }
}

/// A page of a tab's stack: one of More's sections, a page about the work, or All Projects.
private struct RemotePhonePage: View {
    @Environment(RemoteModel.self) private var model
    let place: PhoneTabs.Place

    var body: some View {
        switch place {
        case .section(.workflows): RemoteWorkflowsList().id(model.shownProject)
        case .section(.artifacts): RemoteArtifactsRoot()
        case .section(.connectors): RemoteStatusConnectors(personal: false).id(model.shownProject)
        case .section(.status): RemotePagesList(section: .status, items: PhoneTabs.appStatusPages)
        case .section(.reports): RemotePagesList(section: .reports, items: PhoneTabs.reportPages)
        case .section: NothingPickedPage().paperGround()
        case .page(.workflow(let id, let folder)): WorkflowPage(workflowID: id, folder: folder).paperGround()
        case .page(let item): RemoteActivityPage(item: item)
        case .allProjects: RemoteNoProjectProjects()
        }
    }
}

/// Status's or Reports' pages, a row each, as the sidebar drew them.
struct RemotePagesList: View {
    @Environment(RemoteModel.self) private var model
    let section: PhoneTabs.Section
    let items: [SidebarItem]
    /// The root of a tab (the view with no project, #9241): a large title.
    var isRoot = false

    var body: some View {
        List {
            if section == .status {
                if !isRoot, let project = model.shownProjectName {
                    Section(project) { links(PhoneTabs.projectStatusPages) }
                }
                Section {
                    links(items)
                } header: {
                    Text("App-wide")
                } footer: {
                    Text("Same in every project")
                }
            } else {
                if let name = model.shownProjectName { ReportProjectChip(name: name) }
                links(items)
            }
        }
        .remoteQuietRows()
        .phoneList()
        .navigationTitle(section.rawValue)
        .navigationBarTitleDisplayMode(.large)
        .projectTitleMenu(!isRoot)
        .shows(section == .reports ? [] : [.runtimes, .allowances])
    }

    private func links(_ pages: [SidebarItem]) -> some View {
        ForEach(pages, id: \.self) { item in
            PlaceLink(place: .page(item)) { row(item) }
        }
    }

    @ViewBuilder
    private func row(_ item: SidebarItem) -> some View {
        switch item {
        case .runtimes:
            let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
            RuntimesRow(title: StatusSection.runtimes).activityIcon("cpu", warns: tally.map { $0.noneWorking || $0.isLow } ?? false,
                                       tint: tally?.isLow == true ? .warning : .failure)
        case .events:
            PhoneRow(title: StatusSection.events, icon: "list.bullet.rectangle")
        case .autopilotStatus: PhoneRow(title: StatusSection.autopilot, icon: "clock.arrow.circlepath")
        case .projectConnectorsStatus: PhoneRow(title: StatusSection.connectors, icon: "bolt.horizontal.circle")
        case .personalConnectorsStatus: PhoneRow(title: WelcomeRail.yourConnectors, icon: "bolt.horizontal.circle")
        case .secretsStatus, .accountsStatus, .environmentStatus:
            let kind: StatusSecretsKind = item == .secretsStatus ? .secrets : item == .accountsStatus ? .accounts : .environment
            StatusSecretsRow(kind: kind, state: model.userScope) { model.work.agent($0)?.title }
                .activityIcon(kind.systemImage)
        case .achievements:
            AchievementsRow().accessibilityHint(AchievementsRow.help).activityIcon("multiply.circle")
        case .spending: PhoneRow(title: "Cost", icon: "dollarsign.circle")
        case .velocity: PhoneRow(title: "Velocity", icon: "arrow.triangle.merge")
        case .cycletime: PhoneRow(title: "Cycle time", icon: "hourglass")
        default: EmptyView()
        }
    }
}

// MARK: Parts

/// A row of a tab's list, with its icon in the accent.
struct PhoneRow: View {
    let title: String
    let icon: String
    /// Quiet rows (#9838): the title in ink, also on a button's row.
    @Environment(\.paperRowIcons) private var quiet

    var body: some View {
        HStack {
            if quiet {
                Text(title).foregroundStyle(Paper.ink)
            } else {
                Text(title)
            }
            Spacer()
        }
        .contentShape(Rectangle())
        .activityIcon(icon)
        .appText(.supporting)
    }
}

extension View {
    /// A tab's root list: a large title over Paper (#9123), with the stale line when the data is old.
    func phoneRoot(_ title: String) -> some View {
        phoneList()
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.large)
            // The project in view, as a menu over the large title (#9241).
            .projectTitleMenu()
    }

    /// A tab's list on Paper's ground, not the system's grey.
    func phoneList() -> some View {
        listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .staleBanner()
            .paperGround()
    }
}
