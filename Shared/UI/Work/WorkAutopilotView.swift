import AgentsKitCore
import SwiftUI

/// Autopilot's answer for a project's folder, and the folder **Resume** writes to (#5905), with the
/// activity log (#8185) and when it was read. Work ▸ Next and Work ▸ Autopilot activity read it.
struct WorkAutopilotHeld: Equatable {
    var status: DaemonAPI.AutopilotStatus
    var folder: WorkNext.Folder
    /// The activity log, when it was read, and why the last read failed (#8274).
    var activity = WorkNext.ActivityLog()
    var log: DaemonAPI.AutopilotLog? { activity.log }
    var logRead: Date? { activity.read }

    /// The folder whose Autopilot is not off, else the first that answers. When none answers, `last`
    /// stays with why (#8274), if it is one of these folders; else nil: the pages do not depend on it.
    static func ask(_ model: any WorkModel, _ folders: [WorkNext.Folder], keeping last: WorkAutopilotHeld? = nil) async
        -> WorkAutopilotHeld? {
        var first: WorkAutopilotHeld?
        var why: String?
        for folder in folders {
            do {
                let status = try await model.forge(DaemonAPI.Method.autopilotStatus,
                                                   DaemonAPI.AutopilotRequest(folder: folder.url),
                                                   returning: DaemonAPI.AutopilotStatus.self, on: folder.host)
                let held = WorkAutopilotHeld(status: status, folder: folder)
                if status.mode != .off { return await held.withLog(model, keeping: last) }
                if first == nil { first = held }
            } catch {
                why = why ?? WorkList.failureWords(error)
                continue
            }
        }
        if let first { return await first.withLog(model, keeping: last) }
        guard var last, folders.contains(last.folder) else { return nil }
        last.activity.problem = why ?? WorkNext.activityNotRead
        return last
    }

    /// The same, with the folder's activity log. A failed read keeps `last`'s log of the same folder and
    /// its time, with why; an older daemon has none (#8274).
    func withLog(_ model: any WorkModel, keeping last: WorkAutopilotHeld? = nil) async -> WorkAutopilotHeld {
        var held = self
        let answer: WorkNext.ActivityAnswer
        do {
            answer = try await .log(model.forge(DaemonAPI.Method.autopilotLog,
                                                DaemonAPI.AutopilotRequest(folder: folder.url),
                                                returning: DaemonAPI.AutopilotLog.self, on: folder.host))
        } catch let error as JSONRPCError where error.isMethodNotFound {
            answer = .missing
        } catch {
            answer = .failed(WorkList.failureWords(error))
        }
        held.activity = WorkNext.activityLog(answer, last: last?.folder == folder ? last?.activity : nil)
        return held
    }
}

/// Work ▸ Autopilot activity (#8276, wireframes v2): what Autopilot started, paused, resumed or
/// skipped on each run, and why, newest first, with filters by kind and by epic. The web page is
/// `Web/src/views/WorkAutopilot.tsx`. Next's summary line opens it.
struct WorkAutopilotPage: View {
    let model: any WorkModel
    @State private var project = WorkNext.choice(WorkRememberedStore.kept(.next)).project
    @State private var kind = WorkNext.ActivityKind.all
    @State private var epic = ""
    @State private var held: WorkAutopilotHeld?
    @State private var reading = false
    @State private var read = false
    @State private var asked = 0
    /// The epic Raise estimate… is open for (#8278), and why the last raise failed.
    @State private var raising: RaiseAsk?
    @State private var fixProblem: String?
    @Environment(\.openURL) private var openURL

    /// The window's project (#8764, epic #8761): in a project's window, only its Autopilot, with no Project menu.
    private var projects: [WorkList.Project] { model.workLists.project.map { [$0] } ?? model.workProjects }

    var body: some View {
        let projects = self.projects
        let entries = held?.log?.entries ?? []
        let shown = WorkNext.filtered(entries, kind: kind, epic: epic)
        VStack(spacing: 0) {
            bar(projects, epics: WorkNext.activityEpics(entries))
            if let fixProblem {
                PaneBanner(tone: .failure, fixProblem) {
                    Button("Dismiss") { self.fixProblem = nil }.buttonStyle(.paper)
                }
                .paneBannerInset()
                .padding(.bottom, 6)
            }
            Divider()
            middle(projects: projects, shown: shown)
            WorkPageBar(state: footer(projects), count: held?.log != nil ? WorkLook.pageCount(shown.count, "row") : nil,
                        read: held?.logRead) { asked += 1 }
        }
        .refreshAndRaise(reading: reading, raising: $raising, refresh: { asked += 1 }, raise: raise)
        .task(id: "\(asked) \(project) \(model.forgeMachines.map(\.id.rawValue).joined(separator: ","))") { await load() }
        // An Autopilot run, or an issue or pull request it acts on, reads again (#9468). The log is the
        // machine's own file, so only a moment's wait, which makes a burst one read.
        .task(id: model.workChanges) {
            guard model.workChanges > 0 else { return }
            try? await Task.sleep(for: WorkNext.afterChange(readAt: nil))
            guard !Task.isCancelled else { return }
            asked += 1
        }
        // A fallback for what no event says, such as another machine's Autopilot.
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: WorkNext.refreshEvery)
                guard !Task.isCancelled else { return }
                asked += 1
            }
        }
    }

    private func footer(_ projects: [WorkList.Project]) -> WorkLook.FooterState {
        guard !model.forgeMachines.isEmpty, !projects.isEmpty else { return .none }
        // A failed read says so with Try again; the log on screen stays, with its own time (#8274).
        let lines = held?.activity.problem.map { [$0] } ?? (read && held == nil && !reading ? [WorkNext.activityNotRead] : [])
        return WorkLook.pageFooterState(drawn: held?.log != nil, reading: reading, fromDevice: false, lines: lines)
    }

    private func bar(_ projects: [WorkList.Project], epics: [String]) -> some View {
        HStack(spacing: 14) {
            if projects.count > 1 {
                WorkFilterMenu(name: "Project", selection: $project, options: projects.map(\.id),
                               words: { id in projects.first { $0.id == id }?.name ?? id }, named: true)
            }
            Picker("Kind", selection: $kind) {
                ForEach(WorkNext.ActivityKind.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .fixedSize()
            .accessibilityLabel("Kind")
            if !epics.isEmpty || !epic.isEmpty {
                WorkFilterMenu(name: "Epic", selection: $epic, options: epics.contains(epic) || epic.isEmpty ? epics : epics + [epic],
                               words: { WorkNext.number($0) }, any: "")
            }
            Spacer(minLength: 0)
            // Which runs, newest first (#8764): the approved bar's trailing words.
            Text(WorkNext.activityBarWords)
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
                .lineLimit(1)
                .help(WorkNext.activityPageLine)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }

    @ViewBuilder
    private func middle(projects: [WorkList.Project], shown: [DaemonAPI.AutopilotLogEntry]) -> some View {
        if model.forgeMachines.isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.autopilot.sidebarIcon, title: WorkNext.noMachine)
        } else if projects.isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.autopilot.sidebarIcon, title: WorkNext.noProjectTitle, line: WorkNext.noProject)
        } else if held?.log == nil {
            if reading || !read {
                List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
            } else if held?.activity.missing == true {
                WorkEmptyState(symbol: WorkList.Kind.autopilot.sidebarIcon, title: WorkNext.activityMissing)
            } else {
                // A failed read, not an empty log nor an older machine (#8274).
                WorkEmptyState(symbol: "exclamationmark.triangle", title: WorkNext.activityNotRead,
                               line: held?.activity.problem, action: (WorkLook.tryAgain, { asked += 1 }))
            }
        } else if held?.log?.entries.isEmpty == true {
            WorkEmptyState(symbol: WorkList.Kind.autopilot.sidebarIcon, title: AutopilotWords.never)
        } else if shown.isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.autopilot.sidebarIcon, title: WorkNext.activityEmpty)
        } else {
            Table(shown.indices.map { ActivityItem(index: $0, entry: shown[$0]) }) {
                TableColumn("When") { item in
                    Text(LastUpdate.age(since: item.entry.at)).foregroundStyle(.secondary)
                        .help(WorkNext.clock(item.entry.at))
                }
                .width(min: 70, ideal: 90, max: 120)
                TableColumn("What") { item in
                    if item.entry.kind == .skipped {
                        let count = item.entry.count ?? 1
                        if count == 1 {
                            Text("Skipped · 1 run")
                        } else {
                            Text("Skipped · \(count) runs")
                        }
                    } else {
                        Text(WorkNext.activityWhat(item.entry)).fontWeight(.semibold)
                    }
                }
                .width(min: 120, ideal: 130, max: 170)
                TableColumn("Epic") { item in
                    let words = WorkNext.activityItem(item.entry)
                    if let ref = item.entry.ref, words != "main", !words.isEmpty {
                        Button(words) { model.showWork(WorkPlace(kind: .issue, ref: ref)) }
                            .paperLink()
                    } else if words.isEmpty {
                        // A run that names no epic (#8764): a dash, as the approved rows draw it.
                        Text(WorkNext.activityNoEpic).foregroundStyle(Paper.tertiary)
                            .accessibilityLabel(WorkNext.activityNoEpicSpoken)
                    } else {
                        Text(words)
                    }
                }
                .width(min: 60, ideal: 90, max: 140)
                TableColumn("Why") { item in
                    HStack(spacing: 8) {
                        Text(WorkNext.activityWhy(item.entry)).lineLimit(2)
                        // The same fix as on Next (wireframes v2, #8278), else the session it started.
                        if let fix = WorkNext.activityFix(item.entry, status: held?.status) {
                            FixButtons(fixes: [fix], room: held?.status.room, title: model.workSessionTitle,
                                       openSession: openSession, prominent: false, act: act)
                        } else if let session = item.entry.session, model.workSessionState(session) != nil {
                            // Only a session this app has (#8273): the web leaves the link out the same way.
                            Button(WorkNext.sessionTitle) { openSession(session) }
                                .paperLink()
                                .help("Open the session Autopilot started")
                        }
                    }
                }
            }
        }
    }

    /// A session's chat, when this app still has it; else Work stays open and says why (#8273).
    private func openSession(_ id: UUID) {
        guard model.workSessionState(id) != nil else {
            fixProblem = WorkNext.sessionGone
            return
        }
        model.openWorkSession(id)
    }

    /// A line's fix: Raise estimate… opens its sheet; the rest open a place.
    private func act(_ fix: WorkNext.Fix) {
        if case let .raiseEstimate(ref) = fix {
            guard let budget = WorkNext.autopilotRow(held?.status, ref)?.budget else { return }
            raising = RaiseAsk(ref: ref, title: "", progress: nil, budget: budget)
            return
        }
        switch fix {
        case let .openFixMain(id), let .lastLead(id), let .openLead(id): openSession(id)
        default: WorkNext.open(fix, model: model, folder: held?.folder, openURL: openURL)
        }
    }

    private func raise(_ ask: RaiseAsk, _ dollars: Double, _ hours: Double) async {
        guard let held else { return }
        fixProblem = nil
        do {
            if let after = try await held.raise(ask, dollars: dollars, hours: hours, model: model) { self.held = after }
        } catch {
            fixProblem = WorkNext.fixFailed(.raiseEstimate(ref: ask.ref), ref: ask.ref, WorkList.failureWords(error))
        }
        asked += 1
    }

    private func load() async {
        let projects = self.projects
        guard let picked = projects.first(where: { $0.id == project }) ?? projects.first else { return }
        if project != picked.id { project = picked.id }
        reading = true
        defer {
            reading = false
            read = true
        }
        let folders = WorkNext.folders(picked, hosts: model.forgeMachines.map(\.id))
        if let got = await WorkAutopilotHeld.ask(model, folders, keeping: held), !Task.isCancelled {
            held = got
        }
    }
}

/// A row of the table: its place in the list, which keeps two lines of one run apart.
private struct ActivityItem: Identifiable {
    let index: Int
    let entry: DaemonAPI.AutopilotLogEntry
    var id: Int { index }
}
