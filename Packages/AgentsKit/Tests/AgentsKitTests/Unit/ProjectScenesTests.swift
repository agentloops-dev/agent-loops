import Foundation
import Testing
@testable import AgentsKitCore

/// Each iPad scene of the Remote holds its own project (#9521): which scene draws the
/// device's model, the project each scene starts at, and the project each scene sends.
@Suite("Project scenes", .timeLimit(.minutes(1)))
struct ProjectScenesTests {
    private typealias Scenes = ProjectScenes<String>

    @Test func theSceneWithNoProjectDrawsTheDevicesModelAndEachOtherItsOwn() {
        var scenes = Scenes()
        let answer1 = scenes.open("launch", named: false)
        #expect(answer1)
        let answer2 = scenes.open("project", named: true)
        #expect(!answer2)
        // A new window from the Dock: no project, and the device's model is taken.
        let answer3 = scenes.open("dock", named: false)
        #expect(!answer3)
        #expect(scenes.deviceScene == "launch")
        #expect(scenes.ownScenes == ["project", "dock"])
    }

    @Test func aSceneOpenedWithAProjectNeverDrawsTheDevicesModel() {
        // Restored before the launch scene: the last pick kept stays the launch scene's.
        var scenes = Scenes()
        let answer4 = scenes.open("project", named: true)
        #expect(!answer4)
        #expect(scenes.deviceScene == nil)
        let answer5 = scenes.open("launch", named: false)
        #expect(answer5)
    }

    @Test func aSceneThatAsksAgainKeepsItsModel() {
        // After a new pairing each scene asks again for the new pairing's model.
        var scenes = Scenes()
        _ = scenes.open("launch", named: false)
        _ = scenes.open("project", named: true)
        let answer6 = scenes.open("launch", named: false)
        #expect(answer6)
        let answer7 = scenes.open("project", named: true)
        #expect(!answer7)
        #expect(scenes.ownScenes == ["project"])
    }

    @Test func aClosedScenesOwnModelStopsAndTheDevicesStays() {
        var scenes = Scenes()
        _ = scenes.open("launch", named: false)
        _ = scenes.open("project", named: true)
        let answer8 = scenes.close("project")
        #expect(answer8)
        #expect(scenes.ownScenes.isEmpty)
        // The device's model is not one to stop: a push and the widget need it.
        let answer9 = scenes.close("launch")
        #expect(!answer9)
        #expect(scenes.deviceScene == nil)
        let answer10 = scenes.close("never opened")
        #expect(!answer10)
    }

    @Test func theNextSceneWithNoProjectAfterTheFirstClosedTakesTheDevicesModel() {
        var scenes = Scenes()
        _ = scenes.open("launch", named: false)
        _ = scenes.open("dock", named: false)
        scenes.close("launch")
        let answer11 = scenes.open("next", named: false)
        #expect(answer11)
        // The scene that had its own keeps it: its project does not change under it.
        let answer12 = scenes.open("dock", named: false)
        #expect(!answer12)
    }

    @Test func aSceneOpenedFromTheFrontSceneDrawsThatScenesModel() {
        var scenes = Scenes()
        _ = scenes.open("launch", named: false)
        _ = scenes.open("project", named: true)
        // Restored at launch, before a touch: the device's.
        #expect(!scenes.frontIsOwn)
        scenes.becameFront("project")
        #expect(scenes.frontIsOwn)
        scenes.becameFront("launch")
        #expect(!scenes.frontIsOwn)
        scenes.becameFront("project")
        scenes.close("project")
        #expect(scenes.front == nil)
        #expect(!scenes.frontIsOwn)
        scenes.becameFront("never opened")
        #expect(scenes.front == nil)
    }

    @Test func aSceneStartsAtTheProjectItWasOpenedWith() {
        #expect(Scenes.firstProject(opened: .project("p-b"), deviceShows: .project("p-a")) == .project("p-b"))
        // A new window from the Dock names none: what the device's model shows.
        #expect(Scenes.firstProject(opened: nil, deviceShows: .project("p-a")) == .project("p-a"))
        #expect(Scenes.firstProject(opened: nil, deviceShows: nil) == nil)
    }

    @Test func aSceneOpenedWithAProjectNamesTheProjectPickedInIt() {
        #expect(Scenes.value(opened: .project("p-a"), picked: .project("p-b")) == .project("p-b"))
        #expect(Scenes.value(opened: .project("p-a"), picked: nil) == .project("p-a"))
        // The scene with no project of its own shows the last pick, and stays so.
        #expect(Scenes.value(opened: nil, picked: .project("p-b")) == nil)
    }

    @Test func openInNewWindowIsLeftOutOfTheSceneThatNamesTheProjectInView() {
        #expect(Scenes.offersNewWindow(opened: nil, shown: .project("p-a")))
        #expect(Scenes.offersNewWindow(opened: .project("p-b"), shown: .project("p-a")))
        #expect(!Scenes.offersNewWindow(opened: .project("p-a"), shown: .project("p-a")))
        #expect(!Scenes.offersNewWindow(opened: nil, shown: nil))
    }

    // MARK: The project each scene sends

    /// A host that keeps the `project` of each call it is asked, by method.
    private final class Host: DaemonLink, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [(method: String, project: String?)] = []
        /// What a project page's call named: `workflows/list`'s.
        var projects: [String?] { projects(of: DaemonAPI.Method.workflowsList) }
        func projects(of method: String) -> [String?] { lock.withLock { asked.filter { $0.method == method }.map(\.project) } }

        func transport() async throws -> any LineTransport {
            let (near, far) = PairedTransport.pair()
            _ = Task { [weak self] in
                for try await line in far.lines() {
                    guard let self,
                          let object = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                          let id = object["id"] as? Int else { continue }
                    if let method = object["method"] as? String {
                        let project = (object["params"] as? [String: Any])?["project"] as? String
                        self.lock.withLock { self.asked.append((method, project)) }
                    }
                    try? far.write(line: #"{"jsonrpc":"2.0","id":\#(id),"result":{}}"#)
                }
            }
            return near
        }

        func start() async throws {}
    }

    /// A scene's client, with the project the scene shows on it, as `RemoteModel.projectChanged`.
    private func scene(showing key: ProjectWindowKey?) async throws -> (DaemonClient, Host) {
        let host = Host()
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)
        await client.setProject(ProjectPick.wireProject(key))
        return (client, host)
    }

    @Test func eachSceneSendsItsOwnProject() async throws {
        let (first, firstHost) = try await scene(showing: .project("p-a"))
        let opened = Scenes.firstProject(opened: .project("p-b"), deviceShows: .project("p-a"))
        let (second, secondHost) = try await scene(showing: opened)
        try await first.call(DaemonAPI.Method.workflowsList)
        try await second.call(DaemonAPI.Method.workflowsList)
        #expect(firstHost.projects == ["p-a"])
        #expect(secondHost.projects == ["p-b"])
    }

    @Test func aProjectPickedInOneSceneDoesNotChangeAnother() async throws {
        let (first, firstHost) = try await scene(showing: .project("p-a"))
        let (second, secondHost) = try await scene(showing: .project("p-b"))
        await second.setProject(ProjectPick.wireProject(.project("p-c")))
        try await first.call(DaemonAPI.Method.workflowsList)
        try await second.call(DaemonAPI.Method.workflowsList)
        #expect(firstHost.projects == ["p-a"])
        #expect(secondHost.projects == ["p-c"])
        #expect(await first.project == "p-a")
    }

    /// The one sidebar is every project's (#10770): its reads go with no project from a scene
    /// that shows one, as a Mac window with no project open asks, and a page's read keeps it.
    @Test(arguments: ProjectPick.everyProject.sorted())
    func theSidebarsReadsNameNoProject(_ method: String) async throws {
        let (client, host) = try await scene(showing: .project("p-a"))
        try await client.call(method)
        try await client.call(DaemonAPI.Method.workflowsList)
        #expect(host.projects(of: method) == [nil])
        #expect(host.projects == ["p-a"])
    }

    @Test func aNewWindowFromTheDockSendsTheProjectTheDeviceShows() async throws {
        let opened = Scenes.firstProject(opened: nil, deviceShows: .project("p-a"))
        let (client, host) = try await scene(showing: opened)
        try await client.call(DaemonAPI.Method.workflowsList)
        #expect(host.projects == ["p-a"])
    }
}
