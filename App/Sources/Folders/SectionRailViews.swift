import AgentsKitCore
import AppKit
import SwiftUI

/// The section rail of a project's window (#8564, epic #8559), behind `section-rail`: 56 pt at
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
                    SectionRailItem(section: section, isChosen: window.section == section, badge: badges[section]) {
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

/// The rail's colour under the window's close, minimise and zoom buttons (#9005). The three
/// buttons are wider than the rail, so in the title bar the rail's ground runs on to clear
/// space past the zoom button: over the list's top, or the page's when the list is hidden. The
/// title bar's items draw over it. In full screen the buttons hide, and so does it.
struct SectionRailTitleBand: View {
    @State private var buttons = WindowButtons()

    var body: some View {
        // The overlay starts under the title bar: the band reaches up into it by its height.
        Paper.rail
            .frame(width: max(Paper.Size.railWidth, buttons.end > 0 ? buttons.end + Paper.Space.s : 0),
                   height: buttons.titleBar)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .padding(.top, -buttons.titleBar)
            .background(WindowButtons.Reader(buttons: $buttons))
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }
}

/// Where the window's zoom button ends, from the window's left edge, and how high its title
/// bar is: both 0 in full screen, where the title bar hides the buttons.
private struct WindowButtons: Equatable {
    var end: CGFloat = 0
    var titleBar: CGFloat = 0

    @MainActor
    init(of window: NSWindow? = nil) {
        guard let window, !window.styleMask.contains(.fullScreen),
              let zoom = window.standardWindowButton(.zoomButton), !zoom.isHidden,
              let holder = zoom.superview else { return }
        end = holder.convert(zoom.frame, to: nil).maxX
        titleBar = max(0, window.frame.height - window.contentLayoutRect.height)
    }

    struct Reader: NSViewRepresentable {
        @Binding var buttons: WindowButtons

        func makeNSView(context: Context) -> Probe { Probe() }

        func updateNSView(_ probe: Probe, context: Context) {
            let buttons = $buttons
            probe.report = { if buttons.wrappedValue != $0 { buttons.wrappedValue = $0 } }
        }
    }

    final class Probe: NSView {
        var report: ((WindowButtons) -> Void)?
        private var observers: [NSObjectProtocol] = []

        // Off its window (the window closed), it stops listening.
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            observers.forEach(NotificationCenter.default.removeObserver)
            observers = []
            guard let window else { return }
            for name in [NSWindow.didEnterFullScreenNotification, NSWindow.didExitFullScreenNotification,
                         NSWindow.didResizeNotification] {
                observers.append(NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated { self?.measure() }
                })
            }
            // The title bar lays its buttons out after the content's first pass.
            DispatchQueue.main.async { [weak self] in self?.measure() }
        }

        func measure() { report?(WindowButtons(of: window)) }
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
            // Wider than the item, never wider than the rail: "Connectors" scales a little (#8909).
            Text(section.rawValue)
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
        .help((badge.map { "\(section.rawValue): \($0.words)" } ?? section.rawValue)
              + " (\(MenuKeys.section(section).glyphs))")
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
                    model.settingsPaneAsked = model.addMachinePane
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

/// The list of Work, Workflows, Artifacts, Connectors, Machines, Reports or Status (#8564,
/// #8909): rows of the sidebar's list, each a page. Sessions keeps the folder window's own list.
struct SectionPagesList: View {
    @Environment(AppModel.self) private var model
    let window: FolderWindowState
    let folders: [DaemonAPI.FolderSummary]
    /// The search's words once typing pauses (#8739), trimmed; empty with no search.
    var words = ""
    /// Machines ▸ Other machines, folded until opened (#8558), and kept so.
    @AppStorage("sectionRail.showsOtherMachines", store: WindowDefaults.store) private var showsOtherMachines = false
    @AppStorage("sectionRail.folded", store: WindowDefaults.store) private var foldedWords = ""
    @FocusState private var listFocused: Bool

    private var pick: Binding<SidebarItem?> {
        Binding(get: { window.pick }, set: { if let item = $0, window.pick != item { window.pick = item } })
    }

    private var finds: SectionSearchFinds { SectionSearchFinds(model: model, folders: folders, words: words) }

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
            await model.prefetchWork()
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
            return finds.allMachines.contains(where: finds.shows) || finds.shows(page: "All Machines")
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
        .onTapGesture {
            model.showWork(WorkPlace(kind: kind, ref: item.node.ref, fromList: true))
            if window.pick != .work(kind) { window.pick = .work(kind) }
        }
        .listRowInsets(EdgeInsets())
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { model.showWork(WorkPlace(kind: kind, ref: item.node.ref, fromList: true)) }
    }

    private func workRow(_ row: WorkSectionList.Row) -> some View {
        let count = finds.isSearching ? nil : self.count(row)
        let matched: String? = if finds.isSearching, case .list(let kind) = row, SectionSearchFinds.workKinds.contains(kind) {
            SectionSearch.count(finds.work(kind).count, of: finds.workTotal(kind))
        } else {
            nil
        }
        let trailing = matched ?? count.map { "\($0)" }
        return PaperRow(title(row), trailingWords: trailing) {
            PaperRowIcon(icon: icon(row))
        } trailing: {
            PaperRowTime(text: trailing)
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

    // MARK: Workflows

    /// The project's live workflows (#8909): each folder's own, then the person's, then a row
    /// for each folder's archived ones. Each row opens the workflow's page, as in Sessions.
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
        if finds.shows(page: "All connectors"), let place = (folders.first { $0.host == .mac }
            ?? folders.first { !model.hostUnreachable($0.host) } ?? folders.first)?.key {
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

    /// This project (the machines with its folders), then Other machines, folded with their
    /// names on one line, then All Machines (#8558).
    @ViewBuilder
    private var machines: some View {
        let finds = finds
        let all = finds.allMachines.filter(finds.shows)
        let split = MachinesSectionList.split(all, projectHosts: Set(folders.map(\.host)))
        if !finds.isSearching || !split.project.isEmpty {
            Section {
                ForEach(split.project, id: \.self) { machineRow($0) }
            } header: {
                Text("This project").appText(.label).foregroundStyle(Paper.secondary)
            }
        }
        if !split.others.isEmpty {
            // A search opens Other machines, so a match is never folded away.
            Section(isExpanded: finds.isSearching ? .constant(true) : $showsOtherMachines) {
                ForEach(split.others, id: \.self) { machineRow($0) }
            } header: {
                HStack(spacing: Paper.Space.s) {
                    Text("Other machines").appText(.label).foregroundStyle(Paper.secondary)
                    if !showsOtherMachines, !finds.isSearching {
                        Text(MachinesSectionList.folded(split.others.map { model.hosts.label($0) }))
                            .appText(.fine)
                            .foregroundStyle(Paper.tertiary)
                            .lineLimit(1)
                    }
                }
            }
        }
        if finds.shows(page: "All Machines") {
            Section {
                Text("All Machines")
                    .activityIcon("list.bullet.rectangle")
                    .help("Every machine: search, filter, and start, stop or delete many at once")
                    .appText(.supporting).sidebarInk(.allMachines).tag(SidebarItem.allMachines)
            }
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
        let finds = finds
        let cost = (model.costTab ?? .spend).item
        if finds.shows(page: "Cost") {
            CostRow().activityIcon("dollarsign.circle",
                                   warns: model.costState?.daySpendIsCloseToFull == true || model.costState?.dayTokensAreCloseToFull == true)
                .appText(.supporting).sidebarInk(cost).tag(cost)
        }
        if finds.shows(page: "Velocity") {
            VelocityRow().activityIcon("arrow.triangle.merge")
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

    // MARK: Status

    /// The project's group (Events; its connectors have a section of their own, #8909), then App-wide (Runtimes, Secrets, Accounts,
    /// Environment), "Same in every window" (#8558).
    @ViewBuilder
    private var status: some View {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        let finds = finds
        let kinds = [StatusSecretsKind.secrets, .accounts, .environment].filter { finds.shows(page: $0.title) }
        if finds.shows(page: "Events") {
            Section {
                EventsRow().activityIcon("list.bullet.rectangle")
                    .appText(.supporting).sidebarInk(.events).tag(SidebarItem.events)
            } header: {
                Text("This project").appText(.label).foregroundStyle(Paper.secondary)
            }
        }
        if finds.shows(page: "Runtimes") || !kinds.isEmpty {
            Section {
                if finds.shows(page: "Runtimes") {
                    RuntimesRow().activityIcon("cpu", warns: tally.map { $0.noneWorking || $0.isLow } ?? false,
                                               tint: tally?.isLow == true ? .warning : .failure)
                        .appText(.supporting).sidebarInk(.runtimes).tag(SidebarItem.runtimes)
                }
                ForEach(kinds, id: \.self) { kind in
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

    var isSearching: Bool { !words.isEmpty }

    /// Work's lists whose rows were read, which the search looks in.
    static let workKinds: [WorkList.Kind] = [.issue, .pr, .release]

    // MARK: Sessions

    /// Each folder's fold, as the search leaves it.
    private var folds: [SidebarFolderFold] {
        folders.map { summary in
            SidebarFolderFold(summary.key, label: SidebarOrder.label(summary) { model.hosts.label($0) },
                              in: model.work, query: words, isOpen: true)
        }
    }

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
        return model.workLists[kind].all.filter { SectionSearch.matchesWorkItem(title: $0.title, ref: $0.node.ref, words) }
    }

    /// How many rows a Work list has read.
    func workTotal(_ kind: WorkList.Kind) -> Int { model.workLists[kind].all.count }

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

    var allMachines: [MachineRef] { (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers }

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
    static var statusPages: [String] {
        ["Events", "Runtimes"] + [StatusSecretsKind.secrets, .accounts, .environment].map(\.title)
    }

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
            .init(.machines, count: allMachines.count(where: shows), noun: .machine),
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
