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
    @Environment(\.openSettings) private var openSettings
    @Environment(\.dismiss) private var dismiss
    let requests: WindowRequests
    @State private var query = ""
    @State private var selection: ProjectWindowKey?
    @State private var isCloning = false
    @State private var isChoosingServerFolder = false
    @State private var targetHost: MachineRef = .mac
    @State private var addingMachine: ControlSettingsModel?
    @FocusState private var searching: Bool
    /// Its rail (#9092): the section kept with the window.
    @State private var rail = WelcomeRailState()
    @SceneStorage("welcome.section") private var storedSection = ""
    /// The page a Machines or Status row opened beside the list; nil shows the app and the cards.
    @State private var pick: SidebarItem?
    @AppStorage(SidebarSmartRow.offDefaultsKey, store: WindowDefaults.store) private var smartOff = SidebarSmartRow.offAtFirst

    private var allRows: [WelcomeWindow.Row] {
        WelcomeWindow.rows(model.allProjectGroups, recents: model.recentProjects.entries,
                           projectName: { model.projectNames.name(of: $0) },
                           hostLabel: { model.hosts.label($0) },
                           isOffline: { model.hosts.isOffline($0) })
    }

    var body: some View {
        let rows = allRows
        let state = WelcomeWindow.state(foldersLoaded: model.hasLoadedFolders, rows: rows.count)
        railed(HStack(spacing: 0) {
            Group {
                switch rail.section {
                case .projects: list(rows, state: state)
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
        // A section's key (⌘1–⌘3).
        .onChange(of: rail.sectionAsked) { _, asked in
            guard let asked else { return }
            rail.sectionAsked = nil
            withAnimation(Paper.Motion.standard) { rail.section = asked }
        }
    }

    /// A Machines or Status row's page, beside the list.
    @ViewBuilder
    private func page(_ pick: SidebarItem) -> some View {
        switch pick {
        case .machine(let host): MachineDestination(host: host)
        case .allMachines: MachinesListPage { self.pick = .machine($0) }
        // Your own workflow, from Status (#9218).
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
        var working = 0, waiting = 0
        var last: Date?
        for folder in group.folders {
            for kind in AgentGroup.allCases where kind != .archived {
                let agents = model.work.agents(in: folder.key, group: kind)
                switch kind {
                case .running: working += agents.count
                case .needsAttention, .blocked, .waiting: waiting += agents.count
                default: break
                }
                if let newest = agents.map(\.lastActivityAt).max(), newest > last ?? .distantPast { last = newest }
            }
        }
        let time = WelcomeRail.lastActivity(sessions: last, opened: row.openedAt)
        return (WelcomeRail.projectDetail(row.detail, working: working, waiting: waiting),
                time.map { WorkLook.ageWords(Date().timeIntervalSince($0)) })
    }

    // MARK: Recent projects

    @ViewBuilder
    private func list(_ rows: [WelcomeWindow.Row], state: WelcomeWindow.State) -> some View {
        if state == .firstRun {
            ContentUnavailableView(WelcomeWindow.noProjects, icon: "folder.badge.questionmark",
                                   description: Text(WelcomeWindow.noProjectsDetail))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            let shown = WelcomeWindow.filter(rows, query: query)
            VStack(spacing: 0) {
                TextField(WelcomeWindow.search, text: $query)
                    .textFieldStyle(.roundedBorder)
                    .focused($searching)
                    .onSubmit { open(selection ?? shown.first?.key) }
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.top, Paper.Space.m)
                    .padding(.bottom, Paper.Space.s)
                List(selection: $selection) {
                    Section {
                        if state == .loading {
                            WorkPlaceholderRows()
                        } else if shown.isEmpty {
                            Text(WelcomeWindow.noMatch(query))
                                .appText(.supporting)
                                .foregroundStyle(Paper.secondary)
                                .selectionDisabled()
                        } else {
                            ForEach(shown) { row in
                                let words = words(of: row)
                                PaperRow(row.title, detail: words.detail,
                                         availability: row.offline.map { .offline(machine: $0) } ?? .available,
                                         icon: "folder", time: words.time)
                                    .paperRowSelected(selection == row.key)
                                    .tag(row.key)
                                    .listRowInsets(EdgeInsets())
                            }
                        }
                    } header: {
                        PaperGroupHeader(WelcomeWindow.recent, kind: .smart, isExpanded: .constant(true),
                                         count: state == .loading ? nil : rows.count) {}
                    }
                }
                .listStyle(.sidebar)
                // `PaperRow` draws its own selection grey under ink text (#9004).
                .background(SidebarHighlightOff())
                .scrollContentBackground(.hidden)
                .disabled(state == .loading)
                // A double-click or Return opens the project's window.
                .contextMenu(forSelectionType: ProjectWindowKey.self) { _ in } primaryAction: { keys in
                    open(keys.first)
                }
            }
        }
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
            Spacer(minLength: 0)
            footer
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

    /// The control plane this Mac is in, and Settings….
    private var footer: some View {
        HStack(spacing: Paper.Space.xs) {
            if case .remote(let membership)? = ControlConfig.endpoint {
                Image(icon: "person.crop.circle")
                    .foregroundStyle(Paper.tertiary)
                Text(membership.name)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .lineLimit(1)
            }
            Spacer()
            Button(WelcomeWindow.settings) { openSettings() }
                .paperLink()
        }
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
