import AgentsKitCore
import SwiftUI

/// Status and controls for one machine, in the order shared by all clients. No sessions, worktrees,
/// resources or version history (#10054): the sidebar, the chat, the project's worktrees and
/// Settings ▸ Resources have those.
struct MachinePage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openSettings) private var openSettings
    @Environment(\.openWindow) private var openWindow
    let host: MachineRef

    @State private var softwareExpanded: Bool?
    @State private var identityExpanded: Bool?
    /// The `machine/usage` read every 3 s (#9463): only the child views that show it read it,
    /// so a read redraws the tiles, not the page.
    @State private var reader = MachineUsageRead()
    /// Root set-up by hand, and root.log (#7159).
    @State private var rootSheet: RootSheet?
    /// Why root.sh or setup.sh did not open from its step (#7929).
    @State private var scriptProblem: String?
    /// A runtime of This Mac whose sign-in sheet the need card opened.
    @State private var signingIn: String?

    private var name: String { model.hosts.label(host) }
    private var offline: Bool { model.hostUnreachable(host) }
    private var answersUsage: Bool { model.host(host, has: Capability.machineUsage1) }

    private var row: DaemonAPI.ControlMachine? { model.hosts.controlRows[host] }
    private var needsProject: Bool {
        let record = row ?? model.controlRecord(host)
        let runsAgents = record?.needsProject ?? (host == .mac || model.isOnThisMac(host))
        // A per-host set, not every folder: a session line in any folder does not redraw the page (#9463).
        let projectHosts = model.work.projectHosts
        return runsAgents && !projectHosts.contains(host) && !(record.map { projectHosts.contains($0.id) } ?? false)
    }

    private var activeSetup: DaemonAPI.MachineSetup? {
        // A warm pool's machine shows no steps: they are the claim's (#7110, #10625).
        guard row?.warmPool == nil, let setup = row?.setup,
              MachineSetupWords.isSettingUp(setup) || MachineSetupWords.failedStep(setup) != nil else { return nil }
        return setup
    }
    private var showsUsage: Bool { !offline && answersUsage }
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
    private var softwareIsOpen: Bool { softwareExpanded ?? softwareNeedsAttention }

    private var identityIsOpen: Bool {
        identityExpanded ?? (row?.workspace?.problem != nil || showsOwnRoot)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            head
            if ControlPlaneMachine.controlOnly(row) {
                statusNotice("\(ControlPlaneMachine.rowLine): it has no sessions, start or stop.")
            }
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
        .task(id: offline ? nil : host) {
            guard !offline else { return }
            await refreshRuntimes()
        }
        .task(id: offline ? nil : host) {
            guard !offline else { return }
            await Self.readLeases(model, on: host)
        }
        .task(id: host) {
            reader.reset()
            guard answersUsage else { return }
            while !Task.isCancelled {
                if !offline { await reader.read(model, on: host, name: name) }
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
                    MachineReadAge(reader: reader)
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

    /// The page's top (#8771): the need card, the offline banner, the four tiles, the
    /// project's folders here and Runtimes.
    @ViewBuilder
    private func figures(_ proxy: ScrollViewProxy) -> some View {
        MachineNeedSection(host: host, reader: reader, proxy: proxy,
                           softwareExpanded: $softwareExpanded, signingIn: $signingIn)
        if offline {
            // Offline is not a card: a banner, and the tiles keep the last values with their age.
            Section { MachineOfflineBanner(name: name, reader: reader) }
        }
        if answersUsage, reader.hasUsage || !offline {
            MachineUsageTiles(host: host, reader: reader, offline: offline)
                .id(Self.usageID)
        }
        MachineProjectFolders(host: host)
        if !offline { MachineRuntimesSection(host: host) }
    }

    static let disksID = "machine.disks"
    static let usageID = "machine.usage"
    static let agentsID = "machine.agents"

    private func statusNotice(_ message: String) -> some View { Self.notice(message) }

    /// A grey line under the head, or above the tiles.
    static func notice(_ message: String) -> some View {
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
            if showsUsage && reader.hasUsage {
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
            if moveRecord != nil {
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
        case .summary:
            // CPU, memory, disk and working are the tiles on top (#8771): here, what waits.
            if showsUsage { MachineWaitsSection(host: host, name: name, reader: reader) }
        case .disks:
            if showsUsage { MachineDisksSection(name: name, reader: reader).id(Self.disksID) }
        case .agents:
            MachineAgentsSections(host: host, read: model.machineAgentsReader, changes: model.agentsChanges,
                                  name: name, readUpdate: model.selfUpdateReader(host))
                .id(Self.agentsID)
        case .runtimes:
            // On top, with "Same in every window" (#8771).
            EmptyView()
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
        case .controlMove:
            if let moveRecord { ControlMoveSection(host: host, record: moveRecord) }
        }
    }

    @ViewBuilder
    private var setupSection: some View {
        if let row, let setup = activeSetup {
            MachineSetupSection(row: row, setup: setup,
                                onRetry: { Task { await Self.retry(setup, host: host, model: model) } },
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
    static func retry(_ setup: DaemonAPI.MachineSetup, host: MachineRef, model: AppModel) async {
        if let failed = MachineSetupWords.failedStep(setup), failed.id == "user", !(failed.hash ?? "").isEmpty {
            await model.runSetupAgain(host)
        } else {
            await model.retrySetup(host)
        }
    }

    /// The machine's leases, for the Waits line's leases in line (#4748), read while its page is
    /// open. This Mac's arrive as they change; another machine's are read every few seconds.
    static func readLeases(_ model: AppModel, on host: MachineRef) async {
        await model.refreshLeases(on: host)
        guard host != .mac else { return }
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(5))
            await model.refreshLeases(on: host)
        }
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

extension AppModel {
    func machineShownStatus(_ host: MachineRef) -> MachineSetupWords.Status {
        let row = host == .mac ? controlRecord(host) : hosts.controlRows[host]
        let needsList = controlLink != nil && host != .mac && host != directHost
            && (machineSetupReadAt ?? .distantPast) < (controlPlaneReadAt ?? .distantPast)
        return MachineSetupWords.status(row?.setup, online: !needsList && !hostUnreachable(host), warmPool: row?.warmPool)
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
    func need(of host: MachineRef) -> MachineNeed? { need(of: host, disks: nil) }

    /// The need with `disks` as the machine's page last read them (#9463), so its card says what
    /// the Disk tile says; nil `disks` are what the machine last pushed.
    func need(of host: MachineRef, disks: [DiskAlarm]?) -> MachineNeed? {
        MachineNeed.most(row: hosts.controlRows[host], offline: hostUnreachable(host),
                         runtimes: runtimes(on: host), disks: disks ?? diskAlarms(host), capacity: capacityLevel(host),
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
