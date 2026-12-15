import AgentsKitCore
import Foundation

extension RemoteModel {
    private enum WorkReadFailure: Error { case unavailable }

    func workRootValue(_ row: WorkSectionList.Row, project: WorkList.Project, lists: WorkLists,
                       force: Bool) async throws -> String {
        switch row {
        case .docs, .messages:
            let answer = try await readWorkTeam(row, project: project)
            guard answer.problems.isEmpty else { throw WorkReadFailure.unavailable }
            return row == .docs ? answer.count : "\(answer.unread) unread\(answer.more ? " in this page" : "")"
        case .list(.issue), .list(.pr):
            guard case .list(let kind) = row else { throw WorkReadFailure.unavailable }
            let hosts = forgeMachines.filter { project.hosts.contains($0.id) }
            var answers: [(host: MachineRef, list: DaemonAPI.ForgeList)] = []
            for host in hosts {
                let request = DaemonAPI.ForgeListRequest(folder: project.folder(on: host.id), state: "open",
                                                         limit: 100, fresh: force, project: project.scope)
                let answer = try await forgeList(kind, request, on: host.id)
                guard answer.errors?.isEmpty != false else { throw WorkReadFailure.unavailable }
                answers.append((host.id, answer))
            }
            guard !hosts.isEmpty else { throw WorkReadFailure.unavailable }
            guard shownWorkProject == project, !Task.isCancelled else { throw CancellationError() }
            lists[.release].siblingRepos[kind] = WorkList.projectRepos(
                [project], lists: answers.map { ($0.host, $0.list.items) }
            ).first?.repos ?? []
            return WorkSectionList.openCount(answers.map(\.list))
        case .list(.release):
            let list = lists[.release]
            if force { list.asked += 1 }
            await list.load(model: self)
            guard list.problem == nil else { throw WorkReadFailure.unavailable }
            return list.projectRows.first?.title ?? "0"
        case .list(.goals):
            guard let scope = project.scope else { return "0" }
            var ids: Set<String> = []
            for host in goalStripMachines where project.hosts.contains(host) {
                let (goals, _) = try await readWorkGoals(model: self, project: scope, host: host)
                ids.formUnion(goals.map(\.id))
            }
            return String(ids.count)
        case .list(.lanes):
            guard let scope = project.scope else { return "0" }
            var ids: Set<String> = []
            for host in laneBoardMachines where project.hosts.contains(host) {
                let (lanes, _) = try await readWorkLanes(model: self, project: scope, host: host)
                ids.formUnion(lanes.map(\.id))
            }
            return String(ids.count)
        case .list(.timeline):
            guard project.scope != nil else { return "0" }
            if force { lists.timeline.asked += 1 }
            await lists.timeline.load(model: self)
            guard lists.timeline.problem == nil, lists.timeline.timeline?.errors?.isEmpty != false else { throw WorkReadFailure.unavailable }
            return String(lists.timeline.timeline?.epics.count ?? 0)
        case .list(.next):
            let folders = WorkNext.folders(project, hosts: forgeMachines.map(\.id))
            guard let folder = folders.first else { throw WorkReadFailure.unavailable }
            let answer = try await statusRead(DaemonAPI.Method.forgeNext,
                                              DaemonAPI.ForgeNextRequest(folder: folder.path, level: "epic", blocked: true),
                                              project: project.scope.map(ProjectWindowKey.project), on: folder.host,
                                              returning: DaemonAPI.ForgeNext.self)
            guard answer.errors?.isEmpty != false else { throw WorkReadFailure.unavailable }
            return "\(answer.rows.filter { $0.ready == true }.count) ready"
        case .list(.autopilot):
            let folders = WorkNext.folders(project, hosts: forgeMachines.map(\.id))
            guard let held = await WorkAutopilotHeld.ask(self, folders) else { throw WorkReadFailure.unavailable }
            switch held.status.mode {
            case .off: return "Off"
            case .lowest: return "On"
            case .high: return "High and above"
            default: return AutopilotWords.title(of: held.status.mode)
            }
        case .list(.deploy):
            await lists.deploys.load(model: self)
            guard lists.deploys.problem == nil else { throw WorkReadFailure.unavailable }
            return lists.deploys.indexValue ?? "0"
        }
    }

    func readWorkTeam(_ row: WorkSectionList.Row, project: WorkList.Project) async throws -> WorkTeamAnswer {
        guard shownWorkProject == project else { throw CancellationError() }
        syncWorkProject()
        let started = Date.now
        let answer = try await fetchWorkTeam(row, project: project)
        guard shownWorkProject == project, !Task.isCancelled else { throw CancellationError() }
        let previous = workTeamAnswers[row]
        if let previous, previous.started > started { return previous }
        let merged = answer.keepingOfflineRows(from: previous, started: started)
        workTeamAnswers[row] = merged
        return merged
    }

    private func fetchWorkTeam(_ row: WorkSectionList.Row, project: WorkList.Project) async throws -> WorkTeamPage {
        let scope = project.scope
        switch row {
        case .docs:
            if let scope, let controlPlane {
                let answer = try await controlPlane.call(DaemonAPI.Method.docsListAll,
                                                         DaemonAPI.DocsListAllRequest(project: scope, limit: 100),
                                                         returning: DaemonAPI.DocsListAll.self)
                return WorkTeamPage(docs: answer)
            }
            let host = try teamHost(project)
            let answer = try await statusRead(DaemonAPI.Method.docsList,
                                              DaemonAPI.DocsListRequest(folder: project.folder(on: host), limit: 100),
                                              project: scope.map(ProjectWindowKey.project), on: host,
                                              returning: DaemonAPI.DocsList.self)
            return WorkTeamPage(docs: .init(
                docs: answer.docs.map { .init(machine: host, machineName: hostLabel(host), doc: $0) },
                sources: answer.sources.map { .init(machine: host, machineName: hostLabel(host), source: $0) },
                cursor: answer.cursor
            ))
        case .messages:
            if let scope, let controlPlane {
                let answer = try await controlPlane.call(DaemonAPI.Method.messagesConversationsAll,
                                                         DaemonAPI.MessagesConversationsAllRequest(project: scope, limit: 100),
                                                         returning: DaemonAPI.MessagesConversationsAll.self)
                return WorkTeamPage(messages: answer)
            }
            let host = try teamHost(project)
            let answer = try await statusRead(DaemonAPI.Method.messagesConversations,
                                              DaemonAPI.MessagesConversationsRequest(folder: project.folder(on: host), limit: 100),
                                              project: scope.map(ProjectWindowKey.project), on: host,
                                              returning: DaemonAPI.MessagesConversations.self)
            return WorkTeamPage(messages: .init(
                conversations: answer.conversations.map { .init(machine: host, machineName: hostLabel(host), conversation: $0) },
                errors: (answer.errors ?? []).map { .init(machine: host, machineName: hostLabel(host), error: $0) },
                cursor: answer.cursor
            ))
        default:
            throw WorkReadFailure.unavailable
        }
    }

    private func teamHost(_ project: WorkList.Project) throws -> MachineRef {
        guard project.hosts.count == 1, let host = project.hosts.first,
              project.scope != nil || project.folder(on: host) != nil else { throw WorkReadFailure.unavailable }
        return host
    }
}

extension WorkDeploysState {
    var failedCount: Int { targets?.count(where: { $0.failed != nil }) ?? 0 }

    var indexValue: String? {
        guard let targets else { return nil }
        let failed = failedCount
        return failed == 0 ? String(targets.count) : "\(failed) failed"
    }
}
