import AgentsKitCore
import SwiftUI

struct WorkPlanningRequest: Equatable, Sendable {
    let project: String
    let hosts: [MachineRef]
    let refresh: Int
}

struct WorkPlanningRead<Item: Sendable>: Sendable {
    let project: String
    let items: [Item]
    let at: Date
}

/// The last read of Goals and of Lanes from each machine, kept while the app runs (#8027): a page
/// opened again draws its counts at once, with Last update, and reads again behind them.
@MainActor
enum WorkPlanningKept {
    private static var reads: [String: Any] = [:]

    static func read<Item: Sendable>(_ kind: WorkList.Kind, _ host: MachineRef) -> WorkPlanningRead<Item>? {
        reads["\(kind.rawValue)|\(host.rawValue)"] as? WorkPlanningRead<Item>
    }

    static func keep<Item: Sendable>(_ kind: WorkList.Kind, _ host: MachineRef, _ read: WorkPlanningRead<Item>) {
        reads["\(kind.rawValue)|\(host.rawValue)"] = read
    }
}

/// A document can be copied on several machines. Show the first copy in machine order.
struct WorkPlanningRows<Item: Identifiable & Sendable> where Item.ID == String {
    let items: [Item]
    let readAt: Date?

    init(_ request: WorkPlanningRequest, reads: [MachineRef: WorkPlanningRead<Item>], title: KeyPath<Item, String>) {
        var seen: Set<Item.ID> = []
        var items: [Item] = []
        var times: [Date] = []
        for host in request.hosts {
            guard let read = reads[host], read.project == request.project else { continue }
            let added = read.items.filter { seen.insert($0.id).inserted }
            if !added.isEmpty {
                items.append(contentsOf: added)
                times.append(read.at)
            }
        }
        self.items = items.sorted { ($0[keyPath: title], $0.id) < ($1[keyPath: title], $1.id) }
        readAt = times.min()
    }
}

@MainActor
func readWorkGoals(model: any WorkModel, project: String, host: MachineRef) async throws
    -> ([DaemonAPI.WorkGoalSummary], Bool) {
    let answer = try await model.forge(DaemonAPI.Method.workGoalStrip, DaemonAPI.WorkGoalStripRequest(project: project),
                                       returning: DaemonAPI.WorkGoalStrip.self, on: host)
    return (answer.goals, answer.resolving)
}

/// One read of a machine, asked again after 2, 4 and 8 seconds when it fails (#8162): a read at first load can be
/// refused while the client is still joining the machine, and the Timeline then drew no goal until the next refresh.
@MainActor
private func readAgainOnRefusal<Item: Sendable>(
    _ host: MachineRef, _ read: @MainActor @Sendable (MachineRef) async throws -> ([Item], Bool)
) async -> ([Item], Bool)? {
    for retry in 0...3 {
        if let answer = try? await read(host) { return answer }
        guard retry < 3, !Task.isCancelled else { return nil }
        try? await Task.sleep(for: .seconds(2 << retry))
    }
    return nil
}

@MainActor
@discardableResult
func loadPlanning<Item: Sendable>(
    _ request: WorkPlanningRequest,
    read: @escaping @MainActor @Sendable (MachineRef) async throws -> ([Item], Bool),
    remember: @escaping @MainActor @Sendable (MachineRef, WorkPlanningRead<Item>) -> Void
) async -> Int {
    await withTaskGroup(of: Bool.self) { group in
        for host in request.hosts {
            group.addTask {
                // Give background lookups up to 30 seconds before the next normal refresh. The first answer is
                // kept also when the task was cancelled while it read (#8054): the Remote can cancel a page's task
                // as the page is pushed and never start it again, and the page then stayed on Loading.
                for attempt in 0...15 {
                    guard attempt == 0 || !Task.isCancelled,
                          let (items, resolving) = await readAgainOnRefusal(host, read) else { return false }
                    await remember(host, WorkPlanningRead(project: request.project, items: items, at: .now))
                    guard resolving, attempt < 15, !Task.isCancelled else { break }
                    try? await Task.sleep(for: .seconds(2))
                }
                return true
            }
        }
        var answered = 0
        while let ok = await group.next() {
            if ok { answered += 1 }
        }
        return answered
    }
}

struct WorkPlanningPage<Item: Identifiable & Sendable, Content: View>: View where Item.ID == String {
    let projects: [WorkList.Project]
    let selection: WorkTimelineState
    let machines: [MachineRef]
    let kind: WorkList.Kind
    let title: KeyPath<Item, String>
    let unavailable: String
    let problem: String
    let read: @MainActor @Sendable (String, MachineRef) async throws -> ([Item], Bool)
    /// A new goal or lane in the project on this page (#9101): fills the new-session form, and
    /// says why it did not.
    let startNew: (WorkList.Project, [MachineRef]) -> String?
    /// The page's content, given the items and a way to read them again. It scrolls itself.
    let content: ([Item], @escaping () -> Void) -> Content
    @State private var refresh = 0
    @State private var offerProblem: String?
    @State private var completed: WorkPlanningRequest?
    @State private var answered = 0
    @State private var reads: [MachineRef: WorkPlanningRead<Item>] = [:]
    /// The request of the newest read this page started: an older one's end does not say it is done.
    @State private var asked: WorkPlanningRequest?

    var body: some View {
        let selected = projects.first { $0.id == selection.project } ?? projects.first
        let hosts = machines.filter { host in
            selected?.folders.contains { $0.hasPrefix(host.rawValue + "|") } == true
        }
        let request = WorkPlanningRequest(project: selected?.id ?? "", hosts: hosts, refresh: refresh)
        #if os(iOS)
        let lastHosts = reads.keys.filter { host in
            !hosts.contains(host) && selected?.hosts.contains(host) == true
        }.sorted { $0.rawValue < $1.rawValue }
        let shown = WorkPlanningRequest(project: request.project, hosts: hosts + lastHosts, refresh: refresh)
        #else
        let shown = request
        #endif
        let rows = WorkPlanningRows(shown, reads: reads, title: title)
        let readAt = rows.readAt ?? shown.hosts.compactMap { host in
            reads[host].flatMap { $0.project == request.project ? $0.at : nil }
        }.min()
        let reading = !hosts.isEmpty && completed != request
        let failed = !reading && answered == 0
        VStack(spacing: 0) {
            if projects.count > 1 {
                WorkFilterMenu(name: "Project",
                               selection: Binding(get: { request.project }, set: { selection.project = $0 }),
                               options: projects.map(\.id), words: { id in projects.first { $0.id == id }?.name ?? id },
                               named: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                Divider()
            }
            if let offerProblem {
                Text(offerProblem)
                    .appText(.fine)
                    .tinted(.failure)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 6)
            }
            if !rows.items.isEmpty {
                content(rows.items) { refresh += 1 }
            } else if reading, !projects.isEmpty {
                #if os(iOS)
                PageFirstLoad(.rows, reading: "Reading \(kind.title.lowercased())…")
                    .frame(maxHeight: .infinity)
                #else
                // The first read: the shape of the rows, never a blank page or an empty state (#8767).
                List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
                #endif
            } else {
                ScrollView {
                    if projects.isEmpty {
                        WorkEmptyState(symbol: kind.sidebarIcon, title: "No project to show")
                    } else if hosts.isEmpty || failed {
                        #if os(iOS)
                        WorkEmptyState(symbol: "cloud-off", title: unavailable,
                                       line: "Could not read \(kind.title.lowercased()) in \(selected?.name ?? "this project").",
                                       action: (WorkLook.tryAgain, { refresh += 1 }))
                        #else
                        WorkEmptyState(symbol: kind.sidebarIcon, title: unavailable)
                        #endif
                    } else if !reading, let selected {
                        // The #8767 empty state: what the page shows, and one action, the toolbar's New (#9472).
                        WorkEmptyState(symbol: kind.sidebarIcon, title: WorkPlanningStart.emptyTitle(kind),
                                       line: WorkPlanningStart.emptyLine(kind),
                                       action: (WorkPlanningStart.title(kind), { offerProblem = startNew(selected, hosts) }))
                    }
                }
                .refreshable { refresh += 1 }
                .frame(maxHeight: .infinity)
            }
            WorkPageBar(state: WorkLook.pageFooterState(drawn: readAt != nil, reading: reading, fromDevice: false,
                                                         lines: problems(request)),
                        count: nil, read: readAt) { refresh += 1 }
        }
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                if let selected {
                    Button { offerProblem = startNew(selected, hosts) } label: {
                        Label(WorkPlanningStart.title(kind), toolbarIcon: "plus")
                    }
                    .help("Start an agent to write a new \(kind == .goals ? "goal" : "lane") in this project")
                    .paperToolbarButton()
                }
                WorkRefreshButton(running: reading) { refresh += 1 }
            }
            .paperToolbarBackground()
        }
        .task(id: request) {
            asked = request
            completed = nil
            #if os(iOS)
            reads = reads.filter { selected?.hosts.contains($0.key) == true && $0.value.project == request.project }
            #else
            reads = reads.filter { hosts.contains($0.key) && $0.value.project == request.project }
            #endif
            for host in hosts where reads[host] == nil {
                if let kept: WorkPlanningRead<Item> = WorkPlanningKept.read(kind, host), kept.project == request.project {
                    reads[host] = kept
                }
            }
            let count = await loadPlanning(request, read: { host in
                try await read(request.project, host)
            }, remember: { [kind] host, read in
                guard asked == request else { return }
                reads[host] = read
                WorkPlanningKept.keep(kind, host, read)
            })
            // Not `Task.isCancelled` (#8054): on the Remote the task of the page on screen can be cancelled as the
            // page is pushed, with no new one; only a newer read of this page makes this one's end stale.
            guard asked == request else { return }
            answered = count
            completed = request
        }
    }

    private func problems(_ request: WorkPlanningRequest) -> [String] {
        guard completed == request, !request.hosts.isEmpty, answered < request.hosts.count else { return [] }
        return [problem]
    }
}
