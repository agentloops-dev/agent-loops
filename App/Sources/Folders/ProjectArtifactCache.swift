import AgentsKitCore
import Foundation

/// Ordered page references and one record per artifact or version. Use the same bounded
/// SQLite page store as Work, scoped to the pairing that has access to this project.
@MainActor
final class ProjectArtifactCache {
    struct Index: Codable {
        let refs: [String]
        let next: String?

        init(refs: [String], next: String?) {
            self.refs = refs
            self.next = next
        }
    }

    private var revoked = false
    private var preview: DaemonAPI.StoredArtifactVersion?
    private var previewRead: Date?

    let store: any WorkCaching
    let namespace: String

    init(store: any WorkCaching, client: UUID, project: String) {
        self.store = store
        namespace = "artifacts/\(client.uuidString)/\(project)"
    }

    func forget() async {
        revoked = true
        preview = nil
        previewRead = nil
        await store.forgetPages(namespace)
    }

    func list(_ request: DaemonAPI.ArtifactListRequest) async -> (Index, [DaemonAPI.StoredArtifact], Date)? {
        guard let kept = await store.kept(Index.self, namespace, asked: listKey(request)) else { return nil }
        var artifacts: [DaemonAPI.StoredArtifact] = []
        for ref in kept.value.refs {
            if let artifact = await artifact(ref) { artifacts.append(artifact) }
        }
        return (kept.value, artifacts, kept.read)
    }

    func keepList(_ request: DaemonAPI.ArtifactListRequest, page: DaemonAPI.ArtifactListPage) async {
        for artifact in page.artifacts { await keep(artifact) }
        guard !revoked else { return }
        await store.keep(Index(refs: page.artifacts.map(\.ref), next: page.next), namespace, asked: listKey(request))
    }

    func artifact(_ ref: String) async -> DaemonAPI.StoredArtifact? {
        await store.kept(DaemonAPI.StoredArtifact.self, namespace, asked: "item/\(ref)")?.value
    }

    func keep(_ artifact: DaemonAPI.StoredArtifact) async {
        if let old = await self.artifact(artifact.ref), artifactTimestamp(old.updated) > artifactTimestamp(artifact.updated) { return }
        guard !revoked else { return }
        await store.keep(artifact, namespace, asked: "item/\(artifact.ref)")
    }

    func version(_ ref: String) async -> (value: DaemonAPI.StoredArtifactVersion, read: Date)? {
        if let preview, preview.ref == ref, let previewRead { return (preview, previewRead) }
        return await store.kept(DaemonAPI.StoredArtifactVersion.self, namespace, asked: "version/\(ref)")
    }

    func keep(_ version: DaemonAPI.StoredArtifactVersion) async {
        guard !revoked else { return }
        if version.layers?.contains(where: { $0.data != nil }) == true {
            preview = version
            previewRead = .now
            // Large previews stay open in memory. WorkCache bounds the disk copy.
            if (version.layers ?? []).reduce(0, { $0 + $1.size }) > 2 * 1024 * 1024 {
                return
            }
        }
        if version.layers == nil, let old = await self.version(version.ref),
           old.value.layers != nil, old.value.branch == version.branch { return }
        guard !revoked else { return }
        await store.keep(version, namespace, asked: "version/\(version.ref)")
    }

    func history(_ ref: String, branch: String?, before: Int?) async -> (Index, [DaemonAPI.StoredArtifactVersion], Date)? {
        guard let kept = await store.kept(Index.self, namespace, asked: historyKey(ref, branch, before)) else { return nil }
        var versions: [DaemonAPI.StoredArtifactVersion] = []
        for ref in kept.value.refs {
            if let cached = await version(ref) { versions.append(cached.value) }
        }
        return (kept.value, versions, kept.read)
    }

    func keepHistory(_ ref: String, branch: String?, before: Int?, page: DaemonAPI.ArtifactHistoryPage) async {
        for version in page.versions { await keep(version) }
        let index = Index(refs: page.versions.map(\.ref), next: page.next.map(String.init))
        guard !revoked else { return }
        await store.keep(index, namespace, asked: historyKey(ref, branch, before))
    }

    private func historyKey(_ ref: String, _ branch: String?, _ before: Int?) -> String {
        "history/\(ref)/\(before ?? 0)/\(branch ?? "")"
    }

    private func listKey(_ request: DaemonAPI.ArtifactListRequest) -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let data = (try? encoder.encode(request)) ?? Data()
        return "list/" + String(decoding: data, as: UTF8.self)
    }
}
