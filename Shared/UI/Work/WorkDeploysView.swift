import AgentsKitCore
import SwiftUI

/// Work ▸ Deploys's state (#5270), kept by the model while the app runs, so Back from a
/// release's page finds the page as it was left.
@MainActor
@Observable
final class WorkDeploysState {
    /// The window's project (#8766): only the components of its repos, read from the machines it has a folder on.
    /// Nil for the app's own Work, which reads every machine's.
    var project: WorkList.Project? {
        didSet { if project != oldValue { asked += 1 } }
    }
    var targets: [DaemonAPI.DeployTargetNow]?
    /// The machine each target was read from, by `WorkDeploys.key`: Try Again asks it (#8766).
    var readOn: [String: MachineRef] = [:]
    var problem: String?
    var reading = false
    var asked = 0
    /// Find in the new main window's toolbar (#10013): the targets with every word; the read is not asked again.
    var find = ""
    private var loadID = UUID()
    /// When what is on screen was read (#5139): this device's copy's time, or the last read.
    var read: Date?
    /// What is on screen came from this device's copy (#4930), until the machines answer.
    var fromDevice = false

    init(project: WorkList.Project? = nil) {
        self.project = project
    }

    /// This device's copy of the page, one for each project.
    private var kept: String { project.map { "project:\($0.id)" } ?? "all" }

    /// The machines the page asks: with a project, only those it has a folder on.
    func machines(_ model: any WorkModel) -> [(id: MachineRef, name: String)] {
        guard let project else { return model.deploysMachines }
        let hosts = project.hosts
        return model.deploysMachines.filter { hosts.contains($0.id) }
    }

    func load(model: any WorkModel, online: Bool = true) async {
        let mine = asked
        let id = UUID()
        loadID = id
        reading = true
        defer { if loadID == id { reading = false } }
        if targets == nil, case let (copy, at)? = await model.keptWorkRead([DaemonAPI.DeployTargetNow].self, .deploys, kept),
           loadID == id, asked == mine, !Task.isCancelled, targets == nil {
            targets = copy
            read = at
            fromDevice = true
        }
        guard loadID == id, asked == mine, !Task.isCancelled, online else { return }
        let machines = self.machines(model)
        #if os(iOS)
        // Hosts can arrive after the Work index. An absent host has not reported an empty project.
        guard !machines.isEmpty else { return }
        #endif
        let project = project
        var got: [(Int, [DaemonAPI.DeployTargetNow])] = []
        var failed: [String] = []
        await withTaskGroup(of: (Int, [DaemonAPI.DeployTargetNow]?, String?).self) { group in
            for (i, machine) in machines.enumerated() {
                // A folder window names its folder (#9434), so the machine answers with its targets only.
                let request = DaemonAPI.DeployTargetsRequest(project: project?.scope, folder: project?.folder(on: machine.id))
                group.addTask {
                    // The result first, then the tuple from one place (#5946, `Result.catching`).
                    let got = await Result.catching {
                        try await model.forge(DaemonAPI.Method.deploysTargets, request,
                                              returning: DaemonAPI.DeployTargets.self, on: machine.id)
                    }
                    let problem = got.error.map { error in
                        let words = deployFailureWords(error)
                        #if os(iOS)
                        return "\(machine.name): \(words)"
                        #else
                        return machines.count > 1 ? "\(machine.name): \(words)" : words
                        #endif
                    }
                    return (i, try? got.get().targets, problem)
                }
            }
            for await (i, t, problem) in group {
                if let t { got.append((i, t)) }
                if let problem { failed.append(problem) }
            }
        }
        guard loadID == id, asked == mine, !Task.isCancelled else { return }
        problem = failed.isEmpty ? nil : failed.joined(separator: "\n")
        // Every machine failed: what is on screen stays, with its time in the strip.
        #if os(iOS)
        if !failed.isEmpty, targets != nil { return }
        #endif
        if got.isEmpty, !failed.isEmpty { return }
        let sorted = got.sorted { $0.0 < $1.0 }
        let both = WorkDeploys.mergeKeepingSource(sorted.map(\.1))
        let merged = both.map(\.target)
        readOn = Dictionary(both.map { (WorkDeploys.key($0.target.target), machines[sorted[$0.answer].0].id) },
                            uniquingKeysWith: { a, _ in a })
        targets = merged
        read = .now
        fromDevice = false
        if failed.isEmpty { model.keepWork(merged, .deploys, kept) }
    }
}

/// Work ▸ Deploys (#5270, spec 5239-deploy-model board 4): the environments across in tier
/// order, the components down, each cell a target with its live versions, since when, and what
/// goes next. A click on a cell opens the deploy's job; on a version, its release's page.
struct WorkDeploysPane: View {
    let model: any WorkModel
    @Bindable var state: WorkDeploysState
    @Environment(\.openURL) private var openURL
    /// The new main window's Work (#10013): Find in the toolbar.
    @Environment(\.workFindInToolbar) private var findInToolbar

    var body: some View {
        #if os(iOS)
        RemoteDeploysPane(model: model, state: state)
        #else
        // The read's state, the count and Last update are in the footer bar, as on the lists (#5969); no strip.
        VStack(spacing: 0) {
            content.frame(maxHeight: .infinity)
            if !state.machines(model).isEmpty {
                WorkPageBar(state: WorkLook.pageFooterState(drawn: state.targets != nil, reading: state.reading,
                                                            fromDevice: state.fromDevice, lines: lines),
                            count: state.targets.map { WorkLook.pageCount($0.count, "target") },
                            read: state.targets == nil ? nil : state.read) { state.asked += 1 }
            }
        }
        .toolbar {
            if findInToolbar {
                ToolbarItem {
                    TextField(MainWindowWork.findPrompt(.deploy), text: $state.find)
                        .textFieldStyle(.roundedBorder)
                        .frame(width: 160)
                }
                .paperToolbarBackground()
            }
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: state.reading) { state.asked += 1 }
            }
            .paperToolbarBackground()
        }
        .workTask(id: state.asked) { await state.load(model: model) }
        // Read again every minute, so a deploy that lands shows while the page is open.
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard !Task.isCancelled else { return }
                state.asked += 1
            }
        }
        #endif
    }

    /// What the machines said, one line each.
    private var lines: [String] { state.problem?.components(separatedBy: "\n") ?? [] }

    @ViewBuilder
    private var content: some View {
        if state.machines(model).isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.deploy.sidebarIcon, title: "No machine keeps deploys",
                           line: WorkDeploys.noMachine)
        } else if let targets = state.targets {
            let rows = WorkDeploys.rows(WorkDeploys.found(targets, find: state.find))
            if rows.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    header.padding(.horizontal, 24)
                    if targets.isEmpty {
                        WorkEmptyState(symbol: WorkList.Kind.deploy.sidebarIcon, title: WorkDeploys.emptyTitle,
                                       line: WorkDeploys.emptyLine)
                    } else {
                        WorkEmptyState(symbol: "magnifyingglass", title: WorkDeploys.noneFound,
                                       line: WorkDeploys.noneFoundLine(state.find))
                    }
                }
            } else {
                // Work's one row a target (#10393): no grid, no third column.
                List(rows, id: \.rowKey) { target in
                    WorkDeployRow(model: model, target: target, machine: state.readOn[target.rowKey],
                                  openURL: openURL) { state.asked += 1 }
                        .workRowInsets()
                }
                .listStyle(.inset)
            }
        } else if !state.reading, !lines.isEmpty {
            // Nothing read: what the machines said in the middle, with Try again (#5969).
            WorkEmptyState(symbol: "exclamationmark.triangle", title: WorkDeploys.couldNotRead,
                           line: lines.joined(separator: "\n"), action: (WorkLook.tryAgain, { state.asked += 1 }))
        } else {
            VStack(alignment: .leading, spacing: 0) {
                header.padding(.horizontal, 24)
                WorkPlaceholderRows().padding(.horizontal, 24)
                Spacer(minLength: 0)
            }
        }
    }

    /// The page's title; its "Last update" is in the footer bar (#5969).
    private var header: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(WorkDeploys.title).appText(.title).fontWeight(.bold)
        }
        .padding(.top, 18)
        .padding(.bottom, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

#if os(iOS)
/// The Remote draws the same targets in a vertical list, in environment order.
private struct RemoteDeploysPane: View {
    @Environment(RemoteModel.self) private var remote
    @Environment(\.openURL) private var openURL
    let model: any WorkModel
    let state: WorkDeploysState

    private struct Read: Equatable {
        let asked: Int
        let online: Bool
        let machines: [MachineRef]
        let source: String
    }

    var body: some View {
        let read = Read(asked: state.asked, online: remote.isConnected,
                        machines: state.machines(model).map(\.id), source: remote.workSource)
        ScrollView {
            LazyVStack(alignment: .leading, spacing: Paper.Space.m) {
                if read.online, let problem = state.problem, !state.reading {
                    WorkUpdateFailedBanner(title: state.targets == nil ? WorkDeploys.couldNotRead : WorkLook.couldNotUpdatePage,
                                           lines: problem.components(separatedBy: "\n"), read: state.read) {
                        Button(WorkLook.tryAgain) { state.asked += 1 }
                    }
                }
                if let targets = state.targets, !targets.isEmpty {
                    environments(targets, online: read.online)
                } else if read.online {
                    if state.targets == nil, state.reading || state.problem == nil && !read.machines.isEmpty {
                        PageFirstLoad(.rows, reading: "Reading deploys in \(state.project?.name ?? "")…")
                    } else if state.problem == nil {
                        if read.machines.isEmpty {
                            PageEmpty("No machine keeps deploys", icon: WorkList.Kind.deploy.sidebarIcon, line: WorkDeploys.noMachine)
                        } else {
                            PageEmpty(WorkDeploys.emptyTitle, icon: WorkList.Kind.deploy.sidebarIcon,
                                      line: "There are no deploys in \(state.project?.name ?? "this project") yet.")
                        }
                    }
                }
                if state.reading, state.targets != nil, read.online {
                    PageUpdating()
                } else if let date = state.read, state.problem == nil || !read.online {
                    LastUpdateText(read: date)
                }
            }
            .paperPageEdge()
            .padding(.vertical, Paper.Space.m)
        }
        .safeAreaInset(edge: .top, spacing: 0) {
            if model.isOwnWindow { StaleBanner(chatReadAt: state.read) }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: state.reading) { state.asked += 1 }
                    .disabled(!read.online)
            }
            .paperToolbarBackground()
        }
        .task(id: read) { await state.load(model: model, online: read.online) }
        .refreshable {
            guard read.online else { return }
            await state.load(model: model)
        }
        .task(id: read.online) {
            guard read.online else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard !Task.isCancelled else { return }
                state.asked += 1
            }
        }
    }

    private func environments(_ targets: [DaemonAPI.DeployTargetNow], online: Bool) -> some View {
        VStack(spacing: 0) {
            ForEach(WorkDeploys.rows(targets), id: \.rowKey) { target in
                WorkDeployRow(model: model, target: target, machine: state.readOn[target.rowKey],
                              openURL: openURL) { state.asked += 1 }
                    .id(target.failed?.deploy.id)
                    .disabled(!online)
            }
        }
    }
}

#endif

private extension DaemonAPI.DeployTargetNow {
    var rowKey: String { WorkDeploys.key(target) }
}

/// One target on Work's one row (#10393): its state's icon, "web in production" with the live
/// version in grey, and the info line (live, rolling, failed, its labels; never a time). The row
/// opens the newest deploy's job; Open Job, Try Again and Open Release are in its menu.
private struct WorkDeployRow: View {
    let model: any WorkModel
    let target: DaemonAPI.DeployTargetNow
    /// The machine the target was read from, which Try Again asks.
    let machine: MachineRef?
    let openURL: OpenURLAction
    /// Read the page again, once Try Again started the job.
    let refresh: () -> Void
    @State private var trying = false
    @State private var said: String?

    private var job: URL? {
        (target.failed?.deploy.url ?? target.next.last?.deploy.url ?? target.live.first?.deploy.url).flatMap(URL.init(string:))
    }

    private var release: String? { target.live.first?.release }

    var body: some View {
        let info = [said, WorkDeploys.rowInfo(target)].compactMap { $0 }.joined(separator: " · ")
        Button { if let job { openURL(job) } } label: {
            WorkRow(title: WorkDeploys.rowTitle(target), number: WorkDeploys.rowNumber(target), info: info,
                    state: state.words) {
                PaperRowIcon(icon: state.icon, tint: state.tint)
            }
        }
        .paperRowButton()
        .help(job == nil ? "" : "Open the deploy’s job")
        .contextMenu { actions }
        .accessibilityActions { actions }
    }

    @ViewBuilder
    private var actions: some View {
        if let job { Button(WorkDeploys.openJob) { openURL(job) } }
        if let ref = target.failed?.deploy.ref, let machine {
            Button(WorkDeploys.tryAgain) { Task { await tryAgain(ref, on: machine) } }.disabled(trying)
        }
        if let release {
            Button("Open Release") { model.showWork(WorkPlace(kind: .release, ref: release)) }
        }
    }

    private var state: (icon: String, tint: Color?, words: String) {
        switch WorkDeploys.rowState(target) {
        case .failed: ("xmark.circle", StateTint.failure.color, "Deploy failed")
        case .deploying: ("circle.dashed", .some(Paper.secondary), "Deploying")
        case .live: ("checkmark.circle", .some(WorkLook.Tone.green.color), WorkDeploys.live)
        case .none: ("circle", nil, WorkDeploys.noLive)
        }
    }

    private func tryAgain(_ ref: String, on machine: MachineRef) async {
        guard !trying else { return }
        trying = true
        said = "Starting…"
        defer { trying = false }
        do {
            _ = try await model.forge(DaemonAPI.Method.deploysRerun, DaemonAPI.DeployRerunRequest(ref: ref),
                                      returning: DaemonAPI.ForgeDone.self, on: machine)
            said = WorkDeploys.startedAgain
            refresh()
        } catch {
            said = "Failed: " + deployFailureWords(error)
        }
    }
}

private func deployFailureWords(_ error: any Error) -> String {
    #if os(iOS)
    if error is RemoteModel.HostAway || error is RemoteModel.MacAway {
        return "The machine is offline."
    }
    return (error as? JSONRPCError)?.message
        ?? (error as? LocalizedError)?.errorDescription
        ?? "The machine did not answer."
    #else
    return WorkList.failureWords(error)
    #endif
}
