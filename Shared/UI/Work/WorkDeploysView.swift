#if os(macOS)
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

    func load(model: any WorkModel) async {
        let mine = asked
        reading = true
        defer { if asked == mine { reading = false } }
        if targets == nil, case let (copy, at)? = await model.keptWorkRead([DaemonAPI.DeployTargetNow].self, .deploys, kept),
           asked == mine, targets == nil {
            targets = copy
            read = at
            fromDevice = true
        }
        let machines = self.machines(model)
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
                    let problem = got.error.map { machines.count > 1 ? "\(machine.name): \($0.localizedDescription)" : $0.localizedDescription }
                    return (i, try? got.get().targets, problem)
                }
            }
            for await (i, t, problem) in group {
                if let t { got.append((i, t)) }
                if let problem { failed.append(problem) }
            }
        }
        guard asked == mine else { return }
        problem = failed.isEmpty ? nil : failed.joined(separator: "\n")
        // Every machine failed: what is on screen stays, with its time in the strip.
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

    static let column: CGFloat = 190
    static let nameColumn: CGFloat = 130

    var body: some View {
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
    }

    /// What the machines said, one line each.
    private var lines: [String] { state.problem?.components(separatedBy: "\n") ?? [] }

    @ViewBuilder
    private var content: some View {
        if state.machines(model).isEmpty {
            WorkEmptyState(symbol: WorkList.Kind.deploy.sidebarIcon, title: "No machine keeps deploys",
                           line: WorkDeploys.noMachine)
        } else if let targets = state.targets {
            let grid = WorkDeploys.grid(targets)
            if grid.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    header.padding(.horizontal, 24)
                    WorkEmptyState(symbol: WorkList.Kind.deploy.sidebarIcon, title: WorkDeploys.emptyTitle,
                                   line: WorkDeploys.emptyLine)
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
    @State private var hover = false
    @State private var trying = false
    @State private var tried: String?
    @State private var problem: String?

    private var job: URL? {
        (target.next.last?.deploy.url ?? target.live.first?.deploy.url).flatMap(URL.init(string:))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            let labels = WorkDeploys.labelsLine(target.target)
            if !labels.isEmpty {
                Text(labels).appText(.fine).foregroundStyle(Paper.tertiary).lineLimit(1)
            }
            if target.live.isEmpty {
                Text(WorkDeploys.noLive).appText(.supporting).foregroundStyle(Paper.tertiary)
            }
            ForEach(target.live, id: \.self) { live in
                HStack(spacing: 6) {
                    version(live)
                    Spacer(minLength: 4)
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
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Paper.Radius.card).fill(hover && job != nil ? Paper.well : Paper.raised))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .paperEdge(target.failed == nil ? nil : StateTint.failure.color, cornerRadius: Paper.Radius.card)
        .contentShape(RoundedRectangle(cornerRadius: Paper.Radius.card))
        .onHover { hover = $0 }
        .onTapGesture { if let job { openURL(job) } }
        .help(job == nil ? "" : "Open the deploy’s job")
        .accessibilityAction(named: "Open the deploy’s job") { if let job { openURL(job) } }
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
        HStack(spacing: 8) {
            if let failedJob {
                Button(WorkDeploys.openJob) { openURL(failedJob) }
                    .paperLink()
                    .appText(.fine)
            }
            Spacer(minLength: 4)
            if let ref = failed.deploy.ref, let machine {
                Button(WorkDeploys.tryAgain) { Task { await tryAgain(ref, on: machine) } }
                    .buttonStyle(.paper)
                    .paperBusy(trying, verb: "Starting…")
                    .help("Run the deploy’s job again")
            }
        }
        if let tried {
            Text(tried).appText(.fine).foregroundStyle(Paper.secondary)
        }
        if let problem {
            Text(problem).appText(.fine).foregroundStyle(StateTint.failure.color ?? Paper.secondary)
        }
    }

    private func tryAgain(_ ref: String, on machine: MachineRef) async {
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
            problem = "Failed: " + error.localizedDescription
        }
    }

    /// The version's name; a release's opens its page.
    @ViewBuilder
    private func version(_ live: DaemonAPI.DeployOnTarget) -> some View {
        let words = WorkDeploys.versionWords(live.deploy.version)
        if let release = live.release {
            Button(words) { model.showWork(WorkPlace(kind: .release, ref: release)) }
                .paperLink()
                .appText(.reading)
                .fontWeight(.semibold)
                .help("Open the release’s page")
        } else {
            Text(words).appText(.reading).fontWeight(.semibold).lineLimit(1)
        }
    }
}
#endif
