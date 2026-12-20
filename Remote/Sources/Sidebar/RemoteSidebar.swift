import AgentsKitCore
import SwiftUI
import UIKit

/// The project’s Sessions list, in the iPhone tab or beside the iPad rail.
struct RemoteSidebar: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.horizontalSizeClass) private var sizeClass
    @State private var folds = SidebarFolds(scope: "")
    /// The search field's words, the model's so a label's chip can set them (#3898).
    /// The tabs use project search with scopes.
    private var query: String { inPhoneTabs ? "" : model.sidebarSearch }
    /// The field's words once typing pauses, so a keystroke costs the field and not a
    /// pass over every folder (#176).
    @State private var searched = ""
    /// Status, open until folded, and kept so, as the window keeps it. It keeps Activity's
    /// key (#915), so it opens as Activity was left.
    @AppStorage("showsActivity") private var showsStatus = true
    /// The Work group (#4004), open the first time.
    @AppStorage("showsWork") private var showsWork = true
    /// Machines (#4034), open until folded, and kept so, as the window keeps it.
    @AppStorage("showsMachines") private var showsMachines = true
    /// The machines pinned to the group (#5286), a machine on each line, as the window keeps them.
    @AppStorage(MachinePins.key) private var machinePins = ""
    /// All Machines (N) tapped: the group draws every machine, until the Machines page (#5568).
    @State private var showsAllMachines = false
    /// Reports (#5454), open until folded, and kept so, as the window keeps it.
    @AppStorage("showsReports") private var showsReports = true
    /// Settings (#846), opened from the sidebar's foot.
    @State private var showsSettings = false
    /// The Sessions tab of an iPhone (#9239): Work, Status, Machines, Reports, the workflows,
    /// and Settings have tabs or More's rows of their own, so they leave the list.
    @Environment(\.inPhoneTabs) private var inPhoneTabs
    /// The list column beside an iPad's rail (#9240): the rail has the other sections and Settings,
    /// so they leave the list too; the search field stays.
    @Environment(\.onRail) private var onRail
    /// Work, Status, Machines, Reports, the workflows and Settings are a tab's or the rail's.
    private var sectionsApart: Bool { inPhoneTabs || onRail }
    private var isPhone: Bool { UIDevice.current.userInterfaceIdiom == .phone }
    private var searchesHere: Bool { inPhoneTabs && isPhone }

    private var selection: Binding<SidebarItem?> {
        Binding(get: { model.sidebarItem },
                set: { item in
                    // A list clears its selection by itself while rows come and go, and
                    // that must not empty the detail; going back on a phone clears it
                    // through the split view's column instead.
                    guard let item else { return }
                    // The session already open, picked again: to its latest message (#1349).
                    if item == model.sidebarItem, case .session = item { model.scrollToEnd() }
                    model.sidebarItem = item
                })
    }

    /// No runtime can be started on: Runtimes' icon says so in red (#587); one nearly used
    /// up, in the warning tint (#3956).
    private var runtimesTally: RuntimeTally? {
        RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
    }

    /// Pages shown in the split view before the tabs or rail are available.
    @ViewBuilder private func pages() -> some View {
        if !model.folders.isEmpty {
            // Work, Status, Machines, then Reports, as the window has them (#5454). New Session
            // is in the + (#5447), and a folder's long press.
            // Work (#3119, #3256): a row per list, as the window has them (#4004), above
            // Status: Goals first, then Lanes and Timeline after Issues, as the window has them (#8027).
            if !sectionsApart {
                Section(isExpanded: $showsWork) {
                    ForEach(Self.workKinds) { kind in
                        HStack { Text(kind.title); Spacer() }
                            .accessibilityHint(kind.sidebarHelp)
                            .activityIcon(kind.sidebarIcon).appText(.supporting).paperTag(SidebarItem.work(kind))
                            // Open in New Window on an iPad (#7255): the list, or selected, the page it shows now.
                            .contextMenu {
                                SidebarWindowButton(kind: kind, selected: model.sidebarItem == .work(kind), model: model)
                            }
                    }
                    // Work shown: its first list read ahead, so the page draws at once (#4930), and again when a
                    // machine joins or a folder is added (#6152).
                    .task(id: model.workSource) { await model.prefetchWork() }
                } header: {
                    Text("Work")
                }

                // Pages about all the work rather than one folder, above the smart
                // groups, as the window has them (#495). Plain titles beside their icons
                // in the accent (#155). It folds, as a folder does.
                // Runtimes, Events, Secrets and Accounts, in the window's order (#5454).
                Section(isExpanded: $showsStatus) {
                    RuntimesRow().activityIcon("cpu", warns: runtimesTally.map { $0.noneWorking || $0.isLow } ?? false,
                                               tint: runtimesTally?.isLow == true ? .warning : .failure)
                        .appText(.supporting).paperTag(SidebarItem.runtimes)
                    EventsRow().activityIcon("list.bullet.rectangle").appText(.supporting).paperTag(SidebarItem.events)
                    // What happened last to the person's secrets and accounts (#4161), as the window's.
                    ForEach([StatusSecretsKind.secrets, .accounts], id: \.self) { kind in
                        StatusSecretsRow(kind: kind, state: model.userScope) { model.work.agent($0)?.title }
                            .activityIcon(kind.systemImage)
                            .appText(.supporting).paperTag(kind.sidebarItem)
                    }
                    // The plain variables sessions get (#5260), as the window's.
                    StatusSecretsRow(kind: .environment, state: model.userScope)
                        .activityIcon(StatusSecretsKind.environment.systemImage)
                        .appText(.supporting).paperTag(SidebarItem.environmentStatus)
                } header: {
                    Text("Status")
                }

                // A row per machine (#4034), each its page, as the window's (#3973).
                machinesSection

                // Reports (#5454), after Machines, as the window has them: the pages that report
                // on the work. Tokens and Time are the Mac's and the web's (their tier).
                Section(isExpanded: $showsReports) {
                    // The Achievements page (#4116), first, as the window has it.
                    AchievementsRow().accessibilityHint(AchievementsRow.help)
                        .activityIcon("multiply.circle").appText(.supporting).paperTag(SidebarItem.achievements)
                    HStack { Text("Cost"); Spacer() }
                        .activityIcon("dollarsign.circle").appText(.supporting).paperTag(SidebarItem.spending)
                    // Velocity (#4758): the Multiplier's PRs over time (tier Core).
                    HStack { Text("Velocity"); Spacer() }
                        .accessibilityHint("The pull requests that landed, over time")
                        .activityIcon("arrow.triangle.merge").appText(.supporting).paperTag(SidebarItem.velocity)
                    HStack { Text("Cycle time"); Spacer() }
                        .accessibilityHint("How long work took to land, over time")
                        .activityIcon("hourglass").appText(.supporting).paperTag(SidebarItem.cycletime)
                } header: {
                    Text("Reports")
                }
            }


        }
    }

    /// The Machines group's rows (#5286): at most seven, This Mac, pinned and busy first.
    private var machineRows: MachinesGroup.Rows {
        let pins = Set(MachinePins.pinned(machinePins))
        let machines = model.machines
        let making = model.machinesBeingMade + model.machinesMaking.count
        // Seven or fewer are drawn as they are: nothing asks about their sessions (P20261117-1).
        let ranks = MachinesGroup.ranks(machines.count, making: making, all: showsAllMachines)
        let listed = machines.map { host in
            MachinesGroup.Machine(host: host, pinned: pins.contains(host), active: ranks && model.machineIsActive(host))
        }
        return MachinesGroup.rows(listed, making: making, all: showsAllMachines)
    }

    /// The Machines group (#4034, #5286): its own property, so the sidebar's list type-checks in time.
    @ViewBuilder private var machinesSection: some View {
        if !model.machines.isEmpty {
            // At most seven rows, then All Machines (N) (#5286).
            let rows = machineRows
            Section(isExpanded: $showsMachines) {
                ForEach(rows.machines, id: \.self) { host in
                    RemoteMachineRow(host: host).paperTag(SidebarItem.machine(host))
                }
                // The machines New Machine is making, and the ones the control plane
                // gave up waiting for (#4612), and every other machine of the person's that
                // never joined (#4978): a row each until a machine of the name joins.
                let unnamed = min(model.machinesBeingMade, rows.making)
                ForEach(0..<unnamed, id: \.self) { _ in
                    RemoteMakingMachineRow(making: nil)
                }
                ForEach(model.machinesMaking.prefix(rows.making - unnamed)) { making in
                    RemoteMakingMachineRow(making: making)
                }
                if rows.bounded || showsAllMachines {
                    Button {
                        showsAllMachines.toggle()
                    } label: {
                        HStack {
                            Text(showsAllMachines ? MachinesGroup.fewerTitle : MachinesGroup.allTitle(rows.total))
                                .foregroundStyle(Paper.secondary)
                            Spacer()
                        }
                        .contentShape(Rectangle())
                    }
                    .paperRowButton()
                    .activityIcon(showsAllMachines ? "chevron.up" : "ellipsis.circle")
                    .appText(.supporting)
                    .listRowBackground(Color.clear)
                    .accessibilityHint(showsAllMachines ? "Shows seven machines again" : "Shows every machine")
                }
            } header: {
                Text("Machines")
            }
        }
    }

    /// Work's lists on the Remote.
    private static let workKinds: [WorkList.Kind] = WorkList.Kind.allCases.filter { $0 != .deploy && $0 != .next && $0 != .autopilot }

    private var servers: [MachineRef] {
        model.hostSections.map(\.id).filter { $0 != .mac }
    }

    var body: some View {
        let every = SidebarOrder.folders(model.folders, servers: servers)
        // One project at a time (#8961), as a Mac window: the picker's, else the first.
        let choices = SidebarProjects.groups(every)
        let shown = ProjectPick.shown(choices, picked: model.pickedProject)
        let folders = every.filter { shown?.holds($0) ?? true }
        Group {
            if searchesHere {
                RemotePhoneSearch(inSessions: true, selection: selection) {
                    sessionRows(folders: folders, shown: shown)
                }
            } else {
                List(selection: selection) { sessionRows(folders: folders, shown: shown) }
                    .modifier(SidebarSearchField(isOn: !inPhoneTabs))
            }
        }
        .modifier(RemoteListKeys())
        .remoteQuietRows()
        .environment(\.sidebarPick, model.sidebarItem)
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
        .toolbarBackground(Paper.sidebar, for: .navigationBar)
        .navigationTitle(sectionsApart ? PhoneTabs.Tab.sessions.title : "Dragon Rider")
        // The project in view, as a menu over the large title (#9241): the projects, All Projects,
        // Project Settings… and, on an iPad, Open in New Window.
        .projectTitleMenu(!searchesHere)
        // The + (#5447): New Session, Add Folder… and Clone Git URL… on a machine (#4036), New Machine.
        .toolbar {
            if !model.needsPairing {
                if searchesHere {
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        if let name = model.shownProjectName {
                            ProjectTitlePicker(name: name, inToolbar: true)
                        }
                        NewFolderMenu(showsMachineActions: false)
                    }
                } else {
                    ToolbarItem(placement: .primaryAction) { NewFolderMenu(showsMachineActions: !sectionsApart) }
                }
            }
        }
        .sheet(isPresented: $showsSettings) { RemoteSettings() }
        .task(id: query) {
            guard !inPhoneTabs else { return }
            let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            if words != searched {
                searched = words
            }
            await model.searchSessions(words)
        }
        // Every folder's workflows and pinned pages, the rows' lease marks (#175), and what
        // the Runtimes row's icon and line read (#3956).
        .shows([.workflows, .pins, .leases, .runtimes, .allowances])
        .safeAreaInset(edge: .top, spacing: 0) {
            if showsBanner { StaleBanner() }
            if !model.isStale {
                RemoteSessionsUpdateBanner()
            }
        }
        .overlay {
            // Not over a machine's ask to join (#994): the card is the list's, and the
            // waiting view in the middle would lie over the rows under it.
            if model.folders.isEmpty, model.needsPairing || model.isStale || model.sessionsSnapshot == .ready,
               model.people.open().isEmpty, model.people.openLinks().isEmpty, model.signIn.open().isEmpty,
               model.lock.open().isEmpty, !model.lock.showsThisDevice, model.lock.recoveryCard == .none,
               model.userScope.offers.isEmpty {
                Waiting()
            }
        }
        .refreshable { await model.catchUp() }
        // The names of the projects that group several folders (#3278).
        // And of every project the picker lists (#8961).
        .task(id: projectIDs(choices)) {
            await model.projectNames.load(projectIDs(choices), from: model.controlPlane)
        }
    }

    @ViewBuilder private func sessionRows(folders: [DaemonAPI.FolderSummary], shown: ProjectWindowKey?) -> some View {
        // The ⌘K command menu from the search (#4792), for a phone with no keyboard: what
        // is typed, found in the actions, folders, issues and pull requests too.
        if !query.trimmingCharacters(in: .whitespaces).isEmpty {
            Section {
                Button { model.commandMenu = query } label: {
                    Label(CommandMenuWords.searchRow(query), icon: CommandFinder.Kind.action.symbol)
                        .lineLimit(1)
                }
                .accessibilityHint(CommandMenuWords.label)
            }
        }
        pages()
        RemoteSessionRows(folders: folders, query: searched, folds: folds)
            .id(shown)

        // A host had more matches than its page: the next page, on asking (#176, #533).
        if !searched.isEmpty, model.searchHasMore {
            Button("More matches…") { Task { await model.searchMore() } }
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
        }

        // A server gone quiet is not listed here (#6138), as the window's sidebar foot:
        // its folders are greyed, and Machines, its page and a session's strip say why.

        // A file the Mac keeps that could not be read (#205, #223), as the window's
        // sidebar foot: why paired devices or folders may have gone from view.
        if !model.work.storeNotes.isEmpty {
            Section {
                ForEach(model.work.storeNotes, id: \.self) { note in
                    Label(note, icon: "exclamationmark.triangle")
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                        .accessibilityElement(children: .combine)
                }
            }
        }

        if !sectionsApart || (!isPhone && !model.needsPairing) {
            Section {
                if !sectionsApart {
                    Button("Settings…") { showsSettings = true }
                        .appText(.supporting)
                }
                if !isPhone, !model.needsPairing {
                    ForgetThisDeviceRow()
                }
            }
        }
    }

    /// The shared projects' IDs and every project's the picker lists, for their names.
    private func projectIDs(_ choices: [SidebarProjects.Group]) -> Set<String> {
        Set(SidebarProjects.sharedProjects(choices)).union(choices.compactMap { ProjectPick.wireProject(ProjectWindowKey($0.main)) })
    }

    private var showsBanner: Bool {
        if sizeClass == .regular { return false }
        if model.folders.isEmpty, model.needsPairing || model.isStale { return false }
        return true
    }
}

private struct RemoteSessionsUpdateBanner: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        if model.sessionsSnapshot == .failed {
            LastUpdateTimeline(read: model.sessionsLastRead ?? model.lastReadAt ?? .distantPast) { now in
                PaneBanner(tone: .attention, symbol: "exclamationmark.triangle",
                           line: LastUpdate.banner("Could not update sessions from \(model.macName).",
                                                   read: model.sessionsLastRead ?? model.lastReadAt, now: now),
                           primary: StripButton(title: "Try Again") { Task { await model.catchUp() } })
            }
            .paneBannerInset()
        } else if model.sessionsSnapshot == .loading, let read = model.sessionsLastRead ?? model.work.copyReadAt {
            LastUpdateTimeline(read: read) { now in
                PaneBanner(tone: .neutral, line: LastUpdate.banner("Updating sessions…", read: read, now: now))
            }
            .paneBannerInset()
        }
    }
}

/// One thing waiting for an OK under Needs You (#773), the window's `ApprovalListRow`: a
/// tap opens its Review page (#1472), pushed on an iPhone; a long press answers at once, and
/// so do Approve, a leading swipe, and Deny, a trailing one (#3763).
struct RemoteApprovalRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    private var item: SidebarItem { .review(approval.id, in: folder) }

    var body: some View {
        // A dot and the title with quiet rows (#9838).
        QuietNeedRow(approval: approval, place: place) { ApprovalRowLabel(approval: approval, place: place) }
            .paperTag(item)
            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                if approval.actions.contains(.approve) {
                    Button(approval.word(for: .approve), icon: "checkmark") { answerNow(.approve) }
                        .tint(Paper.accent)
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if approval.actions.contains(.deny) {
                    Button(approval.word(for: .deny), icon: "xmark") { answerNow(.deny) }
                        .tint(StateTint.failure.color)
                }
            }
            .contextMenu {
                Button("Review…", icon: "doc.text.magnifyingglass") { model.sidebarItem = item }
                if approval.actions.contains(.approve) {
                    Button(approval.word(for: .approve)) { answerNow(.approve) }
                }
                if approval.actions.contains(.deny) {
                    Button(approval.word(for: .deny)) { answerNow(.deny) }
                }
                if approval.actions.contains(.requestChanges) {
                    Button(approval.word(for: .requestChanges) + "…") { model.sidebarItem = item }
                }
            }
    }

    private func answerNow(_ action: Approval.Action) {
        Task { await model.settleApproval(approval, action, for: folder) }
    }
}

/// A pull request waiting for the person's approval, under For Review (#3330), the window's
/// `ReviewPullListRow`: a tap opens its Work page, with its screenshots, or its forge page when
/// the host said no ref; Dismiss is a swipe and in
/// the long press, and takes it out for good.
struct RemoteReviewPullRow: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openURL) private var openURL
    let pull: ReviewPull
    let folder: FolderKey
    let place: String?

    var body: some View {
        Button(action: open) {
            QuietNeedRow(title: pull.title, detail: "Pull request #\(pull.number) · \(pull.repo)", place: place,
                         since: pull.updatedAt, dot: .attention, icon: "arrow.triangle.pull", isUnread: pull.isUnread,
                         state: "pull request waiting for your approval") {
                ReviewPullRowLabel(pull: pull, place: place)
            }
        }
        .paperRowButton()
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button("Dismiss", icon: "xmark") { dismissNow() }
                .tint(Paper.edge)
        }
        .contextMenu {
            Button("Open Pull Request", icon: "arrow.up.right.square", action: open)
            Button("Dismiss", icon: "xmark") { dismissNow() }
        }
        .accessibilityAction(named: "Dismiss", dismissNow)
    }

    private func dismissNow() {
        Task { await model.dismissReview(pull, in: folder.folder) }
    }

    /// Opens its Work page, else its forge page, and draws it read from then on (#3464).
    private func open() {
        if let ref = pull.ref { model.showWork(WorkPlace(kind: .pr, ref: ref)) } else { openURL(pull.url) }
        Task { await model.openReview(pull, in: folder.folder) }
    }
}

/// One request to the person under Needs You (#3864), the window's `RequestListRow`: a tap
/// opens the session that asked it, where its card takes the answer. A secret's use (#4017)
/// has no card: Approve is a leading swipe, Deny a trailing one, and the long press has
/// all its answers, as an approval's row has. A terminal's agents-secret (#4179) has no session
/// to open: its long press has Approve, Approve for 1 Hour and Deny.
///
/// Later (#4235) is a trailing swipe, after Deny, that asks when, and a menu in the long press,
/// with the window's choices. In Later, Bring Back Now is a leading swipe and in the long press.
struct RemoteRequestRow: View {
    @Environment(RemoteModel.self) private var model
    let request: NeedRequest
    let place: String?
    @State private var asksWhen = false

    var body: some View {
        if let id = request.askedBy {
            let asker = model.work.agent(id)?.title
            answers(quiet(asker: asker) { RequestRowLabel(request: request, asker: asker, place: place) }
                .paperTag(SidebarItem.session(id)))
        } else if request.isTerminal {
            answers(quiet(asker: nil) { RequestRowLabel(request: request, place: place) })
        }
    }

    /// A dot and the title with quiet rows (#9838): yellow, grey while in Later.
    private func quiet(asker: String?, @ViewBuilder full: @escaping () -> RequestRowLabel) -> some View {
        QuietNeedRow(title: request.title(asker: asker), detail: request.line(asker: asker), place: place,
                     since: request.askedAt, dot: request.isDeferred ? .idle : .attention, icon: request.symbol,
                     state: request.isDeferred ? "in Later" : "Needs you", full: full)
    }

    private func answers(_ row: some View) -> some View {
        row
            .swipeActions(edge: .leading, allowsFullSwipe: false) {
                if let use = request.secretUse, use.awayActions.contains(.once) {
                    Button(NeedRequest.Action.once.word, icon: "checkmark") { answerNow(.once) }
                        .tint(Paper.accent)
                }
                if request.isDeferred {
                    Button("Bring Back", icon: "arrow.uturn.up") { bringBack() }
                        .tint(Paper.accent)
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                if request.secretUse != nil {
                    Button(NeedRequest.Action.deny.word, icon: "xmark") { answerNow(.deny) }
                        .tint(StateTint.failure.color)
                }
                Button("Later", icon: "clock") { asksWhen = true }
                    .tint(Paper.edge)
            }
            .contextMenu {
                if let use = request.secretUse {
                    ForEach(use.awayActions, id: \.self) { action in
                        Button(action.word, role: action == .deny ? .destructive : nil) { answerNow(action) }
                    }
                    Divider()
                }
                if request.isDeferred {
                    Button("Bring Back Now", icon: "arrow.uturn.up") { bringBack() }
                }
                Menu("Later", icon: "clock") { laterButtons }
            }
            .heldAlert("Later", isPresented: $asksWhen) {
                laterButtons
                Button("Cancel", role: .cancel) {}
            } message: {
                Text(request.deferred?.back() ?? "Out of Needs you until then. It still waits for your answer.")
            }
    }

    /// The window's choices (#4234): In 1 Hour, 4 Hours, 8 Hours, 1 Day, then At My Mac.
    @ViewBuilder private var laterButtons: some View {
        ForEach(NeedRequest.Later.allCases, id: \.self) { later in
            Button(later.word) { Task { await model.deferRequest(request, later) } }
        }
    }

    private func bringBack() {
        Task { await model.undeferRequest(request) }
    }

    private func answerNow(_ action: NeedRequest.Action) {
        Task { await model.answerSecretUse(request, action) }
    }
}

/// A workflow that has stopped working, under Needs You (#989), the window's
/// `FailedWorkflowRow`: a tap opens the run's agent, or the workflow when no agent ran;
/// Dismiss is a swipe and in the long press.
struct RemoteFailedWorkflowRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    var body: some View {
        QuietNeedRow(approval: approval, place: place) { ApprovalRowLabel(approval: approval, place: place) }
            .paperTag(item)
            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                if approval.actions.contains(.dismiss) {
                    Button(approval.word(for: .dismiss), icon: "xmark") { dismissNow() }
                        .tint(Paper.edge)
                }
            }
            .contextMenu {
                if approval.agentID != nil {
                    Button("Open Workflow", icon: "flowchart") { model.sidebarItem = workflow }
                }
                if approval.actions.contains(.dismiss) {
                    Button(approval.word(for: .dismiss), icon: "xmark") { dismissNow() }
                }
            }
    }

    private var item: SidebarItem { approval.agentID.map(SidebarItem.session) ?? workflow }

    private var workflow: SidebarItem {
        let id = model.work.workflows(in: folder.folder).first { $0.workflowID == approval.key }?.id
            ?? folder.folder.path + "/" + approval.key
        return .workflow(id, in: folder)
    }

    private func dismissNow() {
        Task { await model.settleApproval(approval, .dismiss, for: folder) }
    }
}

extension View {
    /// Red when the page has something wrong to say (#587): the row has no figure at its
    /// end to colour, which is only a session's.
    /// `tint` is the attention orange for a page that only warns (#4161).
    /// With quiet rows (#9838, flag `dot-rows`) the icon is grey (tertiary) and never warns: trouble
    /// shows on the rail's badge and on the page (#9832).
    func activityIcon(_ systemImage: String, warns: Bool = false, tint: StateTint = .failure) -> some View {
        modifier(ActivityIcon(systemImage: systemImage, warns: warns, tint: tint))
    }
}

private struct ActivityIcon: ViewModifier {
    @Environment(\.paperRowIcons) private var grey
    let systemImage: String
    let warns: Bool
    let tint: StateTint

    func body(content: Content) -> some View {
        HStack(spacing: 8) {
            Image(icon: systemImage)
                .sidebarMark(grey ? AnyShapeStyle(Paper.tertiary)
                             : warns ? tint.style(or: .primary) : AnyShapeStyle(Paper.accent))
                .frame(width: 20)
                .accessibilityHidden(true)
            content
        }
    }
}

/// A folder's long-press menu: New Session, Open Folder, its hidden views and Pin. Folder
/// management (Agent Configuration, Project, the Drop Box, Archive, Export and Import) is
/// Mac + web (#2798).
private struct FolderMenuItems: View {
    @Environment(RemoteModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    /// The project's other folders (#3278): with any, Folders lists them, to open one.
    /// Managing them is the Mac's and the web page's (#2798).
    var others: [DaemonAPI.FolderSummary] = []

    var body: some View {
        NewSessionButton(folder: summary.key)
        // The folder alone (#1089): a scene of its own on an iPad, a screen on an iPhone.
        OpenFolderButton(key: summary.key)
        if !others.isEmpty {
            Menu(SidebarProjects.foldersMenu) {
                ForEach([summary] + others, id: \.key) { folder in
                    let state = SidebarProjects.state(offline: model.hostIsOffline(folder.host),
                                                      workspaceState: model.controlHost(folder.host)?.workspace?.workspaceState)
                    Menu(SidebarProjects.folderLine(folder, machine: model.hostLabel(folder.host), state: state)) {
                        Button(SidebarProjects.openFolder) { model.sidebarItem = .folder(folder.key) }
                    }
                }
            }
        }
        ShowHiddenViewsButton(summary: summary)
        // Work at Once, Sessions and Policy (#2798 kept the rest of it on the Mac and the web).
        Button(RemoteProjectSettingsWords.menuItem, icon: "gearshape") {
            model.projectSettingsFolder = summary.key
        }
        .disabled(model.hostIsOffline(summary.host))
        // To the top of the sidebar, as the window's Pin.
        Button {
            Task { await model.setPinned(!summary.folder.isPinned, for: summary) }
        } label: {
            Label(summary.folder.isPinned ? "Unpin" : "Pin",
                  icon: summary.folder.isPinned ? "pin.slash" : "pin")
        }
        .disabled(model.isStale(on: summary.host))
    }
}

/// New session in a folder: its page, the start form (029, #366).
struct NewSessionButton: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        Button {
            model.sidebarItem = .folder(folder)
        } label: {
            Label("New Session", icon: "plus")
        }
        .disabled(model.isStale)
    }
}

/// The Runtimes row under Activity, as the window's: the title alone (#587), how many of
/// the Mac's runtimes work said to VoiceOver, and none working turns the row's icon red
/// (#379).
struct RuntimesRow: View {
    @Environment(RemoteModel.self) private var model
    /// Quiet rows (#9838, flag `dot-rows`): the title only; VoiceOver keeps the words.
    @Environment(\.paperRowIcons) private var titleOnly

    var title = "Runtimes"

    var body: some View {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        VStack(alignment: .leading, spacing: 2) {
            HStack {
                Text(title)
                Spacer()
            }
            // An allowance nearly used up (#3956): the runtime, in grey under the title.
            // On course to run out before the week resets (#5000) says so in the same place.
            // Else how many are available (#8546), as the window's row.
            if !titleOnly, let line = tally.map({ $0.lowWords ?? $0.availableWords }) {
                Text(line).appText(.fine).foregroundStyle(Paper.secondary).lineLimit(1)
                    .accessibilityHidden(true)
            }
        }
        .accessibilityElement(children: .combine)
        // VoiceOver hears the line with the reset (#5000), in place of the grey line.
        .accessibilityValue(tally.map { [$0.noneWorking ? "None of \($0.total) working"
                                                        : "\($0.working) of \($0.total) working", $0.lowDetail]
                                .compactMap { $0 }.joined(separator: ", ") } ?? "")
        .accessibilityHint("Opens Runtimes")
    }
}

/// The regular iPad sidebar's search field (#176).
private struct SidebarSearchField: ViewModifier {
    @Environment(RemoteModel.self) private var model
    @Environment(\.padSessionSearch) private var padSessionSearch
    let isOn: Bool

    func body(content: Content) -> some View {
        if isOn, let padSessionSearch {
            content.searchable(text: Bindable(model).sidebarSearch, isPresented: padSessionSearch,
                               prompt: "Search")
        } else if isOn {
            content.searchable(text: Bindable(model).sidebarSearch, prompt: "Search")
        } else {
            content
        }
    }
}

/// Quiet rows (#9838, flag `dot-rows`), as the Mac's (#9835, #9836): in a sidebar list, a row with
/// status is the title and its dot at the right, and a row without is a grey icon and the title.
/// A long press says the rest; VoiceOver keeps the full words.
private struct RemoteQuietRows: ViewModifier {
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false

    func body(content: Content) -> some View {
        content.paperRowQuiet(dotRowsOn)
    }
}

extension View {
    /// Draws the sidebar list's rows quiet while the `dot-rows` flag is on (#9838).
    func remoteQuietRows() -> some View {
        modifier(RemoteQuietRows())
    }
}
