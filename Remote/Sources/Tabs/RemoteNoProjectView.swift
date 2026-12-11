import AgentsKitCore
import SwiftUI

/// The view with no project (#9241, gates #9124 and #9126, the Mac's Welcome rail #9092):
/// Projects, Machines and Status for the whole app. All Projects in the title menu or More opens
/// it, and a new pairing with more than one project shows it before a project is picked. A
/// project's row shows that project and goes back to its sections. Tabs on an iPhone; on an
/// iPad the tabs adapt to a sidebar, as the rail.
struct RemoteNoProjectView: View {
    @Environment(RemoteModel.self) private var model
    @SceneStorage("remote.noProjectTab") private var tab = ProjectTitleMenu.Section.projects.rawValue

    var body: some View {
        let badge = statusBadge
        TabView(selection: $tab) {
            ForEach(ProjectTitleMenu.Section.allCases, id: \.self) { section in
                Tab(value: section.rawValue) {
                    NavigationStack {
                        root(section).phonePages()
                    }
                } label: {
                    RemoteTabLabel(title: section.rawValue, iconName: section.icon, isSelected: tab == section.rawValue,
                                   badge: section == .status ? badge : nil)
                }
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        .shows([.runtimes, .allowances])
    }

    private var statusBadge: SectionRail.Badge? {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        let updateFailed = !model.isConnected || model.runtimesFailure[.mac] != nil
        return SectionRail.statusDot(tally, updateFailed: updateFailed).map(SectionRail.Badge.dot)
    }

    @ViewBuilder
    private func root(_ section: ProjectTitleMenu.Section) -> some View {
        switch section {
        case .projects: RemoteNoProjectProjects(isRoot: true)
        case .machines: RemoteNoProjectMachines()
        // The App-wide pages: the same in every project.
        case .status: RemotePagesList(section: .status, items: PhoneTabs.statusPages, isRoot: true).projectTitleMenu()
        }
    }
}

/// Every project, with what waits and works and its machines; a press shows that project.
/// First load, refreshing (pull), a failed update (the stale banner over the last list) and
/// empty, as every page (#9127).
struct RemoteNoProjectProjects: View {
    @Environment(RemoteModel.self) private var model
    var isRoot = false
    @State private var query = ""

    var body: some View {
        let groups = model.projectGroups
        let shown = ProjectTitleMenu.filter(groups, query: query) { model.projectName(of: $0) }
        List {
            Section {
                if groups.isEmpty, !model.isConnected {
                    WorkPlaceholderRows()
                        .accessibilityLabel(ProjectTitleMenu.reading)
                } else {
                    ForEach(shown) { group in
                        row(group)
                    }
                }
            } footer: {
                if !groups.isEmpty, query.isEmpty {
                    Text(ProjectTitleMenu.footer(projects: groups.count, machines: model.machines.count))
                }
            }
        }
        .overlay {
            if groups.isEmpty, model.isConnected {
                ContentUnavailableView(ProjectTitleMenu.noProjects, icon: ProjectTitleMenu.allProjectsIcon,
                                       description: Text(ProjectTitleMenu.noProjectsLine))
            } else if !groups.isEmpty, shown.isEmpty {
                ContentUnavailableView(ProjectTitleMenu.noMatch(query), icon: "magnifyingglass")
            }
        }
        .phoneList()
        .navigationTitle(ProjectTitleMenu.Section.projects.rawValue)
        .navigationBarTitleDisplayMode(isRoot ? .large : .inline)
        .searchable(text: $query, prompt: ProjectTitleMenu.searchPrompt)
        .refreshable { await model.catchUp() }
        .projectTitleMenu()
    }

    private func row(_ group: SidebarProjects.Group) -> some View {
        let key = ProjectWindowKey(group.main)
        let counts = model.work.projectActivity(in: group.folders.map(\.key))
        let machines = Set(group.folders.map(\.host)).count
        let offline = group.folders.allSatisfy { model.machineOffline($0.host) }
        return Button {
            model.pickProject(key)
        } label: {
            PaperRow(model.projectName(of: group),
                     detail: ProjectTitleMenu.projectDetail(working: counts.working, waiting: counts.waiting,
                                                            machines: machines),
                     availability: offline ? .offline(machine: model.machineName(group.main.host)) : .available,
                     icon: "folder",
                     time: counts.last.map { WorkLook.ageWords(Date().timeIntervalSince($0)) })
                .contentShape(Rectangle())
        }
        .paperRowButton()
        .listRowInsets(EdgeInsets())
        .accessibilityAddTraits(key == model.pickedProject ? .isSelected : [])
    }
}

/// Every machine of every project, each pushing its page.
private struct RemoteNoProjectMachines: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        List {
            ForEach(model.machines, id: \.self) { host in
                NavigationLink(value: PhoneTabs.Place.page(.machine(host))) {
                    RemoteMachineRow(host: host)
                }
            }
        }
        .overlay {
            if model.machines.isEmpty {
                ContentUnavailableView("No machines", icon: PhoneTabs.Tab.machines.icon,
                                       description: Text("The machines this device is paired with show here."))
            }
        }
        .phoneList()
        .navigationTitle(ProjectTitleMenu.Section.machines.rawValue)
        .navigationBarTitleDisplayMode(.large)
        .refreshable { await model.catchUp() }
        .projectTitleMenu()
    }
}
