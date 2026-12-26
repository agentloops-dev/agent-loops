import AgentsKitCore
import SwiftUI
import UniformTypeIdentifiers
import UIKit

struct RemoteArtifactsRoot: View {
    @Environment(RemoteModel.self) private var model
    var body: some View {
        if let project = ProjectPick.wireProject(model.featuredProject) {
            RemoteArtifactsList(project: project).id(project)
        } else {
            RemoteEmptyState(icon: "archivebox", title: "Choose a project",
                             sentence: "Artifacts belong to a project.")
                .paperGround()
                .remotePageTitle("Artifacts")
        }
    }
}

private struct RemoteArtifactsList: View {
    @Environment(RemoteModel.self) private var model
    let project: String
    @State private var read = ArtifactPageRead<DaemonAPI.ArtifactListPage>()
    @State private var cursors: [String] = []
    @State private var find = ""

    var body: some View {
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        List {
            read.status("Could not read artifacts", retry: reload)
                .listRowBackground(Color.clear)
            if let page = read.value {
                if page.artifacts.isEmpty, !read.failed {
                    RemoteEmptyState(icon: "archivebox", title: "Nothing published",
                                     sentence: "Reports, builds and images an agent publishes in this project appear here.")
                        .frame(minHeight: 320)
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
                if !query.isEmpty, !page.artifacts.contains(where: { $0.name.localizedStandardContains(query) }) {
                    Text("No artifacts match on this page.").appText(.supporting).foregroundStyle(Paper.tertiary)
                        .listRowBackground(Color.clear)
                }
                ForEach(page.artifacts.newestFirst().filter { query.isEmpty || $0.name.localizedStandardContains(query) }) { artifact in
                    PlaceLink(place: .page(.projectArtifact(project: project, ref: artifact.ref, name: artifact.name))) {
                        row(artifact)
                    }
                }
                if !cursors.isEmpty {
                    Button("Previous page") { changePage(Array(cursors.dropLast())) }
                        .disabled(read.updating)
                }
                if let next = page.next {
                    Button("Next page") { changePage(cursors + [next]) }
                        .disabled(read.updating)
                }
            } else if !read.failed {
                RemoteLoadingRows(count: 3).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
            }
        }
        .searchable(text: $find, prompt: "Find artifacts")
        .phoneList()
        .remotePageTitle("Artifacts")
        .projectTitleMenu()
        .task(id: model.controlPlane.map(ObjectIdentifier.init)) { await load(cursors) }
        .refreshable { await load(cursors) }
    }

    private func row(_ artifact: DaemonAPI.StoredArtifact) -> some View {
        let date = (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(artifact.updated))
            ?? (try? Date.ISO8601FormatStyle().parse(artifact.updated))
        let size = artifact.size.map { ByteCountFormatter.string(fromByteCount: $0, countStyle: .file) }
        let detail = [artifact.kind.capitalized, size].compactMap { $0 }.joined(separator: " · ")
        let icon = artifact.kind == "document" ? "doc.text" : "archivebox"
        return RemoteItemRow(artifact.name, icon: icon, detail: detail,
                             note: date?.formatted(date: .abbreviated, time: .omitted))
    }

    private func reload() { changePage(cursors) }

    private func changePage(_ pages: [String]) {
        Task { await load(pages) }
    }

    private func load(_ pages: [String]) async {
        let applied = await read.load {
            guard project == ProjectPick.wireProject(model.featuredProject) else { throw CancellationError() }
            guard let client = model.controlPlane else { throw URLError(.notConnectedToInternet) }
            let request = DaemonAPI.ArtifactListRequest(topic: project, cursor: pages.last, project: project)
            return try await client.call("artifacts/list", request, returning: DaemonAPI.ArtifactListPage.self)
        }
        if applied { cursors = pages }
    }
}

struct RemoteArtifactPage: View {
    @Environment(RemoteModel.self) private var model
    let project: String
    let ref: String
    let name: String
    var inPane = false
    @State private var read = ArtifactPageRead<DaemonAPI.ArtifactRead>()
    @State private var export: ArtifactExport?
    @State private var exporting = false
    @State private var exportFailed = false

    var body: some View {
        if inPane {
            viewer
        } else {
            viewer
                .staleBanner()
                .navigationTitle(read.value?.artifact.name ?? name)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    copyVersionLink
                    Menu {
                        refresh
                    } label: {
                        Label("Artifact actions", toolbarIcon: "ellipsis.circle")
                    }
                }
        }
    }

    private var viewer: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            if inPane {
                HStack {
                    Text(read.value?.artifact.name ?? name)
                        .appText(.reading)
                        .accessibilityAddTraits(.isHeader)
                    Spacer()
                    Menu {
                        copyVersionLink
                        refresh
                    } label: {
                        Label("Artifact actions", icon: "ellipsis.circle").labelStyle(.iconOnly)
                    }
                }
            }
            read.status("Could not read this artifact", retry: retry)
            if exportFailed { PaneBanner(tone: .failure, "Could not save the file.") }
            if let result = read.value {
                let version = result.version
                Text("Updated \(Self.updated(version.created))").appText(.supporting).foregroundStyle(Paper.secondary)
                    .accessibilityAddTraits(.isHeader)
                if let layers = version.layers, !layers.isEmpty {
                    if layers.count == 1, let layer = layers.first {
                        preview(layer, fallbackName: result.artifact.name)
                    } else {
                        layersList(layers, fallbackName: result.artifact.name).id(version.ref)
                    }
                } else {
                    PageEmpty("No preview", icon: "doc", line: "This version has no files.")
                }
            } else if !read.failed {
                ProgressView("Reading artifact…")
            }
        }
        .padding(Paper.Space.m)
        .frame(maxWidth: 600, maxHeight: .infinity, alignment: .topLeading)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .paperGround()
        .fileExporter(isPresented: $exporting, document: export, contentType: export?.type ?? .data,
                      defaultFilename: export?.name) { result in
            if case .failure = result { exportFailed = true }
            export = nil
        }
        .task(id: model.controlPlane.map(ObjectIdentifier.init)) { await load() }
    }

    @ViewBuilder private var copyVersionLink: some View {
        if let version = read.value?.version {
            Button {
                UIPasteboard.general.string = version.ref
            } label: {
                Label("Copy version link", toolbarIcon: "link")
            }
        }
    }

    private var refresh: some View {
        Button("Refresh", icon: "arrow.clockwise", action: retry)
            .disabled(read.updating)
    }

    private func layersList(_ layers: [DaemonAPI.StoredArtifactLayer], fallbackName: String) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                ForEach(layers.enumerated(), id: \.offset) { index, layer in
                    let title = layer.title ?? "File \(index + 1)"
                    Text(title).appText(.reading).accessibilityAddTraits(.isHeader)
                    preview(layer, fallbackName: fallbackName).frame(height: 320)
                }
            }
        }
    }

    private func preview(_ layer: DaemonAPI.StoredArtifactLayer, fallbackName: String) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            StoredArtifactPreview(layer: layer)
            if let data = layer.data {
                Button("Save File", icon: "arrow.down.circle") {
                    exportFailed = false
                    export = ArtifactExport(data: data, name: layer.title ?? fallbackName, mediaType: layer.mediaType)
                    exporting = true
                }
                .buttonStyle(.paper)
            }
        }
    }

    // The version's own time, not when this page read it (#10520).
    private static func updated(_ raw: String) -> String {
        let date = (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(raw))
            ?? (try? Date.ISO8601FormatStyle().parse(raw))
        return date?.formatted(.relative(presentation: .named)) ?? raw
    }

    private func retry() { Task { await load() } }

    private func load() async {
        await read.load {
            guard project == ProjectPick.wireProject(model.featuredProject) else { throw CancellationError() }
            guard let client = model.controlPlane else { throw URLError(.notConnectedToInternet) }
            let request = DaemonAPI.ArtifactReadRequest(ref: ref, content: true, project: project)
            let result = try await client.call("artifacts/get", request, returning: DaemonAPI.ArtifactRead.self)
            if inPane, result.version.ref != ref || result.version.tombstone == true {
                throw CocoaError(.fileReadNoSuchFile)
            }
            return result
        }
    }
}

@MainActor @Observable
private final class ArtifactPageRead<Value: Sendable> {
    private(set) var value: Value?
    private var readAt: Date?
    private(set) var failed = false
    private var reading: UUID?
    var updating: Bool { reading != nil }

    @discardableResult
    func load(_ fetch: () async throws -> Value) async -> Bool {
        let id = UUID()
        reading = id
        failed = false
        defer { if reading == id { reading = nil } }
        do {
            let result = try await fetch()
            guard !Task.isCancelled, reading == id else { return false }
            value = result
            readAt = .now
            return true
        } catch {
            guard !Task.isCancelled, reading == id else { return false }
            if error is CancellationError { return false }
            if (error as? JSONRPCError)?.code == DaemonAPI.Failure.notPermitted {
                value = nil
                readAt = nil
            }
            failed = true
            return false
        }
    }

    @ViewBuilder
    func status(_ message: String, retry: @escaping () -> Void) -> some View {
        if failed {
            RemoteErrorBanner(title: message,
                              sentence: readAt.map { "Last update \($0.formatted(.relative(presentation: .named)))." },
                              retry: retry)
                .listRowInsets(EdgeInsets())
        } else if updating, value != nil {
            PageUpdating()
        }
    }
}

private struct ArtifactExport: FileDocument {
    static let readableContentTypes: [UTType] = [.data]
    let data: Data
    let name: String
    let type: UTType

    init(data: Data, name: String, mediaType: String) {
        self.data = data
        self.name = name
        self.type = UTType(mimeType: mediaType) ?? .data
    }

    init(configuration: ReadConfiguration) throws {
        guard let data = configuration.file.regularFileContents else { throw CocoaError(.fileReadCorruptFile) }
        self.data = data
        name = configuration.file.filename ?? "Artifact"
        type = configuration.contentType
    }

    func fileWrapper(configuration: WriteConfiguration) throws -> FileWrapper {
        FileWrapper(regularFileWithContents: data)
    }
}
