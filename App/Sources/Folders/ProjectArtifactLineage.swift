import AgentsKitCore
import SwiftUI

struct ProjectArtifactLineage {
    struct Row: Identifiable {
        let node: DaemonAPI.LineageNode
        let at: Date
        var label: String?

        var id: DaemonAPI.LineageNode { node }

        var shortDigest: String {
            String(node.ref.split(separator: "#").last?.dropFirst("sha256:".count).prefix(12) ?? "")
        }
    }

    enum Target {
        case version(DaemonAPI.ArtifactRead)
        case unavailable
    }

    var ref: String?
    var read: Date?
    var limited = false
    var problem = false
    var builtFrom: [Row] = []
    var usedBy: [Row] = []
    var targets: [DaemonAPI.LineageNode: Target] = [:]

    init() {}

    init(graph: DaemonAPI.LineageGraph, node: DaemonAPI.LineageNode, project: String) {
        ref = node.ref
        read = .now
        limited = graph.limited == true
        var sources: Set<DaemonAPI.LineageNode> = []
        var uses: Set<DaemonAPI.LineageNode> = []
        for link in graph.links {
            switch link.rel {
            case "built-from" where link.from == node && Self.isPinned(link.to, in: project):
                if sources.insert(link.to).inserted { builtFrom.append(Row(node: link.to, at: link.at)) }
            case "built-from" where link.to == node && Self.isPinned(link.from, in: project):
                if uses.insert(link.from).inserted { usedBy.append(Row(node: link.from, at: link.at)) }
            case "used-by" where link.from == node && link.to.kind == "deploy":
                if uses.insert(link.to).inserted {
                    usedBy.append(Row(node: link.to, at: link.at, label: graph.resolved?[link.to.ref]?.title))
                }
            default:
                break
            }
        }
    }

    static func isPinned(_ node: DaemonAPI.LineageNode, in project: String) -> Bool {
        node.kind == "artifact" && node.ref.hasPrefix("agents:artifact:\(project)#sha256:")
    }
}

extension ProjectArtifactViewer {
    @ViewBuilder var lineageContent: some View {
        if lineage.ref != lineageRef || (lineage.read == nil && !lineage.problem) {
            ProgressView("Reading lineage…")
        } else {
            VStack(alignment: .leading, spacing: 8) {
                if let read = lineage.read { LastUpdateText(read: read) }
                if lineage.problem {
                    PaneBanner(tone: .failure, lineage.read == nil ? "Could not read lineage." : "Could not refresh lineage.",
                               detail: lineage.read == nil ? nil : "Showing the last saved results.") {
                        Button("Retry") { lineageRetry += 1 }.buttonStyle(.paper)
                    }
                }
                if lineage.read != nil {
                    if lineage.limited {
                        PaneBanner(tone: .attention, "Some relationships are missing from this list.")
                    }
                    relationships("Built from", rows: lineage.builtFrom, empty: "No source version recorded.")
                    relationships("Used by", rows: lineage.usedBy, empty: "No uses recorded.")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func relationships(_ title: String, rows: [ProjectArtifactLineage.Row], empty: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).appText(.reading).fontWeight(.semibold).accessibilityAddTraits(.isHeader)
            if rows.isEmpty {
                Text(lineage.limited ? "No relationships shown." : empty)
                    .appText(.fine).foregroundStyle(Paper.secondary)
            }
            ForEach(rows) { row in
                VStack(alignment: .leading, spacing: 2) {
                    relationship(row)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .paperRow()
            }
        }
    }

    @ViewBuilder private func relationship(_ row: ProjectArtifactLineage.Row) -> some View {
        if row.node.kind == "deploy" {
            Text(row.label ?? row.node.ref)
            Text("Deploy · \(row.at.formatted(date: .abbreviated, time: .shortened))")
                .appText(.fine).foregroundStyle(Paper.secondary)
        } else {
            switch lineage.targets[row.node] {
            case .version(let target):
                artifactLink("\(target.artifact.name) · v\(target.version.number)", node: row.node)
            case .unavailable:
                Text("Version unavailable · \(row.shortDigest)")
            case nil:
                artifactLink(row.shortDigest, node: row.node)
            }
            Text("Artifact version").appText(.fine).foregroundStyle(Paper.secondary)
        }
    }

    private func artifactLink(_ title: String, node: DaemonAPI.LineageNode) -> some View {
        Button(title) { linkedNode = node }
            .buttonStyle(.link)
            .disabled(linkedNode != nil || restoring)
    }

    func loadLineage(_ ref: String) async {
        guard isReadingLineage(ref) else { return }
        if lineage.ref != ref {
            lineage = ProjectArtifactLineage()
            lineage.ref = ref
        }
        lineage.problem = false
        let node = DaemonAPI.LineageNode(kind: "artifact", ref: ref)
        guard ProjectArtifactLineage.isPinned(node, in: project) else { return }
        do {
            // A scoped read detects access loss even if the graph would return no links.
            guard try await readPinned(node) != nil else {
                if isReadingLineage(ref) {
                    lineage = ProjectArtifactLineage()
                    lineage.ref = ref
                    lineage.problem = true
                }
                return
            }
            guard isReadingLineage(ref) else { return }
            let request = DaemonAPI.LineageWalkAllRequest(node: node, depth: 1, scope: .init(kind: .project, project: project))
            let graph = try await client.call(DaemonAPI.Method.lineageWalkAll, request, returning: DaemonAPI.LineageGraph.self)
            guard isReadingLineage(ref) else { return }
            lineage = ProjectArtifactLineage(graph: graph, node: node, project: project)
            for row in lineage.builtFrom + lineage.usedBy where row.node.kind == "artifact" {
                guard isReadingLineage(ref) else { return }
                let target = try await readPinned(row.node)
                guard isReadingLineage(ref) else { return }
                lineage.targets[row.node] = target.map(ProjectArtifactLineage.Target.version) ?? .unavailable
            }
        } catch {
            guard isReadingLineage(ref) else { return }
            if artifactViewerAccessLost(error) {
                lineage = ProjectArtifactLineage()
                await revoke()
            } else {
                lineage.problem = true
            }
        }
    }

    func openLinkedVersion(_ node: DaemonAPI.LineageNode, from ref: String) async {
        defer {
            if !Task.isCancelled, linkedNode == node { linkedNode = nil }
        }
        do {
            let target = try await readPinned(node)
            guard isReadingLineage(ref) else { return }
            if let target {
                openLinked(artifact, ref, target)
            } else {
                lineage.targets[node] = .unavailable
            }
        } catch {
            guard isReadingLineage(ref) else { return }
            if artifactViewerAccessLost(error) {
                lineage = ProjectArtifactLineage()
                await revoke()
            } else {
                lineage.problem = true
            }
        }
    }

    private func isReadingLineage(_ ref: String) -> Bool {
        !Task.isCancelled && lineageRef == ref
    }

    private func readPinned(_ node: DaemonAPI.LineageNode) async throws -> DaemonAPI.ArtifactRead? {
        guard ProjectArtifactLineage.isPinned(node, in: project) else { return nil }
        do {
            let request = DaemonAPI.ArtifactReadRequest(ref: node.ref, content: false)
            let result = try await client.call("artifacts/get", request, returning: DaemonAPI.ArtifactRead.self)
            return result.version.ref == node.ref && result.version.tombstone != true ? result : nil
        } catch let error as JSONRPCError where error.code == JSONRPCError.invalidParams {
            return nil
        }
    }
}

func artifactViewerAccessLost(_ error: any Error) -> Bool {
    // The control plane uses notSupported for project-scoped reads with the flag off.
    artifactAccessLost(error) || (error as? JSONRPCError)?.code == -32009
}
