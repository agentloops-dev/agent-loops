import AgentsKitCore
import SwiftUI

/// The machine page's `machine/usage` read (#9463). The page reads it every 3 s; only the
/// child views that show a value read that value, so a read redraws the tiles, the disks and
/// the head's age, not the whole page. Each value is set only when it changes, and the disk
/// headline is worked out once per read, not once per draw.
@MainActor @Observable
final class MachineUsageRead {
    private(set) var machine: DaemonAPI.MachineUsage?
    /// Nil before the first read that worked.
    private(set) var disks: [DiskAlarm]?
    /// The disk the tile names and the Disks section shows open (#3743).
    private(set) var headline: DiskAlarm?
    private(set) var failure: String?
    /// When the last read worked (#5146): a read that fails then says how old the page is.
    private(set) var readAt: Date?
    /// A read has worked: what the page body reads, once, to show the tiles and Capacity.
    private(set) var hasUsage = false

    func reset() {
        if machine != nil { machine = nil }
        if disks != nil { disks = nil }
        if headline != nil { headline = nil }
        if failure != nil { failure = nil }
        if readAt != nil { readAt = nil }
        if hasUsage { hasUsage = false }
    }

    func read(_ model: AppModel, on host: MachineRef, name: String) async {
        do {
            let usage = try await model.client(for: host).call(DaemonAPI.Method.machineUsage, DaemonAPI.Empty(),
                                                                returning: DaemonAPI.MachineUsageState.self)
            took(usage, folders: model.work.worktreesForCleanup(on: host).map { $0.folder.path(percentEncoded: false) })
        } catch let error as JSONRPCError {
            failed(error.message)
        } catch {
            failed("\(name) cannot be asked now: \(error.localizedDescription)")
        }
    }

    /// One read that worked; `folders` are the machine's worktree folders, for the headline.
    func took(_ usage: DaemonAPI.MachineUsageState, folders: [String], at now: Date = Date()) {
        if machine != usage.machine { machine = usage.machine }
        if disks != usage.disks { disks = usage.disks }
        let head = DiskSpace.headline(usage.disks, folders: folders)
        if headline != head { headline = head }
        if failure != nil { failure = nil }
        readAt = now
        if !hasUsage { hasUsage = true }
    }

    func failed(_ why: String) {
        if failure != why { failure = why }
    }
}

/// The head's "Last update 3 s ago" (#8584): the one part of the head the read moves.
struct MachineReadAge: View {
    let reader: MachineUsageRead

    var body: some View {
        if let readAt = reader.readAt { LastUpdateText(read: readAt) }
    }
}

/// The offline banner: the tiles keep the last values, with their age.
struct MachineOfflineBanner: View {
    let name: String
    let reader: MachineUsageRead

    var body: some View {
        let readAt = reader.readAt
        LastUpdateTimeline(read: readAt ?? .distantPast) { now in
            PaneBanner(tone: .warning, symbol: "icloud.slash",
                       MachinePageWords.offlineBanner(name: name, read: readAt, now: now))
        }
    }
}

/// CPU, memory, disk and working (#8771), and why the last read failed.
struct MachineUsageTiles: View {
    @Environment(AppModel.self) private var model
    @Environment(\.windowFolder) private var windowFolder
    let host: MachineRef
    let reader: MachineUsageRead
    let offline: Bool

    /// The machine's sessions that work and wait: in a project's window, the project's alone (#9461).
    private var workingCounts: MachineSessionCounts {
        guard let windowFolder else { return model.work.sessionCounts(on: host) }
        return model.work.sessionCounts(on: host, in: model.folders(of: model.projectWindowKey(of: windowFolder)))
    }

    var body: some View {
        Section {
            StatTileGrid {
                StatTile(MachinePageWords.cpuTile(reader.machine))
                StatTile(MachinePageWords.memoryTile(reader.machine))
                StatTile(MachinePageWords.diskTile(reader.headline), meter: reader.headline.map(MachinePageWords.diskMeter))
                StatTile(MachinePageWords.workingTile(workingCounts))
            }
            if let failure = reader.failure, !offline {
                let readAt = reader.readAt
                LastUpdateTimeline(read: readAt ?? .distantPast) { now in
                    Text(LastUpdate.banner(failure, read: readAt, now: now)).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The Ask card on top (#8584): what the machine needs, and its one fix. Working while the
/// fix runs, failed with why, settled for 4 s once the need goes. Its disks are the page's
/// own read (#9463), so the card says what the Disk tile says.
struct MachineNeedSection: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let host: MachineRef
    let reader: MachineUsageRead
    let proxy: ScrollViewProxy
    @Binding var softwareExpanded: Bool?
    @Binding var signingIn: String?

    /// The need card's answer while its fix runs or after it failed (#8771).
    @State private var cardAnswer = AskCardAnswer.loaded
    /// The card whose need went: its settled line shows for 4 s (#8581).
    @State private var settledCard: MachineNeedCard?

    private var name: String { model.hosts.label(host) }
    private var offline: Bool { model.hostUnreachable(host) }
    private var row: DaemonAPI.ControlMachine? { model.hosts.controlRows[host] }

    var body: some View {
        // Nil while offline (the banner says it) or with none.
        let card = MachineNeedCard.of(model.need(of: host, disks: reader.disks))
        Group {
            if let card {
                Section { needCard(card) }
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
            if !offline, row?.state == "needsUpdate", card == nil {
                MachinePage.notice("Update Dragon Rider on \(name).")
            }
        }
        .onChange(of: card) { was, now in
            // The need went while the machine is here: its settled line, then nothing (#8581).
            if now == nil, let was, !offline { settledCard = was }
            if now != was { cardAnswer = .loaded }
        }
    }

    private func needCard(_ card: MachineNeedCard) -> some View {
        AskCard(icon: card.icon, title: MachineNeedWords.line(card.need, name: name, row: row), asker: name) {
            EmptyView()
        } decline: {
            EmptyView()
        } buttons: {
            Button(card.fixTitle) { Task { await fix(card) } }
                .buttonStyle(.paperProminent)
                .disabled(cardAnswer != .loaded && !isFailed)
        }
        .askAnswer(cardAnswer)
        .askVoiceOverActions([AskCardAction(card.fixTitle) { Task { await fix(card) } }])
    }

    private var isFailed: Bool {
        if case .failed = cardAnswer { return true }
        return false
    }

    /// The card's one fix: run the set-up again, sign in, or show the part of the page that
    /// says what to do.
    private func fix(_ card: MachineNeedCard) async {
        switch card.fix {
        case .tryAgain:
            cardAnswer = .answering(verb: card.working)
            let before = model.problem
            if let setup = row?.setup {
                await MachinePage.retry(setup, host: host, model: model)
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
            withAnimation(ResponseMotion.response) { proxy.scrollTo(MachinePage.disksID, anchor: .top) }
        case .showProcesses:
            withAnimation(ResponseMotion.response) { proxy.scrollTo(MachinePage.processesID, anchor: .top) }
        case .showUpdate:
            softwareExpanded = true
            await Task.yield()
            withAnimation(ResponseMotion.response) { proxy.scrollTo(MachinePage.agentsID, anchor: .top) }
        }
    }
}

/// The starts that wait for a place here, and the leases that wait for the machine (#4748),
/// with the capacity warning above them (#3743). The queued count is the machine's own
/// (#4377), not every agent held (#9463).
struct MachineWaitsSection: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let name: String
    let reader: MachineUsageRead

    var body: some View {
        let machine = reader.machine
        let warning = machine.flatMap { CapacityWords.warning($0, name: name) }
        let waits = [CapacityWords.queued(model.work.sessionCounts(on: host).queued),
                     CapacityWords.leasesInLine(CapacityWords.leasesInLine(model.leases(on: host)?.resources ?? []))]
            .compactMap { $0 }
        if warning != nil || !waits.isEmpty {
            Section {
                if let warning, let machine {
                    Text(warning)
                        .foregroundStyle(MachinePage.tint(machine.capacity).style(or: .primary))
                        .monospacedDigit()
                }
                if !waits.isEmpty {
                    Text(waits.joined(separator: " · ")).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The disk that is low, or the folders' own when all are OK, with the others closed under
/// Other disks (#3743).
struct MachineDisksSection: View {
    let name: String
    let reader: MachineUsageRead

    var body: some View {
        if let disks = reader.disks {
            let headline = reader.headline
            Section {
                if disks.isEmpty {
                    Text("No disk looked at yet. \(name) looks every minute.").foregroundStyle(.secondary)
                }
                let shown = disks.filter { $0.level != .ok || $0.id == headline?.id }
                ForEach(shown) { disk in diskRow(disk) }
                let others = disks.filter { disk in !shown.contains { $0.id == disk.id } }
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
                    .foregroundStyle(MachinePage.tint(disk.level).style(or: .secondary))
            }
        } label: {
            Text(disk.reading.volume)
        }
        .help(disk.level == .ok ? disk.reading.mount : "\(disk.reading.mount): \(disk.line)")
    }
}

extension AppModel {
    /// The project of the window `folder` is in, and its name; nil outside one (#8756). Read
    /// in the child views that need it, so the page body does not read every folder (#9463).
    func windowProject(_ folder: FolderKey?) -> (group: SidebarProjects.Group, name: String)? {
        guard let folder, let group = projectGroup(projectWindowKey(of: folder)) else { return nil }
        let name = projectNames.name(of: group.main.project)
            ?? SidebarProjects.label(group, projectName: nil) { hosts.label($0) }
        return (group, name)
    }
}

/// "Folders of shop on this machine", chip "shop only" (#8584): only the window's project's
/// folders here. Other projects' folders are not counted: they are Welcome's (#9218).
struct MachineProjectFolders: View {
    @Environment(AppModel.self) private var model
    /// The window's folder: in a project's window, its project's (#8756).
    @Environment(\.windowFolder) private var windowFolder
    let host: MachineRef

    var body: some View {
        if let project = model.windowProject(windowFolder) {
            let name = model.hosts.label(host)
            let folders = project.group.folders.filter { $0.host == host }
            Section {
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
    }
}

/// Worktrees: in a project's window, only this project's folders (#8756).
struct MachineWorktreesPick: View {
    @Environment(AppModel.self) private var model
    @Environment(\.windowFolder) private var windowFolder
    let host: MachineRef

    var body: some View {
        if let project = model.windowProject(windowFolder) {
            ProjectWorktreesSections(host: host, group: project.group, project: project.name)
        } else {
            MachineWorktreesSections(host: host)
        }
    }
}
