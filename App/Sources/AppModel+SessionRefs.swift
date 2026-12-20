import AgentsKitCore
import SwiftUI

/// A session's work refs and a project's session capacity on the Mac (#7938, epic #7932),
/// behind the per-person flag `session-refs`. The flag shows the controls only: the project's
/// limits apply on every host whatever any person's flag says.
extension AppModel {
    /// The flag shows any live session as a parent and the
    /// Session capacity section of Project Settings ▸ Policy show.
    var sessionRefsOn: Bool { flags.isOn(.sessionRefs) }

    /// The cached items of these refs, by node: one cache read a ref (at most 32), no forge
    /// call. An item whose key is not the ref's (another host) is left out.
    func cachedItems(of refs: [SessionRefInput]) async -> [SessionRefKey: DaemonAPI.ForgeItem] {
        guard let cache = workCache else { return [:] }
        return await Self.items(of: refs, in: cache)
    }

    nonisolated private static func items(of refs: [SessionRefInput], in cache: any WorkCaching) async
        -> [SessionRefKey: DaemonAPI.ForgeItem] {
        var out: [SessionRefKey: DaemonAPI.ForgeItem] = [:]
        for ref in refs {
            guard let node = SessionWorkRefs.node(of: ref), let item = await cache.item(node),
                  SessionWorkRefs.input(of: item)?.key == ref.key else { continue }
            out[ref.key] = item
        }
        return out
    }

    // MARK: Project capacity

    /// The folders of the project `summary` is in, on any machine this window holds; the folder
    /// alone when it is in no project.
    func projectFolders(of summary: DaemonAPI.FolderSummary) -> [FolderKey] {
        guard let project = summary.project, !project.isEmpty else { return [summary.key] }
        return folders.filter { $0.project == project }.map(\.key)
    }

    /// The project's sessions that wait for a working place now: each already holds a total
    /// place (`Agent.capacityWait`, set by its host).
    func pendingTurns(of summary: DaemonAPI.FolderSummary) -> [Agent] {
        let keys = Set(projectFolders(of: summary))
        return agents.filter { agent in
            agent.state != .archived && agent.capacityWait != nil
                && keys.contains(FolderKey(host: agent.host, folder: Folder.standardize(agent.folderPath)))
        }
        .sorted { $0.createdAt < $1.createdAt }
    }

    /// Each project session's id, state and wait, for a pane that reads the counts again when
    /// one changes. O(n) in the sessions the window holds; no call.
    func projectStates(of summary: DaemonAPI.FolderSummary) -> [String] {
        let keys = Set(projectFolders(of: summary))
        return agents
            .filter { keys.contains(FolderKey(host: $0.host, folder: Folder.standardize($0.folderPath))) }
            .map { "\($0.id.uuidString) \($0.state.rawValue) \($0.capacityWait ?? "")" }
            .sorted()
    }

    /// The project's limits and use, from the folder's machine; nil when it does not say them
    /// (an older host). A host that cannot confirm capacity answers with `available` false.
    func projectAdmission(_ key: FolderKey) async throws -> DaemonAPI.ProjectAdmissionSummary? {
        guard host(key.host, has: Capability.sessionsAdmission1) else { return nil }
        let started = ContinuousClock.now
        defer { SessionRefsPerf.record(.admission, since: started) }
        return try await client(for: key.host).call(DaemonAPI.Method.foldersProjectAdmission,
                                                    DaemonAPI.FolderRequest(folder: key.folder),
                                                    returning: DaemonAPI.ProjectAdmissionSummary.self)
    }

    /// The first page of the project's pending starts (50, the most a page holds by default).
    func projectPendingStarts(_ key: FolderKey) async throws -> DaemonAPI.ProjectPendingStarts {
        let started = ContinuousClock.now
        defer { SessionRefsPerf.record(.pendingStarts, since: started) }
        return try await client(for: key.host).call(DaemonAPI.Method.foldersProjectPendingStarts,
                                                    DaemonAPI.ProjectPendingStartsRequest(folder: key.folder),
                                                    returning: DaemonAPI.ProjectPendingStarts.self)
    }

    /// Saves the project's limits; the answer is the summary of record.
    func configureProjectAdmission(_ key: FolderKey, limits: DaemonAPI.ProjectAdmissionLimits?) async throws
        -> DaemonAPI.ProjectAdmissionSummary {
        try await client(for: key.host).call(DaemonAPI.Method.foldersConfigureProjectAdmission,
                                             DaemonAPI.ProjectAdmissionConfigure(folder: key.folder, limits: limits),
                                             returning: DaemonAPI.ProjectAdmissionSummary.self)
    }

    /// Cancels a pending start this machine owns.
    func cancelProjectPendingStart(_ key: FolderKey, id: UUID) async throws {
        _ = try await client(for: key.host).call(DaemonAPI.Method.foldersCancelProjectPendingStart,
                                             DaemonAPI.ProjectPendingStartCancel(folder: key.folder, id: id))
    }
}

/// How long the feature's reads and writes took, and how many there were (#7938, stage 8): one
/// `perf session-refs <call> <ms> ms` line in the unified log per call, beside the window's
/// other `perf` lines that `scripts/perf-window.sh` reads.
enum SessionRefsPerf {
    enum Call: String { case admission, pendingStarts }

    static func record(_ call: Call, since started: ContinuousClock.Instant) {
        let elapsed = ContinuousClock.now - started
        let ms = Double(elapsed.components.attoseconds) / 1e15 + Double(elapsed.components.seconds) * 1000
        Perf.log.notice("perf session-refs \(call.rawValue, privacy: .public) \(ms, format: .fixed(precision: 1), privacy: .public) ms")
    }
}
