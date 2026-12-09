import Foundation
import Testing
@testable import AgentsKitCore

/// Project windows open again at start-up (#8730): what each keeps, and what it shows.
@Suite("Project window restore")
struct ProjectWindowRestoreTests {
    private let api = FolderKey(folder: URL(filePath: "/tmp/work/api"))
    private let devbox = MachineRef(rawValue: "devbox01")
    private var remote: FolderKey { FolderKey(host: devbox, folder: URL(filePath: "/srv/api")) }

    @Test func everyPickOfAProjectWindowIsKept() throws {
        let picks: [SidebarItem] = [
            .folder(api), .session(UUID()), .workflow("nightly|build", in: api), .pin("docs/a.md", in: remote),
            .archivedSessions(api), .archivedWorkflows(api), .projectArtifacts(api), .folderMCPServers(remote),
            .review("r1", in: api),
        ]
        for pick in picks {
            let stored = try #require(ProjectWindowPick.stored(pick))
            #expect(ProjectWindowPick.item(stored: stored) == pick)
        }
    }

    @Test func aPickThatIsNotAProjectWindowsIsNotKept() {
        #expect(ProjectWindowPick.stored(.achievements) == nil)
        #expect(ProjectWindowPick.stored(nil) == nil)
        #expect(ProjectWindowPick.item(stored: "") == nil)
        #expect(ProjectWindowPick.item(stored: #"{"kind":"session","id":"not-a-uuid"}"#) == nil)
    }

    @Test func theSnapshotKeepsItsRowsAndMachines() throws {
        let rows = (0 ..< 40).map { ProjectWindowSnapshot.Row(id: UUID(), title: "Row \($0)", folder: $0 < 35 ? api : remote) }
        let snapshot = ProjectWindowSnapshot(title: "shop", folders: [.init(key: api, name: "api"), .init(key: remote, name: "api"),
                                                                      .init(key: api, name: "api")], rows: rows)
        #expect(snapshot.rows.count == ProjectWindowSnapshot.rowLimit)
        #expect(snapshot.hosts == [.mac, devbox])
        let again = try #require(ProjectWindowSnapshot(stored: snapshot.stored))
        #expect(again == snapshot)
        #expect(again.rows(in: api).count == ProjectWindowSnapshot.rowLimit)
        #expect(ProjectWindowSnapshot(stored: "") == nil)
    }

    private func state(_ key: ProjectWindowKey?, live: Bool = false, projects: Set<String>? = nil, loaded: Bool = true,
                       hosts: [MachineRef] = [], offline: Set<MachineRef> = [], pending: Set<MachineRef> = []) -> ProjectWindowRestore.State {
        ProjectWindowRestore.state(key: key, isLive: live, projects: projects, macFoldersLoaded: loaded, hosts: hosts,
                                   offline: { offline.contains($0) }, pending: { pending.contains($0) })
    }

    @Test func aProjectWithFoldersOpensAsItWas() {
        #expect(state(.project("p1"), live: true, projects: []) == .open)
    }

    @Test func aRemovedProjectDoesNotOpen() {
        #expect(state(.project("p1"), projects: ["p2"], hosts: [devbox], offline: [devbox]) == .removed)
        #expect(state(.folder(api)) == .removed)
    }

    /// `projects/list` answers before `folders/list` at start-up: the window waits, and
    /// does not close as removed (#8887).
    @Test func aProjectNotListedBeforeThisMacsFoldersLoadIsNotRemoved() {
        #expect(state(.project("p1"), projects: ["p2"], loaded: false) == .loading)
        #expect(state(.project("p1"), projects: [], loaded: false, hosts: [.mac]) == .loading)
        // Then this Mac's folders come, and none names the project: now it is gone.
        #expect(state(.project("p1"), projects: ["p2"], loaded: true) == .removed)
    }

    @Test func aProjectWhoseMachinesAreAllOfflineShowsItsLastRows() {
        #expect(state(.project("p1"), projects: ["p1"], hosts: [devbox], offline: [devbox]) == .offline)
        #expect(state(.project("p1"), hosts: [.mac, devbox], offline: [.mac, devbox]) == .offline)
        #expect(state(.folder(remote), offline: [devbox]) == .offline)
    }

    @Test func aProjectWithAMachineOnTheWayLoads() {
        #expect(state(.project("p1"), loaded: false) == .loading)
        #expect(state(.project("p1"), hosts: [.mac, devbox], offline: [.mac], pending: [devbox]) == .loading)
    }

    @Test func aProjectWithNothingComingIsNotOpen() {
        #expect(state(nil) == .empty)
        #expect(state(.project("p1"), projects: ["p1"], hosts: [devbox]) == .empty)
    }

    @Test func theToastNamesTheProject() {
        #expect(ProjectWindowRestore.removedLine(title: "shop") == "Could not open “shop”: the project has been removed.")
        #expect(ProjectWindowRestore.removedLine(title: " ").hasPrefix("Could not open a project window"))
    }
}
