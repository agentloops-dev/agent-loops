import AgentsKitCore
import AppKit
import SwiftUI

struct ProjectArtifactViewer: View {
    @State var artifact: DaemonAPI.StoredArtifact
    let project: String
    let client: DaemonClient
    let cache: ProjectArtifactCache
    let revoke: () async -> Void
    let openLinked: (DaemonAPI.StoredArtifact, String, DaemonAPI.ArtifactRead) -> Void

    init(artifact: DaemonAPI.StoredArtifact, pinned: String?, lineageOpen: Bool, project: String,
         client: DaemonClient, cache: ProjectArtifactCache, revoke: @escaping () async -> Void,
         openLinked: @escaping (DaemonAPI.StoredArtifact, String, DaemonAPI.ArtifactRead) -> Void) {
        _artifact = State(initialValue: artifact)
        _selected = State(initialValue: pinned)
        _lineageOpen = State(initialValue: lineageOpen)
        self.project = project
        self.client = client
        self.cache = cache
        self.revoke = revoke
        self.openLinked = openLinked
    }

    @State private var versions: [DaemonAPI.StoredArtifactVersion] = []
    @State private var before: Int?
    @State private var selected: String?
    @State private var version: DaemonAPI.StoredArtifactVersion?
    @State private var layerIndex = 0
    @State private var read: Date?
    @State private var previewProblem: String?
    @State private var historyProblem: String?
    @State private var actionProblem: String?
    @State private var refreshing = false
    @State private(set) var restoring = false
    @State private var confirmRestore = false
    @State private var retry = 0

    @State private var lineageOpen = false
    @State var lineageRetry = 0
    @State var lineage = ProjectArtifactLineage()

    private var pinnedRef: String {
        selected ?? "\(artifact.ref.prefix { $0 != "#" })#\(artifact.head)"
    }

    private var visibleVersion: DaemonAPI.StoredArtifactVersion? {
        version?.ref == pinnedRef ? version : nil
    }

    @State var linkedNode: DaemonAPI.LineageNode?

    var lineageRef: String? {
        guard lineageOpen, let version = visibleVersion, version.tombstone != true else { return nil }
        return version.ref
    }

    private var oldestRead: Date? {
        [visibleVersion == nil ? nil : read, lineageRef == lineage.ref ? lineage.read : nil].compactMap { $0 }.min()
    }

    private var selectedRef: String {
        selected ?? artifact.ref
    }

    private var layer: DaemonAPI.StoredArtifactLayer? {
        guard let layers = visibleVersion?.layers, layers.indices.contains(layerIndex) else { return nil }
        return layers[layerIndex]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                if let oldestRead { LastUpdateText(read: oldestRead) }
                if refreshing { Text("Refreshing…").appText(.fine).foregroundStyle(Paper.secondary) }
            }
            if let actionProblem { PaneBanner(tone: .failure, actionProblem) }
            if let previewProblem {
                PaneBanner(tone: .failure, "Could not read this version.", detail: previewProblem) {
                    Button("Retry") { retry += 1 }.buttonStyle(.paper)
                }
            }
            actions
            if (artifact.heads?.count ?? 0) > 1 {
                PaneBanner(tone: .attention, "Two or more versions have changes.",
                           detail: "Use version history to see each version.")
            }
            HStack(alignment: .top, spacing: 12) {
                content.frame(maxWidth: .infinity, maxHeight: .infinity)
                Divider()
                history.frame(width: 198)
            }
        }
        .task { await loadHistory() }
        .task(id: PreviewRequest(ref: selectedRef, retry: retry)) { await loadPreview() }
        .task(id: LineageRequest(ref: lineageRef, retry: lineageRetry)) {
            guard let ref = lineageRef else { return }
            await DaemonClient.$patience.withValue(.seconds(20)) {
                await loadLineage(ref)
            }
        }
        .task(id: linkedNode) {
            guard let linkedNode, let ref = lineageRef else { return }
            await DaemonClient.$patience.withValue(.seconds(20)) {
                await openLinkedVersion(linkedNode, from: ref)
            }
        }
        .onChange(of: lineageRef) { linkedNode = nil }
        .confirmationDialog("Restore this version?", isPresented: $confirmRestore) {
            Button("Restore") {
                guard let version = visibleVersion else { return }
                Task { await restore(version) }
            }
        } message: {
            Text("This adds a new version with the selected content.")
        }
    }

    private struct PreviewRequest: Equatable {
        let ref: String
        let retry: Int
    }

    private struct LineageRequest: Equatable {
        let ref: String?
        let retry: Int
    }

    private var actions: some View {
        HStack {
            if let version = visibleVersion {
                Button("Download v\(version.number)") { download() }
                    .buttonStyle(.paperProminent)
                    .disabled(layer?.data == nil)
                Button("Copy version link") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(version.ref, forType: .string)
                }
                .buttonStyle(.paper)
                if version.digest != artifact.head, version.tombstone != true, (artifact.heads?.count ?? 0) < 2 {
                    Button(restoring ? "Restoring…" : "Restore v\(version.number)") { confirmRestore = true }
                        .buttonStyle(.paper)
                        .disabled(restoring || refreshing)
                }
            }
        }
    }

    private var content: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                preview
                if let version = visibleVersion {
                    metadata(version)
                    if version.tombstone != true {
                        Divider()
                        DisclosureGroup("Lineage", isExpanded: $lineageOpen) {
                            lineageContent
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private var preview: some View {
        if let version = visibleVersion, let layer {
            if let layers = version.layers, layers.count > 1 {
                Picker("File", selection: $layerIndex) {
                    ForEach(Array(layers.enumerated()), id: \.offset) { index, file in
                        Text(file.title ?? "File \(index + 1)").tag(index)
                    }
                }
            }
            StoredArtifactPreview(layer: layer)
                .id(layer.digest)
                .frame(height: 240)
        } else if refreshing && visibleVersion == nil {
            ProgressView("Reading version…").frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            ContentUnavailableView("Preview unavailable", icon: "doc",
                                   description: Text("Select another version from the list."))
        }
    }

    private func metadata(_ version: DaemonAPI.StoredArtifactVersion) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            if let layer { Text("v\(version.number) · \(layer.mediaType) · \(artifactSize(layer.size))") }
            Text("\(source(version.author)) · \(artifactDate(version.created))")
            Text(version.digest).fontDesign(.monospaced).textSelection(.enabled)
            if let until = version.retainUntil { Text("Kept until \(artifactDate(until)).") }
            if version.hold == true { Text("Legal hold is on.") }
            if version.enforcement == "store" {
                Text("Dragon Rider enforces retention. The folder account can delete the files.")
            } else if version.enforcement == "bucket-lock" {
                Text("The bucket enforces \(version.lockMode ?? "retention").")
            }
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
    }

    private var history: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Versions").appText(.reading).fontWeight(.semibold)
            if let historyProblem {
                PaneBanner(tone: .failure, historyProblem) {
                    Button("Retry") { Task { await loadHistory() } }.buttonStyle(.paper)
                }
            }
            List(versions) { entry in
                Button {
                    selected = entry.ref
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(historyTitle(entry)).fontWeight(.medium)
                        Text("\(artifactDate(entry.created)) · \(entry.capture?.capitalized ?? "Unknown")")
                            .appText(.fine).foregroundStyle(Paper.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .paperRow()
                }
                .buttonStyle(.plain)
                .listRowBackground(entry.digest == version?.digest ? Paper.selection : Color.clear)
                .accessibilityAddTraits(entry.digest == version?.digest ? .isSelected : [])
                .disabled(restoring)
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            if let before {
                Button("Older versions") { Task { await loadHistory(before: before) } }
                    .buttonStyle(.paper)
                    .disabled(restoring)
            }
        }
    }

    private func historyTitle(_ entry: DaemonAPI.StoredArtifactVersion) -> String {
        if entry.digest == artifact.head { return "v\(entry.number) · Current" }
        if artifact.heads?.contains(entry.digest) == true { return "v\(entry.number) · Diverged" }
        return "v\(entry.number)"
    }

    private func source(_ author: String) -> String {
        if let name = author.split(separator: ":", maxSplits: 1).last, author.hasPrefix("session:") {
            return "Session \(name)"
        }
        if let name = author.split(separator: ":", maxSplits: 1).last, author.hasPrefix("person:") {
            return "Person \(name)"
        }
        return "Unknown source"
    }

    private func loadHistory(before cursor: Int? = nil) async {
        historyProblem = nil
        await showKeptHistory(before: cursor)
        do {
            let request = DaemonAPI.ArtifactHistoryRequest(ref: artifact.ref, before: cursor)
            let page = try await client.call("artifacts/versions", request, returning: DaemonAPI.ArtifactHistoryPage.self)
            try Task.checkCancellation()
            await cache.keepHistory(artifact.ref, before: cursor, page: page)
            await showKeptHistory(before: cursor)
        } catch {
            guard !Task.isCancelled else { return }
            if artifactViewerAccessLost(error) { await revoke() }
            historyProblem = artifactError(error)
        }
    }

    private func showKeptHistory(before cursor: Int?) async {
        guard let kept = await cache.history(artifact.ref, before: cursor), !Task.isCancelled else { return }
        if cursor == nil { versions = [] }
        let known = Set(versions.map(\.ref))
        versions += kept.1.filter { !known.contains($0.ref) }
        before = kept.0.next.flatMap(Int.init)
    }

    private func loadPreview() async {
        let ref = selectedRef
        let pinned = pinnedRef
        refreshing = true
        previewProblem = nil
        if let kept = await cache.version(pinned), !Task.isCancelled {
            show(kept)
        } else if !Task.isCancelled {
            version = nil
            read = nil
        }
        do {
            let request = DaemonAPI.ArtifactReadRequest(ref: ref, content: true)
            let got = try await client.call("artifacts/get", request, returning: DaemonAPI.ArtifactRead.self)
            try Task.checkCancellation()
            if let selected, got.version.ref != selected || got.version.tombstone == true {
                version = nil
                read = nil
                previewProblem = "This version is unavailable."
                refreshing = false
                return
            }
            await cache.keep(got.artifact)
            await cache.keep(got.version)
            guard !Task.isCancelled else { return }
            artifact = got.artifact
            if let kept = await cache.version(got.version.ref), !Task.isCancelled { show(kept) }
        } catch {
            guard !Task.isCancelled else { return }
            if artifactViewerAccessLost(error) {
                lineage = ProjectArtifactLineage()
                await revoke()
            }
            if selected != nil, (error as? JSONRPCError)?.code == JSONRPCError.invalidParams {
                version = nil
                read = nil
                previewProblem = "This version is unavailable."
            } else {
                previewProblem = artifactError(error)
            }
        }
        if !Task.isCancelled { refreshing = false }
    }

    private func show(_ kept: (value: DaemonAPI.StoredArtifactVersion, read: Date)) {
        if version?.ref != kept.value.ref { layerIndex = 0 }
        version = kept.value
        read = kept.read
    }

    private func restore(_ version: DaemonAPI.StoredArtifactVersion) async {
        let original = artifact
        let request = DaemonAPI.ArtifactRestoreRequest(ref: artifact.ref, version: version.ref, expectedHead: artifact.head)
        actionProblem = nil
        restoring = true
        artifact.head = version.digest
        defer { restoring = false }
        do {
            let got = try await client.call("artifacts/restore", request, returning: DaemonAPI.ArtifactRead.self)
            await cache.keep(got.artifact)
            await cache.keep(got.version)
            artifact = got.artifact
        } catch {
            artifact = original
            actionProblem = "Could not restore v\(version.number). \(artifactError(error))"
        }
        if selected == nil { retry += 1 } else { selected = nil }
        await loadHistory()
    }

    private func download() {
        guard let layer, let bytes = layer.data else { return }
        let panel = NSSavePanel()
        let name = layer.title ?? artifact.name
        panel.nameFieldStringValue = URL(fileURLWithPath: name).lastPathComponent
        panel.begin { response in
            guard response == .OK, let url = panel.url else { return }
            do {
                // store-bounds: kind=blob; count=1 per download; size=24MiB from the RPC; age=until-deleted; applied=on read and save
                try bytes.write(to: url, options: .atomic)
            } catch {
                actionProblem = "Could not save the file. \(error.localizedDescription)"
            }
        }
    }
}
