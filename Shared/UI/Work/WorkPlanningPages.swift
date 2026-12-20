import AgentsKitCore
import Observation
import SwiftUI

/// The project Goals and Lanes show (#8027), one choice for both, kept for the next launch (#5451) under
/// `WorkRemembered.planningKey`.
@MainActor
@Observable
final class WorkPlanningState {
    /// The project, by id; "" until one is picked, then the first one.
    var project: String {
        didSet { if project != oldValue { WorkRememberedStore.keep(WorkRemembered.planning(project: project), key: WorkRemembered.planningKey) } }
    }

    init() {
        project = WorkRemembered.planning(WorkRememberedStore.kept(key: WorkRemembered.planningKey))
    }
}

/// Work ▸ Goals (#8027): each goal, and the selected one's intended outcome, document and
/// open issues in the work order.
struct WorkGoalsPage: View {
    let model: any WorkModel
    let selection: WorkPlanningState
    @Environment(\.openWorkWindow) private var openWorkWindow

    var body: some View {
        WorkPlanningPage(projects: planningProjects(model), selection: selection,
                         machines: model.goalStripMachines, kind: .goals, title: \.title,
                         unavailable: "Goals unavailable", problem: "Some machines could not read goals.",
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

/// The projects Goals and Lanes read (#8765): a project window's own project only, so the page has no Project menu
/// and every read sends that project (epic #8761); `WorkModel.planningProjects` where Work has no project of its own.
@MainActor
func planningProjects(_ model: any WorkModel) -> [WorkList.Project] {
    model.workLists.project.map { [$0] } ?? model.planningProjects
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
    let selection: WorkPlanningState
    @Environment(\.openWorkWindow) private var openWorkWindow

    var body: some View {
        WorkPlanningPage(projects: planningProjects(model), selection: selection,
                         machines: model.laneBoardMachines, kind: .lanes, title: \.title,
                         unavailable: "Lanes unavailable", problem: "Some machines could not read lanes.",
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
                              edit: planningEdit(model, hosts: model.laneBoardMachines, refresh: refresh),
                              project: model.workLists.project?.id,
                              leads: WorkLaneLeadControl(model: model, refresh: refresh))
        }
    }
}

@MainActor
func readWorkLanes(model: any WorkModel, project: String, host: MachineRef) async throws
    -> ([DaemonAPI.WorkLaneColumn], Bool) {
    // With the person's lane-leads flag and a machine that keeps lead targets, the lanes come with their leads and the
    // folder a lead starts in (#9991): one read of the project's leads, no forge call.
    let leads = WindowDefaults.store.bool(forKey: FeatureFlag.laneLeads.key) && model.leadTargets(on: host)
    let answer = try await model.forge(DaemonAPI.Method.workLaneBoard,
                                       DaemonAPI.WorkLaneBoardRequest(project: project, leads: leads ? true : nil),
                                       returning: DaemonAPI.WorkLaneBoard.self, on: host)
    let lanes = answer.lanes.map { lane in
        var lane = lane
        if leads {
            lane.host = host.rawValue
            lane.leadsUnavailable = answer.leadsUnavailable ?? false
        }
        return lane
    }
    return (lanes, answer.resolving)
}
