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

    static let column: CGFloat = 190
    static let nameColumn: CGFloat = 130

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
            let grid = WorkDeploys.grid(WorkDeploys.found(targets, find: state.find))
            if grid.isEmpty {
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
                ScrollView([.horizontal, .vertical]) {
                    VStack(alignment: .leading, spacing: 0) {
                        header
                        table(grid)
                        Text("A click on a cell opens the deploy’s job; on a version, its release’s page.")
                            .appText(.fine)
                            .foregroundStyle(Paper.tertiary)
                            .padding(.top, 14)
                    }
                    .padding(.horizontal, 24)
                    .padding(.bottom, 24)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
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

    private func table(_ grid: WorkDeploys.Grid) -> some View {
        Grid(alignment: .topLeading, horizontalSpacing: 16, verticalSpacing: 0) {
            GridRow {
                Color.clear.frame(width: Self.nameColumn, height: 1)
                ForEach(grid.columns) { col in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(col.name).appText(.supporting).fontWeight(.semibold).lineLimit(1)
                        if let chip = WorkDeploys.tierChip(col.tier) {
                            WorkReleaseChip(words: chip, color: WorkLook.Tone.purple.color)
                        }
                    }
                    .frame(width: Self.column, alignment: .leading)
                    .padding(.bottom, 10)
                    .accessibilityAddTraits(.isHeader)
                }
            }
            ForEach(grid.rows) { row in
                Divider().gridCellUnsizedAxes(.horizontal)
                GridRow {
                    Text(row.name)
                        .appText(.reading)
                        .fontWeight(.semibold)
                        .lineLimit(2)
                        .frame(width: Self.nameColumn, alignment: .leading)
                        .padding(.top, 14)
                    ForEach(Array(grid.columns.enumerated()), id: \.element.id) { i, col in
                        cell(row.cells[i])
                            .padding(.vertical, 8)
                            .accessibilityElement(children: .contain)
                            .accessibilityLabel(WorkDeploys.cellLabel(component: row.name, environment: col.name, row.cells[i]))
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func cell(_ targets: [DaemonAPI.DeployTargetNow]) -> some View {
        if targets.isEmpty {
            Text(WorkDeploys.none)
                .appText(.reading)
                .foregroundStyle(Paper.tertiary)
                .frame(width: Self.column, alignment: .leading)
                .padding(.top, 6)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(targets, id: \.self) { target in
                    WorkDeployCard(model: model, target: target, machine: state.readOn[WorkDeploys.key(target.target)],
                                   openURL: openURL) { state.asked += 1 }
                }
            }
            .frame(width: Self.column, alignment: .leading)
        }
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
                    environments(WorkDeploys.grid(targets), online: read.online)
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

    private func environments(_ grid: WorkDeploys.Grid, online: Bool) -> some View {
        ForEach(Array(grid.columns.enumerated()), id: \.element.id) { index, environment in
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                Text(environment.name)
                    .appText(.reading)
                    .fontWeight(.semibold)
                    .accessibilityAddTraits(.isHeader)
                if let chip = WorkDeploys.tierChip(environment.tier) {
                    WorkReleaseChip(words: chip, color: WorkLook.Tone.purple.color)
                }
                let targets = grid.rows.flatMap { $0.cells[index] }
                ForEach(targets, id: \.targetKey) { target in
                    WorkDeployCard(model: model, target: target, machine: state.readOn[target.targetKey],
                                   openURL: openURL) { state.asked += 1 }
                        .id(target.failed?.deploy.id)
                        .disabled(!online)
                }
            }
        }
    }
}

private extension DaemonAPI.DeployTargetNow {
    var targetKey: String { WorkDeploys.key(target) }
}
#endif

/// One target in a cell: its labels, each live version (with its share when the traffic is
/// split) and since when, and each next deploy. The card opens the newest deploy's job. A failed
/// deploy (#8766) gives the card the failure edge, "Failed:" with what and when, Open Job and Try Again.
private struct WorkDeployCard: View {
    let model: any WorkModel
    let target: DaemonAPI.DeployTargetNow
    /// The machine the target was read from, which Try Again asks.
    let machine: MachineRef?
    let openURL: OpenURLAction
    /// Read the page again, once Try Again started the job.
    let refresh: () -> Void
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var hover = false
    @State private var trying = false
    @State private var tried: String?
    @State private var problem: String?

    private var job: URL? {
        (target.next.last?.deploy.url ?? target.live.first?.deploy.url).flatMap(URL.init(string:))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            #if os(iOS)
            if target.failed != nil {
                Text("Deploy failed")
                    .appText(.supporting)
                    .foregroundStyle(StateTint.failure.color ?? Paper.secondary)
            }
            Text(WorkDeploys.componentName(target.target.component))
                .appText(.reading)
                .fontWeight(.semibold)
            #endif
            let labels = WorkDeploys.labelsLine(target.target)
            if !labels.isEmpty {
                Text(labels).appText(.fine).foregroundStyle(Paper.tertiary)
                    .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
            }
            if target.live.isEmpty {
                Text(WorkDeploys.noLive).appText(.supporting).foregroundStyle(Paper.tertiary)
            }
            ForEach(target.live, id: \.self) { live in
                liveLayout {
                    version(live)
                    if !typeSize.isAccessibilitySize { Spacer(minLength: 4) }
                    if live.deploy.rollback == true {
                        WorkReleaseChip(words: WorkDeploys.rollback, color: Paper.forgeWaiting)
                    } else if live == target.live.first {
                        WorkReleaseChip(words: WorkDeploys.live, color: WorkLook.Tone.green.color)
                    }
                }
                if let share = WorkDeploys.shareWords(live.share) {
                    HStack(spacing: 6) {
                        GeometryReader { g in
                            ZStack(alignment: .leading) {
                                Capsule().fill(Paper.wash)
                                Capsule().fill(WorkLook.Tone.green.color).frame(width: g.size.width * (live.share ?? 100) / 100)
                            }
                        }
                        .frame(height: 5)
                        Text(share).appText(.fine).foregroundStyle(Paper.secondary).monospacedDigit()
                    }
                }
                if let since = live.since {
                    Text(WorkDeploys.sinceWords(since)).appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
            ForEach(target.next, id: \.self) { next in
                Text(WorkDeploys.nextWords(next)).appText(.fine).foregroundStyle(Paper.tertiary)
            }
            if let failed = target.failed { failure(failed) }
            #if os(iOS)
            if target.failed == nil, let job {
                jobLink(job)
            }
            #endif
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Paper.Radius.card).fill(hover && job != nil ? Paper.well : Paper.raised))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .paperEdge(target.failed == nil ? nil : StateTint.failure.color, cornerRadius: Paper.Radius.card)
        #if os(macOS)
        .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.card))
        .onHover { hover = $0 }
        .onTapGesture { if let job { openURL(job) } }
        .help(job == nil ? "" : "Open the deploy’s job")
        .accessibilityAction(named: "Open the deploy’s job") { if let job { openURL(job) } }
        #endif
    }

    /// The failed deploy (#8766): what failed and when, then Open Job and Try Again, and what Try Again said.
    @ViewBuilder
    private func failure(_ failed: DaemonAPI.DeployOnTarget) -> some View {
        let failedJob = failed.deploy.url.flatMap(URL.init(string:))
        Label {
            Text(WorkDeploys.failedWords(failed)).appText(.fine).foregroundStyle(Paper.ink)
        } icon: {
            Image(icon: "xmark.circle").foregroundStyle(StateTint.failure.color ?? Paper.secondary)
        }
        .padding(.top, 2)
        #if os(iOS)
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Paper.Space.s) { failureActions(failed, job: failedJob) }
            VStack(alignment: .leading, spacing: Paper.Space.s) { failureActions(failed, job: failedJob) }
        }
        #else
        HStack(spacing: 8) { failureActions(failed, job: failedJob) }
        #endif
        if let tried {
            Text(tried).appText(.fine).foregroundStyle(Paper.secondary)
        }
        if let problem {
            Text(problem).appText(.fine).foregroundStyle(StateTint.failure.color ?? Paper.secondary)
        }
    }

    @ViewBuilder
    private func failureActions(_ failed: DaemonAPI.DeployOnTarget, job failedJob: URL?) -> some View {
        if let failedJob { jobLink(failedJob) }
        #if os(macOS)
        Spacer(minLength: 4)
        #endif
        if let ref = failed.deploy.ref, let machine {
            Button(WorkDeploys.tryAgain) { Task { await tryAgain(ref, on: machine) } }
                .buttonStyle(.paper)
                .paperBusy(trying, verb: "Starting…")
                .help("Run the deploy’s job again")
        }
    }

    private func jobLink(_ url: URL) -> some View {
        Button { openURL(url) } label: {
            Text(WorkDeploys.openJob).appText(.fine).paperHitArea()
        }
        .paperLink()
    }

    private func liveLayout<Content: View>(@ViewBuilder content: () -> Content) -> some View {
        let layout = typeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.xs))
            : AnyLayout(HStackLayout(spacing: 6))
        return layout { content() }
    }

    private func tryAgain(_ ref: String, on machine: MachineRef) async {
        guard !trying else { return }
        trying = true
        problem = nil
        tried = nil
        defer { trying = false }
        do {
            _ = try await model.forge(DaemonAPI.Method.deploysRerun, DaemonAPI.DeployRerunRequest(ref: ref),
                                      returning: DaemonAPI.ForgeDone.self, on: machine)
            tried = WorkDeploys.startedAgain
            refresh()
        } catch {
            problem = "Failed: " + deployFailureWords(error)
        }
    }

    /// The version's name; a release's opens its page.
    @ViewBuilder
    private func version(_ live: DaemonAPI.DeployOnTarget) -> some View {
        let words = WorkDeploys.versionWords(live.deploy.version)
        if let release = live.release {
            Button { model.showWork(WorkPlace(kind: .release, ref: release)) } label: {
                Text(words).appText(.reading).fontWeight(.semibold).paperHitArea()
            }
            .paperLink()
            .help("Open the release’s page")
        } else {
            Text(words).appText(.reading).fontWeight(.semibold)
                .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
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
