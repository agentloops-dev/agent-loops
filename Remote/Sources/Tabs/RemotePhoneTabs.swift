import AgentsKitCore
import SwiftUI

extension EnvironmentValues {
    /// Drawn in an iPhone's tabs (#9239): the Sessions tab's list leaves out what other tabs have.
    @Entry var inPhoneTabs = false
}

/// The iPhone's tabs (#9239, gate #9124): **Sessions, Work, Machines, More** and the iOS 26
/// search tab, each with its own navigation stack, and no tab bar on a pushed page. Sessions is
/// the split view, collapsed to its list; the others are stacks of their own, so a tab keeps its
/// place while the person is in another. An iPad at a compact width draws the same (#9126).
struct RemotePhoneTabs<Sessions: View>: View {
    @Environment(RemoteModel.self) private var model
    @ViewBuilder let sessions: () -> Sessions
    @SceneStorage("remote.phoneTab") private var tab = PhoneTabs.first
    @State private var workPath: [PhoneTabs.Place] = []
    @State private var machinesPath: [PhoneTabs.Place] = []
    @State private var morePath: [PhoneTabs.Place] = []

    var body: some View {
        TabView(selection: $tab) {
            Tab(value: PhoneTabs.Tab.sessions) {
                sessions()
            } label: {
                label(.sessions)
            }
            Tab(value: PhoneTabs.Tab.work) {
                NavigationStack(path: $workPath) {
                    RemoteWorkRoot { kind in
                        model.openWorkList(kind)
                        workPath = [.page(.work(kind))]
                    }
                    .phonePages()
                }
            } label: {
                label(.work)
            }
            Tab(value: PhoneTabs.Tab.machines) {
                NavigationStack(path: $machinesPath) {
                    RemoteMachinesRoot().phonePages()
                }
            } label: {
                label(.machines)
            }
            Tab(value: PhoneTabs.Tab.more) {
                NavigationStack(path: $morePath) {
                    RemoteMoreRoot().phonePages()
                }
            } label: {
                label(.more)
            }
            // One dot when a row of More needs the person (#9124).
            .badge(moreDot == nil ? nil : Text(""))
            Tab(value: PhoneTabs.Tab.search, role: .search) {
                NavigationStack {
                    RemotePhoneSearch { item in
                        tab = .sessions
                        model.sidebarItem = item
                    }
                }
            } label: {
                label(.search)
            }
        }
        .environment(\.inPhoneTabs, true)
        .onAppear {
            model.phoneTabs = true
            // A page the split view had open, as an iPad goes to a compact width: to its tab.
            if let open = model.openActivity, PhoneTabs.open(open) != nil {
                model.openActivity = nil
                show(open)
            }
        }
        .onDisappear { model.phoneTabs = false }
        .onChange(of: model.phoneOpen, initial: true) { _, item in
            guard let item else { return }
            model.phoneOpen = nil
            show(item)
        }
        // A session opened from outside (a banner, the widget, a link): the Sessions tab shows it.
        .onChange(of: model.selection) { _, id in
            if id != nil { tab = .sessions }
        }
        .onChange(of: model.composing) { _, composing in
            if composing { tab = .sessions }
        }
        // A label's chip in a chat filters by it (#3898): the search tab has the field.
        .onChange(of: model.sidebarSearch) { _, words in
            if !words.isEmpty, tab != .search { tab = .search }
        }
    }

    private var moreDot: SectionRail.Badge.Dot? {
        PhoneTabs.moreDot([SectionRail.statusDot(RuntimeTally(model.runtimes, allowances: model.runtimeAllowances))])
    }

    private func label(_ tab: PhoneTabs.Tab) -> some View {
        Label(tab.title, icon: tab.icon)
            .accessibilityLabel(PhoneTabs.label(of: tab, dot: tab == .more ? moreDot : nil))
    }

    /// A pick from outside the tab: its tab, with its page on the tab's own stack.
    private func show(_ item: SidebarItem) {
        guard let place = PhoneTabs.open(item) else { return }
        tab = place.tab
        switch place.tab {
        case .work: workPath = place.path
        case .machines: machinesPath = place.path
        case .more: morePath = place.path
        case .sessions, .search: break
        }
    }
}

extension View {
    /// A tab's pages (#9239): pushed with an inline title and no tab bar.
    fileprivate func phonePages() -> some View {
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
    let place: PhoneTabs.Place

    var body: some View {
        switch place {
        case .section(.workflows): RemoteWorkflowsList()
        case .section(.status): RemotePagesList(section: .status, items: PhoneTabs.statusPages)
        case .section(.reports): RemotePagesList(section: .reports, items: PhoneTabs.reportPages)
        case .section: NothingPickedPage().paperGround()
        case .page(.workflow(let id, let folder)): WorkflowPage(workflowID: id, folder: folder).paperGround()
        case .page(let item): RemoteActivityPage(item: item)
        case .allProjects: RemoteAllProjectsList()
        }
    }
}

// MARK: Work

/// Work's root (#9124): its pages in the Mac's groups, Plan then Forge, each pushing its list.
struct RemoteWorkRoot: View {
    @Environment(RemoteModel.self) private var model
    let open: (WorkList.Kind) -> Void

    var body: some View {
        List {
            ForEach(PhoneTabs.workGroups(), id: \.group) { group in
                Section(group.group.rawValue) {
                    ForEach(group.kinds) { kind in
                        Button {
                            open(kind)
                        } label: {
                            PhoneRow(title: kind.title, icon: kind.sidebarIcon)
                        }
                        .accessibilityHint(kind.sidebarHelp)
                    }
                }
            }
        }
        .phoneRoot(PhoneTabs.Tab.work.title)
        // Its first list read ahead, so the page draws at once (#4930), and again when a machine
        // joins or a folder is added (#6152).
        .task(id: model.workSource) { await model.prefetchWork() }
    }
}

// MARK: Machines

/// Machines' root (#9124): the machines of the project in view, each pushing its page, then the
/// ones being made. Every machine when no project is shown yet.
struct RemoteMachinesRoot: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        let hosts = machines
        let making = model.machinesBeingMade + model.machinesMaking.count
        List {
            ForEach(hosts, id: \.self) { host in
                PlaceLink(place: .page(.machine(host))) {
                    RemoteMachineRow(host: host)
                }
            }
            ForEach(0..<model.machinesBeingMade, id: \.self) { _ in
                RemoteMakingMachineRow(making: nil)
            }
            ForEach(model.machinesMaking) { making in
                RemoteMakingMachineRow(making: making)
            }
        }
        .overlay {
            if hosts.isEmpty, making == 0 {
                ContentUnavailableView("No machines", icon: PhoneTabs.Tab.machines.icon,
                                       description: Text("The machines that hold this project's folders show here."))
            }
        }
        .phoneRoot(PhoneTabs.Tab.machines.title)
        .refreshable { await model.catchUp() }
    }

    private var machines: [MachineRef] {
        let folders = model.shownFolders
        guard !folders.isEmpty else { return model.machines }
        return MachinesSectionList.split(model.machines, projectHosts: Set(folders.map(\.host))).project
    }
}

// MARK: More

/// More's root (#9124): Workflows, Reports and Status in the rail's order (#8909), then Settings
/// and All Projects. Artifacts and Connectors join with their pages (#9269, #9270).
private struct RemoteMoreRoot: View {
    @Environment(RemoteModel.self) private var model
    @State private var showsSettings = false

    var body: some View {
        let status = SectionRail.statusDot(RuntimeTally(model.runtimes, allowances: model.runtimeAllowances))
        List {
            Section {
                ForEach(PhoneTabs.moreSections(has: Self.has), id: \.self) { section in
                    NavigationLink(value: PhoneTabs.Place.section(section)) {
                        PhoneRow(title: section.rawValue, icon: PhoneTabs.icon(of: section),
                                 warns: section == .status ? status : nil)
                    }
                }
            }
            Section {
                Button {
                    showsSettings = true
                } label: {
                    PhoneRow(title: "Settings", icon: "gearshape")
                }
                NavigationLink(value: PhoneTabs.Place.allProjects) {
                    PhoneRow(title: "All Projects", icon: "square.grid.2x2")
                }
            }
        }
        .phoneRoot(PhoneTabs.Tab.more.title)
        .sheet(isPresented: $showsSettings) { RemoteSettings() }
        .shows([.runtimes, .allowances])
    }

    /// The sections the Remote has a page for.
    private static func has(_ section: PhoneTabs.Section) -> Bool {
        section != .artifacts && section != .connectors
    }
}

/// Status's or Reports' pages, a row each, as the sidebar drew them.
struct RemotePagesList: View {
    @Environment(RemoteModel.self) private var model
    /// The list column beside an iPad's rail (#9240): the section's root, with a large title.
    @Environment(\.onRail) private var onRail
    let section: PhoneTabs.Section
    let items: [SidebarItem]

    var body: some View {
        List {
            ForEach(items, id: \.self) { item in
                PlaceLink(place: .page(item)) { row(item) }
            }
        }
        .phoneList()
        .navigationTitle(section.rawValue)
        .navigationBarTitleDisplayMode(onRail ? .large : .inline)
        .shows([.runtimes, .allowances])
    }

    @ViewBuilder
    private func row(_ item: SidebarItem) -> some View {
        switch item {
        case .runtimes:
            let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
            RuntimesRow().activityIcon("cpu", warns: tally.map { $0.noneWorking || $0.isLow } ?? false,
                                       tint: tally?.isLow == true ? .warning : .failure)
        case .events:
            EventsRow().activityIcon("list.bullet.rectangle")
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

/// More ▸ Workflows (#9124): the project's live workflows, a group for each folder, each pushing
/// its page in this tab (`WorkflowsSectionList`, as the Mac's section).
struct RemoteWorkflowsList: View {
    @Environment(RemoteModel.self) private var model
    /// The list column beside an iPad's rail (#9240): the section's root, with a large title.
    @Environment(\.onRail) private var onRail

    var body: some View {
        let groups = WorkflowsSectionList.groups(model.shownFolders.map { (key: $0.key, label: $0.name) }) {
            model.work.workflows(in: $0.folder)
        }
        List {
            ForEach(groups, id: \.folder) { group in
                Section(group.title) {
                    ForEach(group.rows) { flow in
                        PlaceLink(place: .page(.workflow(flow.id, in: group.folder))) {
                            PhoneRow(title: flow.workflow.name, icon: PhoneTabs.icon(of: .workflows))
                        }
                    }
                }
            }
        }
        .overlay {
            if groups.isEmpty {
                ContentUnavailableView("No workflows", icon: PhoneTabs.icon(of: .workflows),
                                       description: Text("This project's workflows show here."))
            }
        }
        .phoneList()
        .navigationTitle(PhoneTabs.Section.workflows.rawValue)
        .navigationBarTitleDisplayMode(onRail ? .large : .inline)
        .refreshable { await model.catchUp() }
        .shows([.workflows])
    }
}

/// More ▸ All Projects: the projects, the one in view ticked; a press shows that one.
private struct RemoteAllProjectsList: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let shown = model.shownProject
        List {
            ForEach(model.projectGroups) { group in
                let key = ProjectWindowKey(group.main)
                Button {
                    model.pickProject(key)
                    dismiss()
                } label: {
                    HStack {
                        Text(name(of: group))
                        Spacer()
                        if key == shown {
                            Image(icon: "checkmark").foregroundStyle(Paper.accent).accessibilityHidden(true)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .paperRowButton()
                .accessibilityAddTraits(key == shown ? .isSelected : [])
            }
        }
        .overlay {
            if model.projectGroups.isEmpty {
                ContentUnavailableView("No projects", icon: "square.grid.2x2",
                                       description: Text("Add a folder on a machine to start a project."))
            }
        }
        .phoneList()
        .navigationTitle("All Projects")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func name(of group: SidebarProjects.Group) -> String {
        ProjectPick.wireProject(ProjectWindowKey(group.main)).flatMap { model.projectNames.name(of: $0) } ?? group.main.name
    }
}

// MARK: Search

/// The search tab (#9124): the sessions of the project in view that match, live then archived,
/// as the list's search found them (#176). A press opens the session in the Sessions tab.
/// Its scope bar (Sessions, Work, Workflows) is #9243.
private struct RemotePhoneSearch: View {
    @Environment(RemoteModel.self) private var model
    let open: (SidebarItem) -> Void
    @State private var folds = SidebarFolds(scope: "search")
    /// The field's words once typing pauses (#176).
    @State private var searched = ""
    @State private var showingAllMatches: Set<FolderKey> = []

    var body: some View {
        let groups = SidebarProjects.groups(model.shownFolders)
        List(selection: Binding<SidebarItem?>(get: { nil }, set: { if let item = $0 { open(item) } })) {
            if !searched.isEmpty {
                ForEach(groups) { group in
                    RemoteFolderFold(summary: group.main, folds: folds, query: searched, label: group.main.name,
                                     showsAllMatches: showingAllMatches.contains(group.id),
                                     showAllMatches: { showingAllMatches.insert(group.id) },
                                     others: group.others)
                }
                if model.searchHasMore {
                    Button("More matches…") { Task { await model.searchMore() } }
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                }
            }
        }
        .overlay {
            if searched.isEmpty {
                ContentUnavailableView("Search Sessions", icon: "magnifyingglass",
                                       description: Text("Find a session of this project by its title or labels."))
            }
        }
        .environment(\.sidebarPick, nil)
        .phoneRoot(PhoneTabs.Tab.search.title)
        .searchable(text: Bindable(model).sidebarSearch, prompt: SessionSearchWords.prompt)
        .task(id: model.sidebarSearch) {
            let words = model.sidebarSearch.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            if words != searched {
                searched = words
                showingAllMatches = []
            }
            await model.searchSessions(words)
        }
    }
}

// MARK: Parts

/// A row of a tab's list: its icon in the accent (red or orange with a dot's reason), its title.
private struct PhoneRow: View {
    let title: String
    let icon: String
    var warns: SectionRail.Badge.Dot?

    var body: some View {
        HStack {
            Text(title)
            Spacer()
        }
        .contentShape(Rectangle())
        .activityIcon(icon, warns: warns != nil, tint: warns?.tone == .warning ? .warning : .failure)
        .appText(.supporting)
        .accessibilityValue(warns?.words ?? "")
    }
}

extension View {
    /// A tab's root list: a large title over Paper (#9123), with the stale line when the data is old.
    func phoneRoot(_ title: String) -> some View {
        phoneList()
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.large)
    }

    /// A tab's list on Paper's ground, not the system's grey.
    func phoneList() -> some View {
        listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .staleBanner()
            .paperGround()
    }
}
