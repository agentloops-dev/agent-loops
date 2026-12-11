import AgentsKitCore
import SwiftUI
import UIKit

/// The Mac's one sidebar, on an iPad or an iPhone (#226, #498): Work, then Status, then what wants the person across every folder — Pinned, Needs You,
/// Working, Unread — then a group per folder, its sessions newest first with their state
/// the row's mark, its workflows, and one Archived row opening a page; then the archived
/// folders, folded, each with Unarchive (#343). Never more than two levels deep (#495).
/// New Session and New Machine are in the + at the top (#5447), and a folder's long press.
///
/// The rules are the Mac's own, from `SidebarFolderFold`, `SidebarSmartRow`,
/// `SidebarOrder` and `SidebarFolds` in AgentsKitCore: the same groups, order, pins and
/// folds, kept the same way. Usage, connectors and folder management are Mac + web (#2798); the Achievements page is first under Status (#4116), and Velocity after it (#4758). The views are this device's: on an iPad the list sits beside
/// what it picked; on an iPhone it is the screen the app opens on and a pick is pushed
/// over it. Swipe actions and a long press stand in for the Mac's context menus.
struct RemoteSidebar: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.horizontalSizeClass) private var sizeClass
    @State private var folds = SidebarFolds(scope: "")
    /// The search field's words, the model's so a label's chip can set them (#3898).
    /// Not in an iPhone's Sessions tab: the search tab has the words, and the list stays whole (#9239).
    private var query: String { inPhoneTabs ? "" : model.sidebarSearch }
    /// The field's words once typing pauses, so a keystroke costs the field and not a
    /// pass over every folder (#176).
    @State private var searched = ""
    /// Folders whose every archived match is on show, past the first few (#176).
    @State private var showingAllMatches: Set<FolderKey> = []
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
    /// The smart groups turned off in Settings ▸ Sidebar (#846).
    @AppStorage(SidebarSmartRow.offDefaultsKey) private var smartOff = SidebarSmartRow.offAtFirst
    /// Settings (#846), opened from the sidebar's foot.
    @State private var showsSettings = false
    /// The Sessions tab of an iPhone (#9239): Work, Status, Machines, Reports, the workflows,
    /// Settings and the search have tabs or More's rows of their own, so they leave the list.
    @Environment(\.inPhoneTabs) private var inPhoneTabs
    /// The list column beside an iPad's rail (#9240): the rail has the other sections and Settings,
    /// so they leave the list too; the search field stays.
    @Environment(\.onRail) private var onRail
    /// Work, Status, Machines, Reports, the workflows and Settings are a tab's or the rail's.
    private var sectionsApart: Bool { inPhoneTabs || onRail }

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

    /// Work, Status, Machines, Reports and the smart groups, once there is a folder: a
    /// builder of its own, so the sidebar's list type-checks in time (#8961).
    @ViewBuilder private func pagesAndSmartGroups(folders: [DaemonAPI.FolderSummary], labels: [FolderKey: String]) -> some View {
        if !model.folders.isEmpty {
            // Work, Status, Machines, then Reports, as the window has them (#5454). New Session
            // is in the + (#5447), and a folder's long press.
            // Work (#3119, #3256): a row per list, as the window has them (#4004), above
            // Status: Goals first, then Lanes and Timeline after Issues, as the window has them (#8027).
            // No Deploys: it is Mac + web. No Next: the port is #8214, on hold.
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

            // Pinned, Needs You, Working, Unread: a group each across every folder
            // and host (#495), headed and folding as a folder's is.
            // A group turned off in Settings ▸ Sidebar is not drawn (#846).
            let on = SidebarSmartRow.on(off: smartOff)
            ForEach(SidebarSmartRow.allCases.filter(on.contains), id: \.self) { row in
                RemoteSmartFold(row: row, folders: folders, folds: folds, query: searched, places: labels)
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

    /// Work's lists on the Remote: no Deploys (Mac + web), no Next (#8214, on hold), no Autopilot.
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
        // One group per project (#3278): a project's folders on every machine together.
        let groups = SidebarProjects.groups(folders)
        let labels = groupLabels(choices)
        List(selection: selection) {
            ProjectPickSection(choices: choices, shown: shown, labels: labels)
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
            // A machine asking to join as this person (#994): at the top, as it waits on
            // an answer and its code lasts ten minutes.
            let joining = model.people.open()
            if !joining.isEmpty {
                Section {
                    ForEach(joining) { request in
                        JoinRequestCard(request: request, you: model.people.you?.id,
                                        isAnswering: model.people.answering.contains(request.request),
                                        answer: { approve in Task { await model.answerJoin(request, approve: approve) } })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                }
            }
            // This device, not in the person's machine lock yet, and the clients asking to join it (#3490).
            if model.lock.showsThisDevice || model.lock.recoveryCard != .none || !model.lock.open().isEmpty {
                Section {
                    if model.lock.showsThisDevice {
                        ThisDeviceLockCard(place: model.lock.place, isBusy: model.lock.recoveryBusy,
                                           askAgain: { Task { await model.askLockAgain() } },
                                           useRecovery: { await model.useLockRecovery($0) },
                                           startNewLock: { Task { await model.startNewLock() } })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                    if model.lock.recoveryCard != .none {
                        RecoveryKeyCard(card: model.lock.recoveryCard, isBusy: model.lock.recoveryBusy,
                                        make: { Task { await model.makeLockRecovery() } },
                                        dismiss: { model.dismissLockRecovery() })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                    ForEach(model.lock.open()) { request in
                        LockJoinCard(request: request, step: model.lock.step(request),
                                     isAnswering: model.lock.answering.contains(request.request),
                                     failure: model.lock.failures[request.request],
                                     compare: { Task { await model.compareLock(request) } },
                                     approve: { Task { await model.approveLock(request) } },
                                     deny: { Task { await model.denyLock(request) } })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                }
            }
            // A secret an agent saved on a machine of the person's, until it is theirs (#5308). The
            // Remote does not seal, so it shows the card and the choice is made on the Mac or the web.
            if !model.userScope.offers.isEmpty {
                Section {
                    ForEach(model.userScope.offers) { offer in
                        SecretOfferCard(offer: offer, isAnswering: false, failure: nil, choose: nil)
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                }
            }
            // A new client that signed in with GitHub as this person (#995), beside them.
            let signingIn = model.signIn.open()
            if !signingIn.isEmpty {
                Section {
                    ForEach(signingIn) { request in
                        SignInRequestCard(request: request, isAnswering: model.signIn.answering.contains(request.request),
                                          answer: { approve, code in Task { await model.answerSignIn(request, approve: approve, code: code) } })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                }
            }
            // A channel identity asking to act as this person (#1762), beside the machines.
            let linking = model.people.openLinks()
            if !linking.isEmpty {
                Section {
                    ForEach(linking) { request in
                        ChannelLinkCard(request: request, people: model.people.linkPeople,
                                        isAnswering: model.people.answering.contains(request.request),
                                        answer: { approve, to in Task { await model.answerLink(request, approve: approve, to: to) } })
                            .listRowSeparator(.hidden)
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 12))
                    }
                }
            }

            pagesAndSmartGroups(folders: folders, labels: labels)

            // One group per project (#495, #3278), its name the group's heading, its
            // sessions the rows: Mail's accounts rather than a Folders heading with folds
            // under it. A project with one folder is that folder's group, as before.
            ForEach(groups) { group in
                RemoteFolderFold(summary: group.main, folds: folds, query: searched,
                                  label: labels[group.id] ?? group.main.name,
                                  showsAllMatches: showingAllMatches.contains(group.id),
                                  showAllMatches: { showingAllMatches.insert(group.id) },
                                  others: group.others)
            }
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

            // This device, at the very foot, as the page's sidebar ends with its browser
            // (#344): its Settings (#846), and the way to forget it from here.
            Section {
                if !sectionsApart {
                    Button("Settings…") { showsSettings = true }
                        .appText(.supporting)
                }
                if !model.needsPairing {
                    ForgetThisDeviceRow()
                }
            }
        }
        .modifier(RemoteListKeys())
        .environment(\.sidebarPick, model.sidebarItem)
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(Paper.sidebar)
        .toolbarBackground(Paper.sidebar, for: .navigationBar)
        .navigationTitle(sectionsApart ? PhoneTabs.Tab.sessions.title : "Dragon Rider")
        // The + (#5447): New Session, Add Folder… and Clone Git URL… on a machine (#4036), New Machine.
        .toolbar {
            if !model.needsPairing {
                ToolbarItem(placement: .primaryAction) { NewFolderMenu() }
            }
        }
        .sheet(isPresented: $showsSettings) { RemoteSettings() }
        // On an iPhone the search tab searches (#9239), not a field over the list.
        .modifier(SidebarSearchField(isOn: !inPhoneTabs))
        .task(id: query) {
            let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            if words != searched {
                searched = words
                showingAllMatches = []
            }
            await model.searchSessions(words)
        }
        // Every folder's workflows and pinned pages, the rows' lease marks (#175), and what
        // the Runtimes row's icon and line read (#3956).
        .shows([.workflows, .pins, .leases, .runtimes, .allowances])
        .safeAreaInset(edge: .top, spacing: 0) {
            if showsBanner { StaleBanner() }
        }
        .overlay {
            // Not over a machine's ask to join (#994): the card is the list's, and the
            // waiting view in the middle would lie over the rows under it.
            if model.folders.isEmpty, model.people.open().isEmpty, model.people.openLinks().isEmpty, model.signIn.open().isEmpty,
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

    /// The shared projects' IDs and every project's the picker lists, for their names.
    private func projectIDs(_ choices: [SidebarProjects.Group]) -> Set<String> {
        Set(SidebarProjects.sharedProjects(choices)).union(choices.compactMap { ProjectPick.wireProject(ProjectWindowKey($0.main)) })
    }

    /// Each folder's group name (#3278): `server:Folder` alone, or its project's name.
    private func groupLabels(_ groups: [SidebarProjects.Group]) -> [FolderKey: String] {
        SidebarProjects.labels(groups, projectName: { model.projectNames.name(of: $0) }) { model.hostLabel($0) }
    }

    /// Said once on the screen. Beside the detail on a wide iPad, the detail carries the
    /// line; and with no folders yet, the waiting view in the middle says the same thing
    /// in more words.
    private var showsBanner: Bool {
        if sizeClass == .regular { return false }
        if model.folders.isEmpty, model.needsPairing || model.isStale { return false }
        return true
    }
}

/// One of the groups at the top of the sidebar (#495, #498): Pinned, Needs You, Working
/// or Unread, across every folder and host, each row naming its folder. The window's
/// `SmartFold`. Folded, it reads its count off each folder's shelf and lists nothing
/// (#356).
struct RemoteSmartFold: View {
    @Environment(RemoteModel.self) private var model
    /// Compact: the stale banner over the sidebar carries the one "Last update" (#9237).
    @Environment(\.horizontalSizeClass) private var sizeClass
    let row: SidebarSmartRow
    /// The folders in the sidebar, in its order.
    let folders: [DaemonAPI.FolderSummary]
    let folds: SidebarFolds
    /// The search's words, already trimmed; empty when there is no search.
    let query: String
    /// The smart groups turned off in Settings ▸ Sidebar (#846): their sessions are listed
    /// by the next group they fit.
    @AppStorage(SidebarSmartRow.offDefaultsKey) private var smartOff = SidebarSmartRow.offAtFirst
    /// The groups drawn, when not those Settings ▸ Sidebar turns on: a folder's own
    /// scene has Pinned and Needs You only (#1089).
    var groups: Set<SidebarSmartRow>? = nil
    /// Each folder's group name (#3278): its project's, when it shares one with other folders.
    var places: [FolderKey: String] = [:]
    private var on: Set<SidebarSmartRow> { groups ?? SidebarSmartRow.on(off: smartOff) }

    var body: some View {
        let keys = folders.map(\.key)
        // Empty, or with no match for a search, the group is not drawn (#507); Unread
        // with nothing unread still is while it keeps the open session.
        if row.isShown(in: model.work, folders: keys, query: query, on: on) || keptUnread != nil {
            fold(keys)
        }
    }

    private func fold(_ keys: [FolderKey]) -> some View {
        let isOpen = folds.isOpen(row)
        return Section(isExpanded: Binding(get: { isOpen }, set: { folds.set(row, open: $0) })) {
            if isOpen {
                if row == .pinned {
                    ForEach(keys, id: \.self) { key in pinnedRows(key) }
                } else {
                    // Each request to the person first (#3864), as the window lists them.
                    ForEach(row.requests(in: model.work, folders: keys, query: query), id: \.request.id) { item in
                        RemoteRequestRow(request: item.request, place: place(of: item.folder))
                    }
                    // Each under the session that started it when this group lists that too (#835).
                    ForEach(SidebarTree.rows(shown(keys), in: model.work, folds: folds)) { row in
                        if let agent = model.work.agent(row.id) {
                            SidebarSessionRow(agent: agent, place: place(of: agent), tree: row, folds: folds)
                        }
                    }
                    // Then everything else waiting for an OK (#773), as the window lists it.
                    ForEach(row.approvals(in: model.work, folders: keys, query: query), id: \.approval.id) { item in
                        if item.approval.opensItsSubject {
                            RemoteFailedWorkflowRow(approval: item.approval, folder: item.folder,
                                                    place: place(of: item.folder))
                        } else {
                            RemoteApprovalRow(approval: item.approval, folder: item.folder, place: place(of: item.folder))
                        }
                    }
                    // For Review's pull requests waiting for an approval (#3330), after its sessions.
                    ForEach(row.pulls(in: model.work, folders: keys, query: query), id: \.pull.id) { item in
                        RemoteReviewPullRow(pull: item.pull, folder: item.folder, place: place(of: item.folder))
                    }
                    // Needs You's folded Later group (#4235), at its end, as the window has it.
                    RemoteLaterRows(requests: row.laterRequests(in: model.work, folders: keys, query: query)) {
                        place(of: $0)
                    }
                }
            }
        } header: {
            SmartHeading(row: row, count: row.count(in: model.work, folders: keys, on: on),
                         // One "Last update" on the page (#9237): the stale banner's, when it shows.
                         updatedAt: row == .needsYou && !(sizeClass == .compact && model.isStale) ? model.needsYouUpdatedAt : nil)
        }
    }

    /// What the group lists. Unread keeps the session opened from it (`keptInUnread`) in
    /// its place, read now, until another is opened: its count has already dropped.
    private func shown(_ keys: [FolderKey]) -> [Agent] {
        var agents = row.agents(in: model.work, folders: keys, query: query, on: on)
        if let kept = keptUnread, !agents.contains(where: { $0.id == kept.id }) {
            let at = agents.firstIndex { $0.createdAt < kept.createdAt } ?? agents.endIndex
            agents.insert(kept, at: at)
        }
        return agents
    }

    /// The session Unread keeps, read, while it is the one open, or For Review when it had a
    /// file to see (#3194); none while searching.
    private var keptUnread: Agent? {
        row == SidebarSmartRow.keeper(fileToSee: model.keptHadFile, on: on)
            ? SidebarSmartRow.keptInUnread(model.keptInUnread, in: model.work, query: query, on: on, keptBy: row) : nil
    }

    /// One folder's pinned sessions (#180), then its pinned workflows (#432), each
    /// dragged in the list's edit mode into the order wanted among its own folder's and
    /// its own kind, or moved from a row's menu.
    @ViewBuilder
    private func pinnedRows(_ key: FolderKey) -> some View {
        let searching = !query.isEmpty
        let sessions = SidebarSmartRow.pinned.agents(in: model.work, folders: [key], query: query)
        ForEach(sessions) { agent in
            SidebarSessionRow(agent: agent, place: place(of: agent))
        }
        // The whole order, which a search shows only some of.
        .onMove { from, to in
            guard !searching else { return }
            var ids = sessions.map(\.id)
            ids.move(fromOffsets: from, toOffset: to)
            let shown = Set(ids)
            let rest = model.pinnedSessions(in: key.folder).filter { !shown.contains($0) }
            Task { await model.arrangeSessionPins(ids + rest, in: key.folder) }
        }
        let flows = SidebarSmartRow.pinned.workflows(in: model.work, folders: [key], query: query).map(\.workflow)
        ForEach(flows) { summary in
            SidebarWorkflowRow(summary: summary, folder: key)
        }
        .onMove { from, to in
            guard !searching else { return }
            var ids = flows.map(\.workflowID)
            ids.move(fromOffsets: from, toOffset: to)
            let shown = Set(ids)
            let rest = model.pinnedWorkflows(in: key.folder).filter { !shown.contains($0) }
            Task { await model.arrangeWorkflowPins(ids + rest, in: key.folder) }
        }
    }

    /// The folder's name as its group in the sidebar says it: `server:Folder` on a server.
    private func place(of agent: Agent) -> String? {
        place(of: FolderKey(host: agent.host, folder: agent.folderPath))
    }

    private func place(of key: FolderKey) -> String? {
        if let place = places[key] { return place }
        guard let summary = folders.first(where: { $0.host == key.host && $0.folder.folder == key.folder }) else { return nil }
        return SidebarOrder.label(summary) { model.hostLabel($0) }
    }
}

/// One thing waiting for an OK under Needs You (#773), the window's `ApprovalListRow`: a
/// tap opens its Review page (#1472), pushed on an iPhone; a long press answers at once, and
/// so do Approve, a leading swipe, and Deny, a trailing one (#3763).
private struct RemoteApprovalRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    private var item: SidebarItem { .review(approval.id, in: folder) }

    var body: some View {
        ApprovalRowLabel(approval: approval, place: place)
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
private struct RemoteReviewPullRow: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openURL) private var openURL
    let pull: ReviewPull
    let folder: FolderKey
    let place: String?

    var body: some View {
        Button(action: open) {
            ReviewPullRowLabel(pull: pull, place: place)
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
private struct RemoteRequestRow: View {
    @Environment(RemoteModel.self) private var model
    let request: NeedRequest
    let place: String?
    @State private var asksWhen = false

    var body: some View {
        if let id = request.askedBy {
            answers(RequestRowLabel(request: request, asker: model.work.agent(id)?.title, place: place)
                .paperTag(SidebarItem.session(id)))
        } else if request.isTerminal {
            answers(RequestRowLabel(request: request, place: place))
        }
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

/// Needs You's folded Later group (#4235), the window's `LaterRows`: at its end, a row that
/// folds it and says how many, then the deferred requests, each saying when it comes back.
/// In no count. Folded at first, and kept as it was left on this device.
private struct RemoteLaterRows: View {
    let requests: [(folder: FolderKey, request: NeedRequest)]
    let place: (FolderKey) -> String?
    @AppStorage("sidebar.needsYou.laterOpen") private var open = false

    var body: some View {
        if !requests.isEmpty {
            Button { withAnimation(ResponseMotion.snappy) { open.toggle() } } label: {
                HStack(spacing: 10) {
                    Image(icon: "chevron.right")
                        .imageScale(.small)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .frame(width: 16)
                    Text("Later")
                    Text("\(requests.count)")
                        .monospacedDigit()
                        .appText(.fine)
                    Spacer(minLength: 4)
                }
                .foregroundStyle(Paper.secondary)
                .contentShape(Rectangle())
            }
            .paperRowButton()
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Later, \(requests.count)")
            .accessibilityValue(open ? "unfolded" : "folded")
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { open.toggle() }
            if open {
                ForEach(requests, id: \.request.id) { item in
                    RemoteRequestRow(request: item.request, place: place(item.folder))
                }
            }
        }
    }
}

/// A workflow that has stopped working, under Needs You (#989), the window's
/// `FailedWorkflowRow`: a tap opens the run's agent, or the workflow when no agent ran;
/// Dismiss is a swipe and in the long press.
private struct RemoteFailedWorkflowRow: View {
    @Environment(RemoteModel.self) private var model
    let approval: Approval
    let folder: FolderKey
    let place: String?

    var body: some View {
        ApprovalRowLabel(approval: approval, place: place)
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

/// A smart group's heading: its name, and how many, the count in the attention tint for
/// Needs You and absent at none, so the heading stays put. No icon (Alex, #495): the
/// sessions under it carry the marks.
///
/// Needs You says how old its count is while the Mac is out of reach (#1163, #5141): "Last
/// update 5 min ago", so an old count does not pass for a live one.
private struct SmartHeading: View {
    let row: SidebarSmartRow
    let count: Int
    var updatedAt: Date?

    var body: some View {
        HStack(spacing: 6) {
            Text(row.title).lineLimit(1)
            if let updatedAt {
                LastUpdateTimeline(read: updatedAt) { now in
                    Text(LastUpdate.line(since: updatedAt, now: now))
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: 4)
            if count > 0 {
                Text("\(count)")
                    .monospacedDigit()
                    .foregroundStyle(row == .needsYou ? StateTint.attention.style(or: .secondary)
                                                      : AnyShapeStyle(Paper.secondary))
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([row.title, count > 0 ? "\(count)" : "none", updatedAt.map { LastUpdate.spoken(since: $0) }]
            .compactMap { $0 }.joined(separator: ", "))
    }
}

/// One folder in the sidebar (#495, #498): a group headed by its row, its pinned pages,
/// then its live sessions newest started first, their state the row's mark, then its
/// Workflows fold (#885), then one Archived row opening a page. Its pinned sessions and
/// workflows are in Pinned at the top. The Mac's `FolderFold`, drawn from the same
/// `SidebarFolderFold`.
///
/// In a folder's own scene (#1089) the same rows go under a Sessions heading: the scene
/// is the folder, so its name is the title and not a heading.
struct RemoteFolderFold: View {
    @Environment(RemoteModel.self) private var model
    let summary: DaemonAPI.FolderSummary
    let folds: SidebarFolds
    let query: String
    let label: String
    var showsAllMatches = false
    var showAllMatches: () -> Void = {}

    /// The smart groups turned off in Settings ▸ Sidebar (#846).
    @AppStorage(SidebarSmartRow.offDefaultsKey) private var smartOff = SidebarSmartRow.offAtFirst
    /// The smart groups the list draws, when not those Settings turns on (#1089).
    var smartGroups: Set<SidebarSmartRow>? = nil
    /// Drawn in a folder's own scene (#1089).
    var inScene = false
    /// The project's other folders (#3278), whose sessions are listed in this group too.
    var others: [DaemonAPI.FolderSummary] = []
    /// On an iPhone the workflows are More's (#9239): not under the folder.
    @Environment(\.inPhoneTabs) private var inPhoneTabs
    /// On an iPad the workflows are the rail's Workflows (#9240).
    @Environment(\.onRail) private var onRail

    private var key: FolderKey { summary.key }
    private var group: SidebarProjects.Group { SidebarProjects.Group(main: summary, others: others) }

    var body: some View {
        let on = smartGroups ?? SidebarSmartRow.on(off: smartOff)
        // Members, not sessions (#8922): a session that writes a line draws its own row only.
        let fold = SidebarFolderFold(key, label: label, in: model.work, query: query, isOpen: folds.isOpen(key),
                                      on: on, alsoIn: group.otherKeys, readsAgents: false)
        let isOpen = fold.isUnfolded
        if fold.isShown {
            // A search holds every match open.
            Section(isExpanded: Binding(get: { isOpen },
                                        set: { if !fold.isSearching { folds.set(key, open: $0) } })) {
                // Folded, nothing at all is under the heading (#356): see `isUnfolded`.
                if fold.showsPinnedPages {
                    PinnedPageRows(folder: key)
                    // Then its servers' list views, without a pin (#2032).
                    ServerViewRows(folder: key)
                }
                // Each under the session that started it, folded (#835). Under a Sessions
                // row, as the workflows are under theirs (#2312), unless Settings turns it
                // off; not in a folder's own scene, whose group is headed Sessions already.
                sessionsFold(fold)
                // Its workflows after the sessions (Alex, #495), in a Workflows fold of
                // their own, one level in, as a mailbox's sub-mailboxes in Mail (#885).
                if !fold.workflows.isEmpty, !inPhoneTabs, !onRail {
                    workflowsFold(fold)
                }
                if fold.isSearching {
                    // What matched in the archive, in the group while searching, so a
                    // match is one tap away.
                    searchMatches(fold)
                } else if isOpen {
                    // The archive, a row each for its sessions and its workflows opening a
                    // page (#495, #4448): never a fold inside the group. Each only with
                    // something in it; the count is VoiceOver's (#587).
                    let sessions = fold.archivedCount(summary)
                    if sessions > 0 {
                        FolderPageRow(title: ArchivedPage.Sessions.title, systemImage: ArchivedPage.Sessions.systemImage,
                                       count: sessions, item: .archivedSessions(key))
                    }
                    let flows = fold.archivedWorkflows.count
                    if flows > 0, !inPhoneTabs, !onRail {
                        FolderPageRow(title: ArchivedPage.Workflows.title, systemImage: ArchivedPage.Workflows.systemImage,
                                       count: flows, item: .archivedWorkflows(key))
                    }
                }
            } header: {
                if inScene {
                    Text("Sessions")
                        .task(id: isOpen) {
                            if isOpen { await model.fillFolder(summary.folder.folder) }
                        }
                } else {
                    heading(isOpen)
                }
            }
        }
    }

    /// The folder's row, heading its group in the sidebar of every folder.
    private func heading(_ isOpen: Bool) -> some View {
        FolderRow(summary: summary, label: label, isFolded: !isOpen, asHeading: true)
            .foregroundStyle(model.hostIsOffline(summary.host) ? .secondary : .primary)
            .contextMenu { FolderMenuItems(summary: summary, others: others) }
            .accessibilityHint(isOpen ? "Folds the folder" : "Unfolds the folder")
            // The rest of its live sessions when the first page did not hold them
            // all, the project's other folders' too (#3278). On the heading, which is
            // always there, not on every row.
            .task(id: isOpen) {
                guard isOpen else { return }
                for folder in group.folders { await model.fillFolder(folder.folder.folder) }
            }
    }

    /// The folder's live sessions, as the Mac's `FolderFold` draws them (#2312): under a
    /// Sessions row, open until closed and kept per folder, held open by a search. The
    /// only layout (#2381); not in a folder's own scene, whose group is Sessions already.
    @ViewBuilder
    private func sessionsFold(_ fold: SidebarFolderFold) -> some View {
        let grouped = !inScene && !fold.members.isEmpty
        let isOpen = !grouped || fold.isSearching || folds.isOpen(key, .sessions)
        if grouped {
            SidebarFoldRow(title: "Sessions", count: fold.members.count, isOpen: isOpen) {
                folds.set(key, .sessions, open: !isOpen)
            }
        }
        // A closed fold has no rows at all (#237).
        ForEach(isOpen ? SidebarTree.rows(fold.members, in: model.work, folds: folds) : []) { row in
            // A session on another machine of the project says which (#3278).
            TreeSidebarSessionRow(tree: row, marksMachine: group.spansMachines, folds: folds, isNested: grouped)
        }
        // A search for an epic (#3900): what it found here, live and archived, under a heading
        // for each of its issues, the epic's own first, as the Mac's `FolderFold` draws them.
        ForEach(fold.issueGroups) { issue in
            IssueGroupHeading(title: issue.title, count: issue.sessions.count)
            ForEach(SidebarTree.rows(issue.sessions, in: model.work, folds: folds)) { row in
                TreeSidebarSessionRow(tree: row, marksMachine: group.spansMachines, folds: folds, isNested: true)
            }
        }
    }

    /// The folder's live workflows, under a Workflows row with a chevron and a grey
    /// count (Alex, #885). Closed until opened, kept per folder; a search opens it to
    /// show what matched. The Mac's `FolderWorkflowRows`: a plain row rather than a
    /// `DisclosureGroup`, whose chevron the list puts at the row's end (#1079).
    @ViewBuilder
    private func workflowsFold(_ fold: SidebarFolderFold) -> some View {
        let isOpen = fold.isSearching || folds.isOpen(key, .workflows)
        SidebarFoldRow(title: "Workflows", count: fold.workflows.count, isOpen: isOpen) {
            folds.set(key, .workflows, open: !isOpen)
        }
        // A closed fold has no rows at all (#237).
        if isOpen {
            if !fold.folderWorkflows.isEmpty {
                workflowGroup("Folder workflows", rows: fold.folderWorkflows)
            }
            if !fold.userWorkflows.isEmpty {
                workflowGroup("User workflows", rows: fold.userWorkflows)
            }
        }
    }

    @ViewBuilder
    private func workflowGroup(_ title: String, rows: [WorkflowSummary]) -> some View {
        HStack(spacing: 6) {
            Text(title)
            Text("\(rows.count)").monospacedDigit()
        }
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
            .padding(.leading, 30)
        ForEach(rows) { summary in
            SidebarWorkflowRow(summary: summary, folder: key, isNested: true)
        }
    }

    /// While searching: the archived workflows and sessions that matched, after the live
    /// ones, the sessions capped until Show all (#176).
    @ViewBuilder
    private func searchMatches(_ fold: SidebarFolderFold) -> some View {
        ForEach(fold.archivedWorkflows) { summary in
            SidebarWorkflowRow(summary: summary, folder: key)
        }
        let shown = fold.archivedShown(showingAll: showsAllMatches)
        ForEach(shown) { agent in
            SidebarSessionRow(agent: agent)
        }
        if fold.archived.count > shown.count {
            Button("Show all \(fold.archived.count)", action: showAllMatches)
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
        }
    }
}

/// A row under a folder that opens a page about it (#495, #498, #4448): its archived sessions
/// or its archived workflows. One row each where there used to be folds inside the folder's fold.
private struct FolderPageRow: View {
    let title: String
    let systemImage: String
    let count: Int?
    let item: SidebarItem

    var body: some View {
        HStack(spacing: 8) {
            Image(icon: systemImage)
                .sidebarMark(Paper.accent)
                .frame(width: 20)
                .accessibilityHidden(true)
            // Nothing at its end, which is only a session's (#587): the count is VoiceOver's.
            Text(title)
                .lineLimit(1)
            Spacer(minLength: 4)
        }
        .appText(.supporting)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([title, count.map(String.init)].compactMap { $0 }.joined(separator: ", "))
        .paperTag(item)
    }
}

/// The Workflows row of a folder's fold (#885), and its Sessions row (#2312): the chevron
/// in the session rows' mark well, the word where their titles start, and the count at the
/// end (#1079). A tap anywhere on it folds or unfolds it.
/// The heading over one issue's sessions in a search for an epic (#3900): `#3898 Title` and
/// how many, in line with a fold row's title. Not a fold: the search holds it open.
private struct IssueGroupHeading: View {
    let title: String
    let count: Int

    /// In line with a fold row's title, past its chevron's well (#750).
    @ScaledMetric private var scale: CGFloat = 1

    var body: some View {
        HStack(spacing: 10) {
            Text(title).lineLimit(1)
            Spacer(minLength: 4)
            Text("\(count)").monospacedDigit()
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
        .padding(.leading, 30 * scale)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(title), \(count)")
        .accessibilityAddTraits(.isHeader)
    }
}

private struct SidebarFoldRow: View {
    let title: String
    let count: Int
    let isOpen: Bool
    let toggle: () -> Void

    /// The well grows with the text beside it (#750), as a session's mark does.
    @ScaledMetric private var scale: CGFloat = 1

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 10) {
                Image(icon: "chevron.right")
                    .rotationEffect(.degrees(isOpen ? 90 : 0))
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .frame(width: 20 * scale)
                Text(title).lineLimit(1)
                Spacer(minLength: 4)
                Text("\(count)")
                    .monospacedDigit()
                    .foregroundStyle(Paper.secondary)
            }
            .appText(.supporting)
            .contentShape(Rectangle())
        }
        .paperRowButton()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(title), \(count)")
        .accessibilityValue(isOpen ? "open" : "folded")
        .accessibilityAddTraits(.isButton)
    }
}

/// A page about all the work in the sidebar's Activity group (#495): its icon, in the
/// accent, before the row. Beside the row rather than a `Label`, whose title a sidebar
/// list draws in its own style (#155). More's pages on an iPhone draw it too (#9239).
extension View {
    /// Red when the page has something wrong to say (#587): the row has no figure at its
    /// end to colour, which is only a session's.
    /// `tint` is the attention orange for a page that only warns (#4161).
    func activityIcon(_ systemImage: String, warns: Bool = false, tint: StateTint = .failure) -> some View {
        HStack(spacing: 8) {
            Image(icon: systemImage)
                .sidebarMark(warns ? tint.style(or: .primary) : AnyShapeStyle(Paper.accent))
                .frame(width: 20)
                .accessibilityHidden(true)
            self
        }
    }
}

/// Forget This iPhone… (#344, 071 FR-015): the control plane forgets this device, and only
/// it, asked first as the window asks before forgetting a client. Gone, the app asks for a
/// code again.
private struct ForgetThisDeviceRow: View {
    @Environment(RemoteModel.self) private var model
    @State private var confirming = false

    private var device: String { UIDevice.current.model }

    var body: some View {
        Button("Forget This \(device)…") { confirming = true }
            .appText(.supporting)
            .heldAlert("Forget this \(device)?", isPresented: $confirming) {
                // Not forgotten: the scene's failure toast (#4737).
                Button("Forget", role: .destructive) {
                    Task { if let why = await model.forgetThisDevice() { model.report(why) } }
                }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("This \(device) is cut off at once, at home and away, until it is paired again.")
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

    var body: some View {
        let tally = RuntimeTally(model.runtimes, allowances: model.runtimeAllowances)
        VStack(alignment: .leading, spacing: 2) {
            HStack {
                Text("Runtimes")
                Spacer()
            }
            // An allowance nearly used up (#3956): the runtime, in grey under the title.
            // On course to run out before the week resets (#5000) says so in the same place.
            // Else how many are available (#8546), as the window's row.
            if let line = tally.map({ $0.lowWords ?? $0.availableWords }) {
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

/// The picker's section at the list's top, when there is a project to show.
private struct ProjectPickSection: View {
    let choices: [SidebarProjects.Group]
    let shown: ProjectWindowKey?
    let labels: [FolderKey: String]

    var body: some View {
        if let shown, !choices.isEmpty {
            Section {
                ProjectPickRow(choices: choices, shown: shown, labels: labels)
            }
        }
    }
}

/// The project picker (#8961): the Remote shows one project at a time, as a Mac window does.
/// A menu picker, the design system's Picker for a set of choices.
private struct ProjectPickRow: View {
    @Environment(RemoteModel.self) private var model
    let choices: [SidebarProjects.Group]
    let shown: ProjectWindowKey
    let labels: [FolderKey: String]

    var body: some View {
        Picker(ProjectPick.label, selection: Binding(get: { shown }, set: { model.pickProject($0) })) {
            ForEach(choices) { group in
                Text(name(of: group)).tag(ProjectWindowKey(group.main))
            }
        }
        .pickerStyle(.menu)
        .accessibilityHint(ProjectPick.help)
    }

    private func name(of group: SidebarProjects.Group) -> String {
        ProjectPick.wireProject(ProjectWindowKey(group.main)).flatMap { model.projectNames.name(of: $0) }
            ?? labels[group.id] ?? group.main.name
    }
}

/// The list's search field (#176), when the list searches: not in an iPhone's Sessions tab,
/// where the search tab does (#9239).
private struct SidebarSearchField: ViewModifier {
    @Environment(RemoteModel.self) private var model
    @Environment(\.padSessionSearch) private var padSessionSearch
    let isOn: Bool

    func body(content: Content) -> some View {
        if isOn, let padSessionSearch {
            content.searchable(text: Bindable(model).sidebarSearch, isPresented: padSessionSearch,
                               prompt: SessionSearchWords.prompt)
        } else if isOn {
            content.searchable(text: Bindable(model).sidebarSearch, prompt: SessionSearchWords.prompt)
        } else {
            content
        }
    }
}
