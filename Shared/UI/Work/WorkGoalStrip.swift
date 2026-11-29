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
