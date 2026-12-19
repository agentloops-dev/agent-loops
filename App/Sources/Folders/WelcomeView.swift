import AgentsKitCore
import AppKit
import SwiftUI

/// Welcome to Dragon Rider, the no-project window (#8733, epic #8728; the #8589 wireframe), the
/// main window's content: recent projects on the left; on the right
/// the app, Open Project… / New Project… / Clone from Git URL…, and Needs you: how many need
/// you in each project, as links to its window (a project's sessions are in its own window),
/// then the machine and account cards (#9328). It has
/// the rail (#9092): Projects, Machines and Status for the whole app. It is 860 × 560,
/// fixed, and closes itself when a project window opens. The control plane's banner, when it
/// cannot be reached, is the main window's, above it: the last list stays under it.
struct WelcomeView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.dismiss) private var dismiss
    let requests: WindowRequests
    @State private var query = ""
    @State private var selection: ProjectWindowKey?
    @State private var deleteTarget: DaemonAPI.Project?
    @State private var deleteProblem: String?
    @State private var deleting = false
    @AppStorage("welcomeArchivedProjects", store: WindowDefaults.store) private var archivedIDs = ""
    @State private var isCloning = false
    @State private var isChoosingServerFolder = false
    @State private var targetHost: MachineRef = .mac
    @State private var addingMachine: ControlSettingsModel?
    @FocusState private var searching: Bool
    /// Its rail (#9092): the section kept with the window.
    @State private var rail = WelcomeRailState()
    @SceneStorage("welcome.section") private var storedSection = ""
    /// The page a Workflows, Machines or Status row opened beside the list; nil shows the app and the cards.
    @State private var pick: SidebarItem?
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst

    private var allRows: [WelcomeWindow.Row] {
        WelcomeWindow.rows(model.allProjectGroups, recents: model.recentProjects.entries,
                           projectName: { model.projectNames.name(of: $0) },
                           hostLabel: { model.hosts.label($0) },
                           isOffline: { model.hosts.isOffline($0) })
    }

    var body: some View {
        let all = allRows
        let archived = Set(archivedIDs.split(separator: "\n").map(String.init))
        let rows = all.filter { !archived.contains($0.key.stored) }
        let archivedRows = all.filter { archived.contains($0.key.stored) }
        let projectIDs = Set(all.compactMap { row -> String? in
            if case .project(let id) = row.key { return id }
            return nil
        })
        let emptyProjects = model.projectNames.projects.filter { $0.folders.isEmpty && !projectIDs.contains($0.id) }
        let state = WelcomeWindow.state(foldersLoaded: model.hasLoadedFolders,
                                        rows: all.count + emptyProjects.count)
        railed(HStack(spacing: 0) {
            Group {
                switch rail.section {
                case .projects:
                    list(rows, archived: archivedRows, emptyProjects: emptyProjects, state: state)
                        .task(id: projectIDs) {
                            await model.projectNames.load(projectIDs, from: model.controlRequests, every: true)
                        }
                case .workflows: WelcomeWorkflowsList(pick: $pick)
                case .machines: WelcomeMachinesList(pick: $pick)
                case .status: WelcomeStatusList(pick: $pick)
                }
            }
            .frame(width: 300)
            .background(Paper.sidebar)
            Divider()
            Group {
                if rail.section != .projects, let pick {
                    page(pick)
                } else {
                    main(state: state)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .modifier(WindowToasts())
        })
        // 860 wide, fixed, and 560 tall at least: the main scene's window takes its content's
        // size (`AgentsApp`); the main window's floor lets it grow taller.
        .frame(width: WelcomeWindow.width)
        .frame(minHeight: WelcomeWindow.height, maxHeight: .infinity)
        .paperGround()
        .navigationTitle(WelcomeWindow.title)
        .onAppear { model.keepWindowOpeners(openWindow) }
        // It closes itself when a project window opens: from here, a notification or the Dock.
        .onChange(of: model.projectWindows.count) { before, after in
            if WelcomeWindow.closes(projectWindowsBefore: before, after: after) { dismiss() }
        }
        // File ▸ Add Folder…, Clone Folder from Git URL… and Add a Machine… while it is in front.
        .onChange(of: requests.folderSheet, initial: true) { _, sheet in
            guard let sheet else { return }
            requests.folderSheet = nil
            switch sheet {
            case .chooseFolder(let host):
                targetHost = host
                if model.isOnThisMac(host) { newProject() } else { isChoosingServerFolder = true }
            case .clone(let host):
                targetHost = host
                isCloning = true
            case .addMachine:
                addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
            }
        }
        .heldAlert({ "Delete “\($0.name)”?" }, item: { deleteTarget }, dismiss: { _ in deleteTarget = nil }) { project in
            Button("Delete", role: .destructive) { Task { await deleteProject(project) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("This removes the project record and its settings. Source folders, worktrees and Git repositories stay on disk.")
        }
        .heldProblem("Project Menu", problem: { deleteProblem }, dismiss: { deleteProblem = nil })
        .sheet(isPresented: $isCloning) { CloneSheet(host: targetHost).paperSheet() }
        .sheet(isPresented: $isChoosingServerFolder) { RemoteFolderSheet(host: targetHost).paperSheet() }
        .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
            if let control = addingMachine {
                AddMachineSheet(control: control, start: .newMachine)
                    .task { await control.start() }
                    .onDisappear { control.stop() }
                    .paperSheet()
            }
        }
    }

    // MARK: The rail (#9092)

    /// The rail at the far left, then the list and the page, which start under the title bar
    /// with a rule, as a project window's do (#9005).
    private func railed(_ content: some View) -> some View {
        HStack(spacing: 0) {
            WelcomeRailView(rail: rail)
            VStack(spacing: 0) {
                Rectangle().fill(Paper.rule).frame(height: 1)
                    .background(Paper.rail.ignoresSafeArea(edges: .top))
                content
            }
        }
        .focusedSceneValue(\.welcomeRail, rail)
        .onAppear { rail.section = WelcomeRail.section(stored: storedSection) }
        .onChange(of: rail.section) { _, section in
            storedSection = section.rawValue
            pick = rail.pickAsked
            rail.pickAsked = nil
        }
        // A machine's page asked for from elsewhere, such as Show Machine at the end of a
        // Coder set-up in Settings (#7801): Machines, on that machine.
        .onChange(of: model.machinePage) { _, host in
            guard let host else { return }
            if rail.section == .machines {
                pick = .machine(host)
            } else {
                rail.pickAsked = .machine(host)
                withAnimation(Paper.Motion.standard) { rail.section = .machines }
            }
        }
        // A section's key (⌘1–⌘4).
        .onChange(of: rail.sectionAsked) { _, asked in
            guard let asked else { return }
            rail.sectionAsked = nil
            withAnimation(Paper.Motion.standard) { rail.section = asked }
        }
    }

    /// A Workflows, Machines or Status row's page, beside the list.
    @ViewBuilder
    private func page(_ pick: SidebarItem) -> some View {
        switch pick {
        // A machine's own page, from the list or the rail (#9913).
        case .machine(let host): MachineDestination(host: host)
        case .allMachines:
            MachinesListPage { self.pick = .machine($0) }
        // A personal workflow from Welcome.
        case .workflow(let id, _): WorkflowPage(workflowID: id).paperGround()
        default: SectionPageDetail(pick: pick)
        }
    }

    /// A project's row's second line and time: how many of its sessions work and wait, and its
    /// last activity (#9092); when its group is not found, its folders and when it was opened.
    private func words(of row: WelcomeWindow.Row) -> (detail: String, time: String?) {
        guard row.offline == nil else { return (row.detail, nil) }
        guard let group = row.key.group(in: model.allProjectGroups) else {
            return (row.detail, row.openedAt.map { WorkLook.ageWords(Date().timeIntervalSince($0)) })
        }
        let (working, waiting, last) = model.work.projectActivity(in: group.folders.map(\.key))
        let time = WelcomeRail.lastActivity(sessions: last, opened: row.openedAt)
        return (WelcomeRail.projectDetail(row.detail, working: working, waiting: waiting),
                time.map { WorkLook.ageWords(Date().timeIntervalSince($0)) })
    }

    // MARK: Recent projects

    @ViewBuilder
    private func list(_ rows: [WelcomeWindow.Row], archived: [WelcomeWindow.Row],
                      emptyProjects: [DaemonAPI.Project], state: WelcomeWindow.State) -> some View {
        if state == .firstRun {
            ContentUnavailableView(WelcomeWindow.noProjects, icon: "folder.badge.questionmark",
                                   description: Text(WelcomeWindow.noProjectsDetail))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            let shown = WelcomeWindow.filter(rows, query: query)
            let shownArchived = WelcomeWindow.filter(archived, query: query)
            let shownEmpty = emptyProjects.filter { OpenProjectList.matches(name: $0.name, detail: "", query: query) }
            let shownKeys = Set(shown.map(\.key))
            let groups = model.allProjectGroups.filter { shownKeys.contains(ProjectWindowKey($0.main)) }
            VStack(spacing: 0) {
                TextField(WelcomeWindow.search, text: $query)
                    .textFieldStyle(.roundedBorder)
                    .focused($searching)
                    .onSubmit { openListed(selection ?? shown.first?.key, active: shownKeys) }
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.top, Paper.Space.m)
                    .padding(.bottom, Paper.Space.s)
                List(selection: $selection) {
                    Section {
                        if state == .loading {
                            WorkPlaceholderRows()
                        } else if shown.isEmpty, shownArchived.isEmpty, shownEmpty.isEmpty {
                            Text(WelcomeWindow.noMatch(query))
                                .appText(.supporting)
                                .foregroundStyle(Paper.secondary)
                                .selectionDisabled()
                        } else {
                            ForEach(shown) { projectRow($0) }
                        }
                    } header: {
                        PaperGroupHeader(WelcomeWindow.recent, kind: .smart, isExpanded: .constant(true),
                                         count: state == .loading ? nil : rows.count) {}
                    }
                    if !shownArchived.isEmpty {
                        Section("Archived") {
                            ForEach(shownArchived) { projectRow($0) }
                        }
                    }
                    if !shownEmpty.isEmpty {
                        Section("Projects Without Folders") {
                            ForEach(shownEmpty) { project in
                                let key = ProjectWindowKey.project(project.id)
                                PaperRow(project.name, icon: "folder", time: nil)
                                    .paperRowSelected(selection == key)
                                    .tag(key)
                                    .listRowInsets(EdgeInsets())
                            }
                        }
                    }
                    if !groups.isEmpty { WelcomeProjectHealthRows(groups: groups) }
                }
                .listStyle(.sidebar)
                .modifier(WelcomeQuietRows())
                // `PaperRow` draws its own selection grey under ink text (#9004).
                .background(SidebarHighlightOff())
                .scrollContentBackground(.hidden)
                .disabled(state == .loading)
                // A double-click or Return opens the project's window.
                .contextMenu(forSelectionType: ProjectWindowKey.self) { keys in
                    if keys.count == 1, let key = keys.first {
                        projectMenu(key, active: shownKeys, archived: shownArchived.contains { $0.key == key })
                    }
                } primaryAction: { keys in
                    openListed(keys.first, active: shownKeys)
                }
            }
        }
    }

    private func projectRow(_ row: WelcomeWindow.Row) -> some View {
        let words = words(of: row)
        // Its most urgent session's dot (#9836), drawn only under quiet rows.
        let dot = row.key.group(in: model.allProjectGroups).map {
            model.work.projectDot(in: $0.folders.map(\.key), isOffline: row.offline != nil)
        } ?? RowDot.project(working: 0, needsYou: 0, isOffline: row.offline != nil)
        return PaperRow(row.title, detail: words.detail,
                        availability: row.offline.map { .offline(machine: $0) } ?? .available,
                        icon: "folder", time: words.time, dot: dot)
            .paperRowSelected(selection == row.key)
            .tag(row.key)
            .listRowInsets(EdgeInsets())
    }

    @ViewBuilder
    private func projectMenu(_ key: ProjectWindowKey, active: Set<ProjectWindowKey>, archived: Bool) -> some View {
        if archived {
            Button("Restore Project") { setArchived(key, false) }
        } else if active.contains(key) {
            Button("Archive Project") {
                guard let project = manageableProject(key) else { return }
                setArchived(.project(project.id), true)
            }
        }
        Button("Delete Project…", role: .destructive) {
            guard let project = manageableProject(key) else { return }
            guard key.group(in: model.allProjectGroups) == nil, project.folders.isEmpty else {
                deleteProblem = "Move all folders in “\(project.name)” to another project before you delete it."
                return
            }
            deleteTarget = project
        }
        .disabled(deleting)
    }

    private func manageableProject(_ key: ProjectWindowKey) -> DaemonAPI.Project? {
        guard case .project(let id) = key, let project = model.projectNames.project(id) else {
            deleteProblem = "The project record is unavailable. Check the control plane connection."
            return nil
        }
        guard project.mayChange else {
            deleteProblem = "Only the project’s owner or an admin can change it."
            return nil
        }
        return project
    }

    private func setArchived(_ key: ProjectWindowKey, _ archive: Bool) {
        var ids = Set(archivedIDs.split(separator: "\n").map(String.init))
        if archive { ids.insert(key.stored) } else { ids.remove(key.stored) }
        archivedIDs = ids.sorted().joined(separator: "\n")
        if selection == key { selection = nil }
    }

    private func deleteProject(_ project: DaemonAPI.Project) async {
        guard !deleting else { return }
        guard let control = model.controlRequests else {
            deleteProblem = ProjectWords.noControlPlane
            return
        }
        deleting = true
        defer { deleting = false }
        do {
            _ = try await control.call(DaemonAPI.Method.projectsRemove, DaemonAPI.ProjectRequest(id: project.id),
                                       returning: DaemonAPI.Empty.self)
            setArchived(.project(project.id), false)
            await model.projectNames.load([], from: control, force: true, every: true)
        } catch {
            deleteProblem = model.describe(error)
        }
    }

    private func openListed(_ key: ProjectWindowKey?, active: Set<ProjectWindowKey>) {
        guard let key, active.contains(key) else { return }
        open(key)
    }

    // MARK: The app, the ways to start, Needs you

    private func main(state: WelcomeWindow.State) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            HStack(spacing: Paper.Space.m) {
                Image(nsImage: NSApp.applicationIconImage)
                    .resizable()
                    .frame(width: 56, height: 56)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(WelcomeWindow.title).appText(.title)
                    Text(WelcomeWindow.subtitle(hasProjects: state != .firstRun))
                        .appText(.supporting)
                        .foregroundStyle(Paper.secondary)
                }
            }
            if state == .firstRun {
                HStack(spacing: Paper.Space.s) {
                    Button(WelcomeWindow.newProject) { newProject() }
                        .buttonStyle(.paperProminent)
                    Button(WelcomeWindow.cloneProject) { isCloning = true }
                        .buttonStyle(.paper)
                }
            } else {
                VStack(spacing: 2) {
                    action(WelcomeWindow.openProject, icon: "folder") { openProject() }
                    action(WelcomeWindow.newProject, icon: "folder.badge.plus") { newProject() }
                    action(WelcomeWindow.cloneProject, icon: "arrow.triangle.branch") {
                        targetHost = .mac
                        isCloning = true
                    }
                }
                needsYou
            }
            if model.showsGetStarted {
                ScrollView {
                    GetStartedCard(addProject: newProject)
                }
            }
            Spacer(minLength: 0)
            if case .remote(let membership)? = ControlConfig.endpoint {
                HStack(spacing: Paper.Space.xs) {
                    Image(icon: "person.crop.circle")
                        .foregroundStyle(Paper.tertiary)
                    Text(membership.name)
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                        .lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(Paper.Space.xl)
    }

    private func action(_ title: String, icon: String, _ perform: @escaping () -> Void) -> some View {
        // A row of the list's look (#8589), not a bordered button: the row is what is pressed.
        PaperRow(title, icon: icon, tint: Paper.accent, time: nil)
            .contentShape(Rectangle())
            .onTapGesture(perform: perform)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { perform() }
    }

    /// What needs you across all projects (#9328), and so what the rail's badges count: how many
    /// sessions need you in how many projects, each project a link that opens its window at
    /// Needs you; a card for each machine that needs something; the machine and account cards.
    /// With none, the group keeps its place.
    private var needsYou: some View {
        let needs = model.welcomeNeeds(on: SidebarSmartRow.on(off: smartOff))
        let cards = model.accountCards(showsOffer: { _ in true }).count
        let count = needs.sessions + needs.machines.count + cards
        return VStack(alignment: .leading, spacing: Paper.Space.xs) {
            PaperGroupHeader(WelcomeWindow.needsYou, kind: .needsYou, isExpanded: .constant(true),
                             count: count == 0 ? nil : count) {}
            if count == 0 {
                Text(WelcomeWindow.nothingWaits)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.s)
            } else {
                List {
                    if let line = WelcomeRail.needsYouLine(sessions: needs.sessions, projects: needs.projects.count) {
                        Section {
                            ForEach(needs.projects, id: \.key) { projectNeed($0) }
                        } header: {
                            Text(line).appText(.supporting).foregroundStyle(Paper.secondary)
                        }
                    }
                    ForEach(needs.machines, id: \.self) { machineCard($0) }
                    AccountCards()
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
                .frame(maxHeight: .infinity)
            }
        }
    }

    /// A project's link: its name and how many need you; a click opens its window at Needs you.
    private func projectNeed(_ need: WelcomeRail.ProjectNeed) -> some View {
        let open = { _ = model.showNeedsYou(inProjectWindow: need.key) }
        return PaperRow(need.name, detail: WelcomeRail.projectNeedDetail(need.count), icon: "folder",
                        tint: Paper.accent, time: nil)
            .contentShape(Rectangle())
            .onTapGesture(perform: open)
            .help(WelcomeRail.projectNeedHelp(need.name))
            .listRowInsets(EdgeInsets())
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { open() }
    }

    /// A machine's need as a card (#8584's words); its one button shows the machine's page,
    /// which has the fix.
    private func machineCard(_ host: MachineRef) -> some View {
        let name = model.hosts.label(host)
        let need = model.need(of: host)
        let show = WelcomeRail.showMachine(name)
        let open = {
            rail.pickAsked = .machine(host)
            withAnimation(Paper.Motion.standard) { rail.section = .machines }
        }
        return AskCard(icon: MachineNeedCard.of(need)?.icon ?? WelcomeRail.Section.machines.icon,
                       title: need.map { MachineNeedWords.line($0, name: name, row: model.hosts.controlRows[host]) } ?? name,
                       asker: name) {
            EmptyView()
        } buttons: {
            Button(show, action: open).buttonStyle(.paperProminent)
        }
        .askVoiceOverActions([AskCardAction(show, action: open)])
        .listRowSeparator(.hidden)
    }

    // MARK: Acts

    /// Opens a project's window, or brings it forward; this window then closes.
    private func open(_ key: ProjectWindowKey?) {
        guard let key else { return }
        model.lastProjectWindow = key
        openWindow(id: ProjectWindowScene.id, value: key)
        dismiss()
    }

    /// Open Project…: its window (#8732), which lists every project, open and recent.
    private func openProject() {
        openWindow(id: OpenProjectScene.id)
    }

    /// New Project…: a folder makes a project. The system's folder panel, with the Add Folder
    /// sheet's Project under it (#2671); the new folder's project window then opens.
    private func newProject() {
        Task { open(await model.newProject()) }
    }
}
