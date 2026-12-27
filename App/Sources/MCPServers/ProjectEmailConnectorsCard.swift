import AgentsKitCore
import SwiftUI

struct ProjectPollingConnectorsCard: View {
    let client: DaemonClient
    let project: String
    let health: [DaemonAPI.ProjectConnectorHealth]
    let refresh: @MainActor () async -> Void

    @State private var entries: [DaemonAPI.ProjectConnector]?
    @State private var eventSources: [DaemonAPI.ProjectConnectorEventSource] = []
    @State private var leader: DaemonAPI.ProjectEventLeader?
    @State private var editing: DaemonAPI.ProjectConnector?
    @State private var problem: String?

    var body: some View {
        if entries != nil || problem != nil {
            VStack(alignment: .leading, spacing: 8) {
                Text("Project connectors").appText(.fine).fontWeight(.semibold)
                ForEach(entries ?? []) { connector in
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(connectorTitle(connector)).fontWeight(.semibold)
                            Text(health.first { $0.name == connector.name }?.words ?? "Waiting for this machine")
                                .appText(.fine).foregroundStyle(.secondary)
                            if let topic = connector.topicId {
                                Text(topic).appText(.code).textSelection(.enabled)
                            }
                        }
                        Spacer()
                        if !["slack", "whatsapp"].contains(connector.definition.kind) {
                            Button("Edit…") { editing = connector }
                        }
                    }
                }
                if entries != nil {
                    HStack {
                        Button("Add Email…") { editing = .init() }
                        Button("Add Google Chat…") { editing = .init(definition: .init(kind: "googlechat")) }
                        Button("Add Sentry…") { editing = .init(definition: .init(kind: "sentry")) }
                        Button("Add Better Stack…") { editing = .init(definition: .init(kind: "betterstack")) }
                        Menu("Add forge events") {
                            Button("GitLab…") { editing = .init(definition: .init(kind: "gitlab")) }
                            Button("Forgejo…") { editing = .init(definition: .init(kind: "forgejo")) }
                            Button("Bitbucket…") { editing = .init(definition: .init(kind: "bitbucket")) }
                            Button("Azure Repos and Pipelines…") { editing = .init(definition: .init(kind: "azuredevops")) }
                            Button("Azure Boards…") { editing = .init(definition: .init(kind: "azureboards")) }
                            Button("Linear…") { editing = .init(definition: .init(kind: "linear")) }
                            Button("Jira…") { editing = .init(definition: .init(kind: "jira")) }
                        }
                    }
                }
                if !eventSources.isEmpty {
                    Text("Event sources").appText(.fine).fontWeight(.semibold)
                    Text(leader?.words ?? DaemonAPI.ProjectEventLeader.noneWords)
                        .appText(.fine).foregroundStyle(.secondary)
                    ForEach(eventSources) { source in
                        VStack(alignment: .leading, spacing: 3) {
                            Text("\(source.providerName) · \(source.label)").fontWeight(.semibold)
                            Text("\(source.level.capitalized) · \(source.owner) · \(source.status)")
                                .appText(.fine).foregroundStyle(.secondary)
                            if let machine = source.machine {
                                Text(machine).appText(.fine).foregroundStyle(.secondary)
                            }
                            if let words = source.readWords {
                                Text(words).appText(.fine).foregroundStyle(.secondary)
                            }
                            Text(source.topicId).appText(.code).textSelection(.enabled)
                        }
                    }
                }
                ProjectConnectorGrants(client: client, project: project, sources: eventSources.map(\.topicId) +
                    (entries ?? []).map { "\($0.name):\($0.revision)" }).id(project)
                OwnerLockPinsSection(client: client)
                if let problem {
                    SheetNote(text: problem, reservesSpace: false)
                }
            }
            .sheet(item: $editing) { connector in
                ProjectPollingConnectorEditor(project: project, draft: connector) { request in
                    let answer = try await client.call("projects/setConnector", request, returning: DaemonAPI.ProjectConnectors.self)
                    entries = answer.connectors
                    eventSources = answer.eventSources ?? []
                    leader = answer.leader
                    editing = nil
                    await refresh()
                }
                .paperSheet()
            }
        } else {
            Color.clear.frame(height: 0)
                .task { await read() }
        }
    }

    private func connectorTitle(_ connector: DaemonAPI.ProjectConnector) -> String {
        switch connector.definition.kind {
        case "slack": "Slack"
        case "whatsapp": "WhatsApp"
        default: connector.name
        }
    }

    private func read() async {
        do {
            let answer = try await client.call("projects/connectors", ["project": project], returning: DaemonAPI.ProjectConnectors.self)
            entries = answer.connectors
            eventSources = answer.eventSources ?? []
            leader = answer.leader
            problem = nil
        } catch let error as JSONRPCError where error.isMethodNotFound {
            return
        } catch is CancellationError {
            return
        } catch {
            problem = ReportValueWords.sentence(error)
        }
    }
}

private struct ProjectPollingConnectorEditor: View {
    @Environment(\.dismiss) private var dismiss
    let project: String
    @State var draft: DaemonAPI.ProjectConnector
    let save: @MainActor (DaemonAPI.ProjectConnectorSet) async throws -> Void
    @State private var busy = false
    @State private var problem: String?

    private var isChat: Bool { draft.definition.kind == "googlechat" }
    private var isSentry: Bool { draft.definition.kind == "sentry" }
    private var isBetterStack: Bool { draft.definition.kind == "betterstack" }
    private var isForge: Bool { ["gitlab", "forgejo", "bitbucket", "azuredevops", "azureboards", "linear", "jira"].contains(draft.definition.kind) }
    private var needsServer: Bool { draft.definition.kind == "jira" }
    private var allowsServer: Bool { ["gitlab", "forgejo", "azuredevops", "azureboards", "jira"].contains(draft.definition.kind) }
    private var allowsIdentity: Bool { ["bitbucket", "jira"].contains(draft.definition.kind) }

    private var title: String {
        switch draft.definition.kind {
        case "googlechat": "Project Google Chat connector"
        case "sentry": "Project Sentry events"
        case "betterstack": "Project Better Stack events"
        case "gitlab": "Project GitLab events"
        case "forgejo": "Project Forgejo events"
        case "bitbucket": "Project Bitbucket events"
        case "azuredevops": "Project Azure Repos and Pipelines events"
        case "azureboards": "Project Azure Boards events"
        case "linear": "Project Linear events"
        case "jira": "Project Jira events"
        default: "Project email connector"
        }
    }

    private var endpointHint: String {
        switch draft.definition.kind {
        case "azuredevops": "organisation/project/repository"
        case "azureboards": "organisation/project"
        case "linear": "workspace/TEAM"
        case "jira": "PROJECT"
        default: "owner/repository"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title).appText(.title).fontWeight(.semibold)
            Form {
                TextField("Name", text: $draft.name).disabled(draft.revision > 0)
                if isChat {
                    TextField("Space", text: $draft.definition.endpoint, prompt: Text("spaces/…"))
                    TextField("Dedicated Pub/Sub subscription", text: Binding(
                        get: { draft.definition.subscription ?? "" },
                        set: { draft.definition.subscription = $0 }
                    ), prompt: Text("projects/…/subscriptions/…"))
                    TextField("Credentials secret name", text: $draft.definition.userSecret)
                } else if isSentry {
                    TextField("Organisation and project", text: $draft.definition.endpoint, prompt: Text("organisation/project"))
                    TextField("Event token secret name", text: $draft.definition.userSecret)
                } else if isBetterStack {
                    TextField("Team and monitor ID", text: $draft.definition.endpoint, prompt: Text("team/123"))
                    TextField("Uptime token secret name", text: $draft.definition.userSecret)
                } else if isForge {
                    TextField("Scope", text: $draft.definition.endpoint, prompt: Text(endpointHint))
                    TextField("Event token secret name", text: $draft.definition.userSecret)
                    if allowsIdentity {
                        TextField("Account email secret name (optional)", text: Binding(
                            get: { draft.definition.identitySecret ?? "" }, set: { draft.definition.identitySecret = $0.isEmpty ? nil : $0 }
                        ))
                    }
                    if allowsServer {
                        TextField(needsServer ? "HTTPS server" : "HTTPS server (optional)", text: Binding(
                            get: { draft.definition.server ?? "" }, set: { draft.definition.server = $0.isEmpty ? nil : $0 }
                        ))
                    }
                } else {
                    TextField("IMAP server", text: $draft.definition.endpoint, prompt: Text("imaps://imap.example.com"))
                    TextField("User secret name", text: $draft.definition.userSecret)
                    TextField("Password secret name", text: $draft.definition.passwordSecret)
                }
            }
            .disabled(busy)
            if let problem {
                SheetNote(text: problem, reservesSpace: false)
            }
            HStack {
                if draft.revision > 0 {
                    Button("Remove", role: .destructive) { submit(remove: true) }
                }
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                Button("Save") { submit(remove: false) }
                    .keyboardShortcut(.defaultAction)
                    .disabled(draft.name.isEmpty || draft.definition.endpoint.isEmpty
                              || draft.definition.userSecret.isEmpty
                              || needsServer && (draft.definition.server ?? "").isEmpty
                              || (isChat ? (draft.definition.subscription ?? "").isEmpty :
                                    !isSentry && !isBetterStack && !isForge && draft.definition.passwordSecret.isEmpty))
            }
            .disabled(busy)
        }
        .padding(20)
        .frame(width: 460)
        .interactiveDismissDisabled(busy)
    }

    private func submit(remove: Bool) {
        busy = true
        problem = nil
        Task {
            defer { busy = false }
            do {
                try await save(.init(project: project, name: draft.name, revision: draft.revision,
                                     definition: remove ? nil : draft.definition))
            } catch {
                problem = ReportValueWords.sentence(error)
            }
        }
    }
}
