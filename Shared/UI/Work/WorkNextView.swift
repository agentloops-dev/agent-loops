import AgentsKitCore
import SwiftUI

/// Work ▸ Next (#8211, #8276): the open epics of one project's folder in the order of `forge/next`
/// with `level: epic`, the order Autopilot starts their leads in, as the web page
/// (`Web/src/views/WorkNext.tsx`). Each row says **Starts next**, **Running** with its lead, or
/// **Waits: <reason>**. An opened row reads that epic's children once, when it opens. The Remote
/// has no sidebar row until #8214; the view is shared so that port is the row and Project Settings.
struct WorkNextPage: View {
    let model: any WorkModel
    @State private var choice = WorkNext.choice(WorkRememberedStore.kept(.next))
    @State private var next: DaemonAPI.ForgeNext?
    @State private var autopilot: WorkAutopilotHeld?
    @State private var problem: [String] = []
    @State private var reading = false
    @State private var asked = 0
    @State private var readAt: Date?
    @State private var fromDevice = false
    @State private var generation = 0
    /// The opened epics, by ref, and their children: read when the row opens, not on each refresh.
    @State private var opened: [String: Children] = [:]

    var body: some View {
        let projects = model.workProjects
        let machines = model.forgeMachines
        let rows = next?.rows ?? []
        let running = runningLeads(rows)
        let lines = footerLines
        let drawn = next != nil
        VStack(spacing: 0) {
            bar(projects)
            Text(WorkNext.pageLine)
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.top, 6)
            if let summary = WorkNext.summary(autopilot?.status, starts: rows.first { $0.item.node.ref == WorkNext.startsNext(autopilot?.status, rows) },
                                              log: autopilot?.log) {
                SummaryLine(summary: summary) { model.showWork(WorkPlace(kind: .autopilot)) }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
            }
            Divider()
            middle(projects: projects, machines: machines, rows: rows, running: running, lines: lines)
            WorkPageBar(state: footer(projects: projects, machines: machines, drawn: drawn, lines: lines),
                        count: drawn ? WorkLook.pageCount(rows.count + running.count, "epic") : nil,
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
        return "\(asked) \(WorkNext.query(choice)) \(hosts) \(projects)"
    }

    private var footerLines: [String] {
        problem + (next?.errors ?? []).map(\.message)
    }

    /// The epics whose lead Autopilot started; a lead the window knows is archived has ended.
    private func runningLeads(_ rows: [DaemonAPI.ForgeNextRow]) -> [DaemonAPI.AutopilotRow] {
        WorkNext.running(autopilot?.status, rows).filter { r in
            r.session.map { model.workSessionState($0) != .archived } ?? false
        }
    }

    private func footer(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                        drawn: Bool, lines: [String]) -> WorkLook.FooterState {
        guard !machines.isEmpty, !projects.isEmpty else { return .none }
        return WorkLook.pageFooterState(drawn: drawn, reading: reading, fromDevice: fromDevice, lines: lines)
    }

    @ViewBuilder
    private func bar(_ projects: [WorkList.Project]) -> some View {
        if projects.count > 1 {
            HStack(spacing: 14) {
                WorkFilterMenu(name: "Project", selection: projectChoice(projects), options: projects.map(\.id),
                               words: { id in projects.first { $0.id == id }?.name ?? id }, named: true)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
        }
    }

    @ViewBuilder
    private func middle(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                        rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow], lines: [String]) -> some View {
        let empty = rows.isEmpty && running.isEmpty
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
        } else if empty {
            if reading {
                List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
            } else {
                WorkEmptyState(symbol: WorkList.Kind.next.sidebarIcon, title: WorkNext.emptyTitle, line: WorkNext.emptyLine)
            }
        } else {
            list(rows: rows, running: running)
        }
    }

    private func list(rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow]) -> some View {
        let status = autopilot?.status
        let starts = WorkNext.startsNext(status, rows)
        return List {
            if !rows.isEmpty || !running.isEmpty {
                Section {
                    ForEach(running, id: \.ref) { r in
                        DisclosureGroup(isExpanded: fold(r.ref)) {
                            ChildRows(shown: opened[r.ref], open: { open($0) })
                        } label: {
                            RunningRow(row: r, place: (running.firstIndex(of: r) ?? 0) + 1,
                                       title: r.session.flatMap { model.workSessionTitle($0) },
                                       open: { openRef(r.ref) }, lead: { r.session.map { model.openWorkSession($0) } })
                        }
                    }
                    ForEach(rows, id: \.item.node.ref) { row in
                        let ref = row.item.node.ref
                        DisclosureGroup(isExpanded: fold(ref)) {
                            ChildRows(shown: opened[ref], open: { open($0) })
                        } label: {
                            let state = WorkNext.state(status, row, starts: ref == starts)
                            EpicRow(row: row, place: running.count + row.place, state: state,
                                    detail: WorkNext.stateDetail(state, row, in: rows, running: running.count),
                                    open: { open(row) }, resume: { ref in Task { await resume(ref) } })
                        }
                    }
                }
            } else {
                Section {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(WorkNext.emptyTitle)
                        Text(WorkNext.emptyLine).foregroundStyle(.secondary)
                    }
                    .appText(.supporting)
                }
            }
        }
        .listStyle(.inset)
    }

    /// Whether an epic's row is open. Opening it reads its children: one read, when it opens.
    private func fold(_ ref: String) -> Binding<Bool> {
        Binding(get: { opened[ref] != nil }, set: { open in
            if open {
                guard opened[ref] == nil else { return }
                opened[ref] = .reading
                Task { await readChildren(ref) }
            } else {
                opened[ref] = nil
            }
        })
    }

    private func projectChoice(_ projects: [WorkList.Project]) -> Binding<String> {
        Binding(get: { choice.project }, set: { id in
            guard id != choice.project else { return }
            choice.project = id
            next = nil
            opened = [:]
            remember()
        })
    }

    private func remember() { WorkRememberedStore.keep(WorkNext.query(choice), for: .next) }

    private func open(_ row: DaemonAPI.ForgeNextRow) {
        let node = row.item.node
        model.showWork(WorkPlace(kind: WorkList.kind(of: node) ?? .issue, ref: node.ref))
    }

    private func openRef(_ ref: String) {
        model.showWork(WorkPlace(kind: .issue, ref: ref))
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
        let copyKey = [picked.id, "epics"].joined(separator: "|")
        if next == nil, let copy = await model.keptWorkRead(DaemonAPI.ForgeNext.self, .next, copyKey), generation == mine, next == nil {
            next = copy.value
            readAt = copy.at
            fromDevice = true
        }
        guard generation == mine else { return }
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        // Each pane is drawn when its own read ends (#8271): a slow Autopilot feed does not hold the rows. The blocked
        // view keeps the epics that wait for another, with what they wait for (#8263).
        await withTaskGroup(of: Pane.self) { group in
            group.addTask { .rows(await ask(folders, DaemonAPI.ForgeNextRequest(folder: "", level: "epic", blocked: true))) }
            group.addTask { .autopilot(await askAutopilot(folders)) }
            for await pane in group {
                guard generation == mine else {
                    group.cancelAll()
                    return
                }
                switch pane {
                case let .rows(got):
                    guard let answer = got.got else {
                        problem = got.failed
                        continue
                    }
                    problem = []
                    next = answer
                    readAt = answer.readAt
                    fromDevice = false
                    if answer.errors?.isEmpty != false { model.keepWork(answer, .next, copyKey) }
                case let .autopilot(held):
                    autopilot = held
                }
            }
        }
    }

    /// An opened epic's children, in the order its lead takes them, each ready or with what it waits for.
    private func readChildren(_ ref: String) async {
        let projects = model.workProjects
        let picked = projects.first { $0.id == choice.project } ?? projects.first
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        guard let node = WorkNext.epicNode(ref) else {
            opened[ref] = .failed(WorkNext.couldNotRead)
            return
        }
        let got = await ask(folders, DaemonAPI.ForgeNextRequest(folder: "", epic: node, blocked: true))
        guard opened[ref] != nil else { return }
        if let answer = got.got {
            opened[ref] = .rows(answer.rows, Date())
        } else {
            opened[ref] = .failed(got.failed.isEmpty ? WorkNext.couldNotRead : got.failed.joined(separator: "\n"))
        }
    }

    /// One pane's read in a refresh.
    private enum Pane: Sendable {
        case rows((got: DaemonAPI.ForgeNext?, failed: [String]))
        case autopilot(WorkAutopilotHeld?)
    }

    /// The first folder that answers. Empty rows with forge errors is a failed read, so the rows on screen stay.
    /// `question`'s folder is set to each folder's path in turn.
    private func ask(_ folders: [WorkNext.Folder], _ question: DaemonAPI.ForgeNextRequest) async
        -> (got: DaemonAPI.ForgeNext?, failed: [String]) {
        var failed: [String] = []
        let names = Dictionary(uniqueKeysWithValues: model.forgeMachines.map { ($0.id, $0.name) })
        for folder in folders {
            guard generation > 0 else { break }
            let say: (String) -> String = { folders.count > 1 ? "\(names[folder.host] ?? folder.host.rawValue): \($0)" : $0 }
            var request = question
            request.folder = folder.path
            do {
                let got = try await model.forge(DaemonAPI.Method.forgeNext, request,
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

    private func askAutopilot(_ folders: [WorkNext.Folder]) async -> WorkAutopilotHeld? {
        await WorkAutopilotHeld.ask(model, folders)
    }

    private func resume(_ ref: String) async {
        guard let held = autopilot else { return }
        do {
            let status = try await model.forge(DaemonAPI.Method.autopilotResume,
                                               DaemonAPI.AutopilotResumeRequest(folder: held.folder.url, ref: ref),
                                               returning: DaemonAPI.AutopilotStatus.self, on: held.folder.host)
            autopilot = await WorkAutopilotHeld(status: status, folder: held.folder).withLog(model)
        } catch {
            problem = [WorkList.failureWords(error)]
        }
        asked += 1
    }
}

/// One line of Next's summary: Autopilot's mode or pause, the epic it starts next, and the
/// latest decision, which opens Work ▸ Autopilot activity (wireframes v2, #8276).
private struct SummaryLine: View {
    let summary: WorkNext.Summary
    let openActivity: () -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(summary.head)
                .fontWeight(.semibold)
                .foregroundStyle(summary.paused ? StateTint.warning.style(or: .primary) : AnyShapeStyle(.primary))
            if let starts = summary.starts {
                Text(verbatim: "·").foregroundStyle(.secondary)
                Text(starts).lineLimit(1)
            }
            if let last = summary.lastRun {
                Text(verbatim: "·").foregroundStyle(.secondary)
                Button("\(last) ›", action: openActivity)
                    .buttonStyle(.borderless)
                    .lineLimit(1)
                    .help("Open Work ▸ Autopilot activity")
            }
            Spacer(minLength: 0)
        }
        .appText(.supporting)
        .accessibilityAddTraits(.updatesFrequently)
    }
}

/// An opened epic's children: being read, read, or why they could not be.
private enum Children: Equatable {
    case reading
    case rows([DaemonAPI.ForgeNextRow], Date)
    case failed(String)
}

/// The cell after a row: its state in words, **Lead** when it runs, and **Resume** when Autopilot
/// paused it. The buttons are beside the row's own button, not inside it.
private struct StateCell: View {
    let state: WorkNext.State?
    var detail: String?
    var lead: (() -> Void)?
    var resume: ((String) -> Void)?

    var body: some View {
        if let state {
            VStack(alignment: .trailing, spacing: 2) {
                Text(state.words).appText(.supporting).fontWeight(.semibold).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Autopilot, \(state.words)")
                if let detail {
                    Text(detail).appText(.fine).foregroundStyle(.secondary).multilineTextAlignment(.trailing).lineLimit(1)
                }
                if case .running = state, let lead {
                    Button(WorkNext.openLead, action: lead)
                        .buttonStyle(.borderless)
                        .help(WorkNext.leadHelp)
                }
                if let ref = state.resume, let resume {
                    Button(WorkNext.resumeTitle) { resume(ref) }
                        .buttonStyle(.borderless)
                        .help(WorkNext.resumeHelp)
                }
            }
            .fixedSize()
        }
    }
}

/// An epic of `forge/next`: its place, the item, and its state. The title opens the epic.
private struct EpicRow: View {
    let row: DaemonAPI.ForgeNextRow
    /// Its place on the page: after the running epics, which go first.
    let place: Int
    let state: WorkNext.State?
    let detail: String?
    let open: () -> Void
    let resume: (String) -> Void

    var body: some View {
        let item = row.item
        let labels = WorkNext.rowLabels(item)
        HStack(alignment: .top, spacing: 8) {
            Button(action: open) {
                HStack(alignment: .top, spacing: 8) {
                    Text(verbatim: "\(place)")
                        .appText(.supporting)
                        .monospacedDigit()
                        .foregroundStyle(.secondary)
                        .frame(width: 28, alignment: .trailing)
                        .help(WorkNext.placeHelp)
                        .accessibilityLabel("Place \(place)")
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
            StateCell(state: state, detail: detail, resume: resume)
        }
        .padding(.vertical, 2)
    }

    private var line: String { WorkNext.rowLine(row) }
}

/// An epic whose lead runs: `forge/next` leaves it out, as its lead takes it. Its title is the
/// lead session's, when the window knows it.
private struct RunningRow: View {
    let row: DaemonAPI.AutopilotRow
    let place: Int
    let title: String?
    let open: () -> Void
    let lead: () -> Void

    var body: some View {
        let number = WorkNext.number(row.ref)
        HStack(alignment: .top, spacing: 8) {
            Button(action: open) {
                HStack(alignment: .top, spacing: 8) {
                    Text(verbatim: "\(place)")
                        .appText(.supporting)
                        .monospacedDigit()
                        .foregroundStyle(.secondary)
                        .frame(width: 28, alignment: .trailing)
                        .accessibilityLabel("Place \(place)")
                    WorkStateIcon(kind: "issue", state: "open", stateReason: nil)
                    VStack(alignment: .leading, spacing: 2) {
                        (title.map { Text.forgeTitle($0) } ?? Text(verbatim: "Epic \(number)")).lineLimit(1)
                        Text(verbatim: number).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .buttonStyle(.plain)
            StateCell(state: .running(lead: row.session),
                      detail: title.map { "lead: “\($0)”" }, lead: lead)
        }
        .padding(.vertical, 2)
    }
}

/// An opened epic's children, in the order its lead takes them, each Ready or with what it waits for.
private struct ChildRows: View {
    let shown: Children?
    let open: (DaemonAPI.ForgeNextRow) -> Void

    var body: some View {
        switch shown {
        case .none, .reading:
            Text(WorkNext.readingChildren).appText(.fine).foregroundStyle(.secondary)
        case let .failed(words):
            Text(words).appText(.fine).foregroundStyle(.secondary)
        case let .rows(rows, _) where rows.isEmpty:
            Text(WorkNext.noChildren).appText(.fine).foregroundStyle(.secondary)
        case let .rows(rows, read):
            let first = WorkNext.firstReady(rows)
            Text(WorkNext.childrenTitle).appText(.fine).foregroundStyle(.secondary)
            ForEach(rows, id: \.item.node.ref) { row in
                Button { open(row) } label: {
                    HStack(alignment: .top, spacing: 8) {
                        Text(verbatim: "\(row.place)")
                            .appText(.fine)
                            .monospacedDigit()
                            .foregroundStyle(.secondary)
                            .frame(width: 22, alignment: .trailing)
                            .accessibilityLabel("Place \(row.place)")
                        WorkStateIcon(kind: row.item.node.kind, state: row.item.state, stateReason: row.item.stateReason)
                        VStack(alignment: .leading, spacing: 1) {
                            HStack(spacing: 6) {
                                Text.forgeTitle(row.item.title).lineLimit(1)
                                if let chip = WorkPriorityChip(row.item) { chip }
                            }
                            Text(verbatim: "\(WorkNext.number(row.item.node.ref)) · \(WorkNext.childWords(row, first: row.item.node.ref == first))")
                                .appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            HStack(spacing: 4) {
                LastUpdateText(read: read)
                Text(verbatim: "(\(WorkNext.childrenRead))").appText(.fine).foregroundStyle(.secondary)
            }
        }
    }
}
