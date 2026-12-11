import AgentsKitCore
import AppKit
import SwiftUI

/// The section rail of a project's window (#8564, epic #8559): 56 pt at
/// the far left in the `rail` colour, with a rule to the sidebar, and eight items of 40 × 44.
/// The chosen one has `selection` and the 3 pt accent bar. It never hides: a narrow window
/// and a hidden list keep it (`docs/reference/design-system.md`, Layout). VoiceOver reads it
/// as a tab group: "Machines, tab 6 of 8".
///
/// The eight items fit the window's least height (#8909): the window floor of a project's
/// window is `leastWindowHeight` with the rail. Should the rail still be shorter (a toolbar
/// taller than the floor allows for), the items scroll in it and none is cut.
struct SectionRailView: View {
    @Environment(AppModel.self) private var model
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst
    let window: FolderWindowState
    /// The project's folders: what the badges count (#8565).
    let folders: [DaemonAPI.FolderSummary]
    /// A press on an item: show its section, and the list if it is hidden.
    let press: (SectionRail.Section) -> Void

    /// The rail's items, their gaps and its top and bottom air.
    static var itemsHeight: CGFloat {
        let count = CGFloat(SectionRail.Section.allCases.count)
        return count * Paper.Size.railItemHeight + (count - 1) * Paper.Space.xs + 2 * Paper.Space.s
    }

    /// The least height of a project's window with the rail: its items under a toolbar of 52.
    static var leastWindowHeight: CGFloat { max(420, (itemsHeight + 52).rounded(.up)) }

    var body: some View {
        let badges = badges
        ScrollView(.vertical) {
            VStack(spacing: Paper.Space.xs) {
                ForEach(SectionRail.Section.allCases, id: \.self) { section in
                    let badge = badges[section]
                    SectionRailItem(title: section.rawValue, icon: section.railIcon, isChosen: window.section == section,
                                    badge: badge, keys: MenuKeys.section(section).glyphs,
                                    label: SectionRail.label(of: section, badge: badge),
                                    position: SectionRail.position(of: section)) {
                        press(section)
                    }
                }
            }
            .padding(.vertical, Paper.Space.s)
        }
        .scrollIndicators(.never)
        .scrollBounceBehavior(.basedOnSize)
        .frame(width: Paper.Size.railWidth)
        .frame(maxHeight: .infinity)
        // The rail's colour runs up under the title bar, as the sidebar's does.
        .background(Paper.rail.ignoresSafeArea())
        // The rule starts under the title bar, so it never cuts the window's buttons (#9005).
        .overlay(alignment: .trailing) {
            Rectangle().fill(Paper.rule).frame(width: 1).ignoresSafeArea(edges: .bottom)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Sections")
    }
}

extension SectionRailView {
    /// Each item's badge (#8565), from counts the window already reads, for this project only:
    /// Sessions is its Needs you (as the list's group counts it) and the machine and account
    /// cards that ask, which every window counts; Machines is its machines whose row says
    /// "Waiting for you" (#9498): an offline or stopped machine, or one being set up, is a state
    /// its row says, not a need its list shows, so Welcome alone counts it.
    /// Status has none: the runtimes are the app's, so their dot is on Welcome's Status (#9218).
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
            .count { MachinePageWords.rowNeedsYou(need: model.need(of: $0), status: model.machineShownStatus($0).kind) }
        var badges: [SectionRail.Section: SectionRail.Badge] = [:]
        for section in SectionRail.Section.allCases {
            badges[section] = SectionRail.badge(of: section, sessions: sessions, machines: machines, status: nil)
        }
        return badges
    }
}

/// One item of a rail: an icon of 20 and a one-word label in `fine`, and its badge (#8565)
/// at the icon's top right. A project's window's rail and Welcome's (#9092) draw it.
struct SectionRailItem: View {
    let title: String
    let icon: String
    let isChosen: Bool
    let badge: SectionRail.Badge?
    /// Its key's glyphs, for the help tag: "⌘1".
    let keys: String
    /// What VoiceOver says: "Sessions, 2 need you".
    let label: String
    /// What VoiceOver says after it: "tab 1 of 8".
    let position: String
    let press: () -> Void
    @Environment(\.appearsActive) private var appearsActive
    @State private var hovering = false

    var body: some View {
        VStack(spacing: 2) {
            Image(icon: icon)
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
            // Wider than the item, never wider than the rail: "Connectors" scales a little (#8909).
            Text(title)
                .appText(.fine)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
                .frame(width: Paper.Size.railWidth - Paper.Space.xs)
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
        // With its key (#8740): "Sessions: 2 need you (⌘1)".
        .help((badge.map { "\(title): \($0.words)" } ?? title) + " (\(keys))")
        // One element, so the label is not stacked on its Text's (stacked labels crash AppKit).
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(label)
        .accessibilityValue(position)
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
        case .workflows: "flowchart"
        case .artifacts: "shippingbox"
        case .connectors: "bolt.horizontal.circle"
        case .machines: "desktopcomputer"
        case .reports: "chart.bar"
        // The wireframe's `activity` is not in the icon set: Broadcast, live.
        case .status: "antenna.radiowaves.left.and.right"
        }
    }
}

/// The list's top line (#8564): the section's name and +, which adds that section's own thing
/// (#9329): New session in Sessions, New Workflow… in Workflows (Project Settings ▸ Workflows,
/// where a file is added), Add Connector… in Connectors (the catalogue, over the project's
/// connectors page), Add a machine in Machines (its sheet). Work, Artifacts, Reports
/// and Status have nothing to add, so no +. ⌘N is New session in every section (the File menu).
struct SectionListTop: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    var folders: [DaemonAPI.FolderSummary] = []

    private var connectorsPlace: FolderKey? { SectionPagesList.connectorsPlace(folders, model: model) }

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Text(window.section.rawValue)
                .appText(.label)
                .foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 0)
            if let add = SectionRail.add(in: window.section, canAddConnector: connectorsPlace?.host == .mac) {
                PaperIconButton(add.title, icon: "plus",
                                shortcut: add == .session ? MenuKeys.newSession : nil) { act(add) }
            }
        }
        .padding(.leading, Paper.Space.m)
        .padding(.trailing, Paper.Space.s)
        .frame(height: Paper.Size.rowHeight + Paper.Space.s)
    }

    private func act(_ add: SectionRail.Add) {
        switch add {
        case .session:
            window.pick = .folder(model.newSessionFolder(in: window))
            window.requests.focusPrompt()
        case .workflow:
            window.requests.projectSettings = .workflows
        case .connector:
            guard let place = connectorsPlace else { return }
            window.pick = .folderMCPServers(place)
            window.requests.wantsAddConnector = true
        case .machine:
            window.requests.folderSheet = .addMachine
        }
    }
}

/// The list's search field (#8564), under its top line: the system's sidebar field always goes
/// to the top of the column, above the top line, so the list draws a rounded field as Open
/// Project's is.
struct SectionSearchField: View {
    @Binding var query: String
    /// The section it searches (#8739): only the one on show.
    var section: SectionRail.Section = .sessions
    /// The words in the empty field, for a list that is not a section's: App Settings' rail (#8751).
    var placeholder: String?
    /// Where ⌘F puts the focus, for a window that has no Find menu item of its own (#8751).
    var focus: FocusState<Bool>.Binding?
    /// The window's, for Find Session (⌥⌘F, #8740), which puts the keyboard here.
    @Environment(WindowRequests.self) private var requests: WindowRequests?
    @FocusState private var focused: Bool

    private var prompt: String {
        placeholder ?? (section == .sessions ? SessionSearchWords.prompt : SectionSearch.prompt(section))
    }

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "magnifyingglass")
                .foregroundStyle(Paper.tertiary)
                .accessibilityHidden(true)
            field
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
        .onChange(of: requests?.wantsSessionSearchFocus ?? false, initial: true) { _, wants in
            guard wants else { return }
            requests?.wantsSessionSearchFocus = false
            if let focus { focus.wrappedValue = true } else { focused = true }
        }
    }

    @ViewBuilder
    private var field: some View {
        let field = TextField(prompt, text: $query)
            .textFieldStyle(.plain)
            .accessibilityLabel(prompt)
        if let focus { field.focused(focus) } else { field.focused($focused) }
    }
}

/// The list's foot line (#8564): "shop · 2 folders · 40 sessions", and the Project Settings cog
/// as with the rail off (#9178), not a one-item menu named More at the top.
struct SectionListFoot: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    let folders: [DaemonAPI.FolderSummary]

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            HStack(spacing: Paper.Space.s) {
                Image(icon: "desktopcomputer")
                    .foregroundStyle(Paper.tertiary)
                Text(SectionRail.foot(project: project, folders: folders.count,
                                      sessions: SectionRail.sessionCount(folders)))
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
            .accessibilityElement(children: .combine)
            Spacer(minLength: 0)
            ProjectSettingsCog(window: window)
        }
        .padding(.leading, Paper.Space.m)
        .padding(.trailing, Paper.Space.s)
        .padding(.vertical, Paper.Space.xs)
        .overlay(alignment: .top) { Divider() }
    }

    private var project: String {
        folders.first.flatMap { model.projectNames.name(of: $0.project) } ?? folders.first?.name ?? ""
    }
}

/// The list of Work, Workflows, Artifacts, Connectors, Machines, Reports or Status (#8564,
/// #8909): rows of the sidebar's list, each a page. Sessions keeps the folder window's own list.
struct SectionPagesList: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    let folders: [DaemonAPI.FolderSummary]
    /// The search's words once typing pauses (#8739), trimmed; empty with no search.
    var words = ""
    @AppStorage("sectionRail.folded", store: WindowDefaults.store) private var foldedWords = ""
    @FocusState private var listFocused: Bool
    /// The Reports rail's Cost and Velocity lines from the project's own answers (#9496).
    @State private var railCost: String?
    @State private var railVelocity: String?

    private var pick: Binding<SidebarItem?> {
        Binding(get: { window.pick }, set: { if let item = $0, window.pick != item { window.pick = item } })
    }

    private var finds: SectionSearchFinds {
        SectionSearchFinds(model: model, folders: folders, words: words, workLists: model.workLists(for: window))
    }

    var body: some View {
        Group {
            if finds.isSearching, !hasMatches {
                SectionNoMatch(section: window.section, finds: finds) { section in
                    withAnimation(Paper.Motion.standard) { window.section = section }
                }
            } else {
                list
            }
        }
        // Work's lists read ahead once the list is on show, as the main window's Work group does (#4930);
        // under a search too, which looks in what they read.
        .task(id: window.section == .work && model.firstListDrawn ? model.workSource : nil) {
            guard window.section == .work, model.firstListDrawn else { return }
            // The window's own lists (#9433): only its project's rows are read, never the whole app's.
            await ProjectWorkModel(base: model, lists: model.workLists(for: window), window: window).prefetchWork()
        }
    }

    /// Whether the section on show has something that matches the search.
    private var hasMatches: Bool {
        let finds = finds
        switch window.section {
        case .sessions: return true
        case .work:
            return WorkSectionList.Group.allCases.flatMap(WorkSectionList.rows)
                .contains { finds.shows($0, title: SectionSearchFinds.title($0)) }
        case .machines:
            return finds.projectMachines.contains(where: finds.shows)
        case .workflows: return finds.workflowCount > 0 || finds.shows(page: ArchivedPage.Workflows.title)
        case .artifacts: return SectionSearchFinds.artifactPages.contains(where: finds.shows(page:))
        case .connectors: return SectionSearchFinds.connectorPages.contains(where: finds.shows(page:))
        case .reports: return SectionSearchFinds.reportPages.contains(where: finds.shows(page:))
        case .status: return SectionSearchFinds.statusPages.contains(where: finds.shows(page:))
        }
    }

    private var list: some View {
        List(selection: pick) {
            switch window.section {
            case .sessions: EmptyView()
            case .work: work
            case .workflows: workflows
            case .artifacts: artifacts
            case .connectors: connectors
            case .machines: machines
            case .reports: reports
            case .status: status
            }
        }
        .listStyle(.sidebar)
        .background(SidebarHighlightOff())
        .focused($listFocused)
        .sectionListKeyboard(window, focused: $listFocused)
        .environment(\.sidebarPicks, SidebarPicks(items: Set(window.pick.map { [$0] } ?? []), listFocused: listFocused))
        .environment(\.sidebarRowSize, .small)
        .paperRowMatch(words)
        .scrollContentBackground(.hidden)
        // Reports' lines read the project's answers, as Cost and Achievements do, never the app's
        // day (#9496): while Reports shows, and again when a merge moves the Multiplier or the day's
        // tokens move.
        .task(id: window.section == .reports ? RailRead(project: model.workProject(of: window).id,
                                                        multiplier: model.work.multiplier,
                                                        tokens: model.costState?.tokensToday) : nil) {
            guard window.section == .reports else { return }
            await readRail()
        }
    }

    // MARK: Work

    /// Plan · Forge · Team (#8558), each row a `PaperRow` with its count. The Dashboard is not
    /// here: it is being removed (#8894).
    @ViewBuilder
    private var work: some View {
        let finds = finds
        ForEach(WorkSectionList.Group.allCases, id: \.self) { group in
            let rows = WorkSectionList.rows(group).filter { finds.shows($0, title: title($0)) }
            if !rows.isEmpty {
                // A search holds every group open, so a match is never folded away.
                Section(isExpanded: finds.isSearching ? .constant(true) : folded(group.rawValue)) {
                    ForEach(rows, id: \.self) { row in
                        workRow(row)
                        if case .list(let kind) = row {
                            ForEach(finds.work(kind)) { item in workItem(item, kind: kind) }
                        }
                    }
                } header: {
                    Text(group.rawValue).appText(.label).foregroundStyle(Paper.secondary)
                }
            }
        }
    }

    /// An issue, pull request or release that matches the search (#8739), one level in under
    /// its list: a click opens it on the list's page.
    private func workItem(_ item: WorkList.Row, kind: WorkList.Kind) -> some View {
        let short = WorkList.shortRef(item.node.ref)
        let title = WorkList.titleSaysRef(item.title, item.node.ref) ? item.title : "\(short) \(item.title)"
        return PaperRow(title, level: 1) {
            PaperRowIcon(icon: kind.sidebarIcon)
        } trailing: {
            EmptyView()
        }
        .contentShape(Rectangle())
        .onTapGesture { open(item, kind: kind) }
        .listRowInsets(EdgeInsets())
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open(item, kind: kind) }
    }

    /// A found item, on its list's page in this window (#9314): Back goes to the list.
    private func open(_ item: WorkList.Row, kind: WorkList.Kind) {
        if window.pick != .work(kind) { window.pick = .work(kind) }
        window.showWork(WorkPlace(kind: kind, ref: item.node.ref, fromList: true))
    }

    private func workRow(_ row: WorkSectionList.Row) -> some View {
        let count = finds.isSearching ? nil : self.count(row)
        let matched: String? = if finds.isSearching, case .list(let kind) = row, SectionSearchFinds.workKinds.contains(kind) {
            SectionSearch.count(finds.work(kind).count, of: finds.workTotal(kind))
        } else {
            nil
        }
        let trailing = matched ?? count.map { "\($0)" }
        let label = PaperRow(title(row), trailingWords: trailing) {
            PaperRowIcon(icon: icon(row))
        } trailing: {
            PaperRowTime(text: trailing)
        }
        return Group {
            // List selection does not change when the selected row is clicked again.
            if let kind = window.selectedWorkDetailKind, row.item == .work(kind) {
                Button(action: window.showSelectedWorkList) {
                    label.contentShape(Rectangle())
                }
                .paperRowButton()
            } else {
                label
            }
        }
        .paperRowSelected(window.pick == row.item)
        .help(help(row))
        .listRowInsets(EdgeInsets())
        .tag(row.item)
    }

    private func title(_ row: WorkSectionList.Row) -> String { SectionSearchFinds.title(row) }

    private func icon(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.sidebarIcon
        case .messages: "bubble.left.and.bubble.right"
        case .docs: "doc.text"
        }
    }

    private func help(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.sidebarHelp(project: true)
        case .messages: MessagesList.sidebarHelp
        case .docs: "Every folder’s Markdown docs and your docs connectors’ pages, read only"
        }
    }

    /// The rows a forge list has read, once it has read them; nothing before, so a count is
    /// never a guess.
    private func count(_ row: WorkSectionList.Row) -> Int? {
        guard case .list(let kind) = row, kind.fromForge || kind == .release else { return nil }
        let list = model.workLists(for: window)[kind]
        return list.lists == nil ? nil : list.rows.count
    }

    // MARK: Workflows

    /// The project's live workflows (#8909): each folder's own, then a row for each folder's
    /// archived ones. Each row opens the workflow's page, as in Sessions. The person's own are
    /// on Welcome's Status (#9218).
    @ViewBuilder
    private var workflows: some View {
        let keys = folders.map(\.key)
        let finds = finds
        let groups = WorkflowsSectionList.groups(folders.map { ($0.key, label($0)) }) { model.work.workflows(in: $0.folder) }
            .compactMap { group in
                let rows = group.rows.filter(finds.shows)
                return rows.isEmpty ? nil : WorkflowsSectionList.Group(title: group.title, folder: group.folder, rows: rows)
            }
        let archived = finds.shows(page: ArchivedPage.Workflows.title)
            ? WorkflowsSectionList.archived(keys) { model.work.workflows(in: $0.folder) } : []
        if groups.isEmpty, archived.isEmpty, !finds.isSearching {
            SectionListEmpty(words: "No workflows yet. A workflow is a file in a folder’s .agents/workflows.")
        }
        ForEach(groups, id: \.title) { group in
            Section(isExpanded: finds.isSearching ? .constant(true) : folded("Workflows/" + group.title)) {
                ForEach(group.rows) { WorkflowListRow(summary: $0, folder: group.folder) }
            } header: {
                Text(group.title).appText(.label).foregroundStyle(Paper.secondary)
            }
        }
        if !archived.isEmpty {
            Section {
                ForEach(archived, id: \.folder) { entry in
                    let title = folders.count == 1 ? ArchivedPage.Workflows.title
                        : "\(ArchivedPage.Workflows.title) · \(folders.first { $0.key == entry.folder }.map(label) ?? "")"
                    pageRow(title, icon: ArchivedPage.Workflows.systemImage, item: .archivedWorkflows(entry.folder),
                            count: entry.count, help: ArchivedPage.workflowCount(entry.count))
                }
            }
        }
    }

    /// A folder's name in the list: `server:Folder` on a server, as in Sessions.
    private func label(_ summary: DaemonAPI.FolderSummary) -> String {
        SidebarOrder.label(summary) { model.hosts.label($0) }
    }

    // MARK: Artifacts

    /// The project's artifacts (#8909): one row, the page that lists, searches and opens
    /// them. Kept by the control plane for a project, so a folder in no project has none.
    @ViewBuilder
    private var artifacts: some View {
        let finds = finds
        if !finds.shows(page: "All artifacts") {
            EmptyView()
        } else if let main = folders.first(where: { $0.project != nil }) {
            pageRow("All artifacts", icon: "shippingbox", item: .projectArtifacts(main.key), count: nil,
                    help: "Every build output, image, package and report the project keeps")
        } else {
            SectionListEmpty(words: "Artifacts are kept for a project. This folder is in none.")
        }
    }

    // MARK: Connectors

    /// The project's connectors (#8909): one row for all its folders (#3407), red when one
    /// does not answer or a slot's connection ended, with how many.
    @ViewBuilder
    private var connectors: some View {
        let finds = finds
        if finds.shows(page: "All connectors"), let place = connectorsPlace {
            let servers = model.work.mcpServers(in: place)
            let tally = MCPHealthWords.tally(servers)
            let ended = model.endedConnections.inFolders[place].flatMap { ConnectorSetupWords.endedLine([$0]) }
            pageRow("All connectors", icon: "bolt.horizontal.circle", item: .folderMCPServers(place),
                    count: servers.count, warns: tally?.failing == true || ended != nil,
                    help: [tally?.words ?? "No connectors yet", ended].compactMap { $0 }.joined(separator: ". "))
        }
    }

    /// One page's row: a `PaperRow` with its icon (red when it warns) and its count.
    private func pageRow(_ title: String, icon: String, item: SidebarItem, count: Int?, warns: Bool = false,
                         help: String) -> some View {
        let words = count.flatMap { $0 > 0 ? "\($0)" : nil }
        return PaperRow(title, trailingWords: words) {
            PaperRowIcon(icon: icon, tint: warns ? StateTint.failure.color : nil)
        } trailing: {
            PaperRowTime(text: words)
        }
        .paperRowSelected(window.pick == item)
        .help(help)
        .listRowInsets(EdgeInsets())
        .tag(item)
    }

    // MARK: Machines

    /// This project: the machines with its folders (#8558). Every other machine, and All
    /// Machines, are on Welcome's Machines (#9218).
    @ViewBuilder
    private var machines: some View {
        let finds = finds
        let mine = finds.projectMachines.filter(finds.shows)
        if mine.isEmpty, !finds.isSearching {
            SectionListEmpty(words: "No machines yet. A machine is here once it holds one of the project’s folders.")
        }
        if !mine.isEmpty {
            Section {
                ForEach(mine, id: \.self) { machineRow($0) }
            } header: {
                Text("This project").appText(.label).foregroundStyle(Paper.secondary)
            }
        }
    }

    private func machineRow(_ host: MachineRef) -> some View {
        Group {
            // A machine that runs only the control plane runs no host, so a machine row would
            // say offline: its row's dot is the window's connection to it (#6591, #9093).
            if model.runsControlPlane(host), ControlPlaneMachine.controlOnly(model.controlPlaneHost(host)) {
                ControlPlaneRow(host: host) { window.pick = .machine(host) }
            } else {
                MachineRow(host: host) { window.pick = .machine(host) }
            }
        }
        .appText(.supporting).sidebarInk(.machine(host)).tag(SidebarItem.machine(host))
    }

    // MARK: Reports

    /// Cost, Velocity, Cycle time, Achievements (#8558).
    @ViewBuilder
    private var reports: some View {
        let finds = finds
        let cost = (model.costTab ?? .spend).item
        if finds.shows(page: "Cost") {
            // No warning here: the daily limit is for all projects, so its warning is Welcome's Status dot (#8774).
            CostRow(source: .project(railCost)).activityIcon("dollarsign.circle")
                .appText(.supporting).sidebarInk(cost).tag(cost)
        }
        if finds.shows(page: "Velocity") {
            VelocityRow(source: .project(railVelocity)).activityIcon("arrow.triangle.merge")
                .appText(.supporting).sidebarInk(.velocity).tag(SidebarItem.velocity)
        }
        if finds.shows(page: "Cycle time") {
            CycleTimeRow().activityIcon("hourglass")
                .appText(.supporting).sidebarInk(.cycletime).tag(SidebarItem.cycletime)
        }
        if finds.shows(page: "Achievements") {
            AchievementsRow().activityIcon("multiply.circle")
                .appText(.supporting).sidebarInk(.achievements).tag(SidebarItem.achievements)
        }
    }

    private struct RailRead: Equatable {
        let project: String
        let multiplier: DaemonAPI.Multiplier?
        let tokens: Int?
    }

    private func readRail() async {
        let project = model.workProject(of: window)
        let keys = window.project.map(model.folders(of:)) ?? [window.key]
        if let answers = await model.projectUsage(project, keys: keys, range: .day) {
            guard !Task.isCancelled else { return }
            railCost = ProjectCost(range: .day, machines: answers).railWords
        }
        guard !Task.isCancelled else { return }
        if case .project(let id)? = window.project {
            if let multiplier = await model.projectMultiplier(project: id), !Task.isCancelled {
                railVelocity = ProjectReports.railVelocityWords(multiplier)
            }
        } else {
            // A folder's own window: the Mac's figures, as its Achievements page shows them.
            railVelocity = ProjectReports.railVelocityWords(model.work.multiplier)
        }
    }

    // MARK: Status

    /// The project's group, under its name (#8774): Autopilot (opens Work ▸ Next, with the
    /// Autopilot card), Connectors (opens the project's connectors, red when one does not
    /// answer) and Events. The App-wide pages (Runtimes and allowances, Secrets, Accounts,
    /// Environment, Your connectors) and the daily limit are on Welcome's Status (#9218).
    @ViewBuilder
    private var status: some View {
        let finds = finds
        let pages = StatusSection.projectPages.filter(finds.shows(page:))
        if !pages.isEmpty {
            Section {
                if pages.contains(StatusSection.autopilot) {
                    // As the folders' records say it: each folders/changed carries the mode (#9501).
                    let autopilot = DaemonAPI.AutopilotMode.of(autopilotFolders.map(\.folder))
                    statusRow(StatusSection.autopilot, detail: StatusSection.autopilotWords(autopilot) ?? "Off",
                              icon: "paperplane", item: .work(.next),
                              help: "Whether Autopilot starts this project’s ready work. Opens Next, with its card")
                }
                if pages.contains(StatusSection.connectors), let place = connectorsPlace {
                    let tally = MCPHealthWords.tally(model.work.mcpServers(in: place))
                    statusRow(StatusSection.connectors, detail: StatusSection.connectorWords(tally?.words),
                              icon: "bolt.horizontal.circle", item: .folderMCPServers(place),
                              warns: tally?.failing == true, help: "This project’s connectors and their health")
                }
                if pages.contains(StatusSection.events) {
                    EventsRow().activityIcon("list.bullet.rectangle")
                        .appText(.supporting).sidebarInk(.events).tag(SidebarItem.events)
                }
            } header: {
                Text(model.workProject(of: window).name).appText(.label).foregroundStyle(Paper.secondary)
            }
        }
    }

    /// Where the project's connectors are read: this Mac's folder first, then one on a machine
    /// that answers, as the Connectors section reads them.
    private var connectorsPlace: FolderKey? { Self.connectorsPlace(folders, model: model) }

    /// Where a project of `folders` reads its connectors: its folder on this Mac first, then one
    /// on a machine that answers, then any.
    static func connectorsPlace(_ folders: [DaemonAPI.FolderSummary], model: AppModel) -> FolderKey? {
        (folders.first { $0.host == .mac } ?? folders.first { !model.hostUnreachable($0.host) } ?? folders.first)?.key
    }

    /// The project's folders, those on a machine that answers first: where its Autopilot is read.
    private var autopilotFolders: [DaemonAPI.FolderSummary] {
        folders.filter { !model.hostUnreachable($0.host) } + folders.filter { model.hostUnreachable($0.host) }
    }

    /// A row of the project's Status group: its name, a grey line, and its icon (red when it warns).
    private func statusRow(_ title: String, detail: String, icon: String, item: SidebarItem, warns: Bool = false,
                           help: String) -> some View {
        PaperRow(title, detail: detail, icon: icon, tint: warns ? StateTint.failure.color : nil, time: nil)
            .paperRowSelected(window.pick == item)
            .help(help)
            .listRowInsets(EdgeInsets())
            .tag(item)
    }

    // MARK: Folds

    /// A Work or Workflows group's fold, open until folded, kept by name.
    private func folded(_ name: String) -> Binding<Bool> {
        Binding(get: { !foldedWords.split(separator: "\n").contains(Substring(name)) },
                set: { open in
                    var names = Set(foldedWords.split(separator: "\n").map(String.init))
                    if open { names.remove(name) } else { names.insert(name) }
                    foldedWords = names.sorted().joined(separator: "\n")
                })
    }
}

/// A line in a section's list with no rows: what would be here, in `fine`.
private struct SectionListEmpty: View {
    let words: String

    var body: some View {
        Text(words)
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
            // A sidebar list's rows are one line; this one wraps, never cut (#9333).
            .lineLimit(nil)
            .fixedSize(horizontal: false, vertical: true)
            .listRowSeparator(.hidden)
    }
}

/// A page a section's row opens, in a project's window (#8564). The pages are today's, drawn
/// from the app's page state, which the pick sets; each page epic makes its page the
/// project's own (#8761, #8769).
struct SectionPageDetail: View {
    @Environment(AppModel.self) private var model
    let pick: SidebarItem
    /// The window it is drawn in: Work shows only its project (#8762). Nil in Welcome, which has no project.
    var window: FolderWindowState?

    /// The project the window's reports count (#8773): nil in Welcome, which has no project.
    private var reportProject: ReportProject? {
        guard let window else { return nil }
        let project = model.workProject(of: window)
        if case .project(let id)? = window.project { return ReportProject(id: id, name: project.name) }
        // No project id: the window's own folders on this Mac, whose lineage the pages read (#9501).
        let keys = window.project.map(model.folders(of:)) ?? [window.key]
        let here = keys.filter { $0.host == .mac || model.isOnThisMac($0.host) }.map(\.folder.path)
        return ReportProject(id: nil, name: project.name, folders: here)
    }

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
            // A project's window shows its folders' events and what its sessions wait for (#8774).
            case .events: EventsView(folders: window.map { Set(($0.project.map(model.folders(of:)) ?? [$0.key]).map(\.folder)) })
            case .runtimes: RuntimesView()
            case .secretsStatus: StatusSecretsView(kind: .secrets).id(StatusSecretsKind.secrets)
            case .accountsStatus: StatusSecretsView(kind: .accounts).id(StatusSecretsKind.accounts)
            case .environmentStatus: StatusSecretsView(kind: .environment).id(StatusSecretsKind.environment)
            case .allMachines: MachinesListPage { window?.pick = .machine($0) }
            case .spending, .tokens, .time:
                // A project's window shows only its project (#8772); Welcome the app-wide Cost.
                if let window { ProjectCostView(window: window) } else { CostView() }
            case .velocity:
                if let project = reportProject { ProjectVelocityPage(project: project) } else { VelocityView() }
            case .cycletime:
                if let project = reportProject { ProjectCycleTimePage(project: project) } else { CycleTimeView() }
            case .achievements:
                if let project = reportProject {
                    ProjectAchievementsPage(project: project)
                } else {
                    AchievementsPage(multiplier: model.work.multiplier, read: model.work.multiplierReadAt,
                                 achievements: model.work.achievements,
                                 agentsWorking: model.agents.count { $0.state == .starting || $0.state == .running },
                                 hints: "⌘N new session · ↑↓ move · ⌘K find",
                                 refresh: { await model.refreshMultiplier() })
                }
            case .work:
                if let window {
                    ProjectWorkPage(window: window)
                } else {
                    WorkView(model: model).webPlaceLinks()
                }
            case .docs:
                if let window {
                    ProjectDocsPage(window: window)
                } else {
                    DocsView()
                }
            case .messages:
                if let window {
                    ProjectMessagesPage(window: window)
                } else {
                    MessagesView(list: model.messagesList)
                }
            default: EmptyView()
            }
        }
        .paperGround()
        // The page reads the app's page state: the pick sets it, as the main window's sidebar does.
        .onChange(of: pick, initial: true) { _, pick in
            if window != nil, case .work = pick { return }
            if model.sidebarItem != pick { model.sidebarItem = pick }
        }
    }
}

/// Work in a project's window (#8762): the window's own lists, fixed to its project, which
/// follows the project's folders as they are added or go.
private struct ProjectWorkPage: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    var body: some View {
        let lists = model.workLists(for: window)
        WorkView(model: ProjectWorkModel(base: model, lists: lists, window: window))
            .webPlaceLinks()
            .onChange(of: model.workProject(of: window), initial: true) { _, project in
                if lists.project != project { lists.project = project }
            }
    }
}

/// Docs in a project's window (#8766): the window's own list, of its project's folders only, which follows the
/// project's folders as they are added or go.
private struct ProjectDocsPage: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    var body: some View {
        let list = model.docsList(for: window)
        DocsView(list: list)
            .onChange(of: model.workProject(of: window), initial: true) { _, project in
                if list.project != project { list.project = project }
            }
            // A doc opened or the list again goes on the window's Back and Forward (#9471).
            .onChange(of: model.docsHistory.current, initial: true) { _, place in
                window.showDocs(place ?? DocsPlace())
            }
    }
}

/// Messages in a project's window (#8766): the window's own list, of its project's folders' connectors only.
private struct ProjectMessagesPage: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState

    var body: some View {
        let list = model.messagesList(for: window)
        // The window's Back goes from a conversation to the list (#9471): Messages draws none of its own.
        MessagesView(list: list, windowBack: true)
            .onChange(of: model.workProject(of: window), initial: true) { _, project in
                if list.project != project { list.project = project }
            }
            .onChange(of: list.open?.id, initial: true) { _, id in window.showConversation(id) }
    }
}

// MARK: - Search (#8739)

/// What the rail's search finds in each section of a project's window (#8739): Sessions its
/// titles, labels, folders and what was said; Work the forge lists already read (no forge call
/// per key); Machines names and states; Reports and Status their pages' names.
@MainActor
struct SectionSearchFinds {
    let model: AppModel
    let folders: [DaemonAPI.FolderSummary]
    /// The search's words, trimmed; empty when there is no search.
    let words: String
    /// The window's own Work lists (#8762): the search finds this project's rows only. Nil: the app's.
    var workLists: WorkLists?

    var isSearching: Bool { !words.isEmpty }

    /// Work's lists whose rows were read, which the search looks in.
    static let workKinds: [WorkList.Kind] = [.issue, .pr, .release]

    // MARK: Sessions

    /// Each folder's fold, as the search leaves it: made once, on first ask (#9327), and
    /// handed to the Sessions list, which would make them again.
    var folds: [SidebarFolderFold] {
        if let made = made.folds { return made }
        let folds = folders.map { summary in
            SidebarFolderFold(summary.key, label: SidebarOrder.label(summary) { model.hosts.label($0) },
                              in: model.work, query: words, isOpen: true)
        }
        made.folds = folds
        return folds
    }

    /// What a value of these finds made once: a view makes it again on every draw.
    final class Made {
        var folds: [SidebarFolderFold]?
    }

    let made = Made()

    /// How many sessions match, live and archived, each once.
    var sessions: Int {
        guard isSearching else { return 0 }
        var ids = Set<UUID>()
        for fold in folds {
            ids.formUnion((fold.pinned + fold.sessions + fold.archived).map(\.id))
            for group in fold.issueGroups { ids.formUnion(group.sessions.map(\.id)) }
        }
        return ids.count
    }

    /// Whether Sessions has something to list under the search: a session, a workflow or a
    /// folder whose name matches.
    var sessionsShown: Bool { !isSearching || folds.contains(where: \.isShown) }

    // MARK: Work

    /// The rows a Work list has read that match, in its order.
    func work(_ kind: WorkList.Kind) -> [WorkList.Row] {
        guard isSearching, Self.workKinds.contains(kind) else { return [] }
        return projectRows(kind).filter { SectionSearch.matchesWorkItem(title: $0.title, ref: $0.node.ref, words) }
    }

    /// How many rows a Work list has read.
    func workTotal(_ kind: WorkList.Kind) -> Int { projectRows(kind).count }

    private var lists: WorkLists { workLists ?? model.workLists }

    /// The rows a Work list read of the window's project (#8762), in every state and with no filter.
    private func projectRows(_ kind: WorkList.Kind) -> [WorkList.Row] {
        let list = lists[kind]
        return WorkList.filter(list.all, WorkList.Filter(state: .all, project: list.filter.project), projects: list.projectRepos)
    }

    /// Whether a Work row is shown: its name matches, or it has items that match.
    func shows(_ row: WorkSectionList.Row, title: String) -> Bool {
        guard isSearching else { return true }
        if SectionSearch.matches(title, words) { return true }
        if case .list(let kind) = row { return !work(kind).isEmpty }
        return false
    }

    // MARK: Machines

    /// A machine's name and state, which its search matches.
    func texts(of host: MachineRef) -> [String] {
        let dot = MachineDot.of(model.hosts.controlRows[host], online: !model.hostUnreachable(host),
                                starting: model.hostsBeingStarted.contains(host))
        return [model.hosts.label(host), SectionSearch.state(dot)]
    }

    func shows(_ host: MachineRef) -> Bool { !isSearching || SectionSearch.matches(texts(of: host), words) }

    /// The machines with the project's folders, in the app's order (#9218): the others are Welcome's.
    var projectMachines: [MachineRef] {
        MachinesSectionList.split((model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers,
                                  projectHosts: Set(folders.map(\.host))).project
    }

    // MARK: Pages

    /// Whether a page's row is shown: its name matches.
    func shows(page title: String) -> Bool { !isSearching || SectionSearch.matches(title, words) }

    static let reportPages = ["Cost", "Velocity", "Cycle time", "Achievements"]
    static let artifactPages = ["All artifacts"]
    static let connectorPages = ["All connectors"]

    // MARK: Workflows

    /// Whether a workflow's row is shown: its name matches.
    func shows(_ workflow: WorkflowSummary) -> Bool { !isSearching || SectionSearch.matches(workflow.workflow.name, words) }

    /// How many of the project's live workflows match.
    var workflowCount: Int {
        let groups = WorkflowsSectionList.groups(folders.map { ($0.key, $0.name) }) { model.work.workflows(in: $0.folder) }
        return groups.reduce(0) { $0 + $1.rows.count(where: shows) }
    }
    /// Status's pages in a project's window (#8774): the App-wide ones are on Welcome (#9218).
    static let statusPages = StatusSection.projectPages

    // MARK: Every section

    /// What each section has that matches, for the empty state.
    var all: [SectionSearch.Matches] {
        guard isSearching else { return [] }
        var counts: [WorkList.Kind: Int] = [:]
        for kind in Self.workKinds { counts[kind] = work(kind).count }
        let items = counts.values.reduce(0, +)
        let workPages = WorkSectionList.Group.allCases.flatMap(WorkSectionList.rows)
            .count { SectionSearch.matches(Self.title($0), words) }
        return [
            .init(.sessions, count: sessions, noun: .session),
            items > 0 ? .init(.work, count: items, noun: SectionSearch.workNoun(counts))
                : .init(.work, count: workPages, noun: .page),
            .init(.workflows, count: workflowCount, noun: .workflow),
            .init(.artifacts, count: Self.artifactPages.count(where: shows(page:)), noun: .page),
            .init(.connectors, count: Self.connectorPages.count(where: shows(page:)), noun: .page),
            .init(.machines, count: projectMachines.count(where: shows), noun: .machine),
            .init(.reports, count: Self.reportPages.count(where: shows(page:)), noun: .page),
            .init(.status, count: Self.statusPages.count(where: shows(page:)), noun: .page),
        ]
    }

    /// The other sections that match.
    func elsewhere(than section: SectionRail.Section) -> [SectionSearch.Matches] {
        SectionSearch.elsewhere(all, shown: section)
    }

    /// The project's machines that are offline, so were not searched.
    var offline: String? {
        var seen = Set<MachineRef>()
        let hosts = folders.map(\.host).filter { model.hostUnreachable($0) && seen.insert($0).inserted }
        return SectionSearch.offline(hosts.map { model.hosts.label($0) })
    }

    /// A Work row's name.
    static func title(_ row: WorkSectionList.Row) -> String {
        switch row {
        case .list(let kind): kind.title
        case .messages: "Messages"
        case .docs: "Docs"
        }
    }
}

/// A search that matches nothing in the section on show (#8739): the other sections that
/// match, each a link there that keeps the words, and the offline machines not searched.
struct SectionNoMatch: View {
    let section: SectionRail.Section
    let finds: SectionSearchFinds
    let go: (SectionRail.Section) -> Void

    var body: some View {
        let elsewhere = finds.elsewhere(than: section)
        ContentUnavailableView(SectionSearch.noMatchTitle(section), icon: "magnifyingglass",
                               description: Text(SectionSearch.noMatchDetail(finds.words, elsewhere: elsewhere))) {
            VStack(spacing: Paper.Space.xs) {
                ForEach(elsewhere, id: \.self) { matches in
                    Button(matches.line) { go(matches.section) }
                        .paperLink()
                        .help(SectionSearch.goHelp(matches.section))
                }
                if let offline = finds.offline {
                    Text(offline)
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .multilineTextAlignment(.center)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
