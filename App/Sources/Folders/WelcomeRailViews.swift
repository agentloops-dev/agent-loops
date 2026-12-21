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
/// (#8564), with Projects, Workflows and Machines. Its badges count across all projects (#8565).
struct WelcomeRailView: View {
    @Environment(\.openSettings) private var openSettings
    @Environment(AppModel.self) private var model
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    let rail: WelcomeRailState

    var body: some View {
        let badges = badges
        VStack(spacing: Paper.Space.xs) {
            ForEach(WelcomeRail.macSections, id: \.self) { section in
                let badge = badges[section]
                SectionRailItem(title: section.rawValue, icon: section.icon, isChosen: rail.section == section,
                                badge: badge, keys: MenuKeys.welcomeSection(section).glyphs,
                                label: WelcomeRail.label(of: section, badge: badge),
                                position: WelcomeRail.position(of: section, in: WelcomeRail.macSections)) {
                    withAnimation(Paper.Motion.standard) { rail.section = section }
                }
            }
            Spacer(minLength: 0)
            PaperIconButton(WelcomeWindow.settings, icon: "gearshape") { openSettings() }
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

    /// Each item's badge across all projects.
    private var badges: [WelcomeRail.Section: SectionRail.Badge] {
        let needs = model.welcomeNeeds(on: SidebarSmartRow.on(off: smartOff))
        var badges: [WelcomeRail.Section: SectionRail.Badge] = [:]
        for section in WelcomeRail.macSections {
            badges[section] = WelcomeRail.badge(of: section, needs: needs, status: nil)
        }
        return badges
    }
}

extension AppModel {
    /// Counts for the Welcome rail (#9328): project requests, machines that need attention,
    /// and account requests. A terminal's request counts in its folder's project only.
    func welcomeNeeds(on: Set<SidebarSmartRow>) -> WelcomeRail.Needs {
        let terminal = work.terminalRequests.map { FolderKey(folder: $0.folder) }
        let projectRequests = allProjectGroups.reduce(0) { total, group in
            let keys = group.folders.map(\.key)
            let count = SidebarSmartRow.needsYou.count(in: work, folders: keys, on: on,
                                                       includesTerminalRequests: false)
            let terminalCount = terminal.count { keys.contains($0) }
            return total + max(0, count + terminalCount)
        }
        let machines = ((hasMacHost ? [MachineRef.mac] : []) + hosts.servers)
            .count { !showsControlPlanePage($0) && need(of: $0) != nil }
        return WelcomeRail.Needs(projectRequests: projectRequests, machines: machines,
                                 askingCards: askingAccountCards { _ in true })
    }
}

/// Welcome's Machines (#9092): every machine of every project, then All Machines. A row opens
/// its page beside the list; with none picked, the start actions show there.
struct WelcomeMachinesList: View {
    @Environment(AppModel.self) private var model
    @Binding var pick: SidebarItem?

    var body: some View {
        let machines = (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers
        List(selection: $pick) {
            Section {
                ForEach(machines, id: \.self) { host in
                    SidebarMachineRow(host: host) { pick = .machine(host) }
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

/// Personal workflows open beside the list and keep their row actions.
struct WelcomeWorkflowsList: View {
    @Environment(AppModel.self) private var model
    @Binding var pick: SidebarItem?

    var body: some View {
        let yours = WorkflowsSectionList.user(model.liveFolders.map(\.key)) { model.work.workflows(in: $0.folder) }
        List(selection: $pick) {
            Section {
                if let yours {
                    ForEach(yours.rows) { WorkflowListRow(summary: $0, folder: yours.folder) }
                } else {
                    Text("No personal workflows").appText(.supporting).foregroundStyle(Paper.secondary)
                        .selectionDisabled()
                }
            } header: {
                Text(WorkflowsSectionList.userTitle).appText(.label).foregroundStyle(Paper.secondary)
            }
        }
        .welcomeRailList(pick: pick)
    }
}

/// Quiet rows (#9836, flag `dot-rows`) in a Welcome list: a dot or a grey icon, and the title.
struct WelcomeQuietRows: ViewModifier {
    /// Quiet rows (#9836, flag `dot-rows`): a dot or a grey icon, and the title.
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false

    func body(content: Content) -> some View {
        content.paperRowQuiet(dotRowsOn)
    }
}

extension View {
    /// A Welcome rail list's look (#9092): the sidebar's list, its rows' own picks.
    fileprivate func welcomeRailList(pick: SidebarItem?) -> some View {
        modifier(WelcomeQuietRows())
            .listStyle(.sidebar)
            .background(SidebarHighlightOff())
            .environment(\.sidebarPicks, SidebarPicks(items: Set(pick.map { [$0] } ?? []), listFocused: false))
            .environment(\.sidebarRowSize, .small)
            .scrollContentBackground(.hidden)
    }
}
