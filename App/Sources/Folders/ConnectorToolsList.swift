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
    let client: DaemonClient
    let project: String
    let sources: [String]

    @State private var answer: DaemonAPI.ConnectorActionGrants?
    @State private var failure: String?
    @State private var busy = false
    @State private var destinationID = ""
    @State private var action = GitHubAction.issues
    @State private var kind = CallerKind.person
    @State private var caller = ""
    @State private var item = ""
    @State private var level = DaemonAPI.ConnectorToolLevel.ask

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

    private enum GitHubAction: String, CaseIterable {
        case issues = "forge/issues"
        case issue = "forge/issue"
        case pulls = "forge/pulls"
        case pull = "forge/pull"
        case checks = "forge/checks"
        case comment = "forge/comment"

        var title: String {
            switch self {
            case .issues: "List issues"
            case .issue: "Read an issue"
            case .pulls: "List pull requests"
            case .pull: "Read a pull request"
            case .checks: "Read checks"
            case .comment: "Comment on a pull request"
            }
        }

        var itemKind: String? {
            switch self {
            case .issue: "issue"
            case .pull, .comment: "pr"
            default: nil
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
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
                    if let failure { SheetNote(text: failure, reservesSpace: false) }
                }
            }
        }
        .task(id: sources) { await read() }
    }

    private func grantRow(_ grant: DaemonAPI.ConnectorActionGrant,
                          destinations: [DaemonAPI.ConnectorGrantDestination]) -> some View {
        let destination = destinations.first {
            $0.connection == grant.connection && $0.target.container == grant.target.container
        }
        let label = destination?.label ?? "Repository \(grant.target.container)"
        let title = GitHubAction(rawValue: grant.operation.name)?.title ?? grant.operation.name
        let caller = grant.caller.kind == "person" ? "Project owner" : grant.caller.id
        return HStack {
            VStack(alignment: .leading, spacing: 3) {
                Text("\(title) · \(label)").fontWeight(.semibold)
                let parts = ["Installation \(grant.target.account)", grant.target.item, caller, ConnectorToolWords.title(grant.level)]
                Text(parts.compactMap { $0 }.joined(separator: " · ")).appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Button("Revoke") { update(id: grant.id, grant: nil) }.disabled(busy)
        }
    }

    private func editor(_ destinations: [DaemonAPI.ConnectorGrantDestination], selected: DaemonAPI.ConnectorGrantDestination,
                        scope: DaemonAPI.ConnectorGrantScope, person: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Picker("GitHub repository", selection: Binding(get: { selected.id }, set: { destinationID = $0 })) {
                ForEach(destinations) { destination in
                    Text("\(destination.label) · Installation \(destination.target.account)").tag(destination.id)
                }
            }
            Picker("Action", selection: $action) {
                ForEach(GitHubAction.allCases, id: \.self) { entry in Text(entry.title).tag(entry) }
            }
            .onChange(of: action) { _, _ in item = "" }
            if let itemKind = action.itemKind {
                TextField(itemKind == "pr" ? "Pull request number (optional)" : "Issue number (optional)", text: $item)
            }
            Picker("Caller", selection: $kind) {
                ForEach(CallerKind.allCases, id: \.self) { entry in Text(entry.title).tag(entry) }
            }
            if kind != .person {
                TextField(kind == .session ? "Session ID" : "Workflow ID", text: $caller)
            }
            Picker("Permission", selection: $level) {
                ForEach(DaemonAPI.ConnectorToolLevel.allCases, id: \.self) { entry in
                    Text(ConnectorToolWords.title(entry)).tag(entry)
                }
            }
            Button("Add Grant") {
                let id = UUID().uuidString
                let name = kind == .person ? person : caller.trimmingCharacters(in: .whitespacesAndNewlines)
                let identity = DaemonAPI.ConnectorGrantCaller(scope: scope, kind: kind.rawValue, id: name, person: person)
                let operation = DaemonAPI.ConnectorGrantOperation(name: action.rawValue, writes: action == .comment)
                let resource = action.itemKind.flatMap { item.isEmpty ? nil : "\($0):\(item)" }
                update(id: id, grant: .init(id: id, destination: selected, caller: identity,
                                            operation: operation, item: resource, level: level))
            }
            .disabled(kind != .person && caller.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                      !item.isEmpty && !validItem)
        }
        .disabled(busy)
    }

    private var validItem: Bool {
        guard let number = Int64(item), number > 0 else { return false }
        return String(number) == item
    }

    private func read() async {
        if let values = try? await client.call("projects/actionGrants", ["project": project], returning: DaemonAPI.ConnectorActionGrants.self) {
            answer = values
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
