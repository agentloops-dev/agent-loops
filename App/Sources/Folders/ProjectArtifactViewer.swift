import AgentsKitCore
import AppKit
import SwiftUI

struct ProjectArtifactViewer: View {
    @State var artifact: DaemonAPI.StoredArtifact
    let compact: Bool
    let project: String
    let client: DaemonClient
    let cache: ProjectArtifactCache
    let checkoutBranch: () async -> String?
    let revoke: () async -> Void
    let openLinked: (DaemonAPI.StoredArtifact, String, DaemonAPI.ArtifactRead) -> Void

    init(artifact: DaemonAPI.StoredArtifact, pinned: String?, lineageOpen: Bool, compact: Bool, project: String,
         client: DaemonClient, cache: ProjectArtifactCache, checkoutBranch: @escaping () async -> String?,
         revoke: @escaping () async -> Void,
         openLinked: @escaping (DaemonAPI.StoredArtifact, String, DaemonAPI.ArtifactRead) -> Void) {
        _artifact = State(initialValue: artifact)
        _selected = State(initialValue: pinned)
        _lineageOpen = State(initialValue: lineageOpen)
        self.compact = compact
        self.project = project
        self.client = client
        self.cache = cache
        self.checkoutBranch = checkoutBranch
        self.revoke = revoke
        self.openLinked = openLinked
    }

    @State private var showingHistory = false
    // Most people only want the artifact and when it changed (#10520): the rest waits behind Details.
    @State private var showingDetails = false
    @State private var branch: String?
    @State private var folderBranch: String?
    @State private var choosingBranch = true
    @State private var historyRead: Date?
    @State private var historyGeneration = 0
    @State private var loadingHistory = false
    @State private var resolution: Resolution?
    @State private var confirmResolution = false
    @State private var checkoutNotice: String?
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

    private var head: String {
        guard let branch else { return artifact.head }
        return artifact.branches?[branch]?.head ?? ""
    }

    private var competingHeads: [String] {
        if let branch { return artifact.branches?[branch]?.heads ?? [] }
        return artifact.heads ?? []
    }

    private var pinnedRef: String {
        selected ?? "\(artifact.ref.prefix { $0 != "#" })#\(head)"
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
        [visibleVersion == nil ? nil : read, lineageRef == lineage.ref ? lineage.read : nil, historyRead].compactMap { $0 }.min()
    }

    private var selectedRef: String {
        selected ?? (branch == nil ? artifact.ref : pinnedRef)
    }

    private var layer: DaemonAPI.StoredArtifactLayer? {
        guard let layers = visibleVersion?.layers, layers.indices.contains(layerIndex) else { return nil }
        return layers[layerIndex]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                if let version = visibleVersion {
                    Text("Updated \(artifactTimestamp(version.created).formatted(.relative(presentation: .named)))")
                        .appText(.fine).foregroundStyle(Paper.secondary)
                        .help(artifactDate(version.created))
                }
                if refreshing || loadingHistory { Text("Refreshing…").appText(.fine).foregroundStyle(Paper.secondary) }
                Spacer()
                Button(showingDetails ? "Hide Details" : "Details") { showingDetails.toggle() }
                    .buttonStyle(.paper)
            }
            if showingDetails, let oldestRead { LastUpdateText(read: oldestRead) }
            if let checkoutNotice { PaneBanner(tone: .attention, checkoutNotice) }
            if let actionProblem { PaneBanner(tone: .failure, actionProblem) }
            if let previewProblem {
                PaneBanner(tone: .failure, "Could not read this version.", detail: previewProblem) {
                    Button("Retry") { retry += 1 }.buttonStyle(.paper)
                }
            }
            if showingDetails {
                if compact {
                    ScrollView(.horizontal) { actions }
                        .scrollIndicators(.hidden)
                } else {
                    actions
                }
            }
            if competingHeads.count > 1 {
                PaneBanner(tone: .attention, branch.map { "Competing versions on \($0)" } ?? "Competing versions",
                           detail: showingDetails ? "Select a version to review its contents."
                                                  : "Open Details to select a version.")
            }
            if !showingDetails {
                content.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if compact {
                Button(showingHistory ? "Preview" : "Versions") { showingHistory.toggle() }
                    .buttonStyle(.paper)
                if showingHistory {
                    history
                } else {
                    content.frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else {
                HStack(alignment: .top, spacing: 12) {
                    content.frame(maxWidth: .infinity, maxHeight: .infinity)
                    Divider()
                    history.frame(width: 198)
                }
            }
        }
        .task { await selectInitialBranch() }
        .task(id: PreviewRequest(ref: selectedRef, retry: retry, ready: !choosingBranch)) {
            guard !choosingBranch else { return }
            guard selected != nil || !head.isEmpty else {
                version = nil
                previewProblem = nil
                refreshing = false
                return
            }
            await loadPreview()
        }
        .task(id: HistoryRequest(branch: branch, ready: !choosingBranch)) {
            guard !choosingBranch else { return }
            await loadHistory()
        }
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
        .heldAlert("Restore this version?", isPresented: $confirmRestore) {
            Button("Restore") {
                guard let version = visibleVersion else { return }
                Task { await restore(version) }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            if let branch {
                Text("This adds a version on \(branch) for checkout. A checkout with local edits keeps its file.")
            } else {
                Text("This adds a new version with the selected content.")
            }
        }
        .heldAlert(resolution?.title ?? "Resolve competing versions?", isPresented: $confirmResolution) {
            Button("Resolve") {
                guard let resolution else { return }
                Task { await resolve(resolution) }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This adds a version with the selected content. The competing versions stay in history.")
        }
    }

    private struct Resolution {
        let version: DaemonAPI.StoredArtifactVersion
        let branch: String
        let parents: [String]
        let title: String
    }

    private struct ResolutionRequest: Encodable {
        struct Layer: Encodable {
            let title: String
            let mediaType: String
            let data: Data
        }

        let topic: String
        let id: String
        let resolutionBranch: String
        let parents: [String]
        let layers: [Layer]
    }

    private struct HistoryRequest: Equatable {
        let branch: String?
        let ready: Bool
    }

    private struct PreviewRequest: Equatable {
        let ref: String
        let retry: Int
        let ready: Bool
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
                if let branch, competingHeads.count > 1, competingHeads.contains(version.digest) {
                    Button("Use v\(version.number) to resolve…") {
                        resolution = Resolution(version: version, branch: branch, parents: competingHeads,
                                                title: "Use v\(version.number) for \(branch)?")
                        confirmResolution = true
                    }
                    .buttonStyle(.paperProminent)
                    .disabled(restoring || layer?.data == nil || loadingHistory || refreshing)
                }
                if version.tombstone != true, competingHeads.count < 2,
                   branch == nil ? version.digest != head : version.branch == branch {
                    Button(restoring ? "Restoring…" : "Restore v\(version.number)") { confirmRestore = true }
                        .buttonStyle(.paper)
                        .disabled(restoring || refreshing)
                }
            }
        }
    }

    @ViewBuilder private var content: some View {
        if showingDetails { detailedContent } else { preview }
    }

    private var detailedContent: some View {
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
                .frame(minHeight: showingDetails ? 240 : nil, maxHeight: showingDetails ? 240 : .infinity)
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
            if let capture = version.capture { Text(capture.capitalized) }
            if let revision = version.revision {
                Text("Git revision \(revision)").fontDesign(.monospaced).textSelection(.enabled)
            }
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
            branchPicker
            if let historyProblem {
                PaneBanner(tone: .failure, historyProblem) {
                    Button("Retry") { Task { await loadHistory() } }.buttonStyle(.paper)
                }
            }
            if versions.isEmpty, !choosingBranch, !loadingHistory, historyProblem == nil {
                ContentUnavailableView("No captured versions", icon: "doc",
                                       description: Text(branch.map { "No versions on \($0) on this page." }
                                                         ?? "No versions are available."))
            }
            List(versions) { entry in
                Button {
                    selected = entry.ref
                    showingHistory = false
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(historyTitle(entry)).fontWeight(.medium)
                        Text("\(artifactDate(entry.created)) · \(entry.capture?.capitalized ?? "Unknown")")
                            .appText(.fine).foregroundStyle(Paper.secondary)
                        if entry.branch != nil {
                            Text(source(entry.author)).appText(.fine).foregroundStyle(Paper.secondary)
                        }
                        if let revision = entry.revision {
                            Text(String(revision.prefix(12))).fontDesign(.monospaced)
                                .appText(.fine).foregroundStyle(Paper.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .paperRow()
                }
                .paperRowButton()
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

    @ViewBuilder private var branchPicker: some View {
        if let branches = artifact.branches, !branches.isEmpty {
            Picker("Branch", selection: Binding(get: { branch }, set: { newBranch in
                guard newBranch != branch else { return }
                branch = newBranch
                selected = nil
                versions = []
                before = nil
                historyRead = nil
                actionProblem = nil
                checkoutNotice = nil
            })) {
                ForEach(Set(branches.keys).union(folderBranch.map { [$0] } ?? []).sorted(), id: \.self) { name in
                    Text(name).tag(Optional(name))
                }
            }
            .disabled(restoring || choosingBranch)
        }
    }

    private func selectInitialBranch() async {
        defer { choosingBranch = false }
        // A digest link keeps its version and takes precedence over the checkout.
        if let selected {
            if let cached = await cache.version(selected), let pinnedBranch = cached.value.branch {
                branch = pinnedBranch
                return
            }
            let request = DaemonAPI.ArtifactReadRequest(ref: selected, content: false)
            if let got = try? await client.call("artifacts/get", request, returning: DaemonAPI.ArtifactRead.self),
               !Task.isCancelled {
                artifact = got.artifact
                if let pinnedBranch = got.version.branch {
                    branch = pinnedBranch
                    return
                }
            }
        }
        guard let latest = artifact.latestBranch else { return }
        branch = latest
        if selected == nil, let checkout = await checkoutBranch(), !Task.isCancelled {
            folderBranch = checkout
            branch = checkout
        }
    }

    private func historyTitle(_ entry: DaemonAPI.StoredArtifactVersion) -> String {
        if competingHeads.contains(entry.digest) { return "v\(entry.number) · Competing version" }
        if entry.digest == head { return "v\(entry.number) · Current" }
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
        historyGeneration += 1
        let generation = historyGeneration
        let scope = branch
        loadingHistory = true
        historyProblem = nil
        defer { if generation == historyGeneration { loadingHistory = false } }
        if cursor != nil || versions.isEmpty {
            await showKeptHistory(branch: scope, before: cursor, generation: generation)
        }
        do {
            let request = DaemonAPI.ArtifactHistoryRequest(ref: artifact.ref, before: cursor, branch: scope)
            let page = try await client.call("artifacts/versions", request, returning: DaemonAPI.ArtifactHistoryPage.self)
            try Task.checkCancellation()
            guard generation == historyGeneration, scope == branch else { return }
            await cache.keepHistory(artifact.ref, branch: scope, before: cursor, page: page)
            await showKeptHistory(branch: scope, before: cursor, generation: generation)
        } catch {
            guard !Task.isCancelled, generation == historyGeneration, scope == branch else { return }
            if artifactViewerAccessLost(error) { await revoke() }
            historyProblem = artifactError(error)
        }
    }

    private func showKeptHistory(branch scope: String?, before cursor: Int?, generation: Int) async {
        guard let kept = await cache.history(artifact.ref, branch: scope, before: cursor),
              !Task.isCancelled, generation == historyGeneration, scope == branch else { return }
        if cursor == nil { versions = [] }
        let known = Set(versions.map(\.ref))
        versions += kept.1.filter { !known.contains($0.ref) }
        before = kept.0.next.flatMap(Int.init)
        historyRead = kept.2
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
            if let current = await cache.artifact(got.artifact.ref), !Task.isCancelled { artifact = current }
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

    private func resolve(_ resolution: Resolution) async {
        guard let layer = resolution.version.layers?.first, let data = layer.data, let title = layer.title else { return }
        let request = ResolutionRequest(topic: project, id: artifact.id, resolutionBranch: resolution.branch,
                                        parents: resolution.parents, layers: [.init(title: title, mediaType: layer.mediaType, data: data)])
        actionProblem = nil
        checkoutNotice = nil
        restoring = true
        defer { restoring = false }
        do {
            let got = try await client.call("artifacts/put", request, returning: DaemonAPI.ArtifactRead.self)
            await cache.keep(got.artifact)
            await cache.keep(got.version)
            artifact = got.artifact
            selected = nil
        } catch {
            if artifactViewerAccessLost(error) { await revoke() }
            if (error as? JSONRPCError)?.code == DaemonAPI.Failure.changedElsewhere {
                actionProblem = "The competing versions changed. Review the latest versions before resolving."
            } else {
                actionProblem = "Could not resolve the competing versions. \(artifactError(error))"
            }
        }
        retry += 1
        await loadHistory()
    }

    private func restore(_ version: DaemonAPI.StoredArtifactVersion) async {
        let request = DaemonAPI.ArtifactRestoreRequest(ref: artifact.ref, version: version.ref, expectedHead: head, branch: branch)
        actionProblem = nil
        checkoutNotice = nil
        restoring = true
        defer { restoring = false }
        do {
            let got = try await client.call("artifacts/restore", request, returning: DaemonAPI.ArtifactRead.self)
            await cache.keep(got.artifact)
            await cache.keep(got.version)
            artifact = got.artifact
            selected = nil
            if let branch {
                checkoutNotice = "Restore saved on \(branch). Checkouts with local edits keep their files."
            }
        } catch {
            if artifactViewerAccessLost(error) { await revoke() }
            actionProblem = "Could not restore v\(version.number). \(artifactError(error))"
        }
        retry += 1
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
