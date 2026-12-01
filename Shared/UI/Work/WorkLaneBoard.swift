import AgentsKitCore
import SwiftUI

struct WorkLanesPage: View {
    let model: any WorkModel
    let selection: WorkTimelineState
    @Environment(\.openWorkWindow) private var openWorkWindow

    var body: some View {
        WorkPlanningPage(projects: model.timelineProjects, selection: selection,
                         machines: model.laneBoardMachines, kind: .lanes, title: \.title,
                         empty: "No lanes", unavailable: "Lanes unavailable", problem: "Some machines could not read lanes.",
                         read: { try await readWorkLanes(model: model, project: $0, host: $1) }) { lanes in
            WorkLaneBoard(lanes: lanes) { ref in
                model.follow(WorkPlace(kind: .issue, ref: ref), window: openWorkWindow)
            }
        }
    }
}

@MainActor
func readWorkLanes(model: any WorkModel, project: String, host: MachineRef) async throws
    -> ([DaemonAPI.WorkLaneColumn], Bool) {
    let answer = try await model.forge(DaemonAPI.Method.workLaneBoard, DaemonAPI.WorkLaneBoardRequest(project: project),
                                       returning: DaemonAPI.WorkLaneBoard.self, on: host)
    return (answer.lanes, answer.resolving)
}

private struct WorkLaneBoard: View {
    let lanes: [DaemonAPI.WorkLaneColumn]
    let open: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Lane board")
                .appText(.fine).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
                .padding(.horizontal, 16)
            ScrollView(.horizontal) {
                LazyHStack(alignment: .top, spacing: 8) {
                    ForEach(lanes) { lane in
                        WorkLaneColumnView(lane: lane, open: open)
                    }
                }
                .padding(.horizontal, 16)
            }
            .frame(height: lanes.allSatisfy { $0.issues.isEmpty } ? 88 : 190)
        }
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) { Divider() }
    }
}

private struct WorkLaneColumnView: View {
    let lane: DaemonAPI.WorkLaneColumn
    let open: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(lane.title)
                .appText(.supporting).fontWeight(.semibold)
                .lineLimit(2)
                .accessibilityAddTraits(.isHeader)
            if lane.incomplete {
                Text("Results incomplete")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
            if lane.issues.isEmpty {
                Text("No known matches")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                Spacer(minLength: 0)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 6) {
                        ForEach(lane.issues) { issue in
                            WorkLaneIssueView(issue: issue) { open(issue.ref) }
                        }
                    }
                }
            }
        }
        .padding(10)
        .frame(width: 238, alignment: .leading)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule).allowsHitTesting(false))
    }
}

private struct WorkLaneIssueView: View {
    let issue: DaemonAPI.WorkLaneIssue
    let open: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Button(action: open) {
                Text(issue.title.isEmpty ? issue.ref : issue.title)
                    .appText(.supporting)
                    .multilineTextAlignment(.leading)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .buttonStyle(.plain)
            ForEach(issue.blockers) { blocker in
                if blocker.unresolved {
                    blockerTag("Blocker pending · \(blocker.ref)")
                }
                ForEach(blocker.lanes) { lane in
                    blockerTag("Blocked by \(lane.title)")
                }
            }
            Divider()
        }
    }

    private func blockerTag(_ title: LocalizedStringKey) -> some View {
        Text(title)
            .appText(.fine)
            .foregroundStyle(StateTint.warning.style(or: Paper.secondary))
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
    }
}
