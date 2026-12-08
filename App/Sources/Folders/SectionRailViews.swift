import AgentsKitCore
import AppKit
import SwiftUI

/// The section rail of a project's window (#8564, epic #8559), behind `section-rail`: 56 pt at
/// the far left in the `rail` colour, with a rule to the sidebar, and five items of 40 × 44.
/// The chosen one has `selection` and the 3 pt accent bar. It never hides: a narrow window
/// and a hidden list keep it (`docs/reference/design-system.md`, Layout). VoiceOver reads it
/// as a tab group: "Machines, tab 3 of 5".
struct SectionRailView: View {
    @Environment(AppModel.self) private var model
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    let window: FolderWindowState
    /// The project's folders: what the badges count (#8565).
    let folders: [DaemonAPI.FolderSummary]
    /// A press on an item: show its section, and the list if it is hidden.
    let press: (SectionRail.Section) -> Void

    var body: some View {
        let badges = badges
        VStack(spacing: Paper.Space.xs) {
            ForEach(SectionRail.Section.allCases, id: \.self) { section in
                SectionRailItem(section: section, isChosen: window.section == section, badge: badges[section]) {
                    press(section)
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.top, Paper.Space.s)
        .frame(width: Paper.Size.railWidth)
        .frame(maxHeight: .infinity)
        // The rail's colour runs up under the title bar, as the sidebar's does.
        .background(Paper.rail.ignoresSafeArea())
        .overlay(alignment: .trailing) {
            Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea()
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sections")
    }
}

extension SectionRailView {
    /// Each item's badge (#8565), from counts the window already reads, for this project only:
    /// Sessions is its Needs you (as the list's group counts it) and the machine and account
    /// cards that ask, which every window counts; Machines is its machines that need something;
    /// Status is the runtimes' dot.
    private var badges: [SectionRail.Section: SectionRail.Badge] {
        let projectMachines = model.machineIDs(of: folders)
        let machinesWithFolders = model.machineIDs(of: model.liveFolders)
        let sessions = SidebarSmartRow.needsYou.count(in: model.work, folders: folders.map(\.key),
                                                      on: SidebarSmartRow.on(off: smartOff))
            + model.askingAccountCards {
                ProjectWindowCards.showsOffer(on: $0.machine, projectMachines: projectMachines,
                                              machinesWithFolders: machinesWithFolders)
            }
        let all = (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers
        let machines = MachinesSectionList.split(all, projectHosts: Set(folders.map(\.host))).project
            .count { model.need(of: $0) != nil }
        let status = SectionRail.statusDot(RuntimeTally(model.runtimes, allowances: model.runtimeAllowances))
        var badges: [SectionRail.Section: SectionRail.Badge] = [:]
        for section in SectionRail.Section.allCases {
            badges[section] = SectionRail.badge(of: section, sessions: sessions, machines: machines, status: status)
        }
        return badges
    }
}

/// One item of the rail: an icon of 20 and a one-word label in `fine`, and its badge (#8565)
/// at the icon's top right.
private struct SectionRailItem: View {
    let section: SectionRail.Section
    let isChosen: Bool
    let badge: SectionRail.Badge?
    let press: () -> Void
    @Environment(\.appearsActive) private var appearsActive
    @State private var hovering = false

    var body: some View {
        VStack(spacing: 2) {
            Image(icon: section.railIcon)
                .glyph(size: 20)
                .overlay(alignment: .topTrailing) {
                    if let badge {
                        SectionRailBadge(badge: badge)
                            .alignmentGuide(.top) { $0[VerticalAlignment.center] }
                            .alignmentGuide(.trailing) { $0[HorizontalAlignment.center] }
                            .transition(.opacity)
                    }
                }
                .animation(Paper.Motion.quick, value: badge)
            Text(section.rawValue)
                .appText(.fine)
                .lineLimit(1)
                .fixedSize()
        }
        .foregroundStyle(isChosen ? Paper.ink : Paper.secondary)
        .frame(width: Paper.Size.railItemWidth, height: Paper.Size.railItemHeight)
        .background(RoundedRectangle(cornerRadius: Paper.Radius.row)
            .fill(isChosen ? Paper.selection : hovering ? Paper.wash : Color.clear))
        .contentShape(Rectangle())
        // A tap target, not a `Button`: it draws its own chosen state, as Open Project's rows do.
        .onTapGesture(perform: press)
        .frame(maxWidth: .infinity)
        // The 3 pt bar at the rail's edge: the accent, tertiary when the window is behind.
        .overlay(alignment: .leading) {
            if isChosen {
                Rectangle()
                    .fill(appearsActive ? Paper.accent : Paper.tertiary)
                    .frame(width: 3, height: Paper.Size.railItemHeight)
            }
        }
        .onHover { hovering = $0 }
        .animation(Paper.Motion.quick, value: hovering)
        .help(badge.map { "\(section.rawValue): \($0.words)" } ?? section.rawValue)
        // One element, so the label is not stacked on its Text's (stacked labels crash AppKit).
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SectionRail.label(of: section, badge: badge))
        .accessibilityValue(SectionRail.position(of: section))
        .accessibilityAddTraits(isChosen ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { press() }
    }
}

/// A rail item's badge (#8565): a number in a ring of `tint.attention`, "99+" over 99, or a
/// dot in the failure or warning tint. Both sit on the rail's colour, cut out of the icon.
private struct SectionRailBadge: View {
    let badge: SectionRail.Badge

    var body: some View {
        switch badge {
        case .count(let count):
            Text(SectionRail.Badge.ring(count))
                .appText(.fine)
                .monospacedDigit()
                .foregroundStyle(StateTint.attention.style(or: Paper.ink))
                .padding(.horizontal, 3)
                .frame(minWidth: 16, minHeight: 16)
                .background(Capsule().fill(Paper.rail))
                .overlay(Capsule().strokeBorder(StateTint.attention.style(or: Paper.ink), lineWidth: 1.5))
                .fixedSize()
        case .dot(let dot):
            Circle()
                .fill((dot.tone == .failure ? StateTint.failure : StateTint.warning).style(or: Paper.ink))
                .frame(width: 8, height: 8)
                .padding(2)
                .background(Circle().fill(Paper.rail))
        }
    }
}

extension SectionRail.Section {
    /// The rail's icon (#8558): Lucide, by meaning.
    var railIcon: String {
        switch self {
        case .sessions: "bubble.left"
        case .work: "checklist"
        case .machines: "desktopcomputer"
        case .reports: "chart.bar"
        // The wireframe's `activity` is not in the icon set: Broadcast, live.
        case .status: "antenna.radiowaves.left.and.right"
        }
    }
}

/// The list's top line (#8564): the section's name, + and the menu (…). In Machines, + opens
/// Settings ▸ Machines; in every other section it is New Session.
struct SectionListTop: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    let window: FolderWindowState

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Text(window.section.rawValue)
                .appText(.label)
                .foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 0)
            if window.section == .machines {
                PaperIconButton("Add a machine", icon: "plus") {
                    model.settingsPaneAsked = .machines
                    openSettings()
                }
            } else {
                PaperIconButton("New session", icon: "plus", shortcut: KeyboardShortcut("n")) {
                    window.pick = .folder(model.newSessionFolder(in: window))
                    window.requests.focusPrompt()
                }
            }
            Menu {
                Button(ProjectSettingsWords.menuItem) { window.requests.projectSettings = .general }
            } label: {
                Image(icon: "ellipsis")
            }
            .menuStyle(.button)
            .menuIndicator(.hidden)
            .fixedSize()
            .paperIconButton()
            .help("More")
            .accessibilityLabel("More")
        }
        .padding(.leading, Paper.Space.m)
        .padding(.trailing, Paper.Space.s)
        .frame(height: Paper.Size.rowHeight + Paper.Space.s)
    }
}

/// The list's search field (#8564), under its top line: the system's sidebar field always goes
/// to the top of the column, above the top line, so the list draws a rounded field as Open
/// Project's is.
struct SectionSearchField: View {
    @Binding var query: String

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "magnifyingglass")
                .foregroundStyle(Paper.tertiary)
                .accessibilityHidden(true)
            TextField(SessionSearchWords.prompt, text: $query)
                .textFieldStyle(.plain)
                .accessibilityLabel(SessionSearchWords.prompt)
            if !query.isEmpty {
                PaperIconButton("Clear the search", icon: "xmark.circle.fill", look: .inField) { query = "" }
            }
        }
        .appText(.supporting)
        .padding(.horizontal, Paper.Space.s)
        .frame(height: Paper.Size.rowHeight)
        .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule, lineWidth: 1))
        .padding(.horizontal, Paper.Space.m)
        .padding(.bottom, Paper.Space.s)
    }
}

/// The list's foot line (#8564): "shop · 2 folders · 40 sessions".
struct SectionListFoot: View {
    @Environment(AppModel.self) private var model
    let folders: [DaemonAPI.FolderSummary]

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            Image(icon: "desktopcomputer")
                .foregroundStyle(Paper.tertiary)
            Text(SectionRail.foot(project: project, folders: folders.count, sessions: sessions))
                .lineLimit(1)
                .truncationMode(.middle)
            Spacer(minLength: 0)
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
        .overlay(alignment: .top) { Divider() }
        .accessibilityElement(children: .combine)
    }

    private var project: String {
        folders.first.flatMap { model.projectNames.name(of: $0.project) } ?? folders.first?.name ?? ""
    }

    private var sessions: Int {
        folders.reduce(0) { total, folder in
            total + AgentGroup.allCases.reduce(0) { $0 + model.work.agents(in: folder.key, group: $1).count }
        }
    }
}

/// The list of Work, Machines, Reports or Status (#8564): rows of the sidebar's list, each a
/// page. Sessions keeps the folder window's own list.
struct SectionPagesList: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    let folders: [DaemonAPI.FolderSummary]
    /// Machines ▸ Other machines, folded until opened (#8558), and kept so.
    @AppStorage("sectionRail.showsOtherMachines", store: WindowDefaults.store) private var showsOtherMachines = false
    @AppStorage("sectionRail.folded", store: WindowDefaults.store) private var foldedWords = ""
    @FocusState private var listFocused: Bool

    private var pick: Binding<SidebarItem?> {
        Binding(get: { window.pick }, set: { if let item = $0, window.pick != item { window.pick = item } })
    }

    var body: some View {
        List(selection: pick) {
            switch window.section {
            case .sessions: EmptyView()
            case .work: work
            case .machines: machines
            case .reports: reports
            case .status: status
            }
        }
        .listStyle(.sidebar)
        .background(SidebarHighlightOff())
        .focused($listFocused)
        .environment(\.sidebarPicks, SidebarPicks(items: Set(window.pick.map { [$0] } ?? []), listFocused: listFocused))
        .environment(\.sidebarRowSize, .small)
        .scrollContentBackground(.hidden)
        // Work's lists read ahead once the list is on show, as the main window's Work group does (#4930).
        .task(id: window.section == .work && model.firstListDrawn ? model.workSource : nil) {
            guard window.section == .work, model.firstListDrawn else { return }
            await model.prefetchWork()
        }
    }

    // MARK: Work

    /// Plan · Forge · Team (#8558), each row a `PaperRow` with its count. The Dashboard is not
    /// here: it is being removed (#8894).
    @ViewBuilder
    private var work: some View {
        ForEach(WorkSectionList.Group.allCases, id: \.self) { group in
            Section(isExpanded: folded(group.rawValue)) {
                ForEach(WorkSectionList.rows(group), id: \.self) { row in
                    workRow(row)
                }
            } header: {
                Text(group.rawValue).appText(.label).foregroundStyle(Paper.secondary)
            }
        }
    }

    private func workRow(_ row: WorkSectionList.Row) -> some View {
        let count = self.count(row)
        return PaperRow(title(row), trailingWords: count.map { "\($0)" }) {
            PaperRowIcon(icon: icon(row))
        } trailing: {
            PaperRowTime(text: count.map { "\($0)" })
        }
        .paperRowSelected(window.pick == row.item)
        .help(help(row))
        .listRowInsets(EdgeInsets())
        .tag(row.item)
    }

    private func title(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.title
        case .messages: "Messages"
        case .docs: "Docs"
        }
    }

    private func icon(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.sidebarIcon
        case .messages: "bubble.left.and.bubble.right"
        case .docs: "doc.text"
        }
    }

    private func help(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.sidebarHelp
        case .messages: MessagesList.sidebarHelp
        case .docs: "Every folder’s Markdown docs and your docs connectors’ pages, read only"
        }
    }

    /// The rows a forge list has read, once it has read them; nothing before, so a count is
    /// never a guess.
    private func count(_ row: WorkSectionList.Row) -> Int? {
        guard case .list(let kind) = row, kind.fromForge || kind == .release else { return nil }
        let list = model.workLists[kind]
        return list.lists == nil ? nil : list.rows.count
    }

    // MARK: Machines

    /// This project (the machines with its folders), then Other machines, folded with their
    /// names on one line, then All Machines (#8558).
    @ViewBuilder
    private var machines: some View {
        let all = (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers
        let split = MachinesSectionList.split(all, projectHosts: Set(folders.map(\.host)))
        Section {
            ForEach(split.project, id: \.self) { machineRow($0) }
        } header: {
            Text("This project").appText(.label).foregroundStyle(Paper.secondary)
        }
        if !split.others.isEmpty {
            Section(isExpanded: $showsOtherMachines) {
                ForEach(split.others, id: \.self) { machineRow($0) }
            } header: {
                HStack(spacing: Paper.Space.s) {
                    Text("Other machines").appText(.label).foregroundStyle(Paper.secondary)
                    if !showsOtherMachines {
                        Text(MachinesSectionList.folded(split.others.map { model.hosts.label($0) }))
                            .appText(.fine)
                            .foregroundStyle(Paper.tertiary)
                            .lineLimit(1)
                    }
                }
            }
        }
        Section {
            Text("All Machines")
                .activityIcon("list.bullet.rectangle")
                .help("Every machine: search, filter, and start, stop or delete many at once")
                .appText(.supporting).sidebarInk(.allMachines).tag(SidebarItem.allMachines)
        }
    }

    private func machineRow(_ host: MachineRef) -> some View {
        MachineRow(host: host) { window.pick = .machine(host) }
            .appText(.supporting).sidebarInk(.machine(host)).tag(SidebarItem.machine(host))
    }

    // MARK: Reports

    /// Cost, Velocity, Cycle time, Achievements (#8558).
    @ViewBuilder
    private var reports: some View {
        let cost = (model.costTab ?? .spend).item
        CostRow().activityIcon("dollarsign.circle",
                               warns: model.costState?.daySpendIsCloseToFull == true || model.costState?.dayTokensAreCloseToFull == true)
            .appText(.supporting).sidebarInk(cost).tag(cost)
        VelocityRow().activityIcon("arrow.triangle.merge")
            .appText(.supporting).sidebarInk(.velocity).tag(SidebarItem.velocity)
        CycleTimeRow().activityIcon("hourglass")
            .appText(.supporting).sidebarInk(.cycletime).tag(SidebarItem.cycletime)
        AchievementsRow().activityIcon("multiply.circle")
            .appText(.supporting).sidebarInk(.achievements).tag(SidebarItem.achievements)
    }

    // MARK: Status

    /// The project's group (Connectors, Events), then App-wide (Runtimes, Secrets, Accounts,
    /// Environment), "Same in every window" (#8558).
    @ViewBuilder
    private var status: some View {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        Section {
            // The project's connectors, one row for all its folders (#3407), as its fold in Sessions has it.
            if let place = (folders.first { $0.host == .mac } ?? folders.first { !model.hostUnreachable($0.host) }
                ?? folders.first)?.key {
                let servers = model.work.mcpServers(in: place)
                let tally = MCPHealthWords.tally(servers)
                let ended = model.endedConnections.inFolders[place].flatMap { ConnectorSetupWords.endedLine([$0]) }
                FolderPageRow(title: "Connectors", systemImage: "server.rack",
                              item: .folderMCPServers(place), warns: tally?.failing == true || ended != nil,
                              count: servers.count)
                    .help([tally?.words ?? "No connectors yet", ended].compactMap { $0 }.joined(separator: ". "))
            }
            EventsRow().activityIcon("list.bullet.rectangle")
                .appText(.supporting).sidebarInk(.events).tag(SidebarItem.events)
        } header: {
            Text("This project").appText(.label).foregroundStyle(Paper.secondary)
        }
        Section {
            RuntimesRow().activityIcon("cpu", warns: tally.map { $0.noneWorking || $0.isLow } ?? false,
                                       tint: tally?.isLow == true ? .warning : .failure)
                .appText(.supporting).sidebarInk(.runtimes).tag(SidebarItem.runtimes)
            ForEach([StatusSecretsKind.secrets, .accounts, .environment], id: \.self) { kind in
                let item = kind.sidebarItem
                StatusSecretsRow(kind: kind, state: model.userScope) { model.work.agent($0)?.title }
                    .activityIcon(kind.systemImage)
                    .appText(.supporting).sidebarInk(item).tag(item)
            }
        } header: {
            HStack(spacing: Paper.Space.s) {
                Text("App-wide").appText(.label).foregroundStyle(Paper.secondary)
                Text(ProjectWindowCards.scope).appText(.fine).foregroundStyle(Paper.tertiary)
            }
        }
    }

    // MARK: Folds

    /// A Work group's fold, open until folded, kept by name.
    private func folded(_ name: String) -> Binding<Bool> {
        Binding(get: { !foldedWords.split(separator: "\n").contains(Substring(name)) },
                set: { open in
                    var names = Set(foldedWords.split(separator: "\n").map(String.init))
                    if open { names.remove(name) } else { names.insert(name) }
                    foldedWords = names.sorted().joined(separator: "\n")
                })
    }
}

/// A page a section's row opens, in a project's window (#8564). The pages are today's, drawn
/// from the app's page state, which the pick sets; each page epic makes its page the
/// project's own (#8761, #8769).
struct SectionPageDetail: View {
    @Environment(AppModel.self) private var model
    let pick: SidebarItem

    /// Whether a pick is one of these pages.
    static func shows(_ pick: SidebarItem?) -> Bool {
        switch pick {
        case .events, .runtimes, .secretsStatus, .accountsStatus, .environmentStatus, .allMachines,
             .spending, .tokens, .time, .velocity, .cycletime, .achievements, .work, .docs, .messages:
            true
        default:
            false
        }
    }

    var body: some View {
        Group {
            switch pick {
            case .events: EventsView()
            case .runtimes: RuntimesView()
            case .secretsStatus: StatusSecretsView(kind: .secrets).id(StatusSecretsKind.secrets)
            case .accountsStatus: StatusSecretsView(kind: .accounts).id(StatusSecretsKind.accounts)
            case .environmentStatus: StatusSecretsView(kind: .environment).id(StatusSecretsKind.environment)
            case .allMachines: MachinesListPage()
            case .spending, .tokens, .time: CostView()
            case .velocity: VelocityView()
            case .cycletime: CycleTimeView()
            case .achievements:
                AchievementsPage(multiplier: model.work.multiplier, read: model.work.multiplierReadAt,
                                 achievements: model.work.achievements,
                                 agentsWorking: model.agents.count { $0.state == .starting || $0.state == .running },
                                 hints: "⌘N new session · ↑↓ move · ⌘K find",
                                 refresh: { await model.refreshMultiplier() })
            case .work: WorkView(model: model).webPlaceLinks()
            case .docs: DocsView()
            case .messages: MessagesView(list: model.messagesList)
            default: EmptyView()
            }
        }
        .paperGround()
        // The page reads the app's page state: the pick sets it, as the main window's sidebar does.
        .onChange(of: pick, initial: true) { _, pick in
            if model.sidebarItem != pick { model.sidebarItem = pick }
        }
    }
}
