import AgentsKitCore
import SwiftUI

/// A machine's status, sessions and controls, in the order shared by all clients.
struct RemoteMachinePage: View {
    @Environment(RemoteModel.self) private var model
    let host: MachineRef

    @State private var softwareExpanded: Bool?
    @State private var identityExpanded = false
    @State private var usage: DaemonAPI.MachineUsageState?
    @State private var failure: String?
    @State private var refreshingRuntimes = false
    /// When the last `machine/usage` read worked (#5146): a read that fails then says how old the page is.
    @State private var readAt: Date?

    private var name: String { model.machineName(host) }
    private var offline: Bool { model.machineOffline(host) }
    private var answersUsage: Bool { model.host(host, has: Capability.machineUsage1) }

    private var row: DaemonAPI.ControlMachine? { model.machineRow(host) }

    private var activeSetup: DaemonAPI.MachineSetup? {
        guard let setup = row?.setup, MachineSetupWords.isSettingUp(setup) else { return nil }
        return setup
    }

    private var showsUsage: Bool { !offline && answersUsage }
    private var setupNeedsSignIn: Bool {
        activeSetup?.steps.contains { $0.id == "signIn" && $0.state == .needsYou } == true
    }
    private var installedRuntimes: [RuntimeStatus] { model.runtimes(on: host).filter(\.isInstalled) }
    private var resourcesRequested: Bool { host == .mac && model.resourcesAsked }
    private var softwareNeedsAttention: Bool {
        !offline && (setupNeedsSignIn || installedRuntimes.contains {
            offersSignIn($0) || offersUpdate($0) || $0.availability.isInstalling
        })
    }

    var body: some View {
        ScrollViewReader { proxy in
            List {
                statusHeader
                ForEach(MachinePageLayout.groups) { group in
                    pageGroup(group)
                }
            }
            .task(id: resourcesRequested && model.work.leases != nil) {
                guard resourcesRequested, model.work.leases != nil else { return }
                // Let the Software disclosure expand before asking the list to scroll to its child.
                await Task.yield()
                guard !Task.isCancelled else { return }
                softwareExpanded = true
                withAnimation(ResponseMotion.response) { proxy.scrollTo(ResourcesSections.top, anchor: .top) }
                model.resourcesAsked = false
            }
        }
        .appText(.supporting)
        .navigationTitle(name)
        .shows(host == .mac ? [.leases] : [])
        .task(id: host) {
            await model.refreshMachineRuntimes(host)
            // A tap on a row that says a runtime needs sign-in comes here: Sign In… opens (#4035).
            if case .signIn = model.need(of: host), let first = model.runtimes(on: host).first(where: offersSignIn) {
                model.signingIn = RuntimeSignInTarget(host: host, runtime: first.runtime)
            }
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

    private var statusHeader: some View {
        Section {
            let status = MachineSetupWords.status(row?.setup, online: !offline)
            Text(status.text)
                .foregroundStyle(status.isFailure
                                 ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(Paper.secondary))
            if row?.needsProject == true, !model.work.folders.contains(where: { $0.host == host && $0.project?.isEmpty == false }) {
                Text("Project setup pending. Add an existing folder to a project or pull a project on this machine.")
                    .foregroundStyle(Paper.secondary)
            }
            if offline {
                Text("\(name) is offline, so it cannot say how it is doing now.").foregroundStyle(Paper.secondary)
            } else if activeSetup == nil && !answersUsage {
                Text("Update Dragon Rider on \(name) to see its CPU, memory and disks here.").foregroundStyle(Paper.secondary)
            } else if row?.state == "needsUpdate" {
                Text("Update Dragon Rider on \(name).").foregroundStyle(Paper.secondary)
            }
        }
    }

    @ViewBuilder
    private func pageGroup(_ group: MachinePageLayout.Group) -> some View {
        switch group.id {
        case .now:
            Section("Now") { groupSections(group) }
        case .capacity:
            if showsUsage, usage != nil {
                Section("Capacity") { groupSections(group) }
            }
        case .software:
            Section("Software") {
                DisclosureGroup(isExpanded: Binding(
                    get: { resourcesRequested || (softwareExpanded ?? softwareNeedsAttention) },
                    set: { softwareExpanded = $0 }
                )) {
                    groupSections(group)
                } label: {
                    Text(softwareSummary)
                }
            }
        case .identityLinks:
            if let row {
                Section("Identity & links") {
                    DisclosureGroup(isExpanded: $identityExpanded) {
                        groupSections(group)
                    } label: {
                        let labels = row.labels ?? []
                        Text(labels.isEmpty ? String(localized: "No labels") : labels.prefix(3).formatted())
                    }
                }
            }
        case .controlPlane:
            EmptyView()
        }
    }

    private var softwareSummary: String {
        let version = row?.version ?? ""
        let agents = version.isEmpty ? String(localized: "Agents") : AgentsVersionWords.short(version)
        let runtimes = offline ? [] : installedRuntimes.map(\.runtime.name)
        return ([agents] + runtimes).formatted()
    }

    private func groupSections(_ group: MachinePageLayout.Group) -> some View {
        ForEach(group.sections, id: \.self) { pageSection($0) }
    }

    @ViewBuilder
    private func pageSection(_ section: MachinePageLayout.SectionID) -> some View {
        switch section {
        case .setup:
            if let row, let setup = activeSetup {
                MachineSetupSection(row: row, setup: setup,
                                    sessions: model.work.agents.count { $0.host == host },
                                    onRetry: { Task { await model.retrySetup(host) } },
                                    onDelete: { Task { await model.deleteMachine(host) } })
            }
        case .sessions:
            RemoteMachineSessionsSection(host: host)
        case .summary:
            if showsUsage {
                if let usage {
                    summary(usage)
                } else if let failure {
                    Text(failure).foregroundStyle(Paper.secondary)
                } else {
                    ProgressView()
                }
            }
        case .disks:
            if showsUsage, let usage { disksSection(usage) }
        case .agents:
            MachineAgentsSections(host: host, read: model.machineAgentsReader, changes: model.agentsChanges)
        case .runtimes:
            if !offline {
                Section("Runtimes") {
                    let runtimes = installedRuntimes
                    if setupNeedsSignIn {
                        if let problem = model.runtimesFailure[host] {
                            runtimeRecovery("Could not load runtimes. \(problem)")
                        } else if !runtimes.contains(where: \.needsSignIn) {
                            runtimeRecovery("The machine has no runtime ready to sign in.")
                        }
                    } else if runtimes.isEmpty {
                        Text("None installed here yet.").foregroundStyle(Paper.secondary)
                    }
                    ForEach(runtimes) { status in runtimeRow(status) }
                }
            }
        case .resources:
            // The Remote reads the home Mac's leases alone (#4027).
            if host == .mac { ResourcesSections() }
        case .labels:
            if let row {
                MachineLabelsSection(row: row) { labels in Task { await model.setMachineLabels(host, labels) } }
            }
        case .processes, .worktrees, .providerLink, .yourSetup, .controlFigures, .controlMove:
            EmptyView()
        }
    }

    private func disksSection(_ usage: DaemonAPI.MachineUsageState) -> some View {
        Section("Disks") {
            if usage.disks.isEmpty {
                Text("No disk looked at yet. \(name) looks every minute.").foregroundStyle(Paper.secondary)
            }
            let disks = usage.disks.sorted { $0.level > $1.level }
            ForEach(disks) { disk in
                LabeledContent {
                    VStack(alignment: .trailing, spacing: 2) {
                        Text(DiskSpace.freeWords(disk.reading)).monospacedDigit()
                        Text(DiskSpace.levelWords(disk.level))
                            .foregroundStyle(Self.tint(disk.level).style(or: .secondary))
                    }
                } label: {
                    Text(disk.reading.volume)
                }
            }
        }
    }

    /// A runtime's line (#3629), with **Sign In…** on a server's Claude or Codex that is not
    /// signed in, and **Update** when the app carries a newer copy (#4035), as the window's and
    /// the web page's. This Mac's runtimes sign in on the Mac, which the line says.
    private func runtimeRow(_ status: RuntimeStatus) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            VStack(alignment: .leading, spacing: 2) {
                Text(status.runtime.name)
                Text(status.machineLine).appText(.fine).foregroundStyle(Paper.secondary)
                if host == .mac, status.needsSignIn {
                    Text(RuntimeSignInWords.onTheMac).appText(.fine).foregroundStyle(Paper.secondary)
                } else if setupNeedsSignIn, status.needsSignIn, !offersSignIn(status) {
                    Text("Sign-in for \(status.runtime.name) is unavailable here.")
                        .appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
            .accessibilityElement(children: .combine)
            let update = offersUpdate(status)
            if offersSignIn(status) || update {
                HStack(spacing: 8) {
                    if offersSignIn(status) {
                        Button("Sign In…") { model.signingIn = RuntimeSignInTarget(host: host, runtime: status.runtime) }
                    }
                    if update {
                        Button("Update") { Task { await model.updateRuntime(status.id, on: host) } }
                    }
                }
                .buttonStyle(.paper)
                .controlSize(.small)
            }
        }
    }

    private func runtimeRecovery(_ problem: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(problem).foregroundStyle(Paper.secondary)
            Button("Refresh Runtimes") {
                refreshingRuntimes = true
                Task {
                    await model.refreshMachineRuntimes(host)
                    refreshingRuntimes = false
                }
            }
            .buttonStyle(.paper)
            .disabled(refreshingRuntimes)
        }
    }

    private func offersUpdate(_ status: RuntimeStatus) -> Bool {
        status.outdated && status.runtime.install != nil && !status.availability.isInstalling
    }

    /// Whether Sign In… is offered here: a server's Claude or Codex, not signed in, on a machine
    /// that signs in from a client (#3349). This Mac's daemon refuses it.
    private func offersSignIn(_ status: RuntimeStatus) -> Bool {
        host != .mac && status.signIn != nil && status.needsSignIn && model.host(host, has: Capability.runtimesSignIn1)
    }

    /// "Is this machine OK?" (#3743): CPU, the load and the level (#4582), memory and the worst
    /// disk, each in its tint; above them at near and full, why; under them, the starts that wait.
    private func summary(_ usage: DaemonAPI.MachineUsageState) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            if let warning = CapacityWords.warning(usage.machine, name: name) {
                Text(warning).foregroundStyle(Self.tint(usage.machine.capacity).style(or: .primary))
            }
            Text("CPU \(ProcessWords.machineCPU(usage.machine))"
                + (usage.machine.loadPerCore.map { " · \(CapacityWords.load($0))" } ?? "")
                + " · Memory \(ProcessWords.machineMemory(usage.machine))")
            if let level = CapacityWords.level(usage.machine.capacity) {
                Text(level).foregroundStyle(Self.tint(usage.machine.capacity).style(or: .primary))
            }
            if let disk = DiskSpace.headline(usage.disks, folders: []) {
                Text(DiskSpace.summaryWords(disk)).foregroundStyle(Self.tint(disk.level).style(or: .primary))
            }
            // The starts that wait, and This Mac's leases that wait for the machine (#4748).
            let leases = host == .mac ? CapacityWords.leasesInLine(model.work.leases?.resources ?? []) : 0
            let waits = [CapacityWords.queued(model.work.agents.count { $0.host == host && $0.state == .queued }),
                         CapacityWords.leasesInLine(leases)].compactMap { $0 }
            if !waits.isEmpty {
                Text(waits.joined(separator: " · ")).foregroundStyle(Paper.secondary)
            }
            // A read every 3 s says no age while it works; one that fails says how old this is (#5146).
            if let failure {
                LastUpdateTimeline(read: readAt ?? .distantPast) { now in
                    Text(LastUpdate.banner(failure, read: readAt, now: now)).foregroundStyle(Paper.secondary)
                }
            }
        }
        .monospacedDigit()
        .accessibilityElement(children: .combine)
    }

    private static func tint(_ level: DaemonAPI.CapacityLevel?) -> StateTint {
        switch level {
        case .ok, nil: .none
        case .near: .warning
        case .full: .failure
        }
    }

    private static func tint(_ level: DiskLevel) -> StateTint {
        switch level {
        case .ok: .none
        case .low: .warning
        case .critical: .failure
        }
    }

    private func read() async {
        do {
            usage = try await model.machineUsage(host)
            failure = nil
            readAt = Date()
        } catch let error as JSONRPCError {
            failure = error.message
        } catch {
            failure = "\(name) cannot be asked now: \(error.localizedDescription)"
        }
    }
}
