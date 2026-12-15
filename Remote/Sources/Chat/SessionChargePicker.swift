import AgentsKitCore
import SwiftUI

struct SessionChargePicker: View {
    @Environment(RemoteModel.self) private var model
    let agent: Agent

    var body: some View {
        let key = FolderKey(host: agent.host, folder: agent.folderPath)
        let project = agent.project ?? model.autoMachineProject(key)
        let centre = model.costCentres?.chargeName(project: project, labels: agent.labels.map(\.value))
        let title = SessionWorkRefs.chargePreview(refs: agent.worksOn?.map(\.ref), labels: agent.labels.map(\.value),
                                                  prompt: "", costCentre: centre)
        ChargePicker(cost: Cost.total(of: agent.costToDate), offersFeatures: true, costCentre: title,
                     current: agent.chargeAssignment?.target,
                     canChoose: agent.canAssignCharge && !model.isStale(agent)
                         && model.agent(agent.id, has: Capability.agentsCharge1)) { query in
            try await model.forgeList(.issue, .init(folder: key.folder.path, state: "open", query: query,
                                                    limit: 50, project: project), on: key.host)
        } choose: { target, _ in
            let request = DaemonAPI.ChargeSessionRequest(agentID: agent.id, target: target)
            let changed = try await model.client(for: request).call(DaemonAPI.Method.agentsCharge, request, returning: Agent.self)
            model.work.upsert(changed)
        }
    }
}
