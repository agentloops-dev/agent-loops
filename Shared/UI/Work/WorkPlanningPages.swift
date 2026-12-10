import AgentsKitCore
import SwiftUI

/// Work ▸ Goals (#8027): each goal, and the selected one's intended outcome, document and
/// open issues in the work order.
struct WorkGoalsPage: View {
    let model: any WorkModel
    let selection: WorkTimelineState
    @Environment(\.openWorkWindow) private var openWorkWindow

    var body: some View {
        WorkPlanningPage(projects: model.timelineProjects, selection: selection,
                         machines: model.goalStripMachines, kind: .goals, title: \.title,
                         empty: "No goals", unavailable: "Goals unavailable", problem: "Some machines could not read goals.",
                         read: { try await readWorkGoals(model: model, project: $0, host: $1) },
                         startNew: { project, hosts in
                             guard let folder = WorkPlanningStart.folder(in: project, hosts: hosts) else {
                                 return "No folder of this project is here."
                             }
                             return model.offerStart(AppViewStart(prompt: WorkPlanningStart.prompt(.goals)), in: folder)
                         }) { goals, refresh in
            WorkPlanningSplit(kind: .goals, records: goals.map(WorkPlanningRecord.init(goal:)), open: { ref in
                model.follow(WorkPlace(kind: .issue, ref: ref), window: openWorkWindow)
            }, openDoc: { model.showWorkDoc($0) }, refresh: refresh,
                              edit: planningEdit(model, hosts: model.goalStripMachines, refresh: refresh))
        }
    }
}

/// The machine whose forge an issue row's menu writes to (#8239): the first that takes writes, in machine order.
@MainActor
func planningEdit(_ model: any WorkModel, hosts: [MachineRef], refresh: @escaping () -> Void) -> WorkPlanningEdit? {
    hosts.first { model.forgeWrites(on: $0) }.map { WorkPlanningEdit(model: model, host: $0, refresh: refresh) }
}

/// Work ▸ Lanes (#8027): each lane, and the selected one's rationale, document and the open
/// issues its query matches, in its own order.
struct WorkLanesPage: View {
    let model: any WorkModel
    let selection: WorkTimelineState
    @Environment(\.openWorkWindow) private var openWorkWindow

    var body: some View {
        WorkPlanningPage(projects: model.timelineProjects, selection: selection,
                         machines: model.laneBoardMachines, kind: .lanes, title: \.title,
                         empty: "No lanes", unavailable: "Lanes unavailable", problem: "Some machines could not read lanes.",
                         read: { try await readWorkLanes(model: model, project: $0, host: $1) },
                         startNew: { project, hosts in
                             guard let folder = WorkPlanningStart.folder(in: project, hosts: hosts) else {
                                 return "No folder of this project is here."
                             }
                             return model.offerStart(AppViewStart(prompt: WorkPlanningStart.prompt(.lanes)), in: folder)
                         }) { lanes, refresh in
            WorkPlanningSplit(kind: .lanes, records: lanes.map(WorkPlanningRecord.init(lane:)), open: { ref in
                model.follow(WorkPlace(kind: .issue, ref: ref), window: openWorkWindow)
            }, openDoc: { model.showWorkDoc($0) }, refresh: refresh,
                              edit: planningEdit(model, hosts: model.laneBoardMachines, refresh: refresh))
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
