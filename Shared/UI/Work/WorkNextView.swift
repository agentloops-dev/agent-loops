import AgentsKitCore
import SwiftUI

/// Work ▸ Autopilot (#8211, #8276): the open epics of one project's folder in the order of `forge/next`
/// with `level: epic`, the order Autopilot starts their leads in, as the web page
/// (`Web/src/views/WorkNext.tsx`). Each row says **Starts next**, **Running** with its lead, or
/// **Waits: <reason>**. An opened row reads that epic's children once, when it opens.
struct WorkNextPage: View {
    let model: any WorkModel
    @State private var choice = WorkNext.choice(WorkRememberedStore.kept(.next))
    @State private var next: DaemonAPI.ForgeNext?
    @State private var autopilot: WorkAutopilotHeld?
    @State private var autopilotReadFailed = false
    @State private var problem: [String] = []
    @State private var reading = false
    @State private var asked = 0
    @State private var readAt: Date?
    @State private var fromDevice = false
    @State private var generation = 0
    /// The opened epics, by ref, and their children: read when the row opens, not on each refresh.
    @State private var opened: [String: Children] = [:]
    /// The epics whose fix is on its way (#8278): drawn as if it worked, until the next read.
    @State private var pending: Set<String> = []
    /// Why the last fix failed, with its row back as it was.
    @State private var fixProblem: String?
    /// The epic Raise estimate… is open for.
    @State private var raising: RaiseAsk?
    /// Each machine's forge sources (#8763): which project's folder reads a blocker's repo, for
    /// a link to another project's item. Read in a project's window only.
    @State private var sources: [(host: MachineRef, sources: [DaemonAPI.ForgeSource])] = []
    /// The mode the Autopilot card's control is setting, drawn as set until the machine answers.
    @State private var modeRevision = 0
    @State private var settingMode: DaemonAPI.AutopilotMode?
    @State private var confirmingMode: (folder: WorkNext.Folder, mode: DaemonAPI.AutopilotMode)?
    @Environment(\.openURL) private var openURL
    @Environment(\.narrowWindow) private var narrowWindow
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.dynamicTypeSize) private var typeSize
    private var narrow: Bool { sizeClass == .compact || typeSize.isAccessibilitySize }
    #else
    private var narrow: Bool { narrowWindow }
    #endif

    /// The window's project (#8763): in a project's window, Next has only its epics and no Project menu.
    private var mine: WorkList.Project? { model.workLists.project }

    private var projects: [WorkList.Project] { mine.map { [$0] } ?? model.workProjects }

    var body: some View {
        let machines = model.forgeMachines
        let rows = next?.rows ?? []
        let running = runningLeads(rows)
        let lines = footerLines
        Group {
            #if os(iOS)
            remoteList(rows: rows, running: running, machines: machines, lines: lines)
                .frame(maxWidth: Paper.Size.readingWidth)
                .frame(maxWidth: .infinity)
            #else
            macPage(projects: projects, machines: machines, rows: rows, running: running, lines: lines, drawn: next != nil)
            #endif
        }
        .heldAlert(AutopilotWords.askTitle,
                   isPresented: Binding(get: { confirmingMode != nil }, set: { if !$0 { confirmingMode = nil } }),
                   presenting: confirmingMode) { request in
            Button(AutopilotWords.turnOn) { Task { await setMode(request.mode, on: request.folder) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text(AutopilotWords.askDetail)
        }
        .refreshAndRaise(reading: reading, raising: $raising, refresh: { asked += 1 }, raise: raise)
        .task(id: loadKey) {
            generation += 1
            await load(generation)
        }
        // An issue, pull request or Autopilot event reads again (#9468), once the forge answer of the last
        // read has aged out; the deadline holds across a burst, which is one read.
        .task(id: model.workChanges) {
            guard model.workChanges > 0 else { return }
            try? await Task.sleep(for: WorkNext.afterChange(readAt: readAt))
            guard !Task.isCancelled else { return }
            asked += 1
        }
        // A fallback for what no event says, such as another machine's forge.
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: WorkNext.refreshEvery)
                guard !Task.isCancelled else { return }
                asked += 1
            }
        }
    }

    @ViewBuilder
    private func card(rows: [DaemonAPI.ForgeNextRow]) -> some View {
        if let held = autopilot {
            let next = WorkNext.startsNext(held.status, rows)
            if let card = WorkNext.card(held.status, starts: rows.first { $0.item.node.ref == next }, log: held.log) {
                AutopilotCard(card: card, mode: settingMode ?? held.status.mode, setting: settingMode != nil,
                              problem: held.activity.problem, narrow: narrow,
                              act: { act($0, rows: rows, proxy: nil) }, setMode: chooseMode,
                              retry: { asked += 1 },
                              activity: { model.showWork(WorkPlace(kind: .autopilot)) })
            }
        }
    }

    #if os(iOS)
    private func remoteList(rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                            machines: [(id: MachineRef, name: String)], lines: [String]) -> some View {
        ScrollViewReader { proxy in
            List {
                card(rows: rows)
                    .listRowBackground(Color.clear)
                if autopilotReadFailed, !reading, !machines.isEmpty {
                    WorkUpdateFailedBanner(title: "Could not read Autopilot", lines: [], read: nil) {
                        Button(WorkLook.tryAgain) { asked += 1 }
                    }
                    .listRowBackground(Color.clear)
                }
                if fixProblem != nil {
                    WorkUpdateFailedBanner(title: "Could not apply the change", lines: [], read: nil) {
                        Button("Dismiss") { self.fixProblem = nil }
                    }
                    .listRowBackground(Color.clear)
                }
                if machines.isEmpty && next == nil {
                    PageEmpty(WorkNext.noMachine, icon: "cloud-off", line: "Connect a machine that reads this project’s work.")
                } else if !lines.isEmpty && !reading {
                    WorkUpdateFailedBanner(title: next == nil ? WorkNext.couldNotRead : WorkLook.couldNotUpdatePage,
                                           lines: [], read: readAt) {
                        Button(WorkLook.tryAgain) { asked += 1 }
                    }
                    .listRowBackground(Color.clear)
                }
                if next == nil, !machines.isEmpty, lines.isEmpty || reading {
                    PageFirstLoad(.rows, reading: "Reading epics in \(mine?.name ?? "this project")…")
                        .listRowBackground(Color.clear)
                } else if next != nil, rows.isEmpty, running.isEmpty, lines.isEmpty {
                    PageEmpty(WorkNext.emptyTitle, icon: WorkList.Kind.next.sidebarIcon,
                              line: WorkNext.emptyLine)
                } else {
                    epicRows(rows: rows, running: running, proxy: proxy)
                }
                if reading, next != nil {
                    PageUpdating()
                } else if let readAt, lines.isEmpty {
                    LastUpdateText(read: readAt)
                }
            }
            .listStyle(.inset)
            .refreshable {
                generation += 1
                await load(generation)
            }
        }
    }
    #else
    private func macPage(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                         rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                         lines: [String], drawn: Bool) -> some View {
        VStack(spacing: 0) {
            if mine == nil { bar(projects) }
            Text(WorkNext.pageLine)
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.top, 6)
            card(rows: rows)
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
            if let fixProblem {
                PaneBanner(tone: .failure, fixProblem) {
                    Button("Dismiss") { self.fixProblem = nil }.buttonStyle(.paper)
                }
                .paneBannerInset()
                .padding(.bottom, 6)
            }
            Divider()
            middle(projects: projects, machines: machines, rows: rows, running: running, lines: lines)
            WorkPageBar(state: footer(projects: projects, machines: machines, drawn: drawn, lines: lines),
                        count: drawn ? WorkLook.pageCount(rows.count + running.count, "epic") : nil,
                        read: drawn ? readAt : nil) { asked += 1 }
        }
    }
    #endif

    private var loadKey: String {
        let hosts = model.forgeMachines.map(\.id.rawValue).joined(separator: ",")
        let projects = self.projects.flatMap { [$0.id] + $0.folders.sorted() }.joined(separator: ",")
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
        ScrollViewReader { proxy in
            List {
                epicRows(rows: rows, running: running, proxy: proxy)
            }
            .listStyle(.inset)
        }
    }

    private func epicRows(rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                          proxy: ScrollViewProxy) -> some View {
        let status = shownStatus
        let starts = WorkNext.startsNext(status, rows)
        return Section {
            ForEach(running, id: \.ref) { r in
                NextFoldRow(ref: r.ref, isOpen: fold(r.ref)) {
                    RunningRow(row: r, place: (running.firstIndex(of: r) ?? 0) + 1,
                               title: r.session.flatMap { model.workSessionTitle($0) }, narrow: narrow,
                               open: { openRef(r.ref) }, lead: { r.session.map { model.openWorkSession($0) } })
                }
                if opened[r.ref] != nil {
                    ChildRows(shown: opened[r.ref], wraps: narrow, open: { open($0) }).padding(.leading, foldIndent)
                }
            }
            ForEach(rows, id: \.item.node.ref) { listed in
                let ref = listed.item.node.ref
                let row = shown(listed)
                NextFoldRow(ref: ref, isOpen: fold(ref)) {
                    let state = WorkNext.state(status, row, starts: ref == starts)
                    let blocker = row.waitsFor?.first
                    let other = blocker.flatMap { otherProject($0.ref) }
                    let elsewhere = other.flatMap { o in blocker.flatMap { WorkNext.elsewhere(state, o, ref: $0.ref) } }
                    EpicRow(row: row, place: running.count + row.place, state: state,
                            words: elsewhere?.words,
                            detail: elsewhere?.detail ?? WorkNext.stateDetail(state, row, in: rows, running: running.count, status: status),
                            blocker: blocker, other: other, narrow: narrow,
                            open: { open(row) }, openOther: { if let blocker, let other { openOther(blocker.ref, other) } }) {
                        // At most one fix a row (#8584).
                        let fix = WorkNext.fix(state, row, status: status, blockerElsewhere: other != nil)
                        FixButtons(fixes: fix.map { [$0] } ?? [], room: status?.room,
                                   title: model.workSessionTitle, openSession: model.openWorkSession) {
                            act($0, rows: rows, proxy: proxy)
                        }
                    }
                }
                .id(ref)
                if opened[ref] != nil {
                    ChildRows(shown: opened[ref], wraps: narrow, open: { open($0) }).padding(.leading, foldIndent)
                }
            }
        }
    }

    /// Autopilot's status as drawn: without the rows of the epics whose fix is on its way.
    private var shownStatus: DaemonAPI.AutopilotStatus? {
        guard var status = autopilot?.status else { return nil }
        if !pending.isEmpty {
            status.rows.removeAll { r in pending.contains { $0 == r.ref || WorkNext.number($0) == r.ref } }
        }
        return status
    }

    /// A row as drawn: off hold while its Take off hold is on its way.
    private func shown(_ row: DaemonAPI.ForgeNextRow) -> DaemonAPI.ForgeNextRow {
        guard pending.contains(row.item.node.ref) else { return row }
        var row = row
        row.onHold = false
        return row
    }

    /// Does a fix (#8278). The ones that write are drawn as done at once, and put back with why
    /// when they fail.
    private func act(_ fix: WorkNext.Fix, rows: [DaemonAPI.ForgeNextRow], proxy: ScrollViewProxy?) {
        switch fix {
        case let .raiseEstimate(ref):
            guard let budget = WorkNext.autopilotRow(autopilot?.status, ref)?.budget else {
                fixProblem = WorkNext.fixFailed(fix, ref: ref, WorkNext.Raise.notPaused)
                return
            }
            let row = rows.first { $0.item.node.ref == ref }
            raising = RaiseAsk(ref: ref, title: row?.item.title ?? "", progress: row?.item.progress, budget: budget)
        case let .goTo(ref):
            if let proxy, rows.contains(where: { $0.item.node.ref == ref }) {
                withAnimation { proxy.scrollTo(ref, anchor: .center) }
            } else {
                openRef(ref)
            }
        case let .takeOffHold(ref):
            guard let row = rows.first(where: { $0.item.node.ref == ref }) else { return }
            Task { await takeOffHold(row) }
        case let .resume(ref):
            Task { await resume(ref) }
        case .turnOn:
            chooseMode(.lowest)
        default:
            WorkNext.open(fix, model: model, folder: autopilot?.folder, openURL: openURL)
        }
    }

    /// **Take off hold**: `forge/hold` off, on the machine whose forge read the rows.
    private func takeOffHold(_ row: DaemonAPI.ForgeNextRow) async {
        let ref = row.item.node.ref
        guard let host = autopilot?.folder.host ?? model.forgeMachines.first?.id else { return }
        pending.insert(ref)
        fixProblem = nil
        do {
            _ = try await model.forge(DaemonAPI.Method.forgeHold, DaemonAPI.ForgeHoldRequest(node: row.item.node, on: false),
                                      returning: DaemonAPI.ForgeDone.self, on: host)
        } catch {
            fixProblem = WorkNext.fixFailed(.takeOffHold(ref: ref), ref: ref, WorkList.failureWords(error))
        }
        pending.remove(ref)
        asked += 1
    }

    /// **Raise and resume**: the epic's new estimate (#8277), then, when it resumes the epic,
    /// `autopilot/resume`, so the row does not wait for the next run.
    private func raise(_ ask: RaiseAsk, _ dollars: Double, _ hours: Double) async {
        guard let held = autopilot else { return }
        pending.insert(ask.ref)
        fixProblem = nil
        do {
            if let after = try await held.raise(ask, dollars: dollars, hours: hours, model: model) { autopilot = after }
        } catch {
            fixProblem = WorkNext.fixFailed(.raiseEstimate(ref: ask.ref), ref: ask.ref, WorkList.failureWords(error))
        }
        pending.remove(ask.ref)
        asked += 1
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
            autopilot = nil
            confirmingMode = nil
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

    /// The project of another window that reads `ref`'s repo (#8763); nil when it is this window's.
    private func otherProject(_ ref: String) -> WorkNext.OtherProject? {
        WorkNext.otherProject(ref, mine: mine, projects: model.workLinkProjects, sources: sources)
    }

    /// Another project's item opens that project's window at it (#8763), never this one. With that
    /// window not known yet, its page on the forge.
    private func openOther(_ ref: String, _ other: WorkNext.OtherProject) {
        let key = FolderKey(host: other.host, folder: URL(filePath: other.path, directoryHint: .isDirectory))
        if model.openOutside(.projectWindow(key, WorkPlace(kind: .issue, ref: ref))) { return }
        if let node = WorkNext.epicNode(ref), let url = WorkList.url(node) { openURL(url) }
    }

    private func chooseMode(_ mode: DaemonAPI.AutopilotMode) {
        guard let held = autopilot, held.status.mode != mode, settingMode == nil else { return }
        if AutopilotWords.needsConfirm(from: held.status.mode, to: mode) {
            confirmingMode = (held.folder, mode)
        } else {
            Task { await setMode(mode, on: held.folder) }
        }
    }

    /// The Autopilot card's control (#8763): `autopilot/set` on the folder Autopilot was read
    /// from, drawn as set at once and put back with why when it fails.
    private func setMode(_ mode: DaemonAPI.AutopilotMode, on folder: WorkNext.Folder) async {
        guard let held = autopilot, held.folder == folder, held.status.mode != mode, settingMode == nil else { return }
        modeRevision += 1
        settingMode = mode
        fixProblem = nil
        do {
            let status = try await model.forge(DaemonAPI.Method.autopilotSet,
                                               DaemonAPI.AutopilotSetRequest(folder: held.folder.url, mode: mode),
                                               returning: DaemonAPI.AutopilotStatus.self, on: held.folder.host)
            let updated = await WorkAutopilotHeld(status: status, folder: held.folder).withLog(model, keeping: held)
            if autopilot?.folder == folder { autopilot = updated }
        } catch {
            fixProblem = "\(WorkNext.cardSetFailed): \(WorkList.failureWords(error))"
        }
        settingMode = nil
        asked += 1
    }

    /// Each forge machine's sources (#8763): no forge call. A machine that does not answer has none.
    private func askSources(_ hosts: [MachineRef], project: String? = nil) async -> [(host: MachineRef, sources: [DaemonAPI.ForgeSource])] {
        var out: [(host: MachineRef, sources: [DaemonAPI.ForgeSource])] = []
        let scope: JSONValue = .object(project.map { ["project": .string($0)] } ?? [:])
        for host in hosts {
            guard !Task.isCancelled else { break }
            guard let got = try? await model.forge(DaemonAPI.Method.forgeSources, scope,
                                                   returning: DaemonAPI.ForgeSources.self, on: host) else { continue }
            out.append((host, got.sources))
        }
        return out
    }

    private func load(_ mine: Int) async {
        let projects = self.projects
        let picked = self.mine ?? projects.first { $0.id == choice.project } ?? projects.first
        if self.mine == nil, let picked, choice.project != picked.id {
            choice.project = picked.id
            autopilot = nil
            confirmingMode = nil
            remember()
            return
        }
        guard generation == mine, !Task.isCancelled else { return }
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
        guard generation == mine, !Task.isCancelled else { return }
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        // Each pane is drawn when its own read ends (#8271): a slow Autopilot feed does not hold the rows. The blocked
        // view keeps the epics that wait for another, with what they wait for (#8263).
        let revision = modeRevision
        await withTaskGroup(of: Pane.self) { group in
            group.addTask { .rows(await ask(folders, DaemonAPI.ForgeNextRequest(folder: "", level: "epic", blocked: true))) }
            let last = autopilot
            group.addTask { .autopilot(await askAutopilot(folders, keeping: last)) }
            #if os(iOS)
            if model.workLinkProjects.count > 1 {
                let hosts = model.forgeMachines.map(\.id)
                group.addTask { .sources(await askSources(hosts, project: picked.scope)) }
            }
            #else
            if self.mine != nil {
                let hosts = model.forgeMachines.map(\.id)
                group.addTask { .sources(await askSources(hosts)) }
            }
            #endif
            for await pane in group {
                guard generation == mine, !Task.isCancelled else {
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
                    if settingMode == nil, modeRevision == revision {
                        autopilot = held
                        autopilotReadFailed = held == nil && !folders.isEmpty
                    }
                case let .sources(read):
                    sources = read
                }
            }
        }
    }

    /// An opened epic's children, in the order its lead takes them, each ready or with what it waits for.
    private func readChildren(_ ref: String) async {
        let projects = self.projects
        let picked = mine ?? projects.first { $0.id == choice.project } ?? projects.first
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
        case sources([(host: MachineRef, sources: [DaemonAPI.ForgeSource])])
    }

    /// The first folder that answers. Empty rows with forge errors is a failed read, so the rows on screen stay.
    /// `question`'s folder is set to each folder's path in turn.
    private func ask(_ folders: [WorkNext.Folder], _ question: DaemonAPI.ForgeNextRequest) async
        -> (got: DaemonAPI.ForgeNext?, failed: [String]) {
        var failed: [String] = []
        let names = Dictionary(uniqueKeysWithValues: model.forgeMachines.map { ($0.id, $0.name) })
        for folder in folders {
            guard !Task.isCancelled else { break }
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

    private func askAutopilot(_ folders: [WorkNext.Folder], keeping last: WorkAutopilotHeld?) async -> WorkAutopilotHeld? {
        await WorkAutopilotHeld.ask(model, folders, keeping: last)
    }

    private func resume(_ ref: String) async {
        guard let held = autopilot else { return }
        do {
            let status = try await model.forge(DaemonAPI.Method.autopilotResume,
                                               DaemonAPI.AutopilotResumeRequest(folder: held.folder.url, ref: ref),
                                               returning: DaemonAPI.AutopilotStatus.self, on: held.folder.host)
            autopilot = await WorkAutopilotHeld(status: status, folder: held.folder).withLog(model, keeping: held)
        } catch {
            problem = [WorkList.failureWords(error)]
        }
        asked += 1
    }
}

/// The card has mode controls and offers Resume when Autopilot pauses an epic.
private struct AutopilotCard: View {
    let card: WorkNext.Card
    let mode: DaemonAPI.AutopilotMode
    /// The control's change is on its way.
    var setting = false
    /// Why the last read of the activity failed (#8274): the last read stays, with this and Try Again.
    var problem: String?
    var narrow = false
    let act: (WorkNext.Fix) -> Void
    let setMode: (DaemonAPI.AutopilotMode) -> Void
    /// The slider's step while it moves; nil when it shows `mode`.
    @State private var draft: Int?
    let retry: () -> Void
    let activity: () -> Void

    #if os(iOS)
    @Environment(\.dynamicTypeSize) private var typeSize
    private var modeMenu: Bool { typeSize.isAccessibilitySize }
    #else
    private var modeMenu: Bool { narrow }
    #endif

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Paper.Radius.card)
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            #if os(iOS)
            heading
            #else
            HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
                heading
                Spacer(minLength: Paper.Space.s)
                trailing
            }
            #endif
            Text(card.line)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            #if os(iOS)
            trailing
            #endif
            if mode != .off {
                minimum
            }
            let actionsLayout = narrow
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
                : AnyLayout(HStackLayout(spacing: Paper.Space.m))
            actionsLayout {
                if let link = card.link {
                    Button(link.title) { act(link) }.paperLink().help(link.help)
                }
                if card.kind != .off {
                    Button(WorkNext.cardActivity, action: activity).paperLink().help("Open Work ▸ Autopilot activity")
                }
                if let problem {
                    Text(WorkNext.activityNotUpdated)
                        .foregroundStyle(StateTint.warning.style(or: .primary))
                        .lineLimit(1)
                        .help(problem)
                    Button(WorkLook.tryAgain, action: retry).paperLink()
                }
            }
        }
        .appText(.supporting)
        .padding(Paper.Space.m)
        .padding(.leading, card.kind == .paused ? 3 : 0)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.raised, in: shape)
        .overlay(shape.strokeBorder(Paper.rule, lineWidth: 1))
        .paperEdge(card.kind == .paused ? StateTint.warning.color : nil, cornerRadius: Paper.Radius.card)
        .accessibilityElement(children: .contain)
        .accessibilityAddTraits(.updatesFrequently)
    }

    private var heading: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Image(icon: card.kind == .paused ? "pause.circle" : "bolt")
                .foregroundStyle(card.kind == .paused ? StateTint.warning.style(or: .secondary) : AnyShapeStyle(.secondary))
                .accessibilityHidden(true)
            Text(card.head).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
        }
    }

    @ViewBuilder
    private var trailing: some View {
        #if os(iOS)
        let layout = modeMenu
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
            : AnyLayout(HStackLayout(spacing: Paper.Space.s))
        #else
        let layout = HStackLayout(spacing: Paper.Space.s)
        #endif
        layout {
            if card.kind == .paused, let action = card.action {
                Button(action.title) { act(action) }
                    .buttonStyle(.paper)
                    .controlSize(.small)
                    .help(action.help)
            }
            Toggle(AutopilotWords.title, isOn: Binding(get: { mode != .off }, set: { setMode($0 ? .lowest : .off) }))
                .toggleStyle(.switch)
                .labelsHidden()
                .controlSize(.small)
                .disabled(setting)
                .help(WorkNext.cardModeHelp)
                .accessibilityHint("Off: Autopilot starts nothing. Running sessions continue.")
        }
    }

    /// The minimum priority (#8978): six steps from Urgent to Lowest, set when the slider stops
    /// moving, with what Autopilot starts under it.
    private var minimum: some View {
        let levels = AutopilotWords.levels
        let shown = draft.map { levels[$0] } ?? mode
        let step = Binding<Double>(
            get: { Double(draft ?? levels.firstIndex(of: mode) ?? levels.count - 1) },
            set: { draft = min(levels.count - 1, max(0, Int($0.rounded()))) })
        return VStack(alignment: .leading, spacing: Paper.Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
                Text("\(AutopilotWords.minimum): \(AutopilotWords.level(shown))")
                Slider(value: step, in: 0...Double(levels.count - 1), step: 1) {
                    Text(AutopilotWords.minimum)
                } minimumValueLabel: {
                    Text(AutopilotWords.level(levels[0])).foregroundStyle(.secondary)
                } maximumValueLabel: {
                    Text(AutopilotWords.level(levels[levels.count - 1])).foregroundStyle(.secondary)
                }
                .labelsHidden()
                .controlSize(.small)
                .frame(maxWidth: 320)
                .disabled(setting)
                .help(WorkNext.cardMinimumHelp)
                .accessibilityValue(AutopilotWords.level(shown))
            }
            Text(AutopilotWords.startsLine(shown))
                .foregroundStyle(.secondary)
        }
        // One autopilot/set when the value rests, so a drag or a run of arrow keys is one change.
        .task(id: draft) {
            guard let index = draft else { return }
            try? await Task.sleep(for: .milliseconds(400))
            guard !Task.isCancelled else { return }
            if levels[index] == mode { draft = nil } else { setMode(levels[index]) }
        }
        // The step stays where it was let go until the change lands, or goes back when it fails.
        .onChange(of: mode) { draft = nil }
        .onChange(of: setting) { _, now in if !now { draft = nil } }
    }
}
/// How far an opened row's children sit in: the fold's width and its gap.
#if os(iOS)
private let foldIndent: CGFloat = 48
#else
private let foldIndent: CGFloat = 20
#endif

/// A row of Next with a fold button of its own (#8287). A `DisclosureGroup`'s label is one
/// heading on the Mac, which swallows the buttons in it; here the fold, the row's open button and
/// the Fix column's buttons (Resume, Open lead and the others) are each an element VoiceOver can
/// find and press. The children are the list's rows under it, when it is open.
private struct NextFoldRow<Content: View>: View {
    let ref: String
    @Binding var isOpen: Bool
    @ViewBuilder let content: () -> Content

    var body: some View {
        HStack(alignment: .top, spacing: 4) {
            Button { isOpen.toggle() } label: {
                // One label, from the Label's title: a second one stacked on it crashes AppKit.
                Label {
                    Text(WorkNext.foldLabel(open: isOpen, ref: ref))
                } icon: {
                    Image(icon: "chevron.right")
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                }
                .labelStyle(.iconOnly)
                #if os(iOS)
                .frame(width: 44, height: 44)
                #else
                .frame(width: 16, height: 20)
                #endif
                .contentShape(Rectangle())
            }
            .paperRowButton()
            .help(WorkNext.childrenTitle)
            .accessibilityValue(isOpen ? "open" : "folded")
            content()
        }
        .accessibilityElement(children: .contain)
    }
}

/// An opened epic's children: being read, read, or why they could not be.
private enum Children: Equatable {
    case reading
    case rows([DaemonAPI.ForgeNextRow], Date)
    case failed(String)
}

/// The cell after a row: its state in semibold with its reason under it, and **Open lead** when
/// it runs. The buttons are beside the row's own button, not inside it.
private struct StateCell: View {
    let state: WorkNext.State?
    /// The state's words when the row says them its own way ("Waits: blocker", #8763).
    var words: String?
    var detail: String?
    var lead: (() -> Void)?

    var body: some View {
        if let state {
            let said = words ?? state.words
            VStack(alignment: .trailing, spacing: 2) {
                Text(said).appText(.supporting).fontWeight(.semibold).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Autopilot, \(said)")
                if let detail {
                    Text(detail).appText(.fine).foregroundStyle(.secondary).multilineTextAlignment(.trailing).lineLimit(1)
                }
                if case .running = state, let lead {
                    Button(WorkNext.openLead, action: lead)
                        .paperLink()
                        .help(WorkNext.leadHelp)
                }
            }
            .fixedSize()
        }
    }
}

/// The place number of a row: where Autopilot takes it.
private struct PlaceNumber: View {
    let place: Int
    var body: some View {
        Text(verbatim: "\(place)")
            .appText(.supporting)
            .monospacedDigit()
            .foregroundStyle(.secondary)
            .frame(width: 28, alignment: .trailing)
            .help(WorkNext.placeHelp)
            .accessibilityLabel("Place \(place)")
    }
}

/// An epic's title and its number beside it: "Checkout v2 #812".
private struct EpicTitle: View {
    let title: String
    let number: String
    var wraps = false
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            Text.forgeTitle(title).lineLimit(wraps ? nil : 1)
            Text(verbatim: number).foregroundStyle(.secondary).monospacedDigit().fixedSize()
        }
    }
}

/// A link to another project's item (#8763): accent words with ↗ and a help tag that names the
/// project. A press opens that project's window at the item.
private struct OtherProjectLink: View {
    let ref: String
    let title: String
    let other: WorkNext.OtherProject
    let open: () -> Void

    var body: some View {
        #if os(iOS)
        Button(action: open) {
            Text(verbatim: "\(other.words(ref)) ↗")
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
                .frame(minHeight: Paper.Size.hit, alignment: .leading)
                .contentShape(Rectangle())
        }
        .paperLink()
        .appText(.fine)
        .accessibilityLabel("\(other.words(ref)), in the project \(other.name)")
        .accessibilityHint("Switches to the \(other.name) project")
        #else
        HStack(spacing: 0) {
            Text(verbatim: "blocked by ").foregroundStyle(.secondary)
            Button(action: open) {
                Text(verbatim: "\(other.words(ref)) ↗")
            }
            .paperLink()
            .help(other.help(ref, title: title))
            .accessibilityLabel("\(other.words(ref)), in the project \(other.name)")
            .accessibilityHint("Opens the \(other.name) window")
        }
        .appText(.fine)
        .lineLimit(1)
        #endif
    }
}

/// An epic of `forge/next` (#8763, #8584): its place, the title and number, the detail line,
/// the state with its reason, and at most one fix. The title opens the epic. Under 860 pt the
/// state goes under the detail line, and the fix stays on the row.
private struct EpicRow<Fixes: View>: View {
    let row: DaemonAPI.ForgeNextRow
    /// Its place on the page: after the running epics, which go first.
    let place: Int
    let state: WorkNext.State?
    var words: String?
    let detail: String?
    /// The first blocker, and its project when that is another window's.
    var blocker: DaemonAPI.ForgeNextWait?
    var other: WorkNext.OtherProject?
    var narrow = false
    let open: () -> Void
    var openOther: () -> Void = {}
    /// The one fix (#8278, #8584).
    @ViewBuilder let fixes: () -> Fixes

    var body: some View {
        let item = row.item
        let line = WorkNext.detailLine(row)
        let layout = narrow
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
            : AnyLayout(HStackLayout(alignment: .top, spacing: 8))
        layout {
            VStack(alignment: .leading, spacing: 2) {
                Button(action: open) {
                    HStack(alignment: .top, spacing: 8) {
                        #if os(macOS)
                        PlaceNumber(place: place)
                        #endif
                        VStack(alignment: .leading, spacing: 2) {
                            EpicTitle(title: item.title, number: WorkNext.number(item.node.ref), wraps: narrow)
                            if !line.isEmpty {
                                Text(line).appText(.fine).foregroundStyle(.secondary).lineLimit(narrow ? nil : 1)
                            }
                            if narrow, let state {
                                Text(words ?? state.words).appText(.fine).fontWeight(.semibold)
                                if let detail {
                                    Text(detail).appText(.fine).foregroundStyle(.secondary)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        #if os(iOS)
                        PlaceNumber(place: place)
                        #endif
                    }
                    .contentShape(Rectangle())
                }
                .paperRowButton()
                if let blocker, let other {
                    OtherProjectLink(ref: blocker.ref, title: blocker.title, other: other, open: openOther)
                        .padding(.leading, 36)
                }
            }
            if !narrow {
                StateCell(state: state, words: words, detail: detail)
            }
            fixes()
        }
        .padding(.vertical, 2)
    }
}

/// An epic whose lead runs: `forge/next` leaves it out, as its lead takes it. Its title is the
/// lead session's, when the window knows it.
private struct RunningRow: View {
    let row: DaemonAPI.AutopilotRow
    let place: Int
    let title: String?
    var narrow = false
    let open: () -> Void
    let lead: () -> Void

    var body: some View {
        let number = WorkNext.number(row.ref)
        let state = WorkNext.State.running(lead: row.session)
        let layout = narrow
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.s))
            : AnyLayout(HStackLayout(alignment: .top, spacing: 8))
        layout {
            Button(action: open) {
                HStack(alignment: .top, spacing: 8) {
                    #if os(macOS)
                    PlaceNumber(place: place)
                    #endif
                    VStack(alignment: .leading, spacing: 2) {
                        EpicTitle(title: title ?? "Epic \(number)", number: number, wraps: narrow)
                        if narrow {
                            Text(state.words).appText(.fine).fontWeight(.semibold)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    #if os(iOS)
                    PlaceNumber(place: place)
                    #endif
                }
                .contentShape(Rectangle())
            }
            .paperRowButton()
            if narrow {
                Button(WorkNext.openLead, action: lead).paperLink().help(WorkNext.leadHelp)
            } else {
                StateCell(state: state, detail: title.map { "lead: “\($0)”" }, lead: lead)
            }
        }
        .padding(.vertical, 2)
    }
}

/// An opened epic's children, in the order its lead takes them, each Ready or with what it waits for.
private struct ChildRows: View {
    let shown: Children?
    let wraps: Bool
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
                                Text.forgeTitle(row.item.title).lineLimit(wraps ? nil : 1)
                                if let chip = WorkPriorityChip(row.item) { chip }
                            }
                            Text(verbatim: "\(WorkNext.number(row.item.node.ref)) · \(WorkNext.childWords(row, first: row.item.node.ref == first))")
                                .appText(.fine).foregroundStyle(.secondary).lineLimit(wraps ? nil : 1)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .contentShape(Rectangle())
                }
                .paperRowButton()
            }
            HStack(spacing: 4) {
                LastUpdateText(read: read)
                Text(verbatim: "(\(WorkNext.childrenRead))").appText(.fine).foregroundStyle(.secondary)
            }
        }
    }
}
