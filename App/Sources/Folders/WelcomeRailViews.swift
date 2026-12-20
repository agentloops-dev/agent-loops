import AgentsKitCore
import SwiftUI

/// Welcome's rail (#9092): its section, and what ⌘1–⌘4 ask for while Welcome is in front.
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
/// (#8564), with Projects, Workflows, Machines and Status for the whole app. Its badges count across all
/// projects (#8565's rules).
struct WelcomeRailView: View {
    @Environment(\.openSettings) private var openSettings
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

    /// Each item's badge, across all projects, and the Status dot (runtimes and allowances, #8774).
    private var badges: [WelcomeRail.Section: SectionRail.Badge] {
        let needs = model.welcomeNeeds(on: SidebarSmartRow.on(off: smartOff))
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
}

extension AppModel {
    /// The Status dot (#8774): runtimes and allowances for all projects. Worked
    /// out once per change of what it reads (#9501), not once for the rail and again for the list.
    var statusDot: SectionRail.Badge.Dot? {
        let inputs = StatusDotInputs(runtimes: runtimes, allowances: runtimeAllowances)
        if let memo = statusDotMemo, memo.inputs == inputs { return memo.dot }
        let dot = SectionRail.statusDot(RuntimeTally(inputs.runtimes, allowances: inputs.allowances))
        statusDotMemo = (inputs, dot)
        return dot
    }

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

/// Welcome's app-wide Status pages.
struct WelcomeStatusList: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    @Binding var pick: SidebarItem?

    var body: some View {
        let dot = model.statusDot
        List(selection: $pick) {
            Section {
                // The Status dot's reason is on this row in words (#8774).
                RuntimesRow(title: StatusSection.runtimes)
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
        }
        .welcomeRailList(pick: pick)
    }

    private func yourConnectors() {
        model.settingsPaneAsked = .connectors
        openSettings()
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
