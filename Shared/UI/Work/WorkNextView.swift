import AgentsKitCore
import SwiftUI

/// Work ▸ Autopilot (#8211, #8276, #10154): the ready issues of one project's folder in the order of
/// `forge/next`, the order Autopilot starts a lane for each in, as the web page
/// (`Web/src/views/WorkNext.tsx`). Each row is one issue: **Starts next**, **Running** with its
/// lane's session, or **Waits: <reason>**. The card on top has the Off switch, the minimum
/// priority and the label filter. No epics and no leads (#10151).
struct WorkNextPage: View {
    let model: any WorkModel
    @State private var choice = WorkNext.choice(WorkRememberedStore.kept(.next))
    @State private var next: DaemonAPI.ForgeNext?
    @State private var rowsHost: MachineRef?
    @State private var autopilot: WorkAutopilotHeld?
    @State private var autopilotReadFailed = false
    @State private var problem: [String] = []
    @State private var reading = false
    @State private var asked = 0
    /// The issue picked in the list (#10460).
    @State private var picked: String?
    @State private var readAt: Date?
    @State private var fromDevice = false
    @State private var generation = 0
    /// The issues whose fix is on its way (#8278): drawn as if it worked, until the next read.
    @State private var pending: Set<String> = []
    /// Why the last fix failed, with its row back as it was.
    @State private var fixProblem: String?
    /// Each machine's forge sources (#8763): which project's folder reads a blocker's repo, for
    /// a link to another project's item. Read in a project's window only.
    @State private var sources: [(host: MachineRef, sources: [DaemonAPI.ForgeSource])] = []
    /// The mode the Autopilot card's control is setting, drawn as set until the machine answers.
    @State private var modeRevision = 0
    @State private var settingMode: DaemonAPI.AutopilotMode?
    /// The label filter the card is setting (#10154), drawn as set until the machine answers.
    @State private var settingLabels: [String]?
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

    /// The window's project (#8763): in a project's window, the page has only its issues and no Project menu.
    private var mine: WorkList.Project? { model.workLists.project }

    private var projects: [WorkList.Project] { mine.map { [$0] } ?? model.workProjects }

    var body: some View {
        let machines = model.forgeMachines
        let rows = WorkNext.labelled(next?.rows ?? [], labels)
        let running = runningLanes(rows)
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
        .workRefresh(reading: reading) { asked += 1 }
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
    private func card(rows: [DaemonAPI.ForgeNextRow], narrow: Bool? = nil) -> some View {
        let status = autopilot?.status
        let next = WorkNext.startsNext(status, rows)
        let card = WorkNext.card(status, starts: rows.first { $0.item.node.ref == next })
            ?? WorkNext.unavailableCard(reading: reading)
        AutopilotCard(card: card, mode: settingMode ?? status?.mode ?? .off, labels: labels,
                      setting: status == nil || settingMode != nil || settingLabels != nil, narrow: narrow ?? self.narrow,
                      act: { act($0, rows: rows, proxy: nil) }, setMode: chooseMode,
                      setLabels: { labels in Task { await setLabels(labels) } })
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
                    PageFirstLoad(.rows, reading: "Reading issues in \(mine?.name ?? "this project")…")
                        .listRowBackground(Color.clear)
                } else if next != nil, rows.isEmpty, running.isEmpty, lines.isEmpty {
                    PageEmpty(WorkNext.emptyTitle, icon: WorkList.Kind.next.sidebarIcon, line: emptyLine)
                } else {
                    issueRows(rows: rows, running: running, proxy: proxy)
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
    /// The Mail layout (#10460): the Autopilot card, then the issues as rows, and the picked issue's page.
    private func macPage(projects: [WorkList.Project], machines: [(id: MachineRef, name: String)],
                         rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                         lines: [String], drawn: Bool) -> some View {
        let status = shownStatus
        let starts = WorkNext.startsNext(status, rows)
        let mailRows = running.map { r in
            let state = WorkNext.State.running(session: r.session)
            let title = r.session.flatMap { model.workSessionTitle($0) }
            return MailListRow(id: r.ref, dot: .unread, name: title ?? "Issue \(WorkNext.number(r.ref))", trailing: state.words,
                               line2: WorkNext.number(r.ref), preview: title.map { "session: “\($0)”" } ?? "")
        } + rows.map { listed in
            let row = shown(listed)
            let state = WorkNext.state(status, row, starts: row.item.node.ref == starts)
            let item = row.item
            let detail = WorkNext.stateDetail(state, row, in: rows, running: running.count, status: status)
            let needsYou = WorkNext.fix(state, row, status: status).map { Self.needsYou($0) } ?? false
            let repo = item.node.ref.replacingOccurrences(of: #"[#!]\d+$"#, with: "", options: .regularExpression)
            let line2 = [WorkList.shortRef(item.node.ref), repo.isEmpty ? nil : WorkList.repoName(repo)].compactMap { $0 } + item.labels.map(\.name)
            return MailListRow(id: item.node.ref, dot: needsYou ? .warning : nil, name: item.title,
                               trailing: WorkWords.priorityWords(item) ?? "",
                               line2: line2.joined(separator: " · "),
                               preview: ([state?.words, detail].compactMap { $0 }).joined(separator: " · "))
        }
        let failed = next == nil && !reading && !lines.isEmpty
        let title: String
        let line: String
        if machines.isEmpty {
            (title, line) = (WorkNext.noMachine, "")
        } else if projects.isEmpty {
            (title, line) = (WorkNext.noProjectTitle, WorkNext.noProject)
        } else if failed {
            (title, line) = (WorkNext.couldNotRead, lines.joined(separator: "\n"))
        } else {
            (title, line) = (WorkNext.emptyTitle, emptyLine)
        }
        return MailListPage(rows: mailRows,
                            problem: next != nil && !reading && !lines.isEmpty ? ([WorkLook.couldNotUpdatePage] + lines).joined(separator: ". ") : nil,
                            isReading: !machines.isEmpty && !projects.isEmpty && next == nil && !failed,
                            emptyTitle: title, emptyLine: line, header: AnyView(cardHeader(rows: rows)),
                            selection: $picked) { ref in
            pickedPage(ref, rows: rows, running: running, status: status, starts: starts)
        }
        .toolbar {
            if mine == nil, projects.count > 1 {
                ToolbarItem {
                    WorkFilterMenu(name: "Project", selection: projectChoice(projects), options: projects.map(\.id),
                                   words: { id in projects.first { $0.id == id }?.name ?? id }, named: true)
                }
                .paperToolbarBackground()
            }
        }
    }

    /// The one thing above the rows: the card, and why the last change failed.
    @ViewBuilder
    private func cardHeader(rows: [DaemonAPI.ForgeNextRow]) -> some View {
        VStack(spacing: Paper.Space.s) {
            card(rows: rows, narrow: true)
            if let fixProblem {
                PaneBanner(tone: .failure, fixProblem) {
                    Button("Dismiss") { self.fixProblem = nil }.buttonStyle(.paper)
                }
            }
        }
        .padding(Paper.Space.s)
    }

    /// The picked issue's page, as Issues shows it, under what Autopilot says of it and its one fix.
    private func pickedPage(_ ref: String, rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                            status: DaemonAPI.AutopilotStatus?, starts: String?) -> some View {
        VStack(spacing: 0) {
            if let r = running.first(where: { $0.ref == ref }) {
                autopilotLine(.running(session: r.session), detail: nil) {
                    if let session = r.session {
                        Button(WorkNext.openSession) { model.openWorkSession(session) }.buttonStyle(.paper).help(WorkNext.sessionHelp)
                    }
                }
            } else if let listed = rows.first(where: { $0.item.node.ref == ref }) {
                let row = shown(listed)
                let state = WorkNext.state(status, row, starts: ref == starts)
                if let state {
                    autopilotLine(state, detail: WorkNext.stateDetail(state, row, in: rows, running: running.count, status: status)) {
                        if let fix = WorkNext.fix(state, row, status: status) {
                            FixButtons(fixes: [fix], room: status?.room, title: model.workSessionTitle,
                                       openSession: model.openWorkSession) { act($0, rows: rows, proxy: nil) }
                        }
                    }
                }
            }
            WorkItemPage(model: model, place: WorkPlace(kind: .issue, ref: ref)).id(ref)
        }
    }

    private func autopilotLine(_ state: WorkNext.State, detail: String?, @ViewBuilder fix: () -> some View) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: Paper.Space.s) {
                Text([state.words, detail].compactMap { $0 }.joined(separator: " · "))
                    .appText(.supporting).foregroundStyle(.secondary).lineLimit(2)
                    .accessibilityLabel("Autopilot, \(state.words)")
                Spacer(minLength: Paper.Space.s)
                fix()
            }
            .padding(.horizontal, Paper.Space.m)
            .padding(.vertical, Paper.Space.s)
            Divider()
        }
    }

    /// A fix the person makes: Autopilot waits for them (orange dot).
    private static func needsYou(_ fix: WorkNext.Fix) -> Bool {
        switch fix {
        case .resume, .takeOffHold, .raiseEstimate: true
        default: false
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

    /// The label filter as drawn (#10154): the one on its way, else the machine's.
    private var labels: [String] { settingLabels ?? autopilot?.status.labels ?? [] }

    private var emptyLine: String { labels.isEmpty ? WorkNext.emptyLine : WorkNext.emptyLabelledLine }

    /// The issues whose lane Autopilot started; a lane the window knows is archived has ended.
    private func runningLanes(_ rows: [DaemonAPI.ForgeNextRow]) -> [DaemonAPI.AutopilotRow] {
        WorkNext.running(autopilot?.status, rows).filter { r in
            r.session.map { model.workSessionState($0) != .archived } ?? false
        }
    }

    private func issueRows(rows: [DaemonAPI.ForgeNextRow], running: [DaemonAPI.AutopilotRow],
                           proxy: ScrollViewProxy) -> some View {
        let status = shownStatus
        let starts = WorkNext.startsNext(status, rows)
        return Section {
            ForEach(running, id: \.ref) { r in
                RunningRow(row: r, place: (running.firstIndex(of: r) ?? 0) + 1,
                           title: r.session.flatMap { model.workSessionTitle($0) }, narrow: narrow,
                           open: { openRef(r.ref) }, session: { r.session.map { model.openWorkSession($0) } })
            }
            ForEach(Array(rows.enumerated()), id: \.element.item.node.ref) { index, listed in
                let ref = listed.item.node.ref
                let row = shown(listed)
                let state = WorkNext.state(status, row, starts: ref == starts)
                let blocker = row.waitsFor?.first
                let other = blocker.flatMap { otherProject($0.ref) }
                let elsewhere = other.flatMap { o in blocker.flatMap { WorkNext.elsewhere(state, o, ref: $0.ref) } }
                IssueRow(row: row, place: running.count + index + 1, state: state,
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
                .modifier(issueActions(row))
                .contextMenu { issueActions(row).menu }
                .id(ref)
            }
        }
    }

    private func issueActions(_ row: DaemonAPI.ForgeNextRow) -> WorkIssueActions {
        let node = row.item.node
        guard node.kind == "issue", row.item.state == "open", !fromDevice,
              let host = rowsHost, model.forgeWrites(on: host) else { return .init() }
        let lower = WorkIssueActions.lower(row.item.priority, held: row.onHold, canSetPriority: true, canHold: true)
        return WorkIssueActions(start: row.onHold ? nil : { Task { await changeIssue(row, on: host, lower: nil) } },
                                lowerTitle: lower?.title, lower: lower.map { step in
            { Task { await changeIssue(row, on: host, lower: step) } }
        })
    }

    @State private var writingIssues: Set<String> = []

    private func changeIssue(_ row: DaemonAPI.ForgeNextRow, on host: MachineRef, lower: WorkIssueActions.Lower?) async {
        let node = row.item.node
        guard writingIssues.insert(node.ref).inserted else { return }
        defer { writingIssues.remove(node.ref) }
        fixProblem = nil
        do {
            if let lower {
                let detail = try await model.forgeItem(node, cursor: nil, on: host)
                let action = lower.title == "Put on hold" ? "hold" : "priority"
                guard detail.item.state == "open", detail.item.onHold != true,
                      detail.item.priority == row.item.priority else { return }
                guard detail.actions?.contains(action) == true else {
                    fixProblem = "This forge does not offer that issue action."
                    return
                }
            }
            switch lower {
            case .hold:
                _ = try await model.forge(DaemonAPI.Method.forgeHold, DaemonAPI.ForgeHoldRequest(node: node, on: true),
                                          returning: DaemonAPI.ForgeDone.self, on: host)
            case let .priority(priority):
                _ = try await model.forge(DaemonAPI.Method.forgePriority, DaemonAPI.ForgePriorityRequest(node: node, priority: priority),
                                          returning: DaemonAPI.ForgeDone.self, on: host)
            case nil:
                fixProblem = try await model.offerIssueStart(node, on: host)
            }
            if lower != nil { asked += 1 }
        } catch {
            fixProblem = WorkList.failureWords(error)
        }
    }

    /// Autopilot's status as drawn: without the rows of the issues whose fix is on its way.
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
        case let .goTo(ref):
            if let proxy, rows.contains(where: { $0.item.node.ref == ref }) {
                withAnimation { proxy.scrollTo(ref, anchor: .center) }
            } else if rows.contains(where: { $0.item.node.ref == ref }) {
                picked = ref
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

    private func projectChoice(_ projects: [WorkList.Project]) -> Binding<String> {
        Binding(get: { choice.project }, set: { id in
            guard id != choice.project else { return }
            choice.project = id
            autopilot = nil
            confirmingMode = nil
            next = nil
            rowsHost = nil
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
        if let node = WorkNext.itemNode(ref), let url = WorkList.url(node) { openURL(url) }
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
            let updated = WorkAutopilotHeld(status: status, folder: held.folder)
            if autopilot?.folder == folder { autopilot = updated }
        } catch {
            fixProblem = "\(WorkNext.cardSetFailed): \(WorkList.failureWords(error))"
        }
        settingMode = nil
        asked += 1
    }

    /// The card's label filter (#10154): `autopilot/set` with the folder's mode and the new list,
    /// drawn as set at once and put back with why when it fails.
    private func setLabels(_ labels: [String]) async {
        guard let held = autopilot, settingMode == nil, settingLabels == nil, labels != (held.status.labels ?? []) else { return }
        modeRevision += 1
        settingLabels = labels
        fixProblem = nil
        do {
            let status = try await model.forge(DaemonAPI.Method.autopilotSet,
                                               DaemonAPI.AutopilotSetRequest(folder: held.folder.url, mode: held.status.mode, labels: labels),
                                               returning: DaemonAPI.AutopilotStatus.self, on: held.folder.host)
            let updated = WorkAutopilotHeld(status: status, folder: held.folder)
            if autopilot?.folder == held.folder { autopilot = updated }
        } catch {
            fixProblem = "\(WorkNext.cardSetFailed): \(WorkList.failureWords(error))"
        }
        settingLabels = nil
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
        let copyKey = [picked.id, "issues"].joined(separator: "|")
        if next == nil, let copy = await model.keptWorkRead(DaemonAPI.ForgeNext.self, .next, copyKey), generation == mine, next == nil {
            next = copy.value
            readAt = copy.at
            fromDevice = true
        }
        guard generation == mine, !Task.isCancelled else { return }
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        // Each pane is drawn when its own read ends (#8271): a slow Autopilot feed does not hold the rows. The blocked
        // view keeps the issues that wait for another, with what they wait for (#8263).
        let revision = modeRevision
        await withTaskGroup(of: Pane.self) { group in
            group.addTask { .rows(await ask(folders, DaemonAPI.ForgeNextRequest(folder: "", blocked: true))) }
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
                    rowsHost = got.host
                    readAt = answer.readAt
                    fromDevice = false
                    if answer.errors?.isEmpty != false { model.keepWork(answer, .next, copyKey) }
                case let .autopilot(held):
                    if settingMode == nil, settingLabels == nil, modeRevision == revision {
                        autopilot = held
                        autopilotReadFailed = held == nil && !folders.isEmpty
                    }
                case let .sources(read):
                    sources = read
                }
            }
        }
    }

    /// One pane's read in a refresh.
    private enum Pane: Sendable {
        case rows((got: DaemonAPI.ForgeNext?, failed: [String], host: MachineRef?))
        case autopilot(WorkAutopilotHeld?)
        case sources([(host: MachineRef, sources: [DaemonAPI.ForgeSource])])
    }

    /// The first folder that answers. Empty rows with forge errors is a failed read, so the rows on screen stay.
    /// `question`'s folder is set to each folder's path in turn.
    private func ask(_ folders: [WorkNext.Folder], _ question: DaemonAPI.ForgeNextRequest) async
        -> (got: DaemonAPI.ForgeNext?, failed: [String], host: MachineRef?) {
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
                    return (got, failed, folder.host)
                }
            } catch {
                failed.append(say(WorkNext.problem(WorkList.failureWords(error))))
            }
        }
        return (nil, failed, nil)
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
            autopilot = WorkAutopilotHeld(status: status, folder: held.folder)
        } catch {
            problem = [WorkList.failureWords(error)]
        }
        asked += 1
    }
}

/// The card has the Off switch, the minimum priority and the label filter (#10154), and offers
/// Resume when Autopilot pauses the folder.
private struct AutopilotCard: View {
    let card: WorkNext.Card
    let mode: DaemonAPI.AutopilotMode
    /// The label filter (#10152): any one of them; empty is every issue.
    let labels: [String]
    /// The control's change is on its way.
    var setting = false
    var narrow = false
    let act: (WorkNext.Fix) -> Void
    let setMode: (DaemonAPI.AutopilotMode) -> Void
    let setLabels: ([String]) -> Void
    /// The slider's step while it moves; nil when it shows `mode`.
    @State private var draft: Int?
    /// The label field's words while they change; nil when it shows `labels`.
    @State private var labelWords: String?
    @FocusState private var labelsFocused: Bool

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
            minimum
            if let link = card.link {
                Button(link.title) { act(link) }.paperLink().help(link.help)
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
        let shown = draft.map { levels[$0] } ?? (mode == .off ? .lowest : mode)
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
                .disabled(setting || mode == .off)
                .help(WorkNext.cardMinimumHelp)
                .accessibilityValue(AutopilotWords.level(shown))
            }
            labelFilter
            if mode != .off {
                Text(AutopilotWords.startsLine(shown, labels: draftLabels))
                    .foregroundStyle(.secondary)
            }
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

    /// The labels as drawn: the field's words while they change.
    private var draftLabels: [String] { labelWords.map(AutopilotWords.labels(from:)) ?? labels }

    /// The label filter (#10154): label names, separated by commas; empty is every issue. Set on
    /// Return or when the field loses focus, so typing is one change.
    private var labelFilter: some View {
        HStack(alignment: .firstTextBaseline, spacing: Paper.Space.s) {
            Text("\(WorkNext.cardLabels):")
            TextField(WorkNext.cardLabels, text: Binding(get: { labelWords ?? AutopilotWords.labelsWords(labels) },
                                                         set: { labelWords = $0 }),
                      prompt: Text(WorkNext.cardLabelsPrompt))
                .labelsHidden()
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .frame(maxWidth: 320)
                .focused($labelsFocused)
                .disabled(setting)
                .help(WorkNext.cardLabelsHelp)
                .accessibilityLabel(WorkNext.cardLabels)
                .accessibilityHint(WorkNext.cardLabelsHelp)
                .onSubmit(commitLabels)
            if !labels.isEmpty {
                Button("Clear labels") {
                    labelWords = nil
                    setLabels([])
                }
                .buttonStyle(.paper)
                .controlSize(.small)
                .disabled(setting)
            }
        }
        .onChange(of: labelsFocused) { _, focused in if !focused { commitLabels() } }
        // The field shows the machine's list once it answers, or again when the change failed.
        .onChange(of: labels) { labelWords = nil }
        .onChange(of: setting) { _, now in if !now, !labelsFocused { labelWords = nil } }
    }

    private func commitLabels() {
        guard let words = labelWords else { return }
        let picked = AutopilotWords.labels(from: words)
        if picked == labels { labelWords = nil } else { setLabels(picked) }
    }
}
/// The cell after a row: its state in semibold with its reason under it, and **Open session**
/// when its lane runs. The buttons are beside the row's own button, not inside it.
private struct StateCell: View {
    let state: WorkNext.State?
    /// The state's words when the row says them its own way ("Waits: blocker", #8763).
    var words: String?
    var detail: String?
    var session: (() -> Void)?

    var body: some View {
        if let state {
            let said = words ?? state.words
            VStack(alignment: .trailing, spacing: 2) {
                Text(said).appText(.supporting).fontWeight(.semibold).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Autopilot, \(said)")
                if let detail {
                    Text(detail).appText(.fine).foregroundStyle(.secondary).multilineTextAlignment(.trailing).lineLimit(1)
                }
                if case .running = state, let session {
                    Button(WorkNext.openSession, action: session)
                        .paperLink()
                        .help(WorkNext.sessionHelp)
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

/// An issue's title and its number beside it: "Checkout v2 #812".
private struct IssueTitle: View {
    let title: String
    let number: String
    var wraps = false
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            let name = title.hasSuffix(number) ? String(title.dropLast(number.count)).trimmingCharacters(in: .whitespaces) : title
            Text.forgeTitle(name).lineLimit(wraps ? nil : 1)
            if !number.isEmpty {
                Text(verbatim: number).foregroundStyle(.secondary).monospacedDigit().fixedSize()
            }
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

/// An issue of `forge/next` (#8763, #8584, #10154): its place, the title and number, the detail
/// line, the state with its reason, and at most one fix. The title opens the issue. Under 860 pt
/// the state goes under the detail line, and the fix stays on the row.
private struct IssueRow<Fixes: View>: View {
    let row: DaemonAPI.ForgeNextRow
    /// Its place on the page: after the running issues, which go first.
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
        let line = WorkWords.issueValues(labels: item.labels, priority: item.priority, name: item.priorityName)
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
                            IssueTitle(title: item.title, number: WorkNext.number(item.node.ref), wraps: narrow)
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

/// An issue whose lane runs (#10154): `forge/next` leaves it out, as its session takes it. Its
/// title is the session's, when the window knows it.
private struct RunningRow: View {
    let row: DaemonAPI.AutopilotRow
    let place: Int
    let title: String?
    var narrow = false
    let open: () -> Void
    let session: () -> Void

    var body: some View {
        let number = WorkNext.number(row.ref)
        let state = WorkNext.State.running(session: row.session)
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
                        IssueTitle(title: title ?? "Issue \(number)", number: number, wraps: narrow)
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
                Button(WorkNext.openSession, action: session).paperLink().help(WorkNext.sessionHelp)
            } else {
                StateCell(state: state, detail: title.map { "session: “\($0)”" }, session: session)
            }
        }
        .padding(.vertical, 2)
    }
}
