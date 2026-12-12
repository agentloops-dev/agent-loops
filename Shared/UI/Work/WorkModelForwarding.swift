import AgentsKitCore
import Foundation

/// A Work model that hands what it does not change to another (#8762): a Work page in a window of its own (#5475) and
/// a project window's Work (#8762) each keep a part of their own and send every other read and write to the app's
/// model, so every window draws the same cache, saves and machines.
@MainActor
protocol WorkModelForwarding: WorkModel {
    /// The model that does the rest: the app's.
    var workBase: any WorkModel { get }
}

extension WorkModelForwarding {
    var workLists: WorkLists { workBase.workLists }
    var forgeMachines: [(id: MachineRef, name: String)] { workBase.forgeMachines }
    var boardMachines: [(id: MachineRef, name: String)] { workBase.boardMachines }
    var laneBoardMachines: [MachineRef] { workBase.laneBoardMachines }
    var goalStripMachines: [MachineRef] { workBase.goalStripMachines }
    var timelineMachines: [(id: MachineRef, name: String)] { workBase.timelineMachines }
    var timelineProjects: [WorkList.Project] { workBase.timelineProjects }
    var deploysMachines: [(id: MachineRef, name: String)] { workBase.deploysMachines }
    var workProjects: [WorkList.Project] { workBase.workProjects }
    var workLinkProjects: [WorkList.Project] { workBase.workLinkProjects }
    var workFolders: [FolderKey] { workBase.workFolders }
    var lineageMachines: [(id: MachineRef, name: String)] { workBase.lineageMachines }
    var lineageChanges: Int { workBase.lineageChanges }
    var workChanges: Int { workBase.workChanges }
    var workAgents: [Agent] { workBase.workAgents }
    var workCopy: LocalCopy? { workBase.workCopy }
    var workCache: (any WorkCaching)? { workBase.workCache }
    var workSaves: WorkSaves? { workBase.workSaves }

    func openWorkSession(_ id: UUID) { workBase.openWorkSession(id) }
    func offerStart(_ start: AppViewStart, in key: FolderKey) -> String? { workBase.offerStart(start, in: key) }
    func askWorkConnectors() -> Bool { workBase.askWorkConnectors() }
    func showWorkDoc(_ ref: String) -> Bool { workBase.showWorkDoc(ref) }
    func openOutside(_ place: WorkOutside) -> Bool { workBase.openOutside(place) }
    func forgeWrites(on host: MachineRef) -> Bool { workBase.forgeWrites(on: host) }
    func readsImageHosts(on host: MachineRef) -> Bool { workBase.readsImageHosts(on: host) }
    func workSessionTitle(_ id: UUID) -> String? { workBase.workSessionTitle(id) }
    func workSessionState(_ id: UUID) -> AgentState? { workBase.workSessionState(id) }
    func workLead(of epic: DaemonAPI.LineageNode) -> Agent? { workBase.workLead(of: epic) }

    func forgeList(_ kind: WorkList.Kind, _ request: DaemonAPI.ForgeListRequest,
                   on host: MachineRef) async throws -> DaemonAPI.ForgeList {
        try await workBase.forgeList(kind, request, on: host)
    }

    func forgeItem(_ node: DaemonAPI.LineageNode, cursor: String?,
                   on host: MachineRef) async throws -> DaemonAPI.ForgeItemDetail {
        try await workBase.forgeItem(node, cursor: cursor, on: host)
    }

    func forge<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable, returning: R.Type,
                                        on host: MachineRef) async throws -> R {
        try await workBase.forge(method, params, returning: returning, on: host)
    }

    func controlAll<R: Decodable & Sendable>(_ method: String, _ params: some Encodable & Sendable,
                                             returning: R.Type) async throws -> R? {
        try await workBase.controlAll(method, params, returning: returning)
    }

    func reportNodes(_ query: DaemonAPI.ReportNodesQuery) async throws -> DaemonAPI.ReportNodes? {
        try await workBase.reportNodes(query)
    }

    func lineageSessionsOn(_ nodes: [DaemonAPI.LineageNode]) async -> DaemonAPI.LineageSessionsOn? {
        await workBase.lineageSessionsOn(nodes)
    }

    func lineageWalk(_ node: DaemonAPI.LineageNode, depth: Int, on host: MachineRef) async throws -> DaemonAPI.LineageGraph {
        try await workBase.lineageWalk(node, depth: depth, on: host)
    }

    func lineageCost(_ node: DaemonAPI.LineageNode, on host: MachineRef) async -> DaemonAPI.LineageCostRollup? {
        await workBase.lineageCost(node, on: host)
    }

    func lineageEstimate(_ node: DaemonAPI.LineageNode, on host: MachineRef) async -> DaemonAPI.LineageEstimate? {
        await workBase.lineageEstimate(node, on: host)
    }

    func lineageForecast(_ node: DaemonAPI.LineageNode, on host: MachineRef) async -> DaemonAPI.LineageForecast? {
        await workBase.lineageForecast(node, on: host)
    }
}
