import AgentsKitCore
import SwiftUI

/// A connector's tools, each with Allow, Ask or Off, and one switch for every tool that
/// writes (#4099). Written to your layer for a connector of yours and to the folder's
/// `.agents/policy.json` for one of the folder's; a layer above can only make them tighter,
/// so a looser choice than its cap is kept and the cap's line says why it does not apply.
struct ConnectorToolsList: View {
    @Environment(AppModel.self) private var model
    let name: String
    var place: AgentsPlace

    @State private var answer: DaemonAPI.MCPToolsAnswer?
    @State private var failure: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let answer {
                writesSwitch(answer)
                if let problem = answer.problem {
                    Text(problem).appText(.supporting).foregroundStyle(.secondary)
                } else if answer.tools.isEmpty {
                    Text(ConnectorToolWords.none).appText(.supporting).foregroundStyle(.secondary)
                }
                ForEach(answer.tools) { row in
                    toolRow(row, writes: answer.writes)
                }
            } else {
                ProgressView().controlSize(.small)
            }
            if let failure {
                Text(failure).appText(.fine).foregroundStyle(SharedInk.warning)
            }
        }
        .padding(.top, 4)
        .task(id: name) { answer = await model.mcpTools(name, at: place.destination) }
    }

    private func writesSwitch(_ answer: DaemonAPI.MCPToolsAnswer) -> some View {
        HStack(spacing: 8) {
            Text(ConnectorToolWords.writesTitle).appText(.supporting).fontWeight(.semibold)
            Spacer(minLength: 8)
            if let line = answer.writesCapLine {
                Text(line).appText(.fine).foregroundStyle(.secondary)
            }
            Picker(ConnectorToolWords.writesTitle, selection: Binding(
                get: { answer.writes },
                set: { level in set(tool: nil, to: level) })) {
                Text(ConnectorToolWords.eachTool).tag(DaemonAPI.ConnectorToolLevel?.none)
                ForEach(DaemonAPI.ConnectorToolLevel.allCases, id: \.self) { level in
                    Text(ConnectorToolWords.title(level)).tag(Optional(level))
                }
            }
            .labelsHidden()
            .fixedSize()
        }
    }

    private func toolRow(_ row: DaemonAPI.MCPToolRow, writes: DaemonAPI.ConnectorToolLevel?) -> some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(row.name).appText(.supporting).lineLimit(1).layoutPriority(1)
                    if row.writes { SharedChip(text: ConnectorToolWords.writesChip, tone: .source) }
                }
                if let line = detail(row) {
                    Text(line).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            Spacer(minLength: 8)
            Picker(row.name, selection: Binding(
                get: { row.own },
                set: { level in set(tool: row.name, to: level) })) {
                Text(ConnectorToolWords.byDefault(ConnectorToolWords.defaultLevel(row, writes: writes)))
                    .tag(DaemonAPI.ConnectorToolLevel?.none)
                ForEach(DaemonAPI.ConnectorToolLevel.allCases, id: \.self) { level in
                    Text(ConnectorToolWords.title(level)).tag(Optional(level))
                }
            }
            .labelsHidden()
            .fixedSize()
            .help(ConnectorToolWords.help(row.level))
        }
        .accessibilityElement(children: .contain)
    }

    /// The tool's title, and the cap's line when a layer above holds it tighter than its own.
    private func detail(_ row: DaemonAPI.MCPToolRow) -> String? {
        let capped = row.capLine.flatMap { line in row.own.map { $0.order < (row.cap?.order ?? 0) } == true ? line : nil }
        let parts = [row.title, capped].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private func set(tool: String?, to level: DaemonAPI.ConnectorToolLevel?) {
        Task {
            switch await model.setMCPToolLevel(name, tool: tool, to: level, at: place.destination) {
            case .success(let fresh):
                answer = fresh
                failure = nil
            case .failure(let error):
                failure = MCPCatalogWords.sentence(error)
            }
        }
    }
}

struct ProjectConnectorGrants: View {
    @Environment(AppModel.self) private var model
    let client: DaemonClient
    let project: String
    let sources: [String]

    @State private var answer: DaemonAPI.ConnectorActionGrants?
    @State private var userGrants: DaemonAPI.UserConnectorGrants?
    @State private var readFailure: String?
    @State private var failure: String?
    @State private var busy = false
    @State private var destinationID = ""
    @State private var action = ConnectorAction.issues
    @State private var kind = CallerKind.person
    @State private var caller = ""
    @State private var item = ""
    @State private var folder = ""
    @State private var level = DaemonAPI.ConnectorToolLevel.ask
    @State private var userConnector = ""
    @State private var userTools = ""
    @State private var userEnds = false
    @State private var userEnd = Date()
    @State private var leaderID: MachineRef?
    @State private var projectFolders: [DaemonAPI.ProjectFolder] = []
    // Another member's machines the owner may approve (#10308): the people to pick from, the one picked,
    // the machines read from that member's lock, and the ones ticked.
    @State private var members: [DaemonAPI.TeamPerson] = []
    @State private var memberID = ""
    @State private var memberMachines: [DaemonAPI.UserConnectorMemberMachine] = []
    @State private var ticked: Set<String> = []

    private enum CallerKind: String, CaseIterable {
        case person, session, workflow

        var title: String {
            switch self {
            case .person: "Project owner"
            case .session: "Session"
            case .workflow: "Project workflow"
            }
        }
    }

    private enum ConnectorAction: String, CaseIterable {
        case issues = "forge/issues"
        case issue = "forge/issue"
        case pulls = "forge/pulls"
        case pull = "forge/pull"
        case checks = "forge/checks"
        case comment = "forge/comment"
        case labels = "forge/labels"
        case label = "forge/label"
        case close = "forge/close"
        case approve = "forge/approve"
        case requestChanges = "forge/request-changes"
        case assign = "forge/assign"
        case diff = "forge/diff"
        case log = "forge/log"
        case merge = "forge/merge"
        case rerun = "forge/rerun"
        case cancelAutoMerge = "forge/cancel-auto-merge"
        case ready = "forge/ready"
        case releases = "forge/releases"
        case release = "forge/release"
        case readMail = "email/read"
        case markMail = "email/mark"
        case moveMail = "email/move"
        case readChat = "googlechat/read_message"
        case sendChat = "googlechat/send_message"
        case replyChat = "googlechat/reply_message"
        case askChat = "googlechat/ask_question"
        case askChatThread = "googlechat/ask_in_thread"
        case readSlack = "slack/read_messages"
        case sendSlack = "slack/send_message"
        case replySlack = "slack/reply_message"
        case askSlack = "slack/ask_question"
        case askSlackThread = "slack/ask_in_thread"
        case readWhatsApp = "whatsapp/read_messages"
        case sendWhatsApp = "whatsapp/send_message"
        case replyWhatsApp = "whatsapp/reply_message"
        case templateWhatsApp = "whatsapp/send_template"
        case askWhatsApp = "whatsapp/ask_question"
        case askWhatsAppReply = "whatsapp/ask_reply"

        var title: String {
            switch self {
            case .issues: "List issues"
            case .issue: "Read an issue"
            case .pulls: "List pull requests"
            case .pull: "Read a pull request"
            case .checks: "Read checks"
            case .comment: "Comment on a pull request"
            case .labels: "List available labels"
            case .label: "Change labels"
            case .close: "Change item status"
            case .approve: "Approve a pull request"
            case .requestChanges: "Request changes on a pull request"
            case .assign: "Change assignees"
            case .diff: "Read a pull request diff"
            case .log: "Read failed check logs"
            case .merge: "Merge a pull request"
            case .rerun: "Rerun failed checks"
            case .cancelAutoMerge: "Cancel auto-merge"
            case .ready: "Mark a pull request ready"
            case .releases: "List releases"
            case .release: "Read a release"
            case .readMail: "Read messages"
            case .markMail: "Mark a message read or unread"
            case .moveMail: "Move a message"
            case .readChat: "Read a message"
            case .sendChat, .sendSlack: "Start a thread"
            case .replyChat, .replySlack: "Reply in a thread"
            case .askChat, .askSlack: "Ask a question in a new thread"
            case .askChatThread, .askSlackThread: "Ask a question in a thread"
            case .readSlack, .readWhatsApp: "Read messages"
            case .sendWhatsApp: "Send a message"
            case .replyWhatsApp: "Reply to a message"
            case .templateWhatsApp: "Send a template"
            case .askWhatsApp: "Ask a question"
            case .askWhatsAppReply: "Ask a question in a reply"
            }
        }

        var itemKind: String? {
            switch self {
            case .issue: "issue"
            case .pull, .comment, .approve, .requestChanges, .diff, .log, .merge, .rerun, .cancelAutoMerge, .ready: "pr"
            case .release: "release"
            default: nil
            }
        }

        var provider: String {
            let prefix = String(rawValue.prefix(while: { $0 != "/" }))
            return prefix == "forge" ? "github" : prefix
        }
        var writes: Bool {
            switch self {
            case .comment, .label, .close, .approve, .requestChanges, .assign, .merge, .rerun, .cancelAutoMerge, .ready,
                 .markMail, .moveMail, .sendChat, .replyChat, .askChat, .askChatThread, .sendSlack, .replySlack,
                 .askSlack, .askSlackThread, .sendWhatsApp, .replyWhatsApp, .templateWhatsApp, .askWhatsApp, .askWhatsAppReply: true
            default: false
            }
        }

        var scopeLabel: String? {
            switch self {
            case .replyChat, .askChatThread: "Thread name (optional)"
            case .readSlack, .replySlack, .askSlackThread: "Thread timestamp (optional)"
            case .templateWhatsApp: "Template name (optional)"
            case .askWhatsAppReply: "Quoted message ID (optional)"
            default: nil
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let readFailure { SheetNote(text: readFailure, reservesSpace: false) }
            if let userGrants {
                Text(ConnectorToolWords.userGrantsTitle).appText(.fine).fontWeight(.semibold)
                ForEach(userGrants.grants) { grant in
                    HStack(alignment: .top) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(grant.connector).fontWeight(.semibold)
                            Text(ConnectorToolWords.userGrantLine(grant, names: Dictionary(members.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first }))).appText(.fine).foregroundStyle(.secondary)
                            if let refusal = ConnectorToolWords.userGrantRefusal(grant, in: userGrants) {
                                Text(refusal).appText(.fine).foregroundStyle(SharedInk.warning)
                            }
                        }
                        Spacer()
                        Button("Revoke") { changeUserGrant(id: grant.id, approve: nil) }.disabled(busy)
                    }
                }
                let tools = ConnectorToolWords.userGrantTools(userTools)
                let name = userConnector.trimmingCharacters(in: .whitespaces)
                let leaders = ConnectorToolWords.leaderChoices(folders: projectFolders, machines: model.controlPlaneHosts ?? [],
                                                               first: model.macHostElsewhere)
                let leader = leaders.first { $0.id == leaderID } ?? leaders.first
                let ended = userEnds && ConnectorToolWords.grantEnd(userEnd) <= Date()
                HStack {
                    TextField(ConnectorToolWords.userGrantConnectorLabel, text: $userConnector).textFieldStyle(.roundedBorder)
                    TextField(ConnectorToolWords.userGrantToolsLabel, text: $userTools).textFieldStyle(.roundedBorder)
                }
                HStack {
                    if leaders.count > 1 {
                        Picker(ConnectorToolWords.userGrantLeaderLabel, selection: Binding(get: { leader?.id }, set: { leaderID = $0 })) {
                            ForEach(leaders) { Text($0.name).tag(Optional($0.id)) }
                        }
                        .fixedSize()
                    }
                    Toggle(ConnectorToolWords.userGrantEndLabel, isOn: $userEnds)
                    if userEnds { DatePicker("", selection: $userEnd, displayedComponents: .date).labelsHidden() }
                    Spacer()
                    Button("Approve Grant") {
                        changeUserGrant(id: UUID().uuidString.lowercased(),
                                        approve: (name, tools, userEnds ? ConnectorToolWords.grantEnd(userEnd) : nil, leader?.id))
                    }
                    .disabled(busy || ended || name.isEmpty || tools.isEmpty || (!memberID.isEmpty && ticked.isEmpty))
                }
                if ended { Text(ConnectorToolWords.userGrantEndPast).appText(.fine).foregroundStyle(SharedInk.warning) }
                Text(ConnectorToolWords.userGrantAddHint).appText(.fine).foregroundStyle(.secondary)
                if !members.isEmpty {
                    Picker(ConnectorToolWords.userGrantMemberLabel, selection: $memberID) {
                        Text(ConnectorToolWords.userGrantNoMember).tag("")
                        ForEach(members) { person in Text(person.name).tag(person.id) }
                    }
                    .onChange(of: memberID) { _, _ in readMemberMachines() }
                    if !memberID.isEmpty {
                        if memberMachines.isEmpty {
                            Text(ConnectorToolWords.userGrantNoMachines).appText(.fine).foregroundStyle(.secondary)
                        }
                        ForEach(memberMachines) { machine in
                            Toggle(ConnectorToolWords.memberMachineLine(machine), isOn: Binding(
                                get: { ticked.contains(machine.id) },
                                set: { if $0 { ticked.insert(machine.id) } else { ticked.remove(machine.id) } }))
                                .toggleStyle(.switch)
                        }
                        Text(ticked.isEmpty ? ConnectorToolWords.userGrantNoMachineTicked : ConnectorToolWords.userGrantMemberHint)
                            .appText(.fine).foregroundStyle(.secondary)
                    }
                }
            }
            if let approvals = userGrants?.approvals, !approvals.isEmpty {
                Text(ConnectorToolWords.callApprovalsTitle).appText(.fine).fontWeight(.semibold)
                ForEach(approvals) { approval in
                    HStack(alignment: .firstTextBaseline) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(approval.connector).fontWeight(.semibold)
                            Text(ConnectorToolWords.callApprovalLine(approval)).appText(.fine)
                                .foregroundStyle(approval.status == "pending" ? SharedInk.warning : .secondary)
                        }
                        Spacer()
                        if approval.status == "pending" {
                            Button("Approve") { decideCall(id: approval.id, approved: true) }.disabled(busy)
                            Button("Deny") { decideCall(id: approval.id, approved: false) }.disabled(busy)
                        }
                    }
                }
            }
            if let refusals = userGrants?.refusals, !refusals.isEmpty {
                Text(ConnectorToolWords.userRefusalsTitle).appText(.fine).fontWeight(.semibold)
                ForEach(refusals.prefix(10)) { refusal in
                    Text(ConnectorToolWords.userRefusalLine(refusal)).appText(.fine).foregroundStyle(.secondary)
                }
            }
            if let answer, let scope = answer.scope, let person = answer.person {
                let destinations = answer.destinations ?? []
                if !destinations.isEmpty || !answer.grants.isEmpty {
                    Text("Project action grants").appText(.fine).fontWeight(.semibold)
                    ForEach(answer.grants) { grant in
                        grantRow(grant, destinations: destinations)
                    }
                    if let destination = destinations.first(where: { $0.id == destinationID }) ?? destinations.first {
                        editor(destinations, selected: destination, scope: scope, person: person)
                    }
                }
            }
            if let failure { SheetNote(text: failure, reservesSpace: false) }
        }
        .task(id: [project] + sources) {
            answer = nil
            userGrants = nil
            readFailure = nil
            failure = nil
            // Only the project's owner may read user grants: a failure leaves the section out.
            userGrants = try? await client.call("projects/userGrants", ["project": project], returning: DaemonAPI.UserConnectorGrants.self)
            // The machines with a folder in the project may lead (#10338).
            let list = try? await client.call(DaemonAPI.Method.projectsList, DaemonAPI.Empty(), returning: DaemonAPI.ProjectList.self)
            projectFolders = list?.projects.first { $0.id == project }?.folders ?? []
            memberID = ""
            members = []
            if userGrants != nil, let list = try? await client.call("people/forViews", DaemonAPI.Empty(), returning: DaemonAPI.PeopleForViews.self) {
                members = list.people.filter { $0.kind == .person && $0.you != true }
            }
            await read()
        }
    }

    private func grantRow(_ grant: DaemonAPI.ConnectorActionGrant,
                          destinations: [DaemonAPI.ConnectorGrantDestination]) -> some View {
        let destination = destinations.first {
            $0.connection == grant.connection && $0.target.account == grant.target.account &&
                (grant.target.provider == "email" || grant.target.provider == "whatsapp" || $0.target.container == grant.target.container)
        }
        let label = destination?.label ?? grant.connector
        let title = ConnectorAction(rawValue: grant.operation.name)?.title ?? grant.operation.name
        let caller = grant.caller.kind == "person" ? "Project owner" : grant.caller.id
        let resource = grantResource(grant.target)
        return HStack {
            VStack(alignment: .leading, spacing: 3) {
                Text("\(title) · \(label)").fontWeight(.semibold)
                let parts = [resource, grant.target.item, caller, ConnectorToolWords.title(grant.level)]
                Text(parts.compactMap { $0 }.joined(separator: " · ")).appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Button("Revoke") { update(id: grant.id, grant: nil) }.disabled(busy)
        }
    }

    private func editor(_ destinations: [DaemonAPI.ConnectorGrantDestination], selected: DaemonAPI.ConnectorGrantDestination,
                        scope: DaemonAPI.ConnectorGrantScope, person: String) -> some View {
        let mail = selected.target.provider == "email"
        let whatsApp = selected.target.provider == "whatsapp"
        let tracker = ["azureboards", "linear", "jira"].contains(selected.target.provider)
        let keyed = ["linear", "jira"].contains(selected.target.provider)
        let ownerAllowed = tracker || ["github", "gitlab", "forgejo", "bitbucket", "azuredevops"].contains(selected.target.provider)
        let gitLabOrForgejo = ["gitlab", "forgejo"].contains(selected.target.provider)
        let reviewAllowed = ["gitlab", "forgejo", "azuredevops", "bitbucket"].contains(selected.target.provider)
        let changesAllowed = reviewAllowed && selected.target.provider != "gitlab"
        let logsAllowed = reviewAllowed && selected.target.provider != "forgejo"
        let cancelAutoMergeAllowed = reviewAllowed && selected.target.provider != "bitbucket"
        let actionProvider = ownerAllowed ? "github" : selected.target.provider
        let actions = ConnectorAction.allCases.filter { $0.provider == actionProvider &&
            ($0 != .checks || selected.target.provider == "github") &&
            (selected.target.provider != "github" || $0 != .labels && $0 != .label && $0 != .close) &&
            (reviewAllowed || $0 != .approve && $0 != .diff && $0 != .merge && $0 != .ready) &&
            (changesAllowed || $0 != .requestChanges) && (logsAllowed || $0 != .log && $0 != .rerun) &&
            (cancelAutoMergeAllowed || $0 != .cancelAutoMerge) &&
            (gitLabOrForgejo || $0 != .assign && $0 != .releases && $0 != .release) &&
            (!tracker || $0 != .pull && $0 != .pulls) &&
            (selected.target.provider != "azuredevops" || $0 != .issue && $0 != .issues) }
        let chosenAction = actions.contains(action) ? action : (actions.first ?? .issues)
        let chosenCaller = !ownerAllowed && kind == .person ? .session : kind
        let itemScope = item.trimmingCharacters(in: .whitespacesAndNewlines)
        let itemKind = tracker && chosenAction == .comment ? "issue" : chosenAction.itemKind
        let itemIsValid = chosenAction.scopeLabel != nil ? validScope(itemScope, action: chosenAction, destination: selected) :
            itemKind == "release" ? !item.contains(where: \.isWhitespace) :
            keyed ? item.wholeMatch(of: /[A-Za-z0-9_]+-[1-9][0-9]*/) != nil : validItem
        let conversation = folder.trimmingCharacters(in: .whitespacesAndNewlines)
        return VStack(alignment: .leading, spacing: 6) {
            Picker("Connector account", selection: Binding(get: { selected.id }, set: { destinationID = $0; item = ""; folder = "" })) {
                ForEach(destinations) { destination in
                    Text(destinationLabel(destination)).tag(destination.id)
                }
            }
            Picker("Action", selection: Binding(get: { chosenAction }, set: { action = $0; item = "" })) {
                ForEach(actions, id: \.self) { entry in Text(entry.title).tag(entry) }
            }
            if let itemKind {
                TextField(itemKind == "release" ? "Release tag (optional)" :
                    itemKind == "pr" ? "Pull request number (optional)" : keyed ? "Issue key (optional)" : "Issue number (optional)", text: $item)
            }
            if let scopeLabel = chosenAction.scopeLabel { TextField(scopeLabel, text: $item) }
            if mail { TextField("Mailbox folder", text: $folder) }
            if whatsApp { TextField("Conversation number with country code", text: $folder) }
            Picker("Caller", selection: Binding(get: { chosenCaller }, set: { kind = $0 })) {
                ForEach(CallerKind.allCases.filter { ownerAllowed || $0 != .person }, id: \.self) { entry in Text(entry.title).tag(entry) }
            }
            if chosenCaller != .person {
                TextField(chosenCaller == .session ? "Session ID" : "Workflow ID", text: $caller)
            }
            Picker("Permission", selection: $level) {
                ForEach(DaemonAPI.ConnectorToolLevel.allCases, id: \.self) { entry in
                    Text(ConnectorToolWords.title(entry)).tag(entry)
                }
            }
            Button("Add Grant") {
                let id = UUID().uuidString
                let name = chosenCaller == .person ? person : caller.trimmingCharacters(in: .whitespacesAndNewlines)
                let identity = DaemonAPI.ConnectorGrantCaller(scope: scope, kind: chosenCaller.rawValue, id: name, person: person)
                let operation = DaemonAPI.ConnectorGrantOperation(name: chosenAction.rawValue, writes: chosenAction.writes)
                let resource = chosenAction.scopeLabel != nil ? (itemScope.isEmpty ? nil : itemScope) :
                    itemKind.flatMap { kind in
                        item.isEmpty ? nil : "\(kind == "pr" && selected.target.provider == "gitlab" ? "mr" : kind):\(keyed ? item.uppercased() : item)"
                    }
                update(id: id, grant: .init(id: id, destination: selected, caller: identity,
                                            operation: operation, folder: mail ? mailboxFolder : whatsApp ? conversation : nil, item: resource, level: level))
            }
            .disabled(chosenCaller != .person && caller.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                      whatsApp && conversation.wholeMatch(of: /[0-9]{6,15}/) == nil ||
                      (mail ? mailboxFolder.isEmpty : !item.isEmpty && !itemIsValid))
        }
        .disabled(busy)
    }

    private func destinationLabel(_ destination: DaemonAPI.ConnectorGrantDestination) -> String {
        if destination.target.provider == "email" { return "Email · \(destination.label)" }
        if destination.target.provider == "slack" { return "Slack · \(destination.target.container)" }
        if destination.target.provider == "whatsapp" { return "WhatsApp · \(destination.label)" }
        if ["gitlab", "forgejo", "bitbucket", "azuredevops", "azureboards", "linear", "jira"].contains(destination.target.provider) {
            return "\(destination.target.provider) · \(destination.label)"
        }
        return "\(destination.label) · \(grantResource(destination.target))"
    }

    private func grantResource(_ target: DaemonAPI.ConnectorGrantTarget) -> String {
        switch target.provider {
        case "email": "Folder \(target.container)"
        case "googlechat", "slack": target.container
        case "whatsapp": "Conversation \(target.container)"
        case "github": "Installation \(target.account)"
        default: target.container
        }
    }

    private func validScope(_ scope: String, action: ConnectorAction, destination: DaemonAPI.ConnectorGrantDestination) -> Bool {
        if destination.target.provider == "slack" {
            return scope.wholeMatch(of: /[0-9]{1,12}\.[0-9]{6}/) != nil
        }
        if destination.target.provider == "whatsapp" {
            if action == .askWhatsAppReply {
                return scope.wholeMatch(of: /wamid\.[A-Za-z0-9_+=.\/-]{1,256}/) != nil
            }
            return scope.wholeMatch(of: /[a-z0-9_]{1,512}/) != nil
        }
        return scope.hasPrefix("\(destination.target.container)/threads/")
    }

    private var mailboxFolder: String {
        let value = folder.trimmingCharacters(in: .whitespacesAndNewlines)
        return value.caseInsensitiveCompare("INBOX") == .orderedSame ? "INBOX" : value
    }

    private var validItem: Bool {
        guard let number = Int64(item), number > 0 else { return false }
        return String(number) == item
    }

    private func read() async {
        do {
            let values = try await client.call("projects/actionGrants", ["project": project], returning: DaemonAPI.ConnectorActionGrants.self)
            guard !Task.isCancelled else { return }
            answer = values
            readFailure = nil
        } catch {
            guard !Task.isCancelled else { return }
            answer = nil
            readFailure = ReportValueWords.sentence(error)
        }
    }

    /// Revoke a user grant, or have this machine sign a new one and send it as the owner (#10278).
    private func changeUserGrant(id: String, approve: (connector: String, tools: [String], expires: Date?, leader: MachineRef?)?) {
        guard let revision = userGrants?.revision else { return }
        busy = true
        failure = nil
        let approved = memberMachines.filter { ticked.contains($0.id) }.map {
            DaemonAPI.UserConnectorMemberApprove(person: memberID, machine: $0.id, fingerprint: $0.fingerprint)
        }
        Task {
            defer { busy = false }
            do {
                var request = DaemonAPI.UserConnectorGrantSet(project: project, id: id, revision: revision)
                if let approve {
                    // The machine that leads signs, so the request goes to it (#10338).
                    let signer = approve.leader.map { model.client(for: $0) } ?? model.macClient
                    request = try await signer.call("mcp/approveUserGrant",
                        DaemonAPI.UserConnectorGrantApprove(project: project, connector: approve.connector, operations: approve.tools,
                                                            expires: approve.expires, members: approved.isEmpty ? nil : approved),
                        returning: DaemonAPI.UserConnectorGrantSet.self)
                    userConnector = ""
                    userTools = ""
                    userEnds = false
                    memberID = ""
                }
                _ = try await client.call("projects/setUserGrant", request, returning: DaemonAPI.UserConnectorGrants.self)
            } catch {
                failure = ReportValueWords.sentence(error)
            }
            userGrants = try? await client.call("projects/userGrants", ["project": project], returning: DaemonAPI.UserConnectorGrants.self)
        }
    }

    /// The machines in the picked member's lock, with their key fingerprints (#10308). Nothing is ticked
    /// until the owner has checked a fingerprint with the member.
    private func readMemberMachines() {
        memberMachines = []
        ticked = []
        guard !memberID.isEmpty else { return }
        let person = memberID
        Task {
            do {
                let read = try await client.call("mcp/memberMachines", DaemonAPI.UserConnectorMemberMachinesRequest(project: project, person: person),
                                                 returning: DaemonAPI.UserConnectorMemberMachines.self)
                if person == memberID { memberMachines = read.machines }
            } catch {
                failure = ReportValueWords.sentence(error)
            }
        }
    }

    /// Approve or deny one pending call approval, for that exact call (#10285).
    private func decideCall(id: String, approved: Bool) {
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do {
                userGrants = try await client.call("projects/decideUserCall",
                    DaemonAPI.UserConnectorCallDecision(project: project, id: id, approved: approved),
                    returning: DaemonAPI.UserConnectorGrants.self)
            } catch {
                failure = ReportValueWords.sentence(error)
                userGrants = try? await client.call("projects/userGrants", ["project": project], returning: DaemonAPI.UserConnectorGrants.self)
            }
        }
    }

    private func update(id: String, grant: DaemonAPI.ConnectorActionGrant?) {
        guard let revision = answer?.revision else { return }
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do {
                let request = DaemonAPI.ConnectorActionGrantSet(project: project, id: id, revision: revision, grant: grant)
                _ = try await client.call("projects/setActionGrant", request, returning: DaemonAPI.ConnectorActionGrants.self)
            } catch {
                failure = ReportValueWords.sentence(error)
            }
            await read()
        }
    }
}
