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

struct WorkGoalStrip: View {
    let items: [DaemonAPI.WorkGoalSummary]

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Goals")
                .appText(.fine).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
                .padding(.horizontal, 16)
            ScrollView(.horizontal) {
                HStack(alignment: .top, spacing: 8) {
                    ForEach(items) { goal in
                        WorkGoalCard(goal: goal)
                    }
                }
                .padding(.horizontal, 16)
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) { Divider() }
    }
}

private struct WorkGoalCard: View {
    let goal: DaemonAPI.WorkGoalSummary

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(goal.title)
                .appText(.supporting).fontWeight(.semibold)
                .lineLimit(2)
            HStack(spacing: 8) {
                Text("\(goal.done) of \(goal.total) done")
                    .appText(.fine).fontWeight(.semibold)
                Text(status)
                    .appText(.fine)
                    .foregroundStyle(tint.style(or: Paper.secondary))
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .overlay(Capsule().strokeBorder(tint.color?.opacity(0.45) ?? Paper.rule))
            }
            HStack(spacing: 8) {
                Text("\(goal.open) open")
                Text("\(goal.blocked) blocked")
                if goal.unresolved > 0 {
                    Text("\(goal.unresolved) unknown")
                }
            }
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
        }
        .frame(minWidth: 200, idealWidth: 216, maxWidth: 260, alignment: .leading)
        .padding(10)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .accessibilityElement(children: .combine)
    }

    private var status: LocalizedStringKey {
        switch goal.status {
        case .noIssues: "No issues"
        case .unknown: "Unknown"
        case .blocked: "Blocked"
        case .inProgress: "In progress"
        case .done: "Done"
        }
    }

    private var tint: StateTint {
        switch goal.status {
        case .blocked: .warning
        case .done: .vouched
        default: .none
        }
    }
}

@MainActor
func readWorkGoals(model: any WorkModel, project: String, host: MachineRef) async throws
    -> ([DaemonAPI.WorkGoalSummary], Bool) {
    let answer = try await model.forge(DaemonAPI.Method.workGoalStrip, DaemonAPI.WorkGoalStripRequest(project: project),
                                       returning: DaemonAPI.WorkGoalStrip.self, on: host)
    return (answer.goals, answer.resolving)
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
                // Give background lookups up to 30 seconds before the next normal refresh.
                for attempt in 0...15 {
                    guard !Task.isCancelled, let (items, resolving) = try? await read(host),
                          !Task.isCancelled else { return false }
                    await remember(host, WorkPlanningRead(project: request.project, items: items, at: .now))
                    guard resolving, attempt < 15 else { break }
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
    let empty: String
    let unavailable: String
    let problem: String
    let read: @MainActor @Sendable (String, MachineRef) async throws -> ([Item], Bool)
    let content: ([Item]) -> Content
    @State private var refresh = 0
    @State private var completed: WorkPlanningRequest?
    @State private var answered = 0
    @State private var reads: [MachineRef: WorkPlanningRead<Item>] = [:]

    var body: some View {
        let selected = projects.first { $0.id == selection.project } ?? projects.first
        let hosts = machines.filter { host in
            selected?.folders.contains { $0.hasPrefix(host.rawValue + "|") } == true
        }
        let request = WorkPlanningRequest(project: selected?.id ?? "", hosts: hosts, refresh: refresh)
        let rows = WorkPlanningRows(request, reads: reads, title: title)
        let readAt = rows.readAt ?? hosts.compactMap { host in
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
            ScrollView {
                if !rows.items.isEmpty {
                    content(rows.items)
                } else if projects.isEmpty {
                    WorkEmptyState(symbol: kind.sidebarIcon, title: "No project to show")
                } else if hosts.isEmpty || failed {
                    WorkEmptyState(symbol: kind.sidebarIcon, title: unavailable)
                } else if !reading {
                    WorkEmptyState(symbol: kind.sidebarIcon, title: empty)
                }
            }
            .refreshable { refresh += 1 }
            WorkPageBar(state: WorkLook.pageFooterState(drawn: readAt != nil, reading: reading, fromDevice: false,
                                                         lines: problems(request)),
                        count: nil, read: readAt) { refresh += 1 }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: reading) { refresh += 1 }
            }
        }
        .task(id: request) {
            completed = nil
            reads = reads.filter { hosts.contains($0.key) && $0.value.project == request.project }
            let count = await loadPlanning(request, read: { host in
                try await read(request.project, host)
            }, remember: { reads[$0] = $1 })
            guard !Task.isCancelled else { return }
            answered = count
            completed = request
        }
    }

    private func problems(_ request: WorkPlanningRequest) -> [String] {
        guard completed == request, !request.hosts.isEmpty, answered < request.hosts.count else { return [] }
        return [problem]
    }
}
