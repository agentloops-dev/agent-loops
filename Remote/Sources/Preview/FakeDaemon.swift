import AgentsKitCore
import Foundation

/// A daemon that is not there, so the layout can be judged before the machinery under
/// it exists.
///
/// It is a `DaemonLink` and not a fake model: it answers the real methods over a real
/// `JSONRPCConnection`, so `DaemonClient` and `RemoteModel` above it run exactly as
/// they will when a mailbox is carrying the bytes instead of a pair of streams in
/// memory. That is the point. When the bridge lands, one line changes — which link
/// `RemoteModel` is handed — and nothing above it is touched.
///
/// Delivered late on purpose. A list that appears instantly is a list nobody can tell
/// apart from a hard-coded one, and the whole reason this exists is to find out what
/// the screens feel like over a connection with seconds in it.
final class FakeDaemon: DaemonLink, @unchecked Sendable {
    private let state = FakeState()

    func transport() async throws -> any LineTransport {
        let (near, far) = PairedTransport.pair()
        let state = state
        let connection = JSONRPCConnection(transport: far) { method, params in
            await state.answer(method, params)
        }
        await connection.start()
        await state.hold(connection)
        return near
    }
}

/// The canned Mac: a handful of folders, the agents in them, and one question
/// waiting.
private actor FakeState {
    private var connection: JSONRPCConnection?
    private(set) var agents: [Agent] = Canned.agents
    private(set) var permissions: [PermissionRequest] = [Canned.question]
    private(set) var forms: [ElicitationRequest] = [Canned.form]
    private var multiplierAsks = 0
    private var merged = false
    private let reportProject = "4d8a9a2a-6d4d-4506-916a-89eefb4595b9"
    private let lighthouseProject = "05b01035-35ac-4fad-a6fd-47cfddd1cbff"
    private let lighthouseRef = "github:issue:example/lighthouse#88"
    private var promptBarWalk: Bool { UserDefaults.standard.bool(forKey: "fakePromptBar") }
    private var workMode: String? { UserDefaults.standard.string(forKey: "fakeWork") }
    private var workflowsMode: String? { UserDefaults.standard.string(forKey: "fakeWorkflows") }
    private var reportsMode: String? { UserDefaults.standard.string(forKey: "fakeReports") }

    private func checkReportProject(_ params: JSONValue?) throws {
        guard let scope = try params?.decode(DaemonAPI.ProjectScope.self), scope.project == reportProject else {
            throw JSONRPCError(code: -32602, message: "Expected the report project")
        }
        if reportsMode == "failed" {
            throw JSONRPCError(code: -32603, message: "Report is unavailable")
        }
    }

    func hold(_ connection: JSONRPCConnection) {
        self.connection = connection
    }

    func answer(_ method: String, _ params: JSONValue?) async -> Result<JSONValue, JSONRPCError> {
        // The delay is the feature. A mailbox round trip is a second or two and the
        // screens have to read well with that in them.
        if method != DaemonAPI.Method.ping {
            try? await Task.sleep(for: .milliseconds(350))
        }
        do {
            if workMode != nil, let work = try workAnswer(method, params: params) { return .success(work) }
            switch method {
            case DaemonAPI.Method.ping:
                return .success(.object([:]))

            case DaemonAPI.Method.agentsList:
                if workflowsMode != nil,
                   let request = try? params?.decode(DaemonAPI.ListRequest.self),
                   request.startedByWorkflow != nil {
                    guard request.project == reportProject, request.folder == Canned.agentsFolder else {
                        throw JSONRPCError(code: -32602, message: "Expected the workflow’s project and folder")
                    }
                    if workflowsMode == "runs-failed" {
                        throw JSONRPCError(code: -32603, message: "Runs are unavailable")
                    }
                    return .success(try JSONValue.encoding([Agent]()))
                }
                return .success(try JSONValue.encoding(agents))

            case DaemonAPI.Method.workflowsList:
                if let workflowsMode {
                    let project = try? params?.decode(DaemonAPI.ProjectScope.self)
                    if project?.project == reportProject {
                        if workflowsMode == "failed" {
                            throw JSONRPCError(code: -32603, message: "Workflows are unavailable")
                        }
                        let flow = Workflow(workflowID: "dependency-check", folder: Canned.agentsFolder,
                                            name: "Nightly dependency check")
                        let rows = workflowsMode == "empty" ? [] : [WorkflowSummary(workflow: flow)]
                        return .success(try JSONValue.encoding(rows))
                    }
                    return .success(try JSONValue.encoding([WorkflowSummary]()))
                }
                let request = try? params?.decode(DaemonAPI.WorkflowsListRequest.self)
                return .success(try JSONValue.encoding(Canned.workflows(in: request?.folder)))

            case DaemonAPI.Method.foldersList:
                var folders = Canned.folders(for: agents)
                if reportsMode != nil || promptBarWalk || workMode != nil || workflowsMode != nil {
                    for index in folders.indices { folders[index].project = reportProject }
                }
                if workMode == "project-link" || workflowsMode != nil, let index = folders.firstIndex(where: { $0.name == "marketing/api" }) {
                    folders[index].project = lighthouseProject
                    folders[index].name = "Lighthouse"
                }
                return .success(try JSONValue.encoding(folders))

            case DaemonAPI.Method.permissionsPending:
                return .success(try JSONValue.encoding(permissions))

            case DaemonAPI.Method.elicitationsPending:
                return .success(try JSONValue.encoding(forms))

            case DaemonAPI.Method.runtimesList:
                return .success(try JSONValue.encoding(Canned.runtimes))

            case DaemonAPI.Method.runtimesAccounts:
                return .success(try JSONValue.encoding([RuntimeAccount]()))

            case DaemonAPI.Method.forgeIssues where promptBarWalk:
                try checkReportProject(params)
                let request = try params?.decode(DaemonAPI.ForgeListRequest.self)
                if request?.query == "failed" {
                    throw JSONRPCError(code: -32603, message: "Could not read the scratch issues.")
                }
                let issue = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:example/scratch#42"),
                                                title: "Check the prompt bar", state: "open",
                                                url: "https://github.com/example/scratch/issues/42", updatedAt: Date())
                let query = request?.query ?? ""
                let matches = query.isEmpty || issue.title.localizedCaseInsensitiveContains(query)
                return .success(try JSONValue.encoding(DaemonAPI.ForgeList(items: matches ? [issue] : [])))

            case DaemonAPI.Method.agentsOptions:
                return .success(try JSONValue.encoding(
                    DaemonAPI.OptionsResponse(draftID: UUID(), options: Canned.startOptions)))

            case DaemonAPI.Method.agentsDiscardDraft:
                return .success(.object([:]))

            case DaemonAPI.Method.agentsStart:
                let request = try params?.decode(DaemonAPI.StartRequest.self)
                if let id = request?.requestID, let made = agents.first(where: { $0.startRequestID == id }) {
                    return .success(try JSONValue.encoding(made.id))
                }
                guard let request else { return .failure(JSONRPCError(code: -32602, message: "No start")) }
                var agent = Agent(runtimeID: request.runtimeID, cwd: request.cwd,
                                  title: Agent.fallbackTitle(from: request.prompt), state: .running,
                                  startOptions: request.startOptions,
                                  startRequestID: request.requestID)
                agent.lastActivityAt = Date()
                agent.additionalDirectories = request.additionalDirectories
                agent.mcpServers = request.mcpServers
                agents.append(agent)
                await tell(DaemonAPI.Notification.agentChanged, try? JSONValue.encoding(agent))
                return .success(try JSONValue.encoding(agent.id))

            // The working agent holds "build", so the chat's lease line can be walked (#2447).
            case DaemonAPI.Method.resourcesSnapshot:
                return .success(try JSONValue.encoding(Canned.leases))

            case DaemonAPI.Method.agentsResuming:
                return .success(try JSONValue.encoding(DaemonAPI.ResumingResponse(agentIDs: [])))

            case DaemonAPI.Method.agentsTranscript:
                let request = try params?.decode(DaemonAPI.TranscriptRequest.self)
                let whole = Canned.transcript(for: request?.agentID)
                return .success(try JSONValue.encoding(page(of: whole, request: request)))

            case DaemonAPI.Method.elicitationsAnswer:
                let request = try params?.decode(DaemonAPI.AnswerElicitationRequest.self)
                forms.removeAll { $0.id == request?.requestID }
                return .success(.object([:]))

            case DaemonAPI.Method.permissionsAnswer:
                let request = try params?.decode(DaemonAPI.AnswerRequest.self)
                return .success(try JSONValue.encoding(await answered(request)))

            case DaemonAPI.Method.agentsStop:
                let request = try params?.decode(DaemonAPI.AgentRequest.self)
                await change(request?.agentID) { $0.state = .stopped; $0.endedReason = .cancelled }
                return .success(.object([:]))

            case DaemonAPI.Method.agentsArchive:
                let request = try params?.decode(DaemonAPI.AgentRequest.self)
                await change(request?.agentID) { $0.state = .archived }
                return .success(.object([:]))

            case DaemonAPI.Method.agentsUnarchive:
                let request = try params?.decode(DaemonAPI.AgentRequest.self)
                await change(request?.agentID) { $0.state = .finished }
                return .success(.object([:]))

            case DaemonAPI.Method.agentsSetUnread:
                let request = try params?.decode(DaemonAPI.SetUnreadRequest.self)
                await change(request?.agentID) { $0.isUnread = request?.unread == true }
                return .success(.object([:]))

            case DaemonAPI.Method.agentsSetMuted:
                let request = try params?.decode(DaemonAPI.SetMutedRequest.self)
                await change(request?.agentID) { $0.isMuted = request?.muted == true }
                return .success(.object([:]))

            // Priority ▸ (#5849): set wins; cleared, a scratch session has no issue to follow.
            case DaemonAPI.Method.agentsSetPriority:
                let request = try params?.decode(DaemonAPI.SetPriorityRequest.self)
                await change(request?.agentID) {
                    $0.prioritySet = request?.priority
                    $0.priority = request?.priority
                    $0.prioritySource = request?.priority == nil ? nil : .set
                }
                return .success(.object([:]))

            case DaemonAPI.Method.agentsRename:
                let request = try params?.decode(DaemonAPI.RenameRequest.self)
                await change(request?.agentID) { $0.rename(to: request.flatMap { Agent.cleanedTitle($0.title) }) }
                return .success(.object([:]))

            // The Multiplier page (#4116): 3.2×, then a merge 4 s after the page asks (the
            // second ask: the first is the catch-up's), or `— ×` with `-fakeMultiplier none`.
            case DaemonAPI.Method.multiplierState:
                if reportsMode != nil, let scope = try params?.decode(DaemonAPI.ProjectScope.self), scope.project != nil {
                    try checkReportProject(params)
                    if reportsMode == "empty" {
                        let empty = DaemonAPI.Multiplier(since: Date(), baseline: Canned.multiplier(merged: false).baseline)
                        return .success(try JSONValue.encoding(empty))
                    }
                }
                multiplierAsks += 1
                if multiplierAsks == 2, !Canned.noMultiplier { Task { await merge() } }
                return .success(try JSONValue.encoding(Canned.multiplier(merged: merged)))

            case DaemonAPI.Method.achievementsState:
                return .success(try JSONValue.encoding(Canned.achievements))

            // Velocity (#4758): 13 weeks of scratch PRs, or none with `-fakeMultiplier none`.
            case DaemonAPI.Method.velocityHistory:
                if reportsMode != nil { try checkReportProject(params) }
                let history = Canned.velocity
                return .success(try JSONValue.encoding(reportsMode == "empty" ? VelocityHistory(now: history.now) : history))

            case DaemonAPI.Method.usageProject:
                guard let request = try params?.decode(DaemonAPI.ProjectUsageRequest.self), !request.project.isEmpty else {
                    return .failure(JSONRPCError(code: -32602, message: "A project is required"))
                }
                let mode = UserDefaults.standard.string(forKey: "fakeCost")
                if mode == "failed" || (mode == "failed-update" && request.range != .month) {
                    return .failure(JSONRPCError(code: -32603, message: "Cost is unavailable"))
                }
                let usage = mode == "empty" ? DaemonAPI.ProjectUsage(range: request.range) : Canned.cost(request)
                return .success(try JSONValue.encoding(usage))

            case DaemonAPI.Method.cycletimeHistory:
                if reportsMode != nil { try checkReportProject(params) }
                let history = Canned.cycleTime
                return .success(try JSONValue.encoding(reportsMode == "empty" ? CycleTimeHistory(now: history.now) : history))

            default:
                return .failure(JSONRPCError(code: -32601, message: "Not in the fake: \(method)"))
            }
        } catch let error as JSONRPCError {
            return .failure(error)
        } catch {
            return .failure(JSONRPCError(code: -32603, message: "\(error)"))
        }
    }

    private func workAnswer(_ method: String, params: JSONValue?) throws -> JSONValue? {
        if workMode == "project-link", let answer = try projectLinkAnswer(method, params: params) { return answer }
        if method == DaemonAPI.Method.docsRead {
            let asked = try params?.decode(DaemonAPI.DocsReadRequest.self)
            guard asked?.ref == "doc:scratch/runbook" else {
                throw JSONRPCError(code: -32602, message: "Expected the Harbor runbook")
            }
            let doc = DaemonAPI.Doc(ref: "doc:scratch/runbook", title: "Harbor runbook", source: "Harbor")
            return try JSONValue.encoding(DaemonAPI.DocsReading(doc: doc, text: "Check the tide API first.", to: 1, lines: 1))
        }
        if method == DaemonAPI.Method.deploysRerun {
            let rerun = try params?.decode(DaemonAPI.DeployRerunRequest.self)
            guard rerun?.ref == "github:deploy:example/harbor#42" else {
                throw JSONRPCError(code: -32602, message: "Expected the failed Harbor deploy")
            }
            return try JSONValue.encoding(DaemonAPI.ForgeDone(reran: 1))
        }
        guard [DaemonAPI.Method.deploysTargets, DaemonAPI.Method.workTimeline, DaemonAPI.Method.workGoalStrip, DaemonAPI.Method.workLaneBoard,
               DaemonAPI.Method.forgeIssues, DaemonAPI.Method.forgePulls, DaemonAPI.Method.docsList,
               DaemonAPI.Method.messagesConversations].contains(method) else { return nil }
        let scope = try params?.decode(DaemonAPI.ProjectScope.self)
        guard scope?.project == reportProject else {
            throw JSONRPCError(code: -32602, message: "Expected the Work project")
        }
        if workMode == "failed" { throw JSONRPCError(code: -32603, message: "Scratch forge unavailable") }
        let empty = workMode == "empty"
        let now = Date()
        let folder = Canned.folders(for: agents).first?.key.folder.path(percentEncoded: false)
        let epic = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:example/harbor#41"),
                                       title: "Ship the Harbor dashboard", state: "open", updatedAt: now, level: "epic")
        let issue = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:example/harbor#42"),
                                        title: "Add a summary of open requests", state: "open", folder: folder,
                                        labels: [.init(name: "enhancement")], assignees: ["sam"], updatedAt: now)
        switch method {
        case DaemonAPI.Method.docsList:
            let doc = DaemonAPI.Doc(ref: "doc:scratch/runbook", title: "Harbor runbook", source: "Harbor",
                                    folder: folder, path: "docs/runbook.md", updated: now)
            return try JSONValue.encoding(DaemonAPI.DocsList(docs: empty ? [] : [doc]))
        case DaemonAPI.Method.messagesConversations:
            let thread = DaemonAPI.MessagingConversation(source: "slack", id: "dev", title: "#harbor-dev",
                                                          kind: .channel, unread: 2)
            let mail = DaemonAPI.MessagingConversation(source: "email", id: "mail", title: "App Store review",
                                                        kind: .thread)
            return try JSONValue.encoding(DaemonAPI.MessagesConversations(conversations: empty ? [] : [
                .init(server: "harbor-chat", folder: folder ?? "", conversation: thread),
                .init(server: "releases", folder: folder ?? "", conversation: mail),
            ]))
        case DaemonAPI.Method.deploysTargets:
            let targets: [DaemonAPI.DeployTargetNow] = ["testing", "production"].map { name in
                let production = name == "production"
                let target = DaemonAPI.DeployTarget(
                    component: .init(system: "github", id: "harbor-api"),
                    environment: .init(system: "github", name: name, tier: production ? .production : .testing))
                let deploy = DaemonAPI.Deploy(system: "github", id: name, ref: "github:deploy:example/harbor#42",
                                              target: target, version: .init(artifacts: [], name: "v2.4.0"),
                                              state: production ? .failed : .succeeded, finished: now,
                                              url: production ? "https://example.com/harbor/jobs/42" : nil)
                let row = DaemonAPI.DeployOnTarget(deploy: deploy)
                return .init(target: target, live: production ? [] : [row], next: [], failed: production ? row : nil)
            }
            return try JSONValue.encoding(DaemonAPI.DeployTargets(targets: empty ? [] : targets, at: now))
        case DaemonAPI.Method.workTimeline:
            let from = now.addingTimeInterval(-3600)
            let closed = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:example/harbor#40"),
                                             title: "Draw the dashboard", state: "closed", updatedAt: now)
            let children: [DaemonAPI.WorkTimelineChild] = [
                .init(item: closed, createdAt: from, startedAt: from, closedAt: now),
                .init(item: issue, createdAt: from, startedAt: from),
            ]
            let finish = now.addingTimeInterval(3600)
            let row = DaemonAPI.WorkTimelineEpic(item: epic, createdAt: from, children: children,
                                                 forecast: .init(low: finish, mid: finish, high: finish))
            return try JSONValue.encoding(DaemonAPI.WorkTimeline(epics: empty ? [] : [row]))
        case DaemonAPI.Method.workGoalStrip:
            let goal: JSONValue = .object([
                "ref": .string("github:goal:example/harbor#dashboard"), "title": .string("Make requests easy to find"),
                "description": .string("Put open requests on the dashboard."), "done": .int(1), "total": .int(2),
                "open": .int(1), "blocked": .int(0), "unresolved": .int(0), "status": .string("inProgress"),
                "issueRefs": .array([.string(epic.node.ref)]),
            ])
            return .object(["goals": .array(empty ? [] : [goal]), "resolving": .bool(false)])
        case DaemonAPI.Method.workLaneBoard:
            let lane: JSONValue = .object([
                "ref": .string("github:lane:example/harbor#dashboard"), "title": .string("Dashboard delivery"),
                "description": .string("Build the dashboard in small changes."), "issues": .array([]),
                "incomplete": .bool(false),
            ])
            return .object(["lanes": .array(empty ? [] : [lane]), "resolving": .bool(false)])
        case DaemonAPI.Method.forgeIssues:
            return try JSONValue.encoding(DaemonAPI.ForgeList(items: empty ? [] : [issue]))
        default:
            let pull = DaemonAPI.ForgeItem(node: .init(kind: "pr", ref: "github:example/harbor#43"),
                                           title: "Show the request count", state: "open", folder: folder, labels: issue.labels,
                                           assignees: issue.assignees, updatedAt: now, checks: "passing", review: "approved")
            return try JSONValue.encoding(DaemonAPI.ForgeList(items: empty ? [] : [pull]))
        }
    }

    private func projectLinkAnswer(_ method: String, params: JSONValue?) throws -> JSONValue? {
        let now = Date()
        let project = params?.objectValue?["project"]
        switch method {
        case DaemonAPI.Method.forgeSources:
            guard project == .string(reportProject) else {
                throw JSONRPCError(code: -32602, message: "Expected the source project")
            }
            let folders = Canned.folders(for: agents)
            let path = folders.first { $0.name == "marketing/api" }?.key.folder.path(percentEncoded: false)
            let source = DaemonAPI.ForgeSource(source: "github:example/lighthouse", forge: "github", kinds: ["issue"], folder: path)
            return try JSONValue.encoding(DaemonAPI.ForgeSources(sources: [source]))
        case DaemonAPI.Method.forgeNext:
            guard project == .string(reportProject) else {
                throw JSONRPCError(code: -32602, message: "Expected the source project")
            }
            let epic = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: "github:issue:example/harbor#41"),
                                           title: "Ship the Harbor dashboard", state: "open", updatedAt: now, level: "epic")
            let wait = try JSONValue.object([
                "ref": .string(lighthouseRef), "title": .string("Open the Lighthouse API"),
                "why": .string("open"), "workedOn": .array([]),
            ]).decode(DaemonAPI.ForgeNextWait.self)
            let row = DaemonAPI.ForgeNextRow(item: epic, place: 1, reasons: ["blocked by #88"], ready: false, waitsFor: [wait])
            return try JSONValue.encoding(DaemonAPI.ForgeNext(rows: [row], readAt: now))
        case DaemonAPI.Method.forgeIssue:
            let request = try params?.decode(DaemonAPI.ForgeItemRequest.self)
            guard project == .string(lighthouseProject), request?.node.ref == lighthouseRef else {
                throw JSONRPCError(code: -32602, message: "Expected the Lighthouse project and issue")
            }
            let blocker = DaemonAPI.ForgeItem(node: .init(kind: "issue", ref: lighthouseRef),
                                              title: "Open the Lighthouse API", state: "open", updatedAt: now)
            return try JSONValue.encoding(DaemonAPI.ForgeItemDetail(item: blocker))
        default:
            return nil
        }
    }

    /// The page the reader asked for, out of the whole canned conversation.
    private func page(of whole: [TranscriptEntry],
                      request: DaemonAPI.TranscriptRequest?) -> TranscriptPage {
        let limit = request?.limit ?? 200
        let end = request?.before ?? whole.count
        let start = max(0, end - limit)
        guard start < end else { return TranscriptPage(firstIndex: 0, total: whole.count, entries: []) }
        return TranscriptPage(firstIndex: start, total: whole.count,
                              entries: Array(whole[start..<end]))
    }

    /// First answer wins, as it does on the Mac.
    private func answered(_ request: DaemonAPI.AnswerRequest?) async -> JSONValue {
        guard let request,
              let index = permissions.firstIndex(where: { $0.id == request.permissionID })
        else { return .object([:]) }
        let question = permissions.remove(at: index)
        await change(question.agentID) { $0.state = .running }
        await tell(DaemonAPI.Notification.agentPermission,
                   try? JSONValue.encoding(DaemonAPI.PermissionNotification(agentID: question.agentID,
                                                                           request: nil, requestID: question.id)))
        return .object([:])
    }

    private func change(_ id: UUID?, _ edit: (inout Agent) -> Void) async {
        guard let id, let index = agents.firstIndex(where: { $0.id == id }) else { return }
        edit(&agents[index])
        agents[index].lastActivityAt = Date()
        await tell(DaemonAPI.Notification.agentChanged, try? JSONValue.encoding(agents[index]))
    }

    /// A PR merges while the Multiplier page is open (#4116), for its rising line.
    private func merge() async {
        try? await Task.sleep(for: .seconds(4))
        merged = true
        await tell(DaemonAPI.Notification.multiplierChanged, try? JSONValue.encoding(Canned.multiplier(merged: true)))
    }

    /// Push something at whoever is connected. The far end of a `JSONRPCConnection` is
    /// an actor, so this is a hop rather than a call.
    private func tell(_ method: String, _ params: JSONValue?) async {
        try? connection?.notify(method, params)
    }
}

/// The Multiplier page's figures (#4116), all scratch.
private extension Canned {
    static let noMultiplier = UserDefaults.standard.string(forKey: "fakeMultiplier") == "none"

    static func multiplier(merged: Bool) -> DaemonAPI.Multiplier {
        let baseline = DaemonAPI.MultiplierBaseline(prsPerWeek: 1.4, hoursPerWeek: 40, source: "DX 2025")
        let since = Date().addingTimeInterval(-7 * 86_400)
        if noMultiplier { return DaemonAPI.Multiplier(since: since, baseline: baseline) }
        return DaemonAPI.Multiplier(prsMerged: merged ? 5 : 4, multiplier: merged ? 3.6 : 3.2,
                                    engineerHours: merged ? 143 : 128, agentsWorking: 2, since: since,
                                    baseline: baseline,
                                    changedBy: merged ? DaemonAPI.LineageNode(kind: "pr", ref: "github:example/shop#1234") : nil,
                                    bestWeek: 4.1, mostAtOnce: 9)
    }

    /// Velocity's PRs (#4758): a steady 13 weeks in two scratch repositories, quieter at the
    /// weekend, with a revert now and then; today's by the hour.
    static var velocity: VelocityHistory {
        if noMultiplier { return VelocityHistory(now: stamp(Date(), "yyyy-MM-dd'T'HH")) }
        let calendar = Calendar.current
        let now = Date()
        var days: [String: [String: VelocityBucket]] = [:]
        for back in 0 ..< 91 {
            guard let day = calendar.date(byAdding: .day, value: -back, to: now) else { continue }
            let weekend = calendar.isDateInWeekend(day)
            let shop = weekend ? back % 2 : 3 + (back * 7) % 5
            let docs = weekend ? 0 : back % 3
            days[stamp(day, "yyyy-MM-dd")] = [
                "github:example/shop": VelocityBucket(merged: shop, reverted: back % 17 == 3 ? 1 : 0),
                "github:example/docs": VelocityBucket(merged: docs),
            ]
        }
        var hours: [String: [String: VelocityBucket]] = [:]
        let hour = calendar.component(.hour, from: now)
        for back in 0 ... min(hour, 8) where back % 2 == 0 {
            guard let at = calendar.date(byAdding: .hour, value: -back, to: now) else { continue }
            hours[stamp(at, "yyyy-MM-dd'T'HH")] = ["github:example/shop": VelocityBucket(merged: 1 + back % 3)]
        }
        return VelocityHistory(hours: hours, days: days, now: stamp(now, "yyyy-MM-dd'T'HH"),
                               timeZone: TimeZone.current.identifier)
    }

    static var cycleTime: CycleTimeHistory {
        if noMultiplier { return CycleTimeHistory(now: stamp(Date(), "yyyy-MM-dd'T'HH")) }
        let calendar = Calendar.current
        let now = Date()
        var days: [String: CycleTimeBucket] = [:]
        for back in 0 ..< 91 {
            guard let day = calendar.date(byAdding: .day, value: -back, to: now) else { continue }
            let weekend = calendar.isDateInWeekend(day)
            let count = weekend ? back % 2 : 1 + (back * 3) % 3
            var samples: [CycleTimeSample] = []
            for index in 0 ..< count {
                let cycle = Double(1 + (back * 7 + index * 5) % 14) * 3600
                let coding = index == 0 ? cycle * 0.35 : nil
                let pr = index == 0 ? cycle * 0.65 : nil
                samples.append(CycleTimeSample(cycle: cycle, coding: coding, pr: pr,
                                               level: ["story", "task", "bug"][(back + index) % 3],
                                               repo: index == 0 ? "github:example/shop" : "github:example/docs"))
            }
            days[stamp(day, "yyyy-MM-dd")] = CycleTimeBucket(samples: samples, noStart: back % 17 == 3 ? 1 : 0)
        }
        var hours: [String: CycleTimeBucket] = [:]
        let hour = calendar.component(.hour, from: now)
        for back in 0 ... min(hour, 8) where back % 2 == 0 {
            guard let at = calendar.date(byAdding: .hour, value: -back, to: now) else { continue }
            let cycle = Double(2 + back) * 3600
            hours[stamp(at, "yyyy-MM-dd'T'HH")] = CycleTimeBucket(samples: [
                CycleTimeSample(cycle: cycle, coding: cycle * 0.4, pr: cycle * 0.6,
                                level: "task", repo: "github:example/shop")
            ])
        }
        return CycleTimeHistory(hours: hours, days: days, now: stamp(now, "yyyy-MM-dd'T'HH"),
                                timeZone: TimeZone.current.identifier)
    }

    private static func stamp(_ date: Date, _ format: String) -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = format
        return formatter.string(from: date)
    }

    static var achievements: Achievements {
        if noMultiplier { return Achievements() }
        let day = Date().addingTimeInterval(-3 * 86_400)
        return Achievements(earned: [Achievement.firstAgent, .firstPairing, .firstRemoteAnswer, .firstLandedPR]
            .map { EarnedAchievement(id: $0.rawValue, at: day) })
    }
}
