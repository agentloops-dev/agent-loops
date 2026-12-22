import AgentsKitCore
import SwiftUI
import UniformTypeIdentifiers

struct MainWindowArtifactsPage: View {
    static let title = "Artifacts"

    @Environment(AppModel.self) private var model
    let filter: ProjectWindowKey?
    @Binding var find: String
    @State private var rows: [String: Row] = [:]
    @State private var pending: [PageRequest] = []
    @State private var failures: [PageRequest] = []
    @State private var opened: Row?
    @State private var reading = false
    @State private var loadedScope: Scope?
    @State private var pageNumber = 0
    @State private var choosingFile = false
    @State private var publishing = false
    @State private var publishProblem: String?

    private struct Project: Hashable {
        let id: String
        let folder: FolderKey
    }

    private struct PageRequest: Hashable {
        let project: Project
        var cursor: String? = nil
    }

    private struct Row {
        let project: Project
        let artifact: DaemonAPI.StoredArtifact
    }

    private struct Scope: Equatable {
        let projects: [Project]
        let pairing: UUID?
        let client: ObjectIdentifier?
        let name: String
    }

    private struct Load: Equatable {
        let scope: Scope
        let page: Int
    }

    private var projects: [Project] {
        model.allProjectGroups.compactMap { group in
            let key = ProjectWindowKey(group.main)
            guard filter == nil || filter == key, case .project(let id) = key else { return nil }
            return Project(id: id, folder: group.main.key)
        }
    }

    private var publishProject: Project? {
        filter == nil ? nil : projects.first
    }

    var body: some View {
        let scope = Scope(projects: projects, pairing: ControlConfig.client,
                          client: model.controlRequests.map(ObjectIdentifier.init),
                          name: find.trimmingCharacters(in: .whitespacesAndNewlines))
        Group {
            if let opened {
                ProjectArtifactsPage(folder: opened.project.folder, openedArtifact: opened.artifact) { accessLost in
                    if accessLost {
                        rows = rows.filter { $0.value.project != opened.project }
                        pending.removeAll { $0.project == opened.project }
                        failures.append(PageRequest(project: opened.project))
                    }
                    self.opened = nil
                }
                .id(opened.artifact.ref)
            } else {
                list
            }
        }
        .task(id: Load(scope: scope, page: pageNumber)) {
            if loadedScope != scope {
                loadedScope = scope
                opened = nil
                rows = [:]
                failures = []
                pending = scope.projects.map { PageRequest(project: $0) }
                if !scope.name.isEmpty {
                    do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
                }
            }
            await readPages(name: scope.name.isEmpty ? nil : scope.name)
        }
        .fileImporter(isPresented: $choosingFile, allowedContentTypes: [.data]) { result in
            guard let project = publishProject, let client = model.controlRequests else { return }
            switch result {
            case .success(let url):
                publishing = true
                publishProblem = nil
                Task { await publish(url, to: project, client: client) }
            case .failure(let error):
                publishProblem = artifactError(error)
            }
        }
    }

    private var list: some View {
        let items = rows.values.map { row in
            let artifact = row.artifact
            let name = model.projectWindowName(.project(row.project.id)) ?? row.project.id
            return PaperListPageRow(id: artifact.ref, name: artifact.name, kind: artifact.kind.capitalized,
                                    state: (artifact.heads?.count ?? 0) > 1 ? "Competing versions" : "Published",
                                    projects: [name])
        }.sorted {
            let order = $0.name.localizedStandardCompare($1.name)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
        return VStack(spacing: 0) {
            if let publishProblem {
                PaneBanner(tone: .failure, "Could not publish the artifact.", detail: publishProblem)
            }
            PaperListPage(title: LocalizedStringKey(Self.title), findPrompt: "Find artifacts",
                          addTitle: "Publish Artifact…",
                          addHelp: publishProject == nil ? "Select a project to publish an artifact." : nil,
                          emptyMessage: emptyMessage,
                          noMatchesMessage: reading || !pending.isEmpty || !failures.isEmpty ? "" : "No artifacts match.",
                          rows: items, find: $find, open: { opened = rows[$0] },
                          add: publishProject != nil && model.controlRequests != nil && !publishing
                              ? { choosingFile = true } : nil)
            if reading || publishing {
                ProgressView(publishing ? "Publishing…" : "Reading artifacts…")
                    .controlSize(.small)
                    .padding(Paper.Space.s)
            } else if model.controlRequests != nil, !failures.isEmpty || !pending.isEmpty {
                HStack {
                    if !failures.isEmpty {
                        Text("Some projects could not be read.")
                            .appText(.supporting)
                    }
                    Button(failures.isEmpty ? "Load more" : "Retry") { pageNumber += 1 }
                        .buttonStyle(.paper)
                }
                .padding(Paper.Space.s)
            }
        }
    }

    private var emptyMessage: LocalizedStringKey {
        if model.controlRequests == nil { return "Connect to the control plane to read artifacts." }
        if reading || !failures.isEmpty || !pending.isEmpty { return "" }
        return "No published artifacts."
    }

    private func readPages(name: String?) async {
        guard let client = model.controlRequests else {
            reading = false
            return
        }
        reading = true
        defer { if !Task.isCancelled { reading = false } }
        let retrying = !failures.isEmpty
        let requests = retrying ? failures : pending
        if retrying { failures = [] } else { pending = [] }
        for request in requests {
            do {
                try Task.checkCancellation()
                let query = DaemonAPI.ArtifactListRequest(topic: request.project.id, name: name, cursor: request.cursor)
                let page = try await client.call("artifacts/list", query, returning: DaemonAPI.ArtifactListPage.self)
                try Task.checkCancellation()
                for artifact in page.artifacts {
                    rows[artifact.ref] = Row(project: request.project, artifact: artifact)
                }
                if let cursor = page.next, cursor != request.cursor {
                    pending.append(PageRequest(project: request.project, cursor: cursor))
                }
            } catch {
                guard !Task.isCancelled else { return }
                if artifactAccessLost(error) {
                    rows = rows.filter { $0.value.project != request.project }
                }
                failures.append(request)
            }
        }
    }

    private func publish(_ url: URL, to project: Project, client: DaemonClient) async {
        defer { publishing = false }
        do {
            let request = try await PublishRequest.file(url, project: project.id)
            let result = try await client.call("artifacts/put", request, returning: DaemonAPI.ArtifactRead.self)
            guard projects.contains(project), model.controlRequests === client else { return }
            rows[result.artifact.ref] = Row(project: project, artifact: result.artifact)
            find = ""
        } catch {
            publishProblem = artifactError(error)
        }
    }
}

private struct PublishRequest: Encodable {
    struct Layer: Encodable {
        let title: String
        let mediaType: String
        let data: Data
    }

    let topic: String
    let id: String
    let name: String
    let kind: String
    let layers: [Layer]

    static func file(_ url: URL, project: String) async throws -> Self {
        try await Task.detached {
            let access = url.startAccessingSecurityScopedResource()
            defer { if access { url.stopAccessingSecurityScopedResource() } }
            let values = try url.resourceValues(forKeys: [.isRegularFileKey, .contentTypeKey])
            guard values.isRegularFile == true else { throw FileProblem.regularFile }
            let limit = 24 * 1024 * 1024
            let file = try FileHandle(forReadingFrom: url)
            defer { try? file.close() }
            let data = try file.read(upToCount: limit + 1) ?? Data()
            guard data.count <= limit else { throw FileProblem.tooLarge }
            let type = values.contentType
            let name = url.lastPathComponent
            let kind: String
            if type?.conforms(to: .image) == true {
                kind = "image"
            } else if type?.conforms(to: .text) == true || type == .pdf {
                kind = "document"
            } else if type?.conforms(to: .archive) == true {
                kind = "archive"
            } else {
                kind = "other"
            }
            return Self(topic: project, id: UUID().uuidString.lowercased(), name: name, kind: kind,
                        layers: [.init(title: name, mediaType: type?.preferredMIMEType ?? "application/octet-stream", data: data)])
        }.value
    }

    private enum FileProblem: LocalizedError {
        case regularFile
        case tooLarge

        var errorDescription: String? {
            switch self {
            case .regularFile: "Select a file."
            case .tooLarge: "Select a file of 24 MiB or less."
            }
        }
    }
}
