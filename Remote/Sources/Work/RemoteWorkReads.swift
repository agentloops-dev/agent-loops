import AgentsKitCore
import Foundation

extension RemoteModel {
    private enum WorkReadFailure: Error { case unavailable }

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
