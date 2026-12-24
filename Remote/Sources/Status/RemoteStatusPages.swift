import AgentsKitCore
import SwiftUI

extension RemoteModel {
    /// Use the project of the page that started the read, even if the picker changes before the call.
    func statusRead<Result: Decodable & Sendable>(
        _ method: String, _ request: some Encodable & Sendable, project: ProjectWindowKey?,
        on host: MachineRef, returning: Result.Type
    ) async throws -> Result {
        var fields = try JSONValue.encoding(request).objectValue ?? [:]
        if let id = ProjectPick.wireProject(project) { fields["project"] = .string(id) }
        return try await DaemonClient.$patience.withValue(.seconds(8)) {
            try await forge(method, JSONValue.object(fields), returning: Result.self, on: host)
        }
    }
}

struct RemoteAutopilotStatus: View {
    @Environment(RemoteModel.self) private var model
    @State private var status: DaemonAPI.AutopilotStatus?
    @State private var readAt: Date?
    @State private var reading = false
    @State private var failed = false

    var body: some View {
        List {
            if model.isConnected, model.shownProjectFolder != nil, status == nil, !failed {
                PageFirstLoad(.rows, reading: "Reading Autopilot…")
            } else if reading {
                PageUpdating()
            } else if failed, model.isConnected {
                PaneBanner(tone: .failure, "Could not read Autopilot.") {
                    Button("Try Again") { Task { await reload() } }.buttonStyle(.paper)
                }
            }
            if let readAt, !model.isStale { LastUpdateText(read: readAt) }
            if let status {
                Section {
                    Text(StatusSection.autopilotWords(status.mode) ?? "")
                    if status.rows.isEmpty {
                        PageEmpty("No work yet", icon: "clock.arrow.circlepath",
                                  line: "Autopilot's work in this project shows here.")
                    }
                    ForEach(status.rows, id: \.ref) { row in
                        PaperRow(row.ref, detail: row.reason.isEmpty ? row.state.rawValue.capitalized : row.reason,
                                 icon: "clock.arrow.circlepath", time: nil)
                    }
                }
            } else if model.shownProjectFolder == nil {
                ContentUnavailableView("No project", icon: "folder")
            }
        }
        .phoneList()
        .navigationTitle(StatusSection.autopilot)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: model.isConnected) { await reload() }
        .refreshable { await reload() }
    }

    private func reload() async {
        guard model.isConnected, !reading, let folder = model.shownProjectFolder else { return }
        reading = true
        defer { reading = false }
        do {
            status = try await model.statusRead(DaemonAPI.Method.autopilotStatus,
                                                DaemonAPI.AutopilotRequest(folder: folder.folder),
                                                project: model.shownProject, on: folder.host,
                                                returning: DaemonAPI.AutopilotStatus.self)
            readAt = Date()
            failed = false
        } catch {
            if !Task.isCancelled { failed = true }
        }
    }
}

struct RemoteStatusConnectors: View {
    @Environment(RemoteModel.self) private var model
    let personal: Bool
    @State private var snapshots: [MachineRef: DaemonAPI.MCPHealthSnapshot] = [:]
    @State private var reading = false
    @State private var failed = false
    @State private var find = ""

    private var title: String { personal ? WelcomeRail.yourConnectors : StatusSection.connectors }

    var body: some View {
        let folders = personal ? [] : model.shownFolders
        let hasRows = personal ? snapshots[.mac]?.personal.isEmpty == false
            : folders.contains { snapshots[$0.host]?.servers(in: $0.key.folder.path).isEmpty == false }
        let hasProblems = personal ? snapshots[.mac]?.problem(in: nil) != nil
            : folders.contains { snapshots[$0.host]?.problem(in: $0.key.folder.path) != nil }
        List {
            if model.isConnected, snapshots.isEmpty, !failed {
                RemoteLoadingRows(count: 3).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
            } else if reading {
                PageUpdating()
            } else if (failed || hasProblems), model.isConnected {
                RemoteErrorBanner(title: "Could not read some connectors",
                                  sentence: "The rows below are the last that were read.",
                                  retry: { Task { await reload() } })
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
            }
            if let read = snapshots.values.map(\.at).min(), !model.isStale {
                LastUpdateText(read: read)
            }
            if personal {
                ForEach((snapshots[.mac]?.personal ?? []).filter(matches)) { server in
                    RemoteConnectorRow(server: server)
                }
            } else {
                ForEach(folders, id: \.key) { folder in
                    let servers = (snapshots[folder.host]?.servers(in: folder.key.folder.path) ?? []).filter(matches)
                    if !servers.isEmpty {
                        Section(folder.name) {
                            ForEach(servers) { RemoteConnectorRow(server: $0) }
                        }
                    }
                }
            }
            if hasRows, !hasMatches {
                Text("No connectors match.").appText(.supporting).foregroundStyle(Paper.tertiary)
                    .listRowBackground(Color.clear)
            }
            if !reading, !failed, !hasProblems, !hasRows, !snapshots.isEmpty {
                RemoteEmptyState(icon: "bolt.horizontal.circle", title: "No connectors yet",
                                 sentence: personal ? "A connector gives your agents a tool, such as GitHub or email."
                                     : "A connector gives this project’s agents a tool, such as GitHub or email.")
                    .frame(minHeight: 320)
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
            }
        }
        .searchable(text: $find, prompt: "Find connectors")
        .phoneList()
        .remotePageTitle(title)
        .task(id: model.isConnected) { await reload() }
        .refreshable { await reload() }
    }

    private var query: String { find.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func matches(_ server: DaemonAPI.MCPServerHealth) -> Bool {
        query.isEmpty || server.name.localizedStandardContains(query)
            || MCPHealthWords.kind(server).localizedStandardContains(query)
    }

    private var hasMatches: Bool {
        let all = personal ? (snapshots[.mac]?.personal ?? [])
            : model.shownFolders.flatMap { snapshots[$0.host]?.servers(in: $0.key.folder.path) ?? [] }
        return all.contains(where: matches)
    }

    private func reload() async {
        guard model.isConnected, !reading else { return }
        reading = true
        defer { reading = false }
        let hosts: Set<MachineRef> = personal ? [.mac] : Set(model.shownFolders.map(\.host))
        let project = personal ? nil : model.shownProject
        var missed = false
        for host in hosts {
            do {
                snapshots[host] = try await model.statusRead(DaemonAPI.Method.mcpHealth, DaemonAPI.Empty(),
                                                             project: project, on: host,
                                                             returning: DaemonAPI.MCPHealthSnapshot.self)
            } catch {
                if Task.isCancelled { return }
                missed = true
            }
        }
        failed = missed
    }
}

/// One connector (#10371): the shared item row with its health in a word. The line under the name is how it does.
private struct RemoteConnectorRow: View {
    let server: DaemonAPI.MCPServerHealth

    var body: some View {
        let mark = MCPHealthWords.mark(server)
        RemoteItemRow(server.name, icon: "bolt.horizontal.circle", detail: MCPHealthWords.healthLine(server),
                      state: (Self.words(mark), Self.tone(mark)))
    }

    private static func words(_ mark: MCPHealthWords.Mark) -> String {
        switch mark {
        case .ok: "Ready"
        case .checking: "Checking"
        case .warning: "Problem"
        case .needsYou: "Needs you"
        case .quiet: "Not started"
        }
    }

    private static func tone(_ mark: MCPHealthWords.Mark) -> RemoteItemTone {
        switch mark {
        case .ok: .ok
        case .checking: .working
        case .warning: .failure
        case .needsYou: .attention
        case .quiet: .quiet
        }
    }
}
