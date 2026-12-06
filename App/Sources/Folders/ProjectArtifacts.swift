import AgentsKitCore
import SwiftUI

extension AppModel {
    var artifactFeaturesOn: Bool {
        (try? userScope.settings?.artifactFeatures?.decode(DaemonAPI.ArtifactFeatures.self))?.artifacts == true
    }

    /// The owned documents that a prompt in this folder can attach (#7995), asked of the
    /// machine the session or the draft is on. Empty with the artifacts feature off, or when
    /// that machine does not answer: the @ list then shows files only.
    func ownedDocuments(forAgent agentID: UUID?, folder: URL) async -> [DaemonAPI.OwnedDocument] {
        guard artifactFeaturesOn else { return [] }
        let client = agentID.map { client(forAgent: $0) } ?? draftHostClient
        let list = try? await client.call(DaemonAPI.Method.artifactsOwned,
                                          DaemonAPI.OwnedDocumentsAsk(folder: folder),
                                          returning: DaemonAPI.OwnedDocumentList.self)
        return list?.documents ?? []
    }
}

struct ProjectArtifactsSetting: View {
    @Environment(AppModel.self) private var model
    @State private var saving = false
    @State private var problem: String?

    var body: some View {
        Section {
            Toggle("Artifacts", isOn: Binding(get: { model.artifactFeaturesOn }, set: set))
                .toggleStyle(.switch)
                .accessibilityLabel("Artifacts")
                .disabled(saving || model.userScope.settings == nil)
            if let problem { Text(problem).foregroundStyle(Paper.secondary) }
        } footer: {
            Text("Browse project artifacts and their versions.")
                .appText(.fine)
                .foregroundStyle(Paper.secondary)
        }
        .paperListRow()
    }

    private func set(_ enabled: Bool) {
        saving = true
        Task {
            problem = await model.setUserPart(.artifactFeatures, DaemonAPI.ArtifactFeatures(artifacts: enabled))
            saving = false
        }
    }
}

struct ProjectArtifactsPage: View {
    @Environment(AppModel.self) private var model
    let folder: FolderKey

    var body: some View {
        if model.artifactFeaturesOn, let summary = model.work.folder(folder), let project = summary.project,
           let client = model.controlRequests, let pairing = ControlConfig.client, let store = model.workCache {
            ProjectArtifactBrowser(project: project, title: model.projectNames.name(of: project) ?? summary.name,
                                   client: client, cache: ProjectArtifactCache(store: store, client: pairing, project: project)) {
                let worktrees = try? await model.worktreeClient(folder.host).call(
                    DaemonAPI.Method.worktreesList, DaemonAPI.WorktreesListRequest(folder: folder.folder),
                    returning: DaemonAPI.WorktreesListResponse.self)
                let checkout = worktrees?.worktrees.first { worktree in
                    if worktree.root.standardizedFileURL == folder.folder { return true }
                    return folder.host == .mac && worktree.root.resolvingSymlinksInPath() == folder.folder.resolvingSymlinksInPath()
                }
                return checkout?.branch
            }
                .id("\(pairing)/\(project)")
        } else {
            ContentUnavailableView("Artifacts unavailable", icon: "archivebox",
                                   description: Text("Check Settings and your connection to the control plane."))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

struct ProjectArtifactBrowser: View {
    let project: String
    let title: String
    let client: DaemonClient
    @State var cache: ProjectArtifactCache
    let checkoutBranch: () async -> String?

    @State private var name = ""
    @State private var kind = ""
    @State private var label = ""
    @State private var pageQuery: DaemonAPI.ArtifactListRequest?
    @State private var cursors: [String] = []
    @State private var next: String?
    @State private var rows: [DaemonAPI.StoredArtifact] = []
    @State private var selected: Selection?
    @State private var back: [Selection] = []

    private struct Selection {
        var artifact: DaemonAPI.StoredArtifact
        var version: String?
        var lineageOpen = false
    }
    @State private var read: Date?
    @State private var problem: String?
    @State private var refreshing = false
    @State private var reload = 0

    private var query: DaemonAPI.ArtifactListRequest {
        .init(topic: project, name: filter(name), kind: filter(kind), label: filter(label))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                if selected != nil {
                    Button(back.isEmpty ? "Artifacts" : "Back", icon: "chevron.left") {
                        selected = back.popLast()
                    }
                        .buttonStyle(.paper)
                }
                Text(selected?.artifact.name ?? "\(title) / Artifacts")
                    .appText(.title)
                    .fontWeight(.semibold)
                    .lineLimit(1)
                Spacer()
            }
            if let selected {
                ProjectArtifactViewer(artifact: selected.artifact, pinned: selected.version,
                                      lineageOpen: selected.lineageOpen, project: project,
                                      client: client, cache: cache, checkoutBranch: checkoutBranch, revoke: revoke) { previous, version, target in
                    back.append(Selection(artifact: previous, version: version, lineageOpen: true))
                    self.selected = Selection(artifact: target.artifact, version: target.version.ref)
                }
                .id(ViewerIdentity(artifact: selected.artifact.ref, version: selected.version, depth: back.count))
            } else {
                browser
            }
        }
        .padding(20)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Paper.ground)
    }

    private struct ViewerIdentity: Hashable {
        let artifact: String
        let version: String?
        let depth: Int
    }

    private var browser: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                if let read { LastUpdateText(read: read) }
                if refreshing { Text("Refreshing…").appText(.fine).foregroundStyle(Paper.secondary) }
                Spacer()
                Button("Refresh", icon: "arrow.clockwise") { reload += 1 }
                    .buttonStyle(.paper)
                    .disabled(refreshing)
            }
            HStack {
                TextField("Search names and text", text: $name)
                Picker("Kind", selection: $kind) {
                    Text("All kinds").tag("")
                    ForEach(["archive", "binary", "build", "document", "image", "other", "package"], id: \.self) { kind in
                        Text(kind.capitalized).tag(kind)
                    }
                }
                .fixedSize()
                TextField("Filter by label key", text: $label)
            }
            if let problem {
                PaneBanner(tone: .failure, read == nil ? "Could not read artifacts." : "Could not refresh artifacts.", detail: problem) {
                    Button("Retry") { reload += 1 }.buttonStyle(.paper)
                }
            }
            results
            HStack {
                Text(rows.count == 1 ? "1 artifact on this page" : "\(rows.count) artifacts on this page").appText(.fine).foregroundStyle(Paper.secondary)
                Spacer()
                if !cursors.isEmpty {
                    Button("Previous page") { cursors.removeLast() }.buttonStyle(.paper).disabled(refreshing)
                }
                if let next {
                    Button("Next page") { cursors.append(next) }.buttonStyle(.paper).disabled(refreshing)
                }
            }
        }
        .task(id: Load(query: query, cursor: pageQuery == query ? cursors.last : nil, reload: reload)) {
            var request = query
            if pageQuery != query {
                pageQuery = query
                cursors = []
                rows = []
                next = nil
                read = nil
                if query.name != nil || query.label != nil {
                    do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
                }
            } else {
                request.cursor = cursors.last
            }
            await load(request)
        }
    }

    /// What an empty page says (#8383). A search or filter that finds nothing says so and how
    /// to widen it; only a project with no artifacts at all says how artifacts get there.
    private var emptyText: (title: String, icon: String, detail: String) {
        let searching = !name.isEmpty || !kind.isEmpty || !label.isEmpty
        if next != nil {
            return (searching ? "No matches on this page" : "No artifacts on this page",
                    "archivebox", "Open the next page to continue.")
        }
        if searching {
            return ("No matches", "magnifyingglass",
                    "No artifacts match this search. Change the search text, kind or label key.")
        }
        if !cursors.isEmpty {
            return ("No artifacts on this page", "archivebox", "Go to the previous page.")
        }
        return ("No artifacts in \(title)", "archivebox", "Artifacts appear when a build or session adds them.")
    }

    @ViewBuilder private var results: some View {
        if rows.isEmpty {
            if refreshing && read == nil {
                ProgressView("Reading artifacts…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if problem == nil {
                let empty = emptyText
                ContentUnavailableView(empty.title, icon: empty.icon, description: Text(empty.detail))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Spacer()
            }
        } else {
            Table(rows) {
                TableColumn("Name") { row in
                    Button(row.name) { selected = Selection(artifact: row) }
                        .buttonStyle(.link)
                }
                TableColumn("Kind") { Text($0.kind.capitalized) }.width(min: 75, ideal: 95)
                TableColumn("Size") { row in
                    if let bytes = row.size { Text(artifactSize(bytes)) } else { Text("—") }
                }.width(min: 70, ideal: 90)
                TableColumn("Changed") { Text(artifactDate($0.updated)) }.width(min: 100, ideal: 120)
            }
        }
    }

    private struct Load: Equatable {
        let query: DaemonAPI.ArtifactListRequest
        let cursor: String?
        let reload: Int
    }

    private func load(_ request: DaemonAPI.ArtifactListRequest) async {
        refreshing = true
        problem = nil
        if let kept = await cache.list(request), !Task.isCancelled {
            next = kept.0.next
            rows = kept.1
            read = kept.2
        }
        do {
            if let text = request.name, request.cursor == nil, let found = try await search(text, request) {
                try Task.checkCancellation()
                next = nil
                rows = found
                read = .now
                refreshing = false
                return
            }
            let page = try await client.call("artifacts/list", request, returning: DaemonAPI.ArtifactListPage.self)
            try Task.checkCancellation()
            await cache.keepList(request, page: page)
            try Task.checkCancellation()
            if let kept = await cache.list(request), !Task.isCancelled {
                next = kept.0.next
                rows = kept.1
                read = kept.2
            }
        } catch {
            guard !Task.isCancelled else { return }
            if artifactAccessLost(error) { await revoke() }
            problem = artifactError(error)
        }
        if !Task.isCancelled { refreshing = false }
    }

    /// The full-text search (#5961), best first, one page. The control plane applies the kind
    /// and label filters before it cuts the page (#8381), so a rare label is found; the label
    /// is checked here too, for a control plane from before #8381 that does not know it. Nil
    /// from a control plane that has no search: the name filter then lists.
    private func search(_ text: String, _ request: DaemonAPI.ArtifactListRequest) async throws -> [DaemonAPI.StoredArtifact]? {
        do {
            let page = try await client.call("artifacts/search",
                                             DaemonAPI.ArtifactSearchRequest(topic: request.topic, text: text, kind: request.kind, label: request.label),
                                             returning: DaemonAPI.ArtifactListPage.self)
            guard let label = request.label else { return page.artifacts }
            return page.artifacts.filter { $0.labels?[label] != nil }
        } catch let error as JSONRPCError where error.isMethodNotFound {
            return nil
        }
    }

    private func revoke() async {
        await cache.forget()
        selected = nil
        back.removeAll()
        rows = []
        next = nil
        read = nil
    }

    private func filter(_ value: String) -> String? {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

func artifactError(_ error: any Error) -> String {
    (error as? JSONRPCError)?.message ?? error.localizedDescription
}

func artifactAccessLost(_ error: any Error) -> Bool {
    (error as? JSONRPCError)?.code == DaemonAPI.Failure.notPermitted
}

func artifactSize(_ count: Int64) -> String {
    ByteCountFormatter.string(fromByteCount: count, countStyle: .file)
}

func artifactDate(_ raw: String) -> String {
    artifactTimestamp(raw).formatted(date: .abbreviated, time: .shortened)
}

func artifactTimestamp(_ raw: String) -> Date {
    (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(raw))
        ?? (try? Date.ISO8601FormatStyle().parse(raw))
        ?? .distantPast
}
