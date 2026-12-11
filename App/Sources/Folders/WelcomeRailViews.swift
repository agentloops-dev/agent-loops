import AgentsKitCore
import SwiftUI

/// Welcome's rail (#9092): its section, and what ⌘1–⌘3 ask for while Welcome is in front.
@MainActor
@Observable
final class WelcomeRailState {
    var section: WelcomeRail.Section = WelcomeRail.first
    /// A section's key, for the window to show it.
    var sectionAsked: WelcomeRail.Section?
    /// The page to show beside the next section's list: a machine card's Show (#9328).
    var pickAsked: SidebarItem?
}

extension FocusedValues {
    /// Welcome's rail, when Welcome is the key window and has the rail (#9092).
    @Entry var welcomeRail: WelcomeRailState?
}

/// The rail of Welcome to Dragon Rider (#9092): the project window's rail
/// (#8564), with Projects, Machines and Status for the whole app. Its badges count across all
/// projects (#8565's rules).
struct WelcomeRailView: View {
    @Environment(AppModel.self) private var model
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    let rail: WelcomeRailState

    var body: some View {
        let badges = badges
        VStack(spacing: Paper.Space.xs) {
            ForEach(WelcomeRail.Section.allCases, id: \.self) { section in
                let badge = badges[section]
                SectionRailItem(title: section.rawValue, icon: section.icon, isChosen: rail.section == section,
                                badge: badge, keys: MenuKeys.welcomeSection(section).glyphs,
                                label: WelcomeRail.label(of: section, badge: badge),
                                position: WelcomeRail.position(of: section)) {
                    withAnimation(Paper.Motion.standard) { rail.section = section }
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, Paper.Space.s)
        .frame(width: Paper.Size.railWidth)
        .frame(maxHeight: .infinity)
        // The rail's colour runs up under the title bar, as a project window's does.
        .background(Paper.rail.ignoresSafeArea())
        // The rule starts under the title bar, so it never cuts the window's buttons (#9005).
        .overlay(alignment: .trailing) {
            Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea(edges: .bottom)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sections")
    }

    /// Each item's badge, across all projects: what Welcome's Needs you lists (#9328), and the
    /// Status dot (runtimes, allowances and the daily limit, #8774).
    private var badges: [WelcomeRail.Section: SectionRail.Badge] {
        let needs = model.welcomeNeeds(on: SidebarSmartRow.on(off: smartOff))
        // The runtimes and the daily limit for all projects (#8774).
        let status = model.statusDot
        var badges: [WelcomeRail.Section: SectionRail.Badge] = [:]
        for section in WelcomeRail.Section.allCases {
            badges[section] = WelcomeRail.badge(of: section, needs: needs, status: status)
        }
        return badges
    }
}

/// What the Status dot is worked out from (#8774): a change works it out again.
struct StatusDotInputs: Equatable {
    let runtimes: [RuntimeStatus]
    let allowances: RuntimeAllowances?
    let cost: DaemonAPI.CostState?
}

extension AppModel {
    /// The Status dot (#8774): runtimes, allowances and the daily limit for all projects. Worked
    /// out once per change of what it reads (#9501), not once for the rail and again for the list.
    var statusDot: SectionRail.Badge.Dot? {
        let inputs = StatusDotInputs(runtimes: runtimes, allowances: runtimeAllowances, cost: costState)
        if let memo = statusDotMemo, memo.inputs == inputs { return memo.dot }
        let dot = SectionRail.statusDot(RuntimeTally(inputs.runtimes, allowances: inputs.allowances),
                                        daily: DailyLimitWords(inputs.cost))
        statusDotMemo = (inputs, dot)
        return dot
    }

    /// What Welcome's Needs you lists and its rail's badges count (#9328): each project's
    /// Needs you, as its window counts it; each machine that needs something; the machine and
    /// account cards that ask. A terminal's request counts in its folder's project only.
    func welcomeNeeds(on: Set<SidebarSmartRow>) -> WelcomeRail.Needs {
        let terminal = work.terminalRequests.map { FolderKey(folder: $0.folder) }
        let projects = allProjectGroups.map { group in
            let keys = group.folders.map(\.key)
            // `count` adds every terminal request to each call: keep only this project's.
            let count = SidebarSmartRow.needsYou.count(in: work, folders: keys, on: on)
                - terminal.count + terminal.count { keys.contains($0) }
            let name = SidebarProjects.label(group, projectName: projectNames.name(of: group.main.project),
                                             hostLabel: { hosts.label($0) })
            return WelcomeRail.ProjectNeed(key: ProjectWindowKey(group.main), name: name, count: count)
        }
        let machines = ((hasMacHost ? [MachineRef.mac] : []) + hosts.servers).filter { need(of: $0) != nil }
        return WelcomeRail.Needs(projects: projects, machines: machines,
                                 askingCards: askingAccountCards { _ in true })
    }

    /// A project's window at Sessions, whose top is Needs you (#9328): brought forward or opened.
    @discardableResult
    func showNeedsYou(inProjectWindow key: ProjectWindowKey) -> Bool {
        guard let openProjectWindow else { return false }
        if let window = projectWindows[key] {
            window.section = .sessions
        } else {
            projectWindowSections[key] = .sessions
        }
        openProjectWindow(key)
        return true
    }
}

/// Welcome's Machines (#9092): every machine of every project, then All Machines. A row opens
/// its page beside the list; with none picked, the machine and account cards show there.
struct WelcomeMachinesList: View {
    @Environment(AppModel.self) private var model
    @Binding var pick: SidebarItem?

    var body: some View {
        let machines = (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers
        List(selection: $pick) {
            Section {
                ForEach(machines, id: \.self) { host in
                    MachineRow(host: host) { pick = .machine(host) }
                        .appText(.supporting).sidebarInk(.machine(host)).tag(SidebarItem.machine(host))
                }
            } header: {
                Text(WelcomeRail.allMachines).appText(.label).foregroundStyle(Paper.secondary)
            }
            Section {
                // A PaperRow, as the machine rows above it: one ink for the list's rows (#9333).
                PaperRow("All Machines", icon: "list.bullet.rectangle", time: nil)
                    .paperRowSelected(pick == .allMachines)
                    .help("Every machine: search, filter, and start, stop or delete many at once")
                    .listRowInsets(EdgeInsets())
                    .tag(SidebarItem.allMachines)
            }
        }
        .welcomeRailList(pick: pick)
    }
}

/// Welcome's Status (#9092, #8774): the App-wide pages (runtimes and allowances, with the daily
/// limit for all projects, secrets, accounts,
/// environment, your connectors), then your own workflows, which are no project's (#9218),
/// then each project's Autopilot and connector health. A project's row opens its connectors
/// in its own window.
struct WelcomeStatusList: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    @Binding var pick: SidebarItem?

    var body: some View {
        let daily = DailyLimitWords(model.costState)
        let dot = model.statusDot
        let groups = model.allProjectGroups
        let yours = WorkflowsSectionList.user(model.liveFolders.map(\.key)) { model.work.workflows(in: $0.folder) }
        List(selection: $pick) {
            Section {
                // The Status dot's reason is on this row in words (#8774).
                RuntimesRow(title: StatusSection.runtimes, daily: daily)
                    .activityIcon("cpu", warns: dot != nil, tint: dot?.tone == .warning ? .warning : .failure)
                    .appText(.supporting).sidebarInk(.runtimes).tag(SidebarItem.runtimes)
                ForEach([StatusSecretsKind.secrets, .accounts, .environment], id: \.self) { kind in
                    let item = kind.sidebarItem
                    StatusSecretsRow(kind: kind, state: model.userScope) { model.work.agent($0)?.title }
                        .activityIcon(kind.systemImage)
                        .appText(.supporting).sidebarInk(item).tag(item)
                }
                // A row of the App-wide group's look; it opens Settings, so it is never picked.
                Text(WelcomeRail.yourConnectors)
                    .activityIcon("bolt.horizontal.circle")
                    .appText(.supporting)
                    .contentShape(Rectangle())
                    .onTapGesture(perform: yourConnectors)
                    .help("Your own connectors, in Settings")
                    .accessibilityAddTraits(.isButton)
                    .accessibilityAction { yourConnectors() }
            } header: {
                HStack(spacing: Paper.Space.s) {
                    Text(WelcomeRail.appWide).appText(.label).foregroundStyle(Paper.secondary)
                    Text(ProjectWindowCards.scope).appText(.fine).foregroundStyle(Paper.tertiary)
                }
            }
            if let yours {
                // A row opens the workflow's page beside the list.
                Section {
                    ForEach(yours.rows) { WorkflowListRow(summary: $0, folder: yours.folder) }
                } header: {
                    Text(yours.title).appText(.label).foregroundStyle(Paper.secondary)
                }
            }
            if !groups.isEmpty {
                Section {
                    ForEach(groups, id: \.main.key) { group in projectRow(group) }
                } header: {
                    Text(WelcomeRail.projects).appText(.label).foregroundStyle(Paper.secondary)
                }
            }
        }
        .welcomeRailList(pick: pick)
    }

    private func projectRow(_ group: SidebarProjects.Group) -> some View {
        let name = SidebarProjects.label(group, projectName: model.projectNames.name(of: group.main.project),
                                         hostLabel: { model.hosts.label($0) })
        let place = connectorsPlace(group)
        let tally = MCPHealthWords.tally(model.work.mcpServers(in: place))
        let open = { _ = model.showInProjectWindow(folder: place, at: .folderMCPServers(place)) }
        return PaperRow(name, detail: WelcomeRail.projectHealth(autopilot: autopilot(group), connectors: tally?.words),
                        icon: "folder", tint: tally?.failing == true ? StateTint.failure.color : nil, time: nil)
            .contentShape(Rectangle())
            .onTapGesture(perform: open)
            .help(WelcomeRail.projectHelp(name))
            .listRowInsets(EdgeInsets())
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { open() }
    }

    /// A project's Autopilot as its folders' records say it (#9501): each folders/changed carries
    /// the mode, so no call per project and none goes stale.
    private func autopilot(_ group: SidebarProjects.Group) -> DaemonAPI.AutopilotMode {
        .of(group.folders.map(\.folder))
    }

    /// Where a project's connectors are read: as its window's Connectors section reads them,
    /// this Mac's folder first, then one on a machine that answers.
    private func connectorsPlace(_ group: SidebarProjects.Group) -> FolderKey {
        (group.folders.first { $0.host == .mac } ?? group.folders.first { !model.hostUnreachable($0.host) }
            ?? group.main).key
    }

    private func yourConnectors() {
        model.settingsPaneAsked = .connectors
        openSettings()
    }
}

extension View {
    /// A Welcome rail list's look (#9092): the sidebar's list, its rows' own picks.
    fileprivate func welcomeRailList(pick: SidebarItem?) -> some View {
        listStyle(.sidebar)
            .background(SidebarHighlightOff())
            .environment(\.sidebarPicks, SidebarPicks(items: Set(pick.map { [$0] } ?? []), listFocused: false))
            .environment(\.sidebarRowSize, .small)
            .scrollContentBackground(.hidden)
    }
}
