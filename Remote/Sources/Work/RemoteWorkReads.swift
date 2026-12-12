import AgentsKitCore
import Foundation

extension RemoteModel {
    private enum WorkReadFailure: Error { case unavailable }

    func workRootValue(_ row: WorkSectionList.Row, project: WorkList.Project, lists: WorkLists,
                       force: Bool) async throws -> String {
        switch row {
        case .docs, .messages:
            let answer = try await readWorkTeam(row, project: project)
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
            case .on: return "On"
            case .high: return "High only"
            }
        case .list(.deploy):
            await lists.deploys.load(model: self)
            guard lists.deploys.problem == nil else { throw WorkReadFailure.unavailable }
            return lists.deploys.indexValue ?? "0"
        }
    }

    func readWorkTeam(_ row: WorkSectionList.Row, project: WorkList.Project) async throws -> WorkTeamAnswer {
        switch row {
        case .docs:
            let docs: [DaemonAPI.Doc]
            let more: Bool
            if let scope = project.scope, let controlPlane {
                let answer = try await controlPlane.call(DaemonAPI.Method.docsListAll,
                                                         DaemonAPI.DocsListAllRequest(project: scope, limit: 100),
                                                         returning: DaemonAPI.DocsListAll.self)
                guard answer.unreached.isEmpty, answer.sources.allSatisfy({ $0.source.state != .failed }) else {
                    throw WorkReadFailure.unavailable
                }
                docs = answer.docs.map(\.doc)
                more = answer.cursor != nil
            } else {
                let folder = try projectFolder(project)
                let answer = try await forge(DaemonAPI.Method.docsList, DaemonAPI.DocsListRequest(folder: folder.path, limit: 100),
                                             returning: DaemonAPI.DocsList.self, on: folder.host)
                guard answer.sources.allSatisfy({ $0.state != .failed }) else { throw WorkReadFailure.unavailable }
                docs = answer.docs
                more = answer.cursor != nil
            }
            var seen: Set<String> = []
            let entries = docs.filter { seen.insert($0.ref).inserted }.map {
                WorkTeamAnswer.Entry(id: $0.ref, title: $0.title, url: $0.url.flatMap(URL.init(string:)))
            }
            return WorkTeamAnswer(entries: entries, unread: 0, more: more)
        case .messages:
            let conversations: [DaemonAPI.MessagesConversation]
            let more: Bool
            if let scope = project.scope, let controlPlane {
                let answer = try await controlPlane.call(DaemonAPI.Method.messagesConversationsAll,
                                                         DaemonAPI.MessagesConversationsAllRequest(project: scope, limit: 100),
                                                         returning: DaemonAPI.MessagesConversationsAll.self)
                guard answer.unreached.isEmpty, answer.errors.isEmpty else { throw WorkReadFailure.unavailable }
                conversations = answer.conversations.map(\.conversation)
                more = answer.cursor != nil
            } else {
                let folder = try projectFolder(project)
                let answer = try await forge(DaemonAPI.Method.messagesConversations,
                                             DaemonAPI.MessagesConversationsRequest(folder: folder.path, limit: 100),
                                             returning: DaemonAPI.MessagesConversations.self, on: folder.host)
                guard answer.errors?.isEmpty != false else { throw WorkReadFailure.unavailable }
                conversations = answer.conversations
                more = answer.cursor != nil
            }
            var seen: Set<[String]> = []
            let distinct = conversations.filter { seen.insert([$0.server, $0.conversation.source, $0.conversation.id]).inserted }
            let entries = distinct.map { row in
                let id = [row.server, row.conversation.source, row.conversation.id]
                    .map { "\($0.utf8.count):\($0)" }.joined()
                return WorkTeamAnswer.Entry(id: id, title: row.conversation.title,
                                     url: row.conversation.link.flatMap(URL.init(string:)))
            }
            return WorkTeamAnswer(entries: entries, unread: distinct.reduce(0) { $0 + ($1.conversation.unread ?? 0) }, more: more)
        default:
            throw WorkReadFailure.unavailable
        }
    }

    private func projectFolder(_ project: WorkList.Project) throws -> (host: MachineRef, path: String) {
        guard let host = project.hosts.first, let path = project.folder(on: host) else { throw WorkReadFailure.unavailable }
        return (host, path)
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
