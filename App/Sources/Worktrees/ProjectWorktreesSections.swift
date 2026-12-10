import AgentsKitCore
import SwiftUI

/// Worktrees on the machine page of a project's window (#8756, epic #8750, the #8589
/// wireframes, section 8): only this project's folders, a card
/// each with Clean Up…, and the other projects' worktrees as a count, because they show in
/// their own windows (there are no cross-project features, #8556). States: first load,
/// empty, failed (the list it had stays) and the Remove alert, whose Return is Cancel.
struct ProjectWorktreesSections: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let group: SidebarProjects.Group
    let project: String
    @State private var loading = true
    @State private var problem: String?

    private var machine: String { model.hosts.label(host) }

    var body: some View {
        let split = ProjectWorktrees(model.work.worktreesForCleanup(on: host)) {
            group.holds(FolderKey(host: host, folder: $0))
        }
        let others = ProjectWorktrees.othersLine(split.othersCount, machine: machine)
        let slots = Slot.slots(split.groups)
        // The first section has one identity, empty or not, and only it reads the list, so the
        // list is read once for the page: not again when it fills, nor once per card (#9171).
        ForEach(slots) { slot in
            Section {
                if slot.isFirst { states(empty: slot.folder == nil) }
                if let folder = slot.folder { ProjectWorktreesFolder(group: folder, host: host, machine: machine) }
            } header: {
                if slot.isFirst { header(split.groups) }
            } footer: {
                if slot.id == slots.last?.id, let others { othersFooter(others) }
            }
            .task(id: host) {
                guard slot.isFirst else { return }
                await load()
            }
        }
    }

    /// A section of the list: the first, which has the title and the states, then one per
    /// folder card. The first is there when there are no cards.
    private struct Slot: Identifiable {
        let id: String
        let folder: DaemonAPI.FolderWorktrees?
        var isFirst: Bool { id == Self.first }

        static let first = "first"

        static func slots(_ groups: [DaemonAPI.FolderWorktrees]) -> [Slot] {
            guard !groups.isEmpty else { return [Slot(id: first, folder: nil)] }
            return groups.enumerated().map { index, group in
                Slot(id: index == 0 ? first : group.folder.path, folder: group)
            }
        }
    }

    /// The title, whose project and machine, how much they hold, how old the list is, and
    /// Refresh.
    private func header(_ groups: [DaemonAPI.FolderWorktrees]) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("Worktrees")
            Text(ProjectWorktrees.headLine(project: project, machine: machine, groups))
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Spacer(minLength: 8)
            if let readAt = model.work.worktreesReadAt[host] { LastUpdateText(read: readAt) }
            Button("Refresh") { Task { await load() } }
                .buttonStyle(.paper)
                .appText(.fine)
                .disabled(loading)
                .help("List the worktrees again")
        }
    }

    /// The failed read (the list stays under it), the first load, and empty.
    @ViewBuilder
    private func states(empty: Bool) -> some View {
        if let problem {
            PaneBanner(tone: .failure, ProjectWorktrees.failedTitle(machine: machine), detail: problem) {
                Button("Try Again") { Task { await load() } }
                    .disabled(loading)
            }
        } else if empty, loading {
            WorkPlaceholderRows(count: 3)
        } else if empty {
            ContentUnavailableView(ProjectWorktrees.emptyTitle, icon: "arrow.triangle.branch",
                                   description: Text(ProjectWorktrees.emptyLine))
        }
    }

    private func othersFooter(_ words: String) -> some View {
        Text(words)
            .appText(.supporting)
            .foregroundStyle(.secondary)
    }

    private func load() async {
        loading = true
        defer { if !Task.isCancelled { loading = false } }
        let problem = await model.loadWorktrees(on: host, project: group.main.project)
        if !Task.isCancelled { self.problem = problem }
    }
}

/// One folder's card: its name, how many worktrees and how much they hold, Clean Up…, then a
/// row per worktree.
private struct ProjectWorktreesFolder: View {
    @Environment(AppModel.self) private var model
    let group: DaemonAPI.FolderWorktrees
    let host: MachineRef
    let machine: String
    @State private var cleaningUp = false

    private var name: String {
        model.work.folder(FolderKey(host: host, folder: group.folder))?.name ?? group.folder.lastPathComponent
    }

    var body: some View {
        let candidates = ProjectWorktrees.cleanUpCandidates(group.worktrees)
        // The button is beside the row, not in it: a row is one element to VoiceOver, so a
        // control inside it could not be reached.
        HStack(spacing: 8) {
            PaperRow(name, detail: ProjectWorktrees.folderSummary(group.worktrees), size: .reading) {
                PaperRowIcon(icon: "folder")
            } trailing: {
                EmptyView()
            }
            Button(ProjectWorktrees.cleanUpOpen) { cleaningUp = true }
                .buttonStyle(.paper)
                .appText(.fine)
                .disabled(candidates.isEmpty)
                .help(candidates.isEmpty ? ProjectWorktrees.cleanUpNone
                      : "Remove the worktrees that no session uses and whose changes are committed")
        }
        .sheet(isPresented: $cleaningUp) {
            CleanUpWorktreesSheet(folderName: name, folder: group.folder, host: host, candidates: candidates)
                .paperSheet()
        }
        ForEach(group.worktrees) { worktree in
            ProjectWorktreeRow(worktree: worktree, folder: group.folder, host: host, machine: machine)
        }
    }
}

/// One worktree: its name, branch, state and who is in it, its size, and the … menu with
/// Remove Build Output, Bring Back and Remove Worktree… (off while an agent works there).
private struct ProjectWorktreeRow: View {
    @Environment(AppModel.self) private var model
    let worktree: DaemonAPI.WorktreeSummary
    let folder: URL
    let host: MachineRef
    let machine: String

    @State private var asking: DaemonAPI.RemovalCheck?
    @State private var isBusy = false
    /// What Remove Build Output freed, under the row until the list changes.
    @State private var freed: String?
    @State private var bringingBack: BringBackFromHostRequest?
    @State private var picking: MachinePickerAsk?

    private var ownsIt: Bool { worktree.madeByApp && worktree.exists }
    private var canBringBack: Bool { host == .mac && worktree.exists && !model.bringBackSources.isEmpty }
    private var sizeWords: String? {
        worktree.exists ? (worktree.size?.words ?? WorktreeTally.measuring) : nil
    }

    var body: some View {
        // The … menu is beside the row, not in it, so VoiceOver reaches it (a row is one element).
        HStack(spacing: 8) {
            PaperRow(worktree.name, detail: detail, size: .reading,
                     availability: worktree.exists ? .available : .folderMissing, trailingWords: sizeWords) {
                PaperRowIcon(icon: "arrow.triangle.branch")
            } trailing: {
                if let sizeWords {
                    Text(sizeWords)
                        .appText(.supporting)
                        .monospacedDigit()
                        .foregroundStyle(worktree.size == nil ? .tertiary : .secondary)
                }
            } footer: {
                if let freed {
                    Text(freed)
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                }
            }
            .help(worktree.root.path(percentEncoded: false))
            if ownsIt || canBringBack { menu }
        }
        .machinePickerSheet($picking)
        .sheet(item: $bringingBack) { BringBackSheet(request: $0).paperSheet() }
        // It cannot be undone, so it is an alert; with a destructive button, Return is Cancel (#8585).
        .heldAlert({ title($0.value) }, item: { asking.map(AlertValue.init) },
                   dismiss: { if asking == $0.value { asking = nil } }) { shown in
            if shown.value.blockedBy.isEmpty {
                Button("Remove Worktree", role: .destructive) {
                    Task { await model.removeWorktree(worktree.root, in: folder, on: host, confirmed: true) }
                }
                Button("Cancel", role: .cancel) {}
            } else {
                Button("OK", role: .cancel) {}
            }
        } message: { shown in
            Text(message(shown.value))
        }
    }

    private var menu: some View {
        Menu {
            if ownsIt {
                Button("Remove Build Output") { Task { await removeBuildOutput() } }
                    .disabled(isBusy || !worktree.isIdle)
                    .help("Delete build, .build, DerivedData, node_modules, target and dist that git ignores")
            }
            if canBringBack {
                Button(MachinePickerAsk.bringBackMenu) {
                    picking = .bringBack(model.bringBackSources) {
                        bringingBack = BringBackFromHostRequest(folder: worktree.root, from: model.thisMacHostID ?? .mac, host: $0)
                    }
                }
            }
            if ownsIt {
                Divider()
                Button("Remove Worktree…") { Task { await remove() } }
                    .disabled(isBusy || !worktree.isIdle)
                    .helpTag("Remove Worktree…", off: worktree.isIdle ? nil : ProjectWorktrees.inUseHelp)
            }
        } label: {
            Image(icon: "ellipsis")
        }
        .menuStyle(.button)
        .menuIndicator(.hidden)
        .fixedSize()
        .paperIconButton()
        // A worktree an agent works in has Remove off, and its help tag says why (#8589).
        .helpTag("More", off: worktree.isIdle ? nil : ProjectWorktrees.inUseHelp)
        .accessibilityLabel("More for \(worktree.name)")
    }

    /// "agents/fix-tests · 2 uncommitted · 1 agent working", or that its folder is gone.
    private var detail: String {
        let branch = worktree.branch ?? "detached"
        guard worktree.exists else { return "\(branch) · its folder is gone" }
        var parts = [branch]
        if let status = worktree.status { parts.append(status.summary) }
        switch worktree.agents.count {
        case 0: break
        case 1: parts.append("1 agent working")
        case let count: parts.append("\(count) agents working")
        }
        return parts.joined(separator: " · ")
    }

    private func removeBuildOutput() async {
        isBusy = true
        defer { isBusy = false }
        freed = await model.removeBuildOutput(worktree.root, in: folder, on: host)
    }

    /// Always asked: removing a worktree cannot be undone. The check says what goes.
    private func remove() async {
        isBusy = true
        defer { isBusy = false }
        asking = await model.checkWorktreeRemoval(worktree.root, in: folder, on: host)
    }

    private func title(_ check: DaemonAPI.RemovalCheck) -> String {
        check.blockedBy.isEmpty ? ProjectWorktrees.removeTitle(worktree.name) : "\(worktree.name) is in use"
    }

    private func message(_ check: DaemonAPI.RemovalCheck) -> String {
        guard check.blockedBy.isEmpty else {
            let names = check.blockedBy.map { model.work.agent($0)?.title ?? "An agent" }
            return "Still working here: \(names.joined(separator: ", ")). Archive them first."
        }
        return ProjectWorktrees.removeMessage(check, machine: machine, branch: worktree.branch)
    }
}

/// Clean Up… (#8756): a narrow sheet that lists what goes, with a checkbox each. It offers the
/// worktrees the app made that no session uses and that have no uncommitted changes; one whose
/// branch has commits that are not merged starts unticked.
private struct CleanUpWorktreesSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let folderName: String
    let folder: URL
    let host: MachineRef
    let candidates: [DaemonAPI.WorktreeSummary]

    @State private var chosen: Set<URL> = []
    @State private var busy = false
    /// Which of the ticked worktrees it is removing, from 1 (#9171).
    @State private var removing = 0
    @State private var problem: String?

    var body: some View {
        PaperSheet(title: ProjectWorktrees.cleanUpTitle(folderName), busy: busy) {
            ScrollView {
                PaperSettingsSection(ProjectWorktrees.cleanUpListTitle, note: ProjectWorktrees.cleanUpNote) {
                    ForEach(candidates) { worktree in
                        PaperSettingsRow(worktree.name, help: ProjectWorktrees.cleanUpDetail(worktree),
                                         checked: Binding(get: { chosen.contains(worktree.root) },
                                                          set: { if $0 { chosen.insert(worktree.root) } else { chosen.remove(worktree.root) } }))
                            .disabled(busy)
                    }
                }
            }
            .frame(maxHeight: 320)
            if let problem { SheetNote(text: problem, reservesSpace: false) }
        } actions: {
            Button("Cancel") { dismiss() }
                .keyboardShortcut(.cancelAction)
                .disabled(busy)
            Button(problem == nil ? ProjectWorktrees.cleanUpButton(chosen.count) : "Try Again") {
                Task { await removeChosen() }
            }
            .keyboardShortcut(.defaultAction)
            .buttonStyle(.paperProminent)
            .disabled(chosen.isEmpty)
            .paperBusy(busy, verb: ProjectWorktrees.cleanUpRemoving(removing, of: chosen.count))
        }
        .frame(width: Paper.SheetWidth.narrow)
        .onAppear { chosen = Set(candidates.filter(ProjectWorktrees.cleanUpChecks).map(\.root)) }
    }

    private func removeChosen() async {
        busy = true
        removing = 0
        defer { busy = false }
        problem = await model.removeWorktrees(candidates.filter { chosen.contains($0.root) }, in: folder, on: host) {
            removing = $0
        }
        if problem == nil { dismiss() }
    }
}
