import AgentsKitCore
import SwiftUI

/// Work ▸ Next (#8211): the rows of `forge/next` for one project's folder, as the web page
/// (`Web/src/views/WorkNext.tsx`). The Remote has no sidebar row until #8214; the view is shared
/// so that port is the row and Project Settings.
struct WorkNextPage: View {
    let model: any WorkModel
    @State private var choice = WorkNext.choice(WorkRememberedStore.kept(.next))
    @State private var next: DaemonAPI.ForgeNext?
    @State private var epics: DaemonAPI.ForgeNext?
    @State private var autopilot: Held?
    @State private var problem: [String] = []
    @State private var reading = false
    @State private var asked = 0
    @State private var readAt: Date?
    @State private var fromDevice = false
    @State private var generation = 0
    @State private var showBlocked = false

    var body: some View {
        let projects = model.workProjects
        let machines = model.forgeMachines
        let parts = WorkNext.split(next)
        let lines = footerLines
        let drawn = next != nil
        VStack(spacing: 0) {
            bar(projects)
            if let strip = WorkNext.strip(autopilot?.status) {
                Text(strip.text)
                    .appText(.supporting)
                    .foregroundStyle(strip.paused ? StateTint.warning.style(or: .secondary) : AnyShapeStyle(.secondary))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
                    .accessibilityAddTraits(.updatesFrequently)
            }
            Divider()
            middle(projects: projects, machines: machines, ready: parts.ready, onHold: parts.onHold,
                   blocked: parts.blocked, lines: lines)
            WorkPageBar(state: footer(projects: projects, machines: machines, drawn: drawn, lines: lines),
                        count: drawn ? WorkLook.pageCount(parts.ready.count + parts.onHold.count,
                                                          choice.level == .epic ? "epic" : "issue") : nil,
                        read: drawn ? readAt : nil) { asked += 1 }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: reading) { asked += 1 }
            }
        }
        .workTask(id: loadKey) {
            generation += 1
            await load(generation)
        }
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard !Task.isCancelled else { return }
                asked += 1
            }
        }
    }

    private var loadKey: String {
        let hosts = model.forgeMachines.map(\.id.rawValue).joined(separator: ",")
        let projects = model.workProjects.map(\.id).joined(separator: ",")
        return "\(asked) \(WorkNext.query(choice)) blocked=\(showBlocked) \(hosts) \(projects)"
    }

    private var footerLines: [String] {
        problem + (next?.errors ?? []).map(\.message)
    }

    private func footer(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                        drawn: Bool, lines: [String]) -> WorkLook.FooterState {
        guard !machines.isEmpty, !projects.isEmpty else { return .none }
        return WorkLook.pageFooterState(drawn: drawn, reading: reading, fromDevice: fromDevice, lines: lines)
    }

    private func bar(_ projects: [WorkList.Project]) -> some View {
        let choices = WorkNext.epicChoices(epics)
        return HStack(spacing: 14) {
            if projects.count > 1 {
                WorkFilterMenu(name: "Project", selection: projectChoice(projects), options: projects.map(\.id),
                               words: { id in projects.first { $0.id == id }?.name ?? id }, named: true)
            }
            if choice.level == .issue, !choices.isEmpty || !choice.epic.isEmpty {
                let options = choices.map(\.value) + (choice.epic.isEmpty || choices.contains { $0.value == choice.epic } ? [] : [choice.epic])
                WorkFilterMenu(name: "Epic", selection: epicChoice, options: options,
                               words: { ref in choices.first { $0.value == ref }?.words ?? WorkNext.number(ref) },
                               any: "", anyWords: WorkNext.allEpics)
            }
            Toggle("Show blocked", isOn: $showBlocked)
                .toggleStyle(.switch)
                .fixedSize()
                .onChange(of: showBlocked) { _, _ in asked += 1 }
            Spacer(minLength: 0)
            Picker("Show", selection: levelChoice) {
                ForEach(WorkNext.Level.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            .accessibilityLabel("Show")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }

    @ViewBuilder
    private func middle(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                        ready: [DaemonAPI.ForgeNextRow], onHold: [DaemonAPI.ForgeNextRow],
                        blocked: [DaemonAPI.ForgeNextRow], lines: [String]) -> some View {
        if machines.isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.next.sidebarIcon, title: WorkNext.noMachine)
        } else if projects.isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.next.sidebarIcon, title: WorkNext.noProjectTitle, line: WorkNext.noProject)
        } else if next == nil {
            if !reading, !lines.isEmpty {
                WorkEmptyState(symbol: "exclamationmark.triangle", title: WorkNext.couldNotRead,
                               line: lines.joined(separator: "\n"), action: (WorkLook.tryAgain, { asked += 1 }))
            } else {
                List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
            }
        } else if ready.isEmpty, onHold.isEmpty, blocked.isEmpty {
            if reading {
                List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
            } else {
                WorkEmptyState(symbol: WorkList.Kind.next.sidebarIcon, title: WorkNext.emptyTitle(choice),
                               line: WorkNext.emptyLine(choice))
            }
        } else {
            rows(ready: ready, onHold: onHold, blocked: blocked)
        }
    }

    private func rows(ready: [DaemonAPI.ForgeNextRow], onHold: [DaemonAPI.ForgeNextRow],
                      blocked: [DaemonAPI.ForgeNextRow]) -> some View {
        let starts = WorkNext.startsNext(autopilot?.status, ready)
        return List {
            if !ready.isEmpty {
                Section {
                    ForEach(ready, id: \.item.node.ref) { row in
                        NextRow(row: row, status: autopilot?.status, starts: row.item.node.ref == starts,
                                open: { open(row) }, resume: { ref in Task { await resume(ref) } })
                    }
                }
                .accessibilityLabel(choice.level == .epic ? "Epics in order" : "Ready, in order")
            }
            if !onHold.isEmpty {
                Section {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(WorkNext.onHoldTitle).fontWeight(.semibold)
                            Text("\(onHold.count)").foregroundStyle(.secondary).monospacedDigit()
                        }
                        Text(WorkNext.onHoldLine).appText(.fine).foregroundStyle(.secondary)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityAddTraits(.isHeader)
                    ForEach(onHold, id: \.item.node.ref) { row in
                        NextRow(row: row, status: autopilot?.status, starts: false,
                                open: { open(row) }, resume: { ref in Task { await resume(ref) } })
                    }
                }
            }
            if !blocked.isEmpty {
                Section("Blocked") {
                    ForEach(blocked, id: \.item.node.ref) { row in
                        NextRow(row: row, status: nil, starts: false,
                                open: { open(row) }, resume: { _ in })
                            .padding(.leading, 18)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
        .listStyle(.inset)
    }

    private func projectChoice(_ projects: [WorkList.Project]) -> Binding<String> {
        Binding(get: { choice.project }, set: { id in
            guard id != choice.project else { return }
            choice.project = id
            choice.epic = ""
            next = nil
            remember()
        })
    }

    private var epicChoice: Binding<String> {
        Binding(get: { choice.epic }, set: { ref in
            guard ref != choice.epic else { return }
            choice.epic = ref
            next = nil
            remember()
        })
    }

    private var levelChoice: Binding<WorkNext.Level> {
        Binding(get: { choice.level }, set: { level in
            guard level != choice.level else { return }
            choice.level = level
            if level == .epic { choice.epic = "" }
            next = nil
            remember()
        })
    }

    private func remember() { WorkRememberedStore.keep(WorkNext.query(choice), for: .next) }

    private func open(_ row: DaemonAPI.ForgeNextRow) {
        let node = row.item.node
        model.showWork(WorkPlace(kind: WorkList.kind(of: node) ?? .issue, ref: node.ref))
    }

    private func load(_ mine: Int) async {
        let projects = model.workProjects
        let picked = projects.first { $0.id == choice.project } ?? projects.first
        if let picked, choice.project != picked.id {
            choice.project = picked.id
            remember()
            return
        }
        guard generation == mine else { return }
        guard let picked, !model.forgeMachines.isEmpty else {
            reading = false
            return
        }
        reading = true
        defer { if generation == mine { reading = false } }
        let copyKey = [picked.id, choice.level.rawValue, choice.epic, showBlocked ? "blocked" : "ready"].joined(separator: "|")
        if next == nil, let copy = await model.keptWorkRead(DaemonAPI.ForgeNext.self, .next, copyKey), generation == mine, next == nil {
            next = copy.value
            readAt = copy.at
            fromDevice = true
        }
        guard generation == mine else { return }
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        let epic = choice.level == .issue ? WorkNext.epicNode(choice.epic) : nil
        let level = choice.level == .epic ? "epic" : nil
        async let rows = ask(folders, level: level, epic: epic)
        async let epicRows = listedEpics(folders, level: choice.level)
        let got = await rows
        let epicsGot = await epicRows
        guard generation == mine else { return }
        if let list = epicsGot?.got ?? (choice.level == .epic ? got.got : nil) { epics = list }
        guard let answer = got.got else {
            problem = got.failed
            return
        }
        problem = []
        autopilot = await askAutopilot(folders).map { Held(status: $0.status, folder: $0.folder) }
        guard generation == mine else { return }
        next = answer
        readAt = answer.readAt
        fromDevice = false
        if answer.errors?.isEmpty != false { model.keepWork(answer, .next, copyKey) }
    }

    /// The open epics, for the Epic menu. At epic level the page's own read is that list.
    private func listedEpics(_ folders: [WorkNext.Folder], level: WorkNext.Level) async
        -> (got: DaemonAPI.ForgeNext?, failed: [String])? {
        guard level == .issue else { return nil }
        return await ask(folders, level: "epic", epic: nil)
    }

    /// The first folder that answers. Empty rows with forge errors is a failed read, so the rows on screen stay.
    private func ask(_ folders: [WorkNext.Folder], level: String?, epic: DaemonAPI.LineageNode?) async
        -> (got: DaemonAPI.ForgeNext?, failed: [String]) {
        var failed: [String] = []
        let names = Dictionary(uniqueKeysWithValues: model.forgeMachines.map { ($0.id, $0.name) })
        for folder in folders {
            guard generation > 0 else { break }
            let say: (String) -> String = { folders.count > 1 ? "\(names[folder.host] ?? folder.host.rawValue): \($0)" : $0 }
            do {
                let got = try await model.forge(DaemonAPI.Method.forgeNext,
                                                DaemonAPI.ForgeNextRequest(folder: folder.path, epic: epic, level: level,
                                                                           blocked: showBlocked ? true : nil),
                                                returning: DaemonAPI.ForgeNext.self, on: folder.host)
                if got.rows.isEmpty, let errors = got.errors, !errors.isEmpty {
                    failed += errors.map { say($0.message) }
                } else {
                    return (got, failed)
                }
            } catch {
                failed.append(say(WorkNext.problem(WorkList.failureWords(error))))
            }
        }
        return (nil, failed)
    }

    /// The folder whose Autopilot is not off, else the first that answers. A failure leaves the strip off.
    private func askAutopilot(_ folders: [WorkNext.Folder]) async -> (status: DaemonAPI.AutopilotStatus, folder: WorkNext.Folder)? {
        var first: (status: DaemonAPI.AutopilotStatus, folder: WorkNext.Folder)?
        for folder in folders {
            do {
                let status = try await model.forge(DaemonAPI.Method.autopilotStatus,
                                                   DaemonAPI.AutopilotRequest(folder: folder.url),
                                                   returning: DaemonAPI.AutopilotStatus.self, on: folder.host)
                if status.mode != .off { return (status, folder) }
                if first == nil { first = (status, folder) }
            } catch {
                continue
            }
        }
        return first
    }

    private func resume(_ ref: String) async {
        guard let held = autopilot else { return }
        do {
            let status = try await model.forge(DaemonAPI.Method.autopilotResume,
                                               DaemonAPI.AutopilotResumeRequest(folder: held.folder.url, ref: ref),
                                               returning: DaemonAPI.AutopilotStatus.self, on: held.folder.host)
            autopilot = Held(status: status, folder: held.folder)
        } catch {
            problem = [WorkList.failureWords(error)]
        }
        asked += 1
    }
}

/// Autopilot's answer, and the folder **Resume** writes to.
private struct Held: Equatable {
    var status: DaemonAPI.AutopilotStatus
    var folder: WorkNext.Folder
}

/// One row: its place, the item, and Autopilot's cell. **Resume** is beside the row's button, not inside it.
private struct NextRow: View {
    let row: DaemonAPI.ForgeNextRow
    let status: DaemonAPI.AutopilotStatus?
    let starts: Bool
    let open: () -> Void
    let resume: (String) -> Void

    var body: some View {
        let item = row.item
        let labels = WorkNext.rowLabels(item)
        let cell = WorkNext.cell(status, row, starts: starts)
        HStack(alignment: .top, spacing: 8) {
            Button(action: open) {
                HStack(alignment: .top, spacing: 8) {
                    Text(verbatim: row.onHold ? "–" : "\(row.place)")
                        .appText(.supporting)
                        .monospacedDigit()
                        .foregroundStyle(.secondary)
                        .frame(width: 28, alignment: .trailing)
                        .help(row.onHold ? WorkNext.onHoldLine : WorkNext.placeHelp)
                        .accessibilityLabel(row.onHold ? WorkNext.onHoldTitle : "Place \(row.place)")
                    WorkStateIcon(kind: item.node.kind, state: item.state, stateReason: item.stateReason)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text.forgeTitle(item.title).lineLimit(1)
                            if let chip = WorkPriorityChip(item) { chip }
                            ForEach(labels.prefix(WorkLook.rowChips), id: \.self) { WorkLabelChip(label: $0) }
                            WorkMoreChips(count: labels.count - WorkLook.rowChips)
                        }
                        Text(line).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .buttonStyle(.plain)
            if let cell {
                VStack(alignment: .trailing, spacing: 2) {
                    if !cell.words.isEmpty {
                        Text(cell.words).appText(.fine).foregroundStyle(.secondary).multilineTextAlignment(.trailing)
                            .accessibilityLabel("Autopilot, \(cell.words)")
                    }
                    if let ref = cell.resume {
                        Button(WorkNext.resumeTitle) { resume(ref) }
                            .buttonStyle(.borderless)
                            .help(WorkNext.resumeHelp)
                    }
                }
                .fixedSize()
            }
        }
        .padding(.vertical, 2)
    }

    private var line: String {
        let number = WorkNext.number(row.item.node.ref)
        let why = WorkNext.reasons(row)
        return why.isEmpty ? number : "\(number) · \(why)"
    }
}
