import AgentsKitCore
import SwiftUI

/// Status, sessions and controls for one machine, in the order shared by all clients.
struct MachinePage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    @Environment(\.openWindow) private var openWindow
    /// The window's folder: in a project's window, its project's (#8756).
    @Environment(\.windowFolder) private var windowFolder
    let host: MachineRef

    @State private var softwareExpanded: Bool?
    @State private var identityExpanded: Bool?
    @State private var usage: DaemonAPI.MachineUsageState?
    @State private var failure: String?
    /// When the last `machine/usage` read worked (#5146): a read that fails then says how old the page is.
    @State private var readAt: Date?
    /// Root set-up by hand, and root.log (#7159).
    @State private var rootSheet: RootSheet?
    /// Why root.sh or setup.sh did not open from its step (#7929).
    @State private var scriptProblem: String?
    /// The need card's answer while its fix runs or after it failed (#8771).
    @State private var cardAnswer = AskCardAnswer.loaded
    /// The card whose need went: its settled line shows for 4 s (#8581).
    @State private var settledCard: MachineNeedCard?
    /// A runtime of This Mac whose sign-in sheet the need card opened.
    @State private var signingIn: String?

    private var name: String { model.hosts.label(host) }
    private var offline: Bool { model.hostUnreachable(host) }
    private var answersUsage: Bool { model.host(host, has: Capability.machineUsage1) }

    private var row: DaemonAPI.ControlMachine? { model.hosts.controlRows[host] }
    private var needsProject: Bool {
        let record = row ?? model.controlRecord(host)
        let runsAgents = record?.needsProject ?? (host == .mac || model.isOnThisMac(host))
        return runsAgents && !model.work.folders.contains {
            ($0.host == host || $0.host == record?.id) && $0.project?.isEmpty == false
        }
    }

    private var activeSetup: DaemonAPI.MachineSetup? {
        guard let setup = row?.setup,
              MachineSetupWords.isSettingUp(setup) || MachineSetupWords.failedStep(setup) != nil else { return nil }
        return setup
    }
    private var showsUsage: Bool { !offline && answersUsage }
    private var showsProcesses: Bool { !offline && model.host(host, has: Capability.processes1) }
    private var showsOwnRoot: Bool {
        guard host != .mac, !offline, let row else { return false }
        return row.workspace == nil && row.platform.lowercased().hasPrefix("linux")
            && model.host(host, has: Capability.machineRootSetup1)
    }
    private var moveRecord: DaemonAPI.ControlMachine? {
        guard model.showsControlPlaneMove, let record = model.controlRecord(host),
              !model.runsControlCopy(record) else { return nil }
        return record
    }
    private var softwareNeedsAttention: Bool {
        if row?.offersUpdate == true { return true }
        guard !offline else { return false }
        return model.runtimes(on: host).contains { $0.needsSignIn || $0.outdated || $0.availability.isInstalling }
    }
    private var softwareIsOpen: Bool {
        (host == .mac && model.resourcesAsked != nil) || (softwareExpanded ?? softwareNeedsAttention)
    }

    /// The machine's sessions that work and wait: in a project's window, the project's alone (#9461).
    private var workingCounts: MachineSessionCounts {
        guard let windowFolder else { return model.work.sessionCounts(on: host) }
        return model.work.sessionCounts(on: host, in: model.folders(of: model.projectWindowKey(of: windowFolder)))
    }

    /// The project of the window this page is in, and its name; nil outside one.
    private var windowProject: (group: SidebarProjects.Group, name: String)? {
        guard let windowFolder, let group = model.projectGroup(model.projectWindowKey(of: windowFolder)) else { return nil }
        let name = model.projectNames.name(of: group.main.project)
            ?? SidebarProjects.label(group, projectName: nil) { model.hosts.label($0) }
        return (group, name)
    }

    private var identityIsOpen: Bool {
        identityExpanded ?? (row?.workspace?.problem != nil || showsOwnRoot)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            head
            if needsProject {
                statusNotice("Project setup pending. Add an existing folder to a project or pull a project on this machine.")
            }
            if !offline, !answersUsage {
                statusNotice("Update Dragon Rider on \(name) to see its CPU, memory and disks here.")
            }

            ScrollViewReader { proxy in
                Form {
                    figures(proxy)
                    ForEach(MachinePageLayout.groups) { group in
                        pageGroup(group)
                    }
                }
                .paperForm()
                .onAppear { scroll(proxy) }
                .onChange(of: model.resourcesAsked) { scroll(proxy) }
                .onChange(of: softwareIsOpen) { scroll(proxy) }
                .onChange(of: model.leases(on: host)?.resources.count) { scroll(proxy) }
            }
        }
        .pageTitle(name)
        .heldProblem("The script cannot be opened", problem: { scriptProblem }, dismiss: { scriptProblem = nil })
        .sheet(item: $rootSheet) { shown in
            switch shown {
            case .command(let failed): RootCommandSheet(host: host, name: name, failed: failed).paperSheet()
            case .log: RootLogSheet(host: host, name: name).paperSheet()
            }
        }
        .sheet(isPresented: Binding(get: { signingIn != nil }, set: { if !$0 { signingIn = nil } })) {
            if let signingIn { RuntimeAccountView(runtimeID: signingIn).paperSheet() }
        }
        .onChange(of: card) { was, now in
            // The need went while the machine is here: its settled line, then nothing (#8581).
            if now == nil, let was, !offline { settledCard = was }
            if now != was { cardAnswer = .loaded }
        }
        .task(id: offline ? nil : host) {
            guard !offline else { return }
            await refreshRuntimes()
        }
        .task(id: offline ? nil : host) {
            guard !offline else { return }
            await MachineResourcesSection.read(model, on: host)
        }
        .task(id: host) {
            usage = nil
            failure = nil
            readAt = nil
            guard answersUsage else { return }
            while !Task.isCancelled {
                if !offline { await read() }
                try? await Task.sleep(for: .seconds(3))
            }
        }
    }

    /// The name in `title`, "Online · Agent Loops 0.31" and Last update (#8584).
    private var head: some View {
        HStack(alignment: .firstTextBaseline, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                Text(name).appText(.title).fontWeight(.semibold).foregroundStyle(Paper.ink)
                let status = model.machineShownStatus(host)
                HStack(spacing: Paper.Space.s) {
                    Text(MachinePageWords.headLine(status: status.text, version: row?.version ?? model.controlRecord(host)?.version))
                        .foregroundStyle(status.isFailure ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(Paper.secondary))
                    if let readAt { LastUpdateText(read: readAt) }
                }
                .appText(.supporting)
            }
            Spacer(minLength: 0)
            if host == .mac {
                Button("Settings…") {
                    model.settingsPaneAsked = .machines
                    openSettings()
                }
                .help("\(name)’s sleep, backups and desktop control, in Settings ▸ Machines ▸ This Mac")
            }
        }
        .padding(.horizontal, 24)
        .padding(.top, 24)
    }

    /// The need card's need now: nil while offline (the banner says it) or with none.
    private var card: MachineNeedCard? { MachineNeedCard.of(model.need(of: host)) }

    /// The page's top (#8771): the need card, the offline banner, the four tiles, the
    /// project's folders here and Runtimes.
    @ViewBuilder
    private func figures(_ proxy: ScrollViewProxy) -> some View {
        if let card {
            Section { needCard(card, proxy: proxy) }
        } else if let settledCard {
            Section {
                AskCard(icon: settledCard.icon, title: MachineNeedWords.line(settledCard.need, name: name, row: row),
                        asker: name) {
                    EmptyView()
                } decline: {
                    EmptyView()
                } buttons: {
                    EmptyView()
                }
                .askAnswer(.answeredElsewhere(settledCard.settled(name: name))) { self.settledCard = nil }
            }
        }
        if offline {
            // Offline is not a card: a banner, and the tiles keep the last values with their age.
            Section {
                LastUpdateTimeline(read: readAt ?? .distantPast) { now in
                    PaneBanner(tone: .warning, symbol: "icloud.slash",
                               MachinePageWords.offlineBanner(name: name, read: readAt, now: now))
                }
            }
        } else if row?.state == "needsUpdate", card == nil {
            statusNotice("Update Dragon Rider on \(name).")
        }
        if answersUsage, usage != nil || !offline {
            Section {
                StatTileGrid {
                    StatTile(MachinePageWords.cpuTile(usage?.machine))
                    StatTile(MachinePageWords.memoryTile(usage?.machine))
                    StatTile(MachinePageWords.diskTile(headline), meter: headline.map(MachinePageWords.diskMeter))
                    StatTile(MachinePageWords.workingTile(workingCounts))
                }
                if let failure, !offline {
                    LastUpdateTimeline(read: readAt ?? .distantPast) { now in
                        Text(LastUpdate.banner(failure, read: readAt, now: now)).foregroundStyle(.secondary)
                    }
                }
            }
        }
        if let project = windowProject {
            projectFolders(project)
        }
        if !offline { MachineRuntimesSection(host: host) }
    }

    /// The Ask card on top (#8584): what the machine needs, and its one fix. Working while the
    /// fix runs, failed with why, settled for 4 s once the need goes.
    private func needCard(_ card: MachineNeedCard, proxy: ScrollViewProxy) -> some View {
        AskCard(icon: card.icon, title: MachineNeedWords.line(card.need, name: name, row: row), asker: name) {
            EmptyView()
        } decline: {
            EmptyView()
        } buttons: {
            Button(card.fixTitle) { Task { await fix(card, proxy: proxy) } }
                .buttonStyle(.paperProminent)
                .disabled(cardAnswer != .loaded && !isFailed)
        }
        .askAnswer(cardAnswer)
        .askVoiceOverActions([AskCardAction(card.fixTitle) { Task { await fix(card, proxy: proxy) } }])
    }

    private var isFailed: Bool {
        if case .failed = cardAnswer { return true }
        return false
    }

    /// The card's one fix: run the set-up again, sign in, or show the part of the page that
    /// says what to do.
    private func fix(_ card: MachineNeedCard, proxy: ScrollViewProxy) async {
        switch card.fix {
        case .tryAgain:
            cardAnswer = .answering(verb: card.working)
            let before = model.problem
            if let setup = row?.setup {
                await retry(setup)
            } else {
                await model.checkAgain(host)
            }
            // The card stays until the control plane says the set-up runs; a refusal says why.
            if let problem = model.problem, problem != before {
                cardAnswer = .failed("Could not set up \(name) again: \(problem) Try again.")
            } else {
                cardAnswer = .loaded
            }
        case .signIn(let runtime):
            guard let status = model.runtimes(on: host).first(where: { $0.runtime.name == runtime }) else { return }
            if host == .mac {
                signingIn = status.id
            } else {
                openWindow(id: ServerSignInScene.id, value: ServerSignInKey(host: host, runtime: status.runtime))
            }
        case .showDisks:
            withAnimation(ResponseMotion.response) { proxy.scrollTo(Self.disksID, anchor: .top) }
        case .showProcesses:
            withAnimation(ResponseMotion.response) { proxy.scrollTo(Self.processesID, anchor: .top) }
        case .showUpdate:
            softwareExpanded = true
            await Task.yield()
            withAnimation(ResponseMotion.response) { proxy.scrollTo(Self.agentsID, anchor: .top) }
        }
    }

    static let disksID = "machine.disks"
    static let processesID = "machine.processes"
    static let agentsID = "machine.agents"

    /// "Folders of shop on this machine", chip "shop only" (#8584): only the window's project's
    /// folders here. Other projects' folders are not counted: they are Welcome's (#9218).
    private func projectFolders(_ project: (group: SidebarProjects.Group, name: String)) -> some View {
        let folders = project.group.folders.filter { $0.host == host }
        return Section {
            if folders.isEmpty {
                Text(MachinePageWords.noFolders(project: project.name, name: name)).foregroundStyle(.secondary)
            }
            ForEach(folders, id: \.key) { folder in
                PaperRow(folder.name, detail: folder.folder.folder.path(percentEncoded: false),
                         availability: folder.exists ? .available : .folderMissing) {
                    PaperRowIcon(icon: "folder")
                } trailing: {
                    EmptyView()
                } footer: {
                    EmptyView()
                }
            }
        } header: {
            HStack(spacing: Paper.Space.s) {
                Text(MachinePageWords.foldersTitle(project: project.name, isThisMac: host == .mac))
                ProjectOnlyChip(project: project.name)
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
        }
    }

    private func statusNotice(_ message: String) -> some View {
        Text(message)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 24)
            .padding(.top, 8)
    }

    @ViewBuilder
    private func pageGroup(_ group: MachinePageLayout.Group) -> some View {
        switch group.id {
        case .now:
            Section("Now") { groupSections(group) }
        case .capacity:
            if (showsUsage && usage != nil) || showsProcesses {
                Section("Capacity") { groupSections(group) }
            }
        case .software:
            Section("Software") {
                DisclosureGroup(isExpanded: Binding(
                    get: { softwareIsOpen },
                    set: { softwareExpanded = $0 }
                )) {
                    EmptyView()
                } label: {
                    Text(softwareSummary)
                }
                if softwareIsOpen { groupSections(group) }
            }
        case .identityLinks:
            if row != nil {
                Section("Identity & links") {
                    DisclosureGroup(isExpanded: Binding(
                        get: { identityIsOpen },
                        set: { identityExpanded = $0 }
                    )) {
                        EmptyView()
                    } label: {
                        Text(identitySummary)
                    }
                    if identityIsOpen { groupSections(group) }
                }
            }
        case .controlPlane:
            if model.runsControlPlane(host) || moveRecord != nil {
                Section(ControlMoveWords.section) { groupSections(group) }
            }
        }
    }

    private var softwareSummary: String {
        var parts = [String(localized: "Agents")]
        if let version = row?.version, !version.isEmpty {
            parts[0] = String(localized: "Agents \(AgentsVersionWords.short(version))")
        }
        if !offline {
            parts.append(contentsOf: model.runtimes(on: host).filter(\.isInstalled).map(\.runtime.name))
            // Worktrees is in this group too, so its folded label names it (#9171).
            return String(localized: "\(parts.formatted()) · Worktrees")
        }
        return parts.formatted()
    }

    private var identitySummary: String {
        let labels = row?.labels ?? []
        let labelSummary = labels.isEmpty ? String(localized: "No labels") : labels.prefix(3).formatted()
        if let workspace = row?.workspace {
            return "\(labelSummary) · \(workspace.workspaceName)"
        }
        return labelSummary
    }

    private func groupSections(_ group: MachinePageLayout.Group) -> some View {
        ForEach(group.sections, id: \.self) { pageSection($0) }
    }

    @ViewBuilder
    private func pageSection(_ section: MachinePageLayout.SectionID) -> some View {
        switch section {
        case .setup:
            setupSection
        case .sessions:
            MachineSessionsSection(host: host)
        case .summary:
            // CPU, memory, disk and working are the tiles on top (#8771): here, what waits.
            if showsUsage { waitsSection }
        case .disks:
            if showsUsage { disksSection.id(Self.disksID) }
        case .processes:
            if showsProcesses {
                MachineProcessesSection(client: model.client(for: host), hostName: name, showsTotals: false, folds: true)
                    .id(Self.processesID)
            }
        case .agents:
            MachineAgentsSections(host: host, read: model.machineAgentsReader, changes: model.agentsChanges,
                                  name: name, readUpdate: model.selfUpdateReader(host))
                .id(Self.agentsID)
        case .runtimes:
            // On top, with "Same in every window" (#8771).
            EmptyView()
        case .worktrees:
            if !offline {
                // In a project's window, only this project's folders (#8756).
                if let project = windowProject {
                    ProjectWorktreesSections(host: host, group: project.group, project: project.name)
                } else {
                    MachineWorktreesSections(host: host)
                }
            }
        case .resources:
            if !offline { MachineResourcesSection(host: host) }
        case .labels:
            if let row {
                LabeledContent("OS", value: MachineListChoice.osTitle(row.os ?? "unknown"))
                LabeledContent("Architecture", value: row.arch ?? String(localized: "Unknown"))
                if let provider = row.provider.map(MachineListChoice.providerTitle) ?? row.workspace?.providerName {
                    LabeledContent("Provider", value: provider)
                }
                MachineLabelsSection(row: row) { labels in Task { await model.setMachineLabels(host, labels) } }
            }
        case .providerLink:
            if let row { MachineLinkSections(row: row) }
        case .yourSetup:
            if showsOwnRoot {
                OwnServerRootSection(name: name) { rootSheet = .command(failed: false) }
            }
            if let row, model.showsMachineScripts(host), activeSetup == nil {
                Section("Your set-up") { MachineScriptsSection(host: host, row: row) }
            }
        case .controlFigures:
            if model.runsControlPlane(host) { ControlPlaneSection(host: host) }
        case .controlMove:
            if let moveRecord { ControlMoveSection(host: host, record: moveRecord) }
        }
    }

    @ViewBuilder
    private var setupSection: some View {
        if let row, let setup = activeSetup {
            MachineSetupSection(row: row, setup: setup,
                                onRetry: { Task { await retry(setup) } },
                                onRetryStep: model.canRetryMachineSetupStep ? { step in
                                    await model.retrySetup(host, step: step)
                                } : nil,
                                readAt: model.machineSetupReadAt,
                                onDelete: { Task { await model.deleteMachine(host) } },
                                onRootCommand: { rootSheet = .command(failed: true) },
                                onRootLog: { rootSheet = .log },
                                userSetup: model.showsMachineScripts(host) ? {
                                    AnyView(MachineScriptsSection(host: host, row: row))
                                } : nil,
                                onOpenScript: model.showsMachineScriptsSettings && host != .mac ? { name in
                                    Task { scriptProblem = await model.openSetupScript(name) }
                                } : nil,
                                foldsReady: false) {
                MachineSignInCards(host: host)
            }
            // From a warm pool, or a claim that found it empty (#5366, board 4).
            if let note = model.machinePoolNotes[row.name] {
                Section { Text(note).appText(.supporting).foregroundStyle(.secondary) }
            }
        }
    }

    private func refreshRuntimes() async {
        if host == .mac {
            await model.refreshRuntimes()
        } else {
            await model.refreshServerRuntimes(host)
            // The machine's sidebar line can lead straight to the runtime's sign-in.
            if case .signIn = model.need(of: host),
               let first = model.runtimes(on: host).first(where: { model.offersServerSignIn($0, on: host) }) {
                openWindow(id: ServerSignInScene.id, value: ServerSignInKey(host: host, runtime: first.runtime))
            }
        }
    }

    /// Try Again: your set-up runs on the machine itself (#7155), so it runs its copy again there;
    /// any other step, and a Your set-up that never got a script (no hash), is the control
    /// plane's to run again: it asks the sender again for that one (#7545).
    private func retry(_ setup: DaemonAPI.MachineSetup) async {
        if let failed = MachineSetupWords.failedStep(setup), failed.id == "user", !(failed.hash ?? "").isEmpty {
            await model.runSetupAgain(host)
        } else {
            await model.retrySetup(host)
        }
    }

    /// The disk the summary names and the Disks section shows open (#3743).
    private var headline: DiskAlarm? {
        guard let usage else { return nil }
        let folders = model.work.worktreesForCleanup(on: host).map { $0.folder.path(percentEncoded: false) }
        return DiskSpace.headline(usage.disks, folders: folders)
    }

    /// The sessions here that wait for a place to start (#4377), for the summary's second line (#4582).
    private var queuedStarts: Int {
        model.work.agents.filter { $0.host == host && $0.state == .queued }.count
    }

    /// The starts that wait for a place here, and the leases that wait for the machine (#4748),
    /// with the capacity warning above them (#3743).
    @ViewBuilder
    private var waitsSection: some View {
        let warning = usage.flatMap { CapacityWords.warning($0.machine, name: name) }
        let waits = [CapacityWords.queued(queuedStarts),
                     CapacityWords.leasesInLine(CapacityWords.leasesInLine(model.leases(on: host)?.resources ?? []))]
            .compactMap { $0 }
        if warning != nil || !waits.isEmpty {
            Section {
                if let warning, let usage {
                    Text(warning)
                        .foregroundStyle(Self.tint(usage.machine.capacity).style(or: .primary))
                        .monospacedDigit()
                }
                if !waits.isEmpty {
                    Text(waits.joined(separator: " · ")).foregroundStyle(.secondary)
                }
            }
        }
    }

    /// The disk that is low, or the folders' own when all are OK, with the others closed under
    /// Other disks (#3743).
    @ViewBuilder
    private var disksSection: some View {
        if let usage {
            Section {
                if usage.disks.isEmpty {
                    Text("No disk looked at yet. \(name) looks every minute.").foregroundStyle(.secondary)
                }
                let shown = usage.disks.filter { $0.level != .ok || $0.id == headline?.id }
                ForEach(shown) { disk in diskRow(disk) }
                let others = usage.disks.filter { disk in !shown.contains { $0.id == disk.id } }
                if !others.isEmpty {
                    DisclosureGroup("Other disks (\(others.count))") {
                        ForEach(others) { disk in diskRow(disk) }
                    }
                }
            } header: {
                Text("Disks")
                    .help("Each disk its agents write to. Low and almost full are the lines set in Folder Settings ▸ Disk Space.")
            }
        }
    }

    private func diskRow(_ disk: DiskAlarm) -> some View {
        LabeledContent {
            HStack(spacing: 8) {
                Text(DiskSpace.freeWords(disk.reading)).monospacedDigit().fixedSize()
                Text(DiskSpace.levelWords(disk.level))
                    .foregroundStyle(Self.tint(disk.level).style(or: .secondary))
            }
        } label: {
            Text(disk.reading.volume)
        }
        .help(disk.level == .ok ? disk.reading.mount : "\(disk.reading.mount): \(disk.line)")
    }

    static func tint(_ level: DaemonAPI.CapacityLevel?) -> StateTint {
        switch level {
        case .ok, nil: .none
        case .near: .warning
        case .full: .failure
        }
    }

    static func tint(_ level: DiskLevel) -> StateTint {
        switch level {
        case .ok: .none
        case .low: .warning
        case .critical: .failure
        }
    }

    /// To the resource a chat's capsule named, or the Resources section, once (#3629). Only
    /// This Mac's page is asked; the leases may arrive after the page does.
    private func scroll(_ proxy: ScrollViewProxy) {
        guard host == .mac, let asked = model.resourcesAsked, model.leases != nil else { return }
        softwareExpanded = true
        Task { @MainActor in
            // Give the disclosure group time to lay out the rows before scrolling.
            await Task.yield()
            guard model.resourcesAsked == asked else { return }
            withAnimation(ResponseMotion.response) {
                if let name = asked.name, model.leases?.resources.contains(where: { $0.name == name }) == true {
                    proxy.scrollTo(name, anchor: .top)
                } else {
                    proxy.scrollTo(MachineResourcesSection.top, anchor: .top)
                }
            }
            model.resourcesAsked = nil
        }
    }

    private func read() async {
        do {
            usage = try await model.client(for: host).call(DaemonAPI.Method.machineUsage, DaemonAPI.Empty(),
                                                             returning: DaemonAPI.MachineUsageState.self)
            failure = nil
            readAt = Date()
        } catch let error as JSONRPCError {
            failure = error.message
        } catch {
            failure = "\(name) cannot be asked now: \(error.localizedDescription)"
        }
    }
}

/// What Settings ▸ Machines' menu had for one machine and its row's menu leaves out (#3975):
/// a provider's options and Unlink (rare, so not in the row's menu; the wireframe's section 4).
private struct MachineLinkSections: View {
    @Environment(AppModel.self) private var model
    let row: DaemonAPI.ControlMachine
    @State private var unlinking = false

    var body: some View {
        if let workspace = row.workspace {
            Section {
                Toggle("Start when used", isOn: Binding(
                    get: { workspace.startWhenUsed },
                    set: { on in Task { await model.setMachineOptions(row.id, startWhenUsed: on) } }))
                    .toggleStyle(.switch)
                    .accessibilityLabel("Start when used")
                Toggle("Start for scheduled workflows", isOn: Binding(
                    get: { workspace.startForSchedules ?? true },
                    set: { on in Task { await model.setMachineOptions(row.id, startForSchedules: on) } }))
                    .toggleStyle(.switch)
                    .accessibilityLabel("Start for scheduled workflows")
                Picker("Stop when idle", selection: Binding(
                    get: { workspace.stopWhenIdleMinutes ?? 0 },
                    set: { minutes in Task { await model.setMachineOptions(row.id, stopWhenIdleMinutes: minutes) } })) {
                    ForEach(MachineProviderWords.idleChoices, id: \.minutes) { Text($0.label).tag($0.minutes) }
                }
                Button("Unlink from \(workspace.workspaceName)…") { unlinking = true }
            } header: {
                Text("\(workspace.providerName): \(workspace.workspaceName)")
            } footer: {
                if let problem = workspace.problem { PaneBanner(tone: .failure, problem) }
                if let words = footer(workspace) { Text(words) }
            }
            .heldAlert("Unlink \(row.name) from \(workspace.workspaceName)?", isPresented: $unlinking) {
                Button("Unlink") { Task { await model.unlinkMachine(row.id) } }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("\(workspace.providerName) can no longer start or stop it.")
            }
        }
    }

    /// When it starts again or stays up (#1004 FR-007), and the scheduled workflows it does
    /// not run while stopped (L8), as its row in Settings ▸ Machines said.
    private func footer(_ workspace: DaemonAPI.MachineWorkspace) -> String? {
        var lines: [String] = []
        if row.state != "online", let wake = OfflineWords.wakeLine(workspace) { lines.append(wake) }
        if row.state == "online", let up = OfflineWords.staysUpLine(workspace) { lines.append(up) }
        if let awake = OfflineWords.keptAwakeLine(workspace) { lines.append(awake) }
        let started = (workspace.startForSchedules ?? true) && workspace.tellsSchedule == true
        let scheduled = workspace.stopWhenIdleMinutes == nil || started ? 0 : model.work.folders.filter { $0.host == row.id }
            .flatMap { model.work.workflows(in: $0.folder.folder) }
            .filter { !$0.isArchived && $0.isEnabled && !$0.workflow.schedules.isEmpty }
            .count
        if scheduled > 0 {
            lines.append("\(scheduled == 1 ? "1 scheduled workflow here does not" : "\(scheduled) scheduled workflows here do not") run while it is stopped.")
        }
        return lines.isEmpty ? nil : lines.joined(separator: "\n")
    }
}

/// A machine's row under Machines in the sidebar (#3626): its name and its dot, and under it,
/// in grey, the most urgent thing it needs (#3764). The dot and the line say only the machine's
/// own state: its sessions do not roll up into it (#3973). Its menu and swipes start, stop,
/// delete or remove it, as the web page's rows do (#3974).
struct MachineRow: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let open: () -> Void

    /// "Control plane near capacity", when it runs the control plane too (#6591).
    private var controlLine: String? {
        model.runsControlPlane(host) ? ControlPlaneMachine.agentsRowLine(model.controlPlaneLook(host)) : nil
    }
    @State private var deleting = false
    /// What Delete loses: the worktrees on it with work not pushed (#3979), asked as it opens.
    @State private var deleteWork: DaemonAPI.StartedMachinePreview?
    @State private var askingWork = false
    @State private var removing = false
    /// Stop, asked first while agents work there, with who they are.
    @State private var stoppingNames: [String] = []
    /// A sheet from its menu (#3979), as Settings ▸ Machines opened them.
    @State private var sheet: MachineSheet?
    /// The control plane's model, for the sheets that need it, made as one opens.
    @State private var control: ControlSettingsModel?
    /// The machines pinned to the sidebar's group (#5286).
    @AppStorage(MachinePins.key, store: WindowDefaults.store) private var machinePins = ""

    var body: some View {
        let name = model.hosts.label(host)
        let row = model.hosts.controlRows[host]
        let need = model.need(of: host)
        let state = need.map { MachineNeedWords.line($0, name: name, row: row) }
        let actions = MachineRowActions.of(row, isThisMac: host == .mac)
        let status = model.machineShownStatus(host)
        let dot = status.dot(online: MachineDot.of(row, online: true, starting: model.hostsBeingStarted.contains(host)))
        // A second line only when it needs you, is being made, or failed (#8771, #8584). It runs
        // the control plane too, and that is near or at capacity (#6591): that needs you too.
        let line = MachinePageWords.rowHasSecondLine(need: need, status: status.kind)
            ? (status.kind == .online ? state : status.text) : (status.kind == .online ? controlLine : nil)
        // Offline is one line: `cloud-off` and "<name> offline", in tertiary (#8583).
        let offline = need == .offline
        let needsYou = line != nil && status.kind == .online && MachineNeedCard.of(need) != nil
        PaperRow(name, place: MachinePageWords.rowPlace(os: row?.os, platform: row?.platform),
                 detail: line, availability: offline ? .offline(machine: name) : .available,
                 state: needsYou ? WaitingForYouLabel.words : nil, startsWithState: needsYou,
                 trailingWords: offline ? nil : MachinePageWords.rowTrailing(model.work.sessionCounts(on: host))) {
            // A laptop, a cloud or a rack, in its state's colour (#4113): the row has no dot.
            MachineIconView(symbol: MachineIcon.symbol(isThisMac: host == .mac, row: row),
                            icon: MachineIcon.of(dot, diskLow: model.diskWarns(host), capacity: model.capacityLevel(host)))
        } trailing: {
            PaperRowTime(text: MachinePageWords.rowTrailing(model.work.sessionCounts(on: host)))
        } footer: {
            EmptyView()
        }
        .help(state.map { "\(name): \($0)" } ?? (model.diskWarns(host)
            ? "\(name): a disk is low. Its CPU, memory, disks, worktrees, runtimes and resources"
            : "\(name): its CPU, memory, disks, worktrees, runtimes and resources"))
        .swipeActions(edge: .leading) {
            if actions.start {
                SwipeAction("Start", systemImage: "play") { await model.startHost(host) }.tint(Paper.accent)
            } else if actions.stop {
                SwipeAction("Stop", systemImage: "stop") { await stop() }.tint(Paper.accent)
            }
        }
        // A full swipe never deletes: Delete and Remove ask first.
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if actions.delete {
                Button("Delete", icon: "trash", role: .destructive) { askDelete() }
            } else if actions.remove {
                Button("Remove", icon: "minus.circle") { removing = true }.tint(.gray)
            }
        }
        .contextMenu {
            Button("Open", action: open)
            // Pinned: after This Mac in the group, also past seven machines (#5286).
            if host != .mac {
                Button(MachinePins.menuTitle(pinned: MachinePins.pinned(machinePins).contains(host))) {
                    if let next = MachinePins.toggled(host, in: machinePins) {
                        machinePins = next
                    } else {
                        model.show(problem: MachinePins.fullWords)
                    }
                }
            }
            // This Mac's one item, as its row in Settings ▸ Machines had it (#656, #3975).
            if let row, host == .mac {
                Divider()
                Button("Choose Folders…") { show(.folders) }.disabled(!row.answers)
            }
            if let row, host != .mac {
                // The items of Settings ▸ Machines' menu, moved here (#3979).
                Divider()
                if actions.start {
                    Button("Start") { Task { await model.startHost(host) } }
                } else if actions.stop {
                    Button("Stop") { Task { await stop() } }
                }
                Button("Check Again") { Task { await model.checkAgain(host) } }
                if row.offersUpdate {
                    Button("Update…") { show(.update) }
                }
                Divider()
                Button("Choose Folders…") { show(.folders) }.disabled(!row.answers)
                if model.host(host, has: Capability.backups1) {
                    Button("Backups…") { show(.backups) }.disabled(!row.answers)
                }
                if model.host(host, has: Capability.processes1) {
                    Button("Processes…") { show(.processes) }.disabled(!row.answers)
                }
                if row.workspace == nil {
                    Button("Link to Provider…") { show(.link) }
                }
            }
            if actions.delete || actions.remove {
                Divider()
                if actions.delete {
                    Button("Delete \(name)…", role: .destructive) { askDelete() }
                } else {
                    Button("Remove \(name)…") { removing = true }
                }
            }
        }
        .heldAlert("Delete \(name)?", isPresented: $deleting) {
            Button("Delete", role: .destructive) { Task { await model.deleteMachine(host) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            if let row {
                Text(MachineRowActions.deleteMessage(row, sessions: model.work.agents.filter { $0.host == host }.count,
                                                     preview: deleteWork, asking: askingWork))
            }
        }
        .sheet(item: $sheet, onDismiss: { control?.stop(); control = nil }) { shown in
            sheetView(shown).paperSheet()
        }
        .heldAlert("Remove \(name)?", isPresented: $removing) {
            Button("Remove", role: .destructive) { Task { await model.removeMachine(host) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("It stops connecting, and every window and device stops seeing it. Its agents are left running where they are.")
        }
        .heldAlert("Stop \(name)?", isPresented: Binding(get: { !stoppingNames.isEmpty },
                                                         set: { if !$0 { stoppingNames = [] } })) {
            Button("Stop") { Task { _ = await model.stopHost(host, confirmed: true) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("\(MachineRow.list(stoppingNames)) \(stoppingNames.count == 1 ? "is" : "are") working there. Stopping the machine stops them.")
        }
    }

    /// "Claude (fix-login) and Codex (docs)".
    static func list(_ names: [String]) -> String {
        guard names.count > 1 else { return names.first ?? "" }
        return names.dropLast().joined(separator: ", ") + " and " + names.last!
    }

    /// Stop asks only when sessions run there: the control plane says who.
    private func stop() async {
        if let names = await model.stopHost(host) { stoppingNames = names }
    }

    /// Delete asks at once, and the machine is asked meanwhile which worktrees have work not pushed.
    private func askDelete() {
        deleteWork = nil
        askingWork = true
        deleting = true
        Task {
            deleteWork = await model.deletePreview(host)
            askingWork = false
        }
    }

    private func show(_ shown: MachineSheet) {
        if shown.needsControl {
            control = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
            guard control != nil else { return }
        }
        sheet = shown
    }

    @ViewBuilder
    private func sheetView(_ shown: MachineSheet) -> some View {
        if let row = model.hosts.controlRows[host] {
            switch shown {
            case .backups: HostBackupsSheet(host: row)
            case .processes: MachineProcessesSheet(host: row)
            case .folders:
                if let control {
                    HostFoldersPicker(host: host, hostName: model.hosts.label(host), paths: control.suggestedPaths) { sheet = nil }
                        .frame(width: Paper.SheetWidth.wide)
                        .task { await control.start() }
                }
            case .update:
                if let control {
                    ControlAddServerSheet(control: control, updating: row).task { await control.start() }
                }
            case .link:
                if let control {
                    LinkWorkspaceSheet(control: control, host: row).task { await control.start() }
                }
            }
        }
    }
}

/// A sheet a machine's row opens from its menu (#3979).
enum MachineSheet: String, Identifiable {
    case update, folders, backups, processes, link
    var id: String { rawValue }
    /// Opened with the control plane's model, as Settings ▸ Machines had them.
    var needsControl: Bool { self == .update || self == .folders || self == .link }
}

extension AppModel {
    func machineShownStatus(_ host: MachineRef) -> MachineSetupWords.Status {
        let setup = host == .mac ? controlRecord(host)?.setup : hosts.controlRows[host]?.setup
        let needsList = controlLink != nil && host != .mac && host != directHost
            && (machineSetupReadAt ?? .distantPast) < (controlPlaneReadAt ?? .distantPast)
        return MachineSetupWords.status(setup, online: !needsList && !hostUnreachable(host))
    }

    /// The machine's sessions, counted once for its sidebar line and its page (#5489, #5488).
    func machineSessions(_ host: MachineRef) -> MachineSessions {
        MachineSessions(work.agents.filter { $0.host == host })
    }

    /// Whether the Machines group shows the machine before the rest (#5286): it needs something,
    /// it is starting, or sessions work or wait for the person there. It reads the machine's
    /// counts, not every agent held, so one agent changing does not redraw the group (P20261117-1).
    func machineIsActive(_ host: MachineRef) -> Bool {
        if need(of: host) != nil || hostsBeingStarted.contains(host) { return true }
        return work.sessionCounts(on: host).busy
    }

    /// A machine's most urgent need, as its row says it (#3764). Sign-in is what its runtimes
    /// last said: This Mac's are always read, a server's when its page was opened.
    func need(of host: MachineRef) -> MachineNeed? {
        MachineNeed.most(row: hosts.controlRows[host], offline: hostUnreachable(host),
                         runtimes: runtimes(on: host), disks: diskAlarms(host), capacity: capacityLevel(host),
                         capacityReasons: capacityLevel(host) == nil ? [] : work.capacity[host]?.allReasons ?? [])
    }

    /// The machine's capacity level, as it last pushed it (#4748); nil while it is unreachable,
    /// where what it last said is old.
    func capacityLevel(_ host: MachineRef) -> DaemonAPI.CapacityLevel? {
        hostUnreachable(host) ? nil : work.capacity[host]?.level
    }

    /// Whether a disk on the machine is low or almost full, as its page says (#3626, #3628).
    func diskWarns(_ host: MachineRef) -> Bool {
        diskAlarms(host).contains { $0.level != .ok }
    }

    private func diskAlarms(_ host: MachineRef) -> [DiskAlarm] {
        host == .mac ? work.disk.alarms : serverDisks[host]?.alarms ?? []
    }
}

/// A machine New Machine made that has not joined yet (#4610), as the web page's MakingRow:
/// an amber, pulsing cloud and *Making…* while the control plane waits for it; red with the
/// reason, and Delete, once the control plane gave up. Nil while providers/create has not
/// answered yet: a row at once, named once the provider names it. A machine of the person's that
/// never joined, such as a codespace made on github.com (#4978), is grey and *Not joined*: a
/// click joins it, and the line says each step and why it failed. A make that failed is red with
/// why, and Delete drops its row; a DigitalOcean machine that did not join has Retry (#7785: these
/// were on Settings ▸ Machine Providers' rows).
struct MakingMachineRow: View {
    @Environment(AppModel.self) private var model
    let making: MachineMaking?
    @State private var deleting = false

    var body: some View {
        let joined = making.flatMap { model.machineJoins[$0.id] }
        let name = making?.name ?? "New machine"
        let line = making?.line(joined) ?? "Making…"
        let failed = making?.failed(joined) ?? false
        let canDelete = making?.canDelete(joined) ?? false
        let hint = joined?.isJoining == true ? nil : making?.joinHint
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            MachineIconView(symbol: "cloud", icon: making?.icon(joined) ?? .busy)
                .frame(width: 16)
            VStack(alignment: .leading, spacing: 2) {
                Text(name).foregroundStyle(making?.joinable == true && joined == nil ? AnyShapeStyle(.secondary) : AnyShapeStyle(.primary))
                    .lineLimit(1)
                Text(line)
                    .appText(.fine)
                    .foregroundStyle(failed ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(.secondary))
                    .lineLimit(3)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 4)
        }
        .contentShape(Rectangle())
        // A click on one that never joined joins it (#4978).
        .onTapGesture { join(trust: nil) }
        .help(hint.map { "\(name): \(line). Click: \($0)." } ?? "\(name): \(line)")
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(name), \(line)")
        .accessibilityHint(hint ?? "")
        .accessibilityAction { join(trust: nil) }
        // A swipe to the right joins it, as a click does.
        .swipeActions(edge: .leading) {
            if hint != nil {
                Button(failed ? "Join Again" : "Join", icon: "arrow.right.circle") { join(trust: nil) }.tint(Paper.accent)
            }
        }
        // A full swipe never deletes: Delete asks first.
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if canDelete {
                Button("Delete", icon: "trash", role: .destructive) { deleting = true }
            }
        }
        .contextMenu {
            if hint != nil {
                Button(failed ? "Join \(name) Again" : "Join \(name)") { join(trust: nil) }
            }
            if let setup = making?.retrySetup {
                Button("Retry") { retry(setup) }
            }
            if canDelete {
                if hint != nil || making?.retrySetup != nil { Divider() }
                Button("Delete \(name)…", role: .destructive) { deleting = true }
            }
        }
        .heldAlert("Trust \(name)’s host key?",
                   isPresented: Binding(get: { joined?.fingerprint != nil },
                                        set: { if !$0, let making, joined?.fingerprint != nil { model.cancelJoin(making) } })) {
            Button("Trust and Join") { join(trust: joined?.fingerprint) }
            Button("Cancel", role: .cancel) { if let making { model.cancelJoin(making) } }
        } message: {
            Text("The control plane has not seen this key before: \(joined?.fingerprint ?? ""). Join only if it is \(name)’s.")
        }
        .heldAlert("Delete \(name)?", isPresented: $deleting) {
            Button("Delete", role: .destructive) {
                if let making { Task { await model.deleteWorkspace(making.provider, workspace: making.workspace) } }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(making?.deleteMessage ?? "")
        }
    }

    private func join(trust: String?) {
        guard let making, making.canJoin else { return }
        Task { await model.joinMachine(making, trust: trust) }
    }

    /// Retry on a DigitalOcean machine that did not join, as its provider's row had it (#6577).
    private func retry(_ setup: String) {
        guard let control = ControlConfig.endpoint.flatMap({ ControlSettingsModel(endpoint: $0) }) else { return }
        Task {
            _ = await control.retryPendingJoin(setup)
            if let problem = control.problem { model.problem = problem }
            await model.loadMachineProviders()
        }
    }
}
