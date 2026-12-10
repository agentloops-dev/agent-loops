import Foundation
import Observation
import Testing
@testable import AgentsKitCore

/// Project windows draw again only for their own project (#8883), and keep their newest rows.
@Suite("Project groups")
@MainActor
struct ProjectGroupsTests {
    private let api = URL(filePath: "/tmp/work/api")
    private let web = URL(filePath: "/tmp/work/web")
    private let docs = URL(filePath: "/tmp/work/docs")
    private let devbox = MachineRef(rawValue: "devbox01")

    private func summary(_ folder: URL, host: MachineRef = .mac, project: String? = nil,
                         at seconds: Double = 0) -> DaemonAPI.FolderSummary {
        var summary = DaemonAPI.FolderSummary(folder: Folder(folder: folder), name: folder.lastPathComponent,
                                               exists: true, lastActivityAt: Date(timeIntervalSince1970: seconds), counts: [:])
        summary.host = host
        summary.project = project
        return summary
    }

    /// Whether reading `read` is told of the next change.
    private final class Told: @unchecked Sendable { var told = false }

    private func watch(_ read: @escaping () -> Void) -> Told {
        let told = Told()
        withObservationTracking(read) { told.told = true }
        return told
    }

    @Test func theCellIsTheProjectsGroup() {
        let groups = ProjectGroups()
        groups.update(folders: [summary(api, project: "p1"), summary(web),
                                summary(api, host: devbox, project: "p1")], servers: [devbox])
        let cell = groups.cell(ProjectWindowKey.project("p1"))
        #expect(cell.group?.main.key == FolderKey(folder: api))
        #expect(cell.group?.others.map(\.key) == [FolderKey(host: devbox, folder: api)])
        #expect(groups.cell(ProjectWindowKey.project("gone")).group == nil)
        #expect(groups.cell(FolderKey(folder: web)).summary?.name == "web")
    }

    @Test func aChangeInOneProjectLeavesTheOthersAlone() {
        let groups = ProjectGroups()
        let busy = summary(api, project: "p1")
        let quiet = summary(web, project: "p2")
        groups.update(folders: [busy, quiet], servers: [])
        let p1 = groups.cell(ProjectWindowKey.project("p1"))
        let p2 = groups.cell(ProjectWindowKey.project("p2"))
        let web = groups.cell(FolderKey(folder: web))
        let toldP1 = watch { _ = p1.group }
        let toldP2 = watch { _ = p2.group }
        let toldWeb = watch { _ = web.summary }

        // A session in p1 is busy: its folder's activity moves.
        var moved = busy
        moved.lastActivityAt = Date(timeIntervalSince1970: 10)
        groups.update(folders: [moved, quiet], servers: [])

        #expect(toldP1.told)
        #expect(!toldP2.told)
        #expect(!toldWeb.told)
        #expect(p1.group?.main.lastActivityAt == Date(timeIntervalSince1970: 10))
    }

    /// A project window frames itself with the shape cell (#9062): a line or a start in its
    /// project moves its folder's activity, counts and cost, and the window is not told; a
    /// renamed or added folder is a new shape, and it is.
    @Test func theShapeCellChangesOnlyWithTheGroupsShape() {
        let groups = ProjectGroups()
        let busy = summary(api, project: "p1")
        groups.update(folders: [busy], servers: [])
        let shape = groups.shapeCell(ProjectWindowKey.project("p1"))
        #expect(shape.group?.main.key == FolderKey(folder: api))

        let line = watch { _ = shape.group }
        var moved = busy
        moved.lastActivityAt = Date(timeIntervalSince1970: 10)
        moved.counts = [.running: 1]
        moved.costToDate = ["USD": 1]
        moved.unmeasuredAgents = 1
        groups.update(folders: [moved], servers: [])
        #expect(!line.told)
        #expect(groups.cell(ProjectWindowKey.project("p1")).group?.main.counts == [.running: 1])

        let renamed = watch { _ = shape.group }
        moved.name = "api (renamed)"
        groups.update(folders: [moved], servers: [])
        #expect(renamed.told)
        #expect(shape.group?.main.name == "api (renamed)")

        let added = watch { _ = shape.group }
        groups.update(folders: [moved, summary(web, project: "p1")], servers: [])
        #expect(added.told)
        #expect(shape.group?.others.map(\.key) == [FolderKey(folder: web)])
    }

    @Test func theListIsEveryGroupInTheSidebarsOrderAndChangesOnlyWithThem() {
        let groups = ProjectGroups()
        let here = summary(api, project: "p1")
        let there = summary(api, host: devbox, project: "p1")
        let folders = [here, summary(web), there]
        groups.update(folders: folders, servers: [devbox])
        #expect(groups.all.groups == SidebarProjects.groups(SidebarOrder.folders(folders, servers: [devbox])))
        #expect(groups.all.groups.count == 2)

        // The same folders again: Welcome, Open Project and the menus are not told (#8892).
        let same = watch { _ = groups.all.groups }
        groups.update(folders: folders, servers: [devbox])
        #expect(!same.told)

        var archived = summary(web)
        archived.folder.archivedAt = Date()
        let changed = watch { _ = groups.all.groups }
        groups.update(folders: [here, archived, there], servers: [devbox])
        #expect(changed.told)
        #expect(groups.all.groups.map(\.main.key) == [FolderKey(folder: api)])
    }

    @Test func anArchivedFolderLeavesItsGroup() {
        let groups = ProjectGroups()
        var archived = summary(docs, project: "p3")
        archived.folder.archivedAt = Date()
        groups.update(folders: [archived], servers: [])
        #expect(groups.cell(ProjectWindowKey.project("p3")).group == nil)
        #expect(groups.cell(FolderKey(folder: docs)).summary != nil)
    }

    @Test func theSnapshotKeepsTheProjectsNewestRows() throws {
        let main = FolderKey(folder: api)
        let other = FolderKey(host: devbox, folder: api)
        func agent(_ seconds: Double, _ title: String) -> Agent {
            Agent(runtimeID: "claude", cwd: api, title: title, lastActivityAt: Date(timeIntervalSince1970: seconds))
        }
        // The main folder has more than a sidebar's rows, all older than the other's.
        let old = (0..<ProjectWindowSnapshot.rowLimit + 5).map { agent(Double($0), "old \($0)") }
        let new = [agent(1_000, "newest"), agent(500, "newer")]
        let rows = ProjectWindowSnapshot.rows([(key: main, agents: old), (key: other, agents: new)])

        try #require(rows.count == ProjectWindowSnapshot.rowLimit)
        #expect(rows.prefix(2).map(\.title) == ["newest", "newer"])
        #expect(rows.prefix(2).allSatisfy { $0.folder == other })
        #expect(rows[2].title == "old \(ProjectWindowSnapshot.rowLimit + 4)")
        #expect(rows.last?.title == "old 7")
    }
}
