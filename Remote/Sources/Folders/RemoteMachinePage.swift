import AgentsKitCore
import SwiftUI

/// The machine in view, with folders and session counts from the current project.
struct RemoteMachinePage: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.horizontalSizeClass) private var sizeClass
    let host: MachineRef

    @State private var identityExpanded = false
    @State private var usage: DaemonAPI.MachineUsageState?
    @State private var usageReadAt: Date?
    @State private var usageFailed = false
    @State private var usageRetry = 0
    @State private var usageUpdating = false
    @State private var runtimesReadAt: Date?
    @State private var refreshingRuntimes = false
    @State private var runtimeRetry = 0
    @State private var cardAnswer = AskCardAnswer.loaded

    private var name: String { model.machineName(host) }
    private var offline: Bool { model.machineOffline(host) }
    private var answersUsage: Bool { model.host(host, has: Capability.machineUsage1) }
    private var row: DaemonAPI.ControlMachine? { model.machineRow(host) }
    private var project: ProjectWindowKey? { model.showsNoProject ? nil : model.shownProject }
    private var wireProject: String? { ProjectPick.wireProject(project) }
    private var installedRuntimes: [RuntimeStatus] { model.runtimes(on: host).filter(\.isInstalled) }
    private var resourcesRequested: Bool { host == .mac && model.resourcesAsked }
    private var setupNeedsSignIn: Bool { row?.setup?.steps.contains { $0.id == "signIn" && $0.state == .needsYou } == true }

    private var folderScope: (named: [DaemonAPI.FolderSummary], otherCount: Int) {
        MachinePageWords.folders(model.folders, on: host, project: project)
    }

    private var projectFolders: [DaemonAPI.FolderSummary] { folderScope.named }

    private var headline: DiskAlarm? {
        DiskSpace.headline(usage?.disks ?? [], folders: projectFolders.map { $0.key.folder.path })
    }

    private var needCard: MachineNeedCard? {
        if offline || row?.setup.map(MachineSetupWords.isSettingUp) == true { return nil }
        return MachineNeedCard.of(model.need(of: host))
    }

    private struct ReadKey: Equatable {
        let project: ProjectWindowKey?
        let readsUsage: Bool
        let retry: Int
    }

    var body: some View {
        ScrollViewReader { proxy in
            List {
                statusHeader
                if let card = needCard { needSection(card, proxy: proxy) }
                setupSection
                usageSection.id("usage")
                if project != nil { foldersSection }
                runtimesSection.id("runtimes")
                if project != nil {
                    RemoteMachineSessionsSection(host: host, folders: Set(projectFolders.map(\.key)))
                }
                if let usage { disksSection(usage).id("disks") }
                MachineAgentsSections(host: host, read: model.machineAgentsReader, changes: model.agentsChanges)
                    .id("agents")
                if host == .mac { ResourcesSections() }
                if let row {
                    Section("Identity and links") {
                        DisclosureGroup("Labels", isExpanded: $identityExpanded) {
                            MachineLabelsSection(row: row) { labels in
                                Task { await model.setMachineLabels(host, labels) }
                            }
                        }
                    }
                }
            }
            .task(id: resourcesRequested && model.work.leases != nil) {
                guard resourcesRequested, model.work.leases != nil else { return }
                await Task.yield()
                guard !Task.isCancelled else { return }
                proxy.scrollTo(ResourcesSections.top, anchor: .top)
                model.resourcesAsked = false
            }
        }
        .appText(.supporting)
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
        .shows(host == .mac ? [.leases] : [])
        .task(id: ReadKey(project: project, readsUsage: !offline, retry: runtimeRetry)) {
            if !offline { await refreshRuntimes() }
        }
        .task(id: ReadKey(project: project, readsUsage: !offline && answersUsage, retry: usageRetry)) {
            guard !offline, answersUsage else { return }
            while !Task.isCancelled {
                await readUsage()
                if usageFailed { break }
                try? await Task.sleep(for: .seconds(3))
            }
        }
        .refreshable {
            guard !offline else { return }
            retryUsage()
            runtimeRetry += 1
        }
        .onChange(of: needCard) { _, _ in cardAnswer = .loaded }
    }

    private var statusHeader: some View {
        Section {
            let status = MachineSetupWords.status(row?.setup, online: !offline)
            Text(MachinePageWords.headLine(status: status.text, version: row?.version))
                .foregroundStyle(Paper.secondary)
            if row?.needsProject == true, !model.work.folders.contains(where: { $0.host == host && $0.project?.isEmpty == false }) {
                Text("Project setup pending. Add an existing folder to a project or pull a project on this machine.")
                    .foregroundStyle(Paper.secondary)
            }
            if offline {
                let read = usageReadAt ?? runtimesReadAt
                LastUpdateTimeline(read: read ?? .distantPast) { now in
                    PaneBanner(tone: .neutral, symbol: "icloud.slash",
                               MachinePageWords.offlineBanner(name: name, read: read, now: now))
                }
                if case .stopped = model.need(of: host) {
                    Button("Start") { Task { await model.startHost(host) } }
                        .buttonStyle(.paper)
                        .disabled(model.hostsBeingStarted.contains(host))
                }
            } else if !answersUsage {
                Text("Update Dragon Rider on \(name) to see its CPU, memory and disks here.")
                    .foregroundStyle(Paper.secondary)
            }
        }
    }

    @ViewBuilder
    private var setupSection: some View {
        if let row, let setup = row.setup, MachineSetupWords.isSettingUp(setup) {
            MachineSetupSection(row: row, setup: setup,
                                sessions: model.work.agents.count { $0.host == host },
                                onRetry: { Task { await model.retrySetup(host) } },
                                onDelete: { Task { await model.deleteMachine(host) } })
        }
    }

    private func needSection(_ card: MachineNeedCard, proxy: ScrollViewProxy) -> some View {
        let title = switch card.fix {
        case .showProcesses: "Show Usage"
        case .signIn where !installedRuntimes.contains(where: offersSignIn): "Show Runtimes"
        default: card.fixTitle
        }
        return Section {
            AskCard(icon: card.icon, title: MachineNeedWords.line(card.need, name: name, row: row), asker: name) {
                EmptyView()
            } decline: {
                EmptyView()
            } buttons: {
                Button(title) { Task { await fix(card, proxy: proxy) } }
                    .buttonStyle(.paperProminent)
                    .disabled(cardAnswer != .loaded)
            }
            .askAnswer(cardAnswer)
        }
    }

    private func fix(_ card: MachineNeedCard, proxy: ScrollViewProxy) async {
        switch card.fix {
        case .showDisks: proxy.scrollTo(usage == nil ? "usage" : "disks", anchor: .top)
        case .showProcesses: proxy.scrollTo("usage", anchor: .top)
        case .showUpdate: proxy.scrollTo("agents", anchor: .top)
        case .signIn:
            if let first = installedRuntimes.first(where: offersSignIn) {
                model.signingIn = RuntimeSignInTarget(host: host, runtime: first.runtime)
            } else {
                proxy.scrollTo("runtimes", anchor: .top)
            }
        case .tryAgain:
            cardAnswer = .answering(verb: card.working)
            await model.retrySetup(host)
            cardAnswer = .loaded
        }
    }

    private var usageSection: some View {
        Section {
            Group {
                if !offline, answersUsage, usage == nil, !usageFailed {
                    PageFirstLoad(.tiles(4), reading: "Reading machine usage…")
                } else {
                    let counts = model.work.sessionCounts(on: host, in: projectFolders.map(\.key))
                    StatTileGrid {
                        StatTile(MachinePageWords.cpuTile(usage?.machine))
                        StatTile(MachinePageWords.memoryTile(usage?.machine))
                        StatTile(MachinePageWords.diskTile(headline), meter: headline.map(MachinePageWords.diskMeter))
                        StatTile(MachinePageWords.workingTile(counts))
                    }
                }
            }
            .environment(\.windowIsNarrow, sizeClass == .compact)
            .listRowBackground(Color.clear)
            if !offline && answersUsage {
                if usageFailed {
                    LastUpdateTimeline(read: usageReadAt ?? .distantPast) { now in
                        PaneBanner(tone: .failure, "Could not read usage from \(name).",
                                   detail: usageReadAt.map { LastUpdate.line(since: $0, now: now) }) {
                            Button("Try Again", action: retryUsage)
                        }
                    }
                } else if usageUpdating, usage != nil {
                    PageUpdating()
                }
            }
        }
    }

    private var foldersSection: some View {
        Section(MachinePageWords.foldersTitle(project: model.shownProjectName ?? "this project", isThisMac: host == .mac)) {
            if projectFolders.isEmpty {
                PageEmpty("No project folders", icon: "folder",
                          line: MachinePageWords.noFolders(project: model.shownProjectName ?? "this project", name: name))
            }
            ForEach(projectFolders) { folder in
                Label(folder.name, systemImage: "folder")
            }
            let otherCount = folderScope.otherCount
            if otherCount > 0 {
                Text(otherCount == 1 ? "1 other folder" : "\(otherCount) other folders")
                    .foregroundStyle(Paper.secondary)
            }
        }
    }

    private var runtimesSection: some View {
        Section("Runtimes") {
            if !offline, refreshingRuntimes {
                if installedRuntimes.isEmpty, runtimesReadAt == nil {
                    PageFirstLoad(.rows, reading: "Reading runtimes…")
                } else {
                    PageUpdating()
                }
            } else if !offline, model.runtimesFailure[host] != nil {
                LastUpdateTimeline(read: runtimesReadAt ?? .distantPast) { now in
                    PaneBanner(tone: .failure, "Could not read runtimes from \(name).",
                               detail: runtimesReadAt.map { LastUpdate.line(since: $0, now: now) }) {
                        Button("Try Again") { runtimeRetry += 1 }
                    }
                }
            } else if installedRuntimes.isEmpty {
                PageEmpty(offline ? "No runtime values" : "No runtimes installed", icon: "terminal",
                          line: offline ? "Runtimes appear when \(name) answers." : "No runtime is installed on \(name).")
            }
            ForEach(installedRuntimes) { status in runtimeRow(status) }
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
                    VStack(alignment: .trailing, spacing: Paper.Space.xs) {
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
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            VStack(alignment: .leading, spacing: Paper.Space.xs) {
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
            if !offline && (offersSignIn(status) || update) {
                HStack(spacing: Paper.Space.s) {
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

    private func offersUpdate(_ status: RuntimeStatus) -> Bool {
        status.outdated && status.runtime.install != nil && !status.availability.isInstalling
    }

    /// Whether Sign In… is offered here: a server's Claude or Codex, not signed in, on a machine
    /// that signs in from a client (#3349). This Mac's daemon refuses it.
    private func offersSignIn(_ status: RuntimeStatus) -> Bool {
        host != .mac && status.signIn != nil && status.needsSignIn && model.host(host, has: Capability.runtimesSignIn1)
    }

    private static func tint(_ level: DiskLevel) -> StateTint {
        switch level {
        case .ok: .none
        case .low: .warning
        case .critical: .failure
        }
    }

    private func retryUsage() {
        usageFailed = false
        usageUpdating = true
        usageRetry += 1
    }

    private func readUsage() async {
        defer { if !Task.isCancelled { usageUpdating = false } }
        do {
            let read = try await model.machineUsage(host, project: wireProject)
            try Task.checkCancellation()
            usage = read
            usageReadAt = Date()
            usageFailed = false
        } catch {
            if !Task.isCancelled { usageFailed = true }
        }
    }

    private func refreshRuntimes() async {
        refreshingRuntimes = true
        defer { if !Task.isCancelled { refreshingRuntimes = false } }
        await model.refreshMachineRuntimes(host, project: wireProject)
        if !Task.isCancelled, model.runtimesFailure[host] == nil { runtimesReadAt = Date() }
    }
}
