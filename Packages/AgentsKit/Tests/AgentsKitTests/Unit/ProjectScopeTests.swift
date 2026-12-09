import Foundation
import Testing
@testable import AgentsKitCore

/// Each project window asks for and watches only its project (#8960).
@Suite("A call's project and the projects a connection watches")
struct ProjectScopeTests {
    private let api = FolderKey(host: .mac, folder: URL(filePath: "/tmp/work/api"))
    private let web = FolderKey(host: MachineRef(rawValue: "server-1"), folder: URL(filePath: "/srv/web"))
    private let session = UUID()

    private func project(_ params: [String: JSONValue], on host: MachineRef = .mac) -> String? {
        ProjectScope.project(of: params, on: host,
                             agentFolder: { $0 == session ? api : nil },
                             folderProject: { key in
                                 switch (key.host, key.folder.path) {
                                 case (.mac, "/tmp/work/api"): "shop"
                                 case (MachineRef(rawValue: "server-1"), "/srv/web"): "site"
                                 default: nil
                                 }
                             })
    }

    @Test("A session's call is in its folder's project")
    func bySession() {
        #expect(project(["agentID": .string(session.uuidString)]) == "shop")
        #expect(project(["session": .string(session.uuidString), "text": .string("hi")]) == "shop")
        #expect(project(["agentID": .string(UUID().uuidString)]) == nil)
    }

    @Test("A folder's call is in its project, by path or file URL, on the client's machine")
    func byFolder() {
        #expect(project(["folder": .string("/tmp/work/api")]) == "shop")
        #expect(project(["folder": .string("/tmp/work/api/")]) == "shop")
        #expect(project(["cwd": .string("file:///tmp/work/api/")]) == "shop")
        #expect(project(["folder": .string("/srv/web")], on: web.host) == "site")
        // The same path on another machine is another folder.
        #expect(project(["folder": .string("/srv/web")]) == nil)
        #expect(project(["folder": .string("relative/path")]) == nil)
    }

    @Test("A call that names its project keeps it; one that names nothing has none")
    func namedOrNone() {
        #expect(project(["project": .string("other"), "folder": .string("/tmp/work/api")]) == "other")
        #expect(project(["limit": .int(20)]) == nil)
    }

    @Test("Only a project-scoped method gets the project, and only when it names none")
    func scoped() async {
        let method = "agents/stop"
        #expect(Capability.projectScoped.contains(method))
        let asked = JSONValue.object(["agentID": .string(session.uuidString)])
        let found = await ProjectScope.scoped(method, asked) { _ in "shop" }
        guard case .object(let object)? = found else {
            Issue.record("not an object")
            return
        }
        #expect(object["project"] == .string("shop"))
        #expect(object["agentID"] == .string(session.uuidString))

        #expect(await ProjectScope.scoped("machines/list", asked) { _ in "shop" } == asked)
        let named = JSONValue.object(["project": .string("mine")])
        #expect(await ProjectScope.scoped(method, named) { _ in "shop" } == named)
        #expect(await ProjectScope.scoped(method, asked) { _ in nil } == asked)
        #expect(await ProjectScope.scoped(method, nil) { _ in "shop" } == nil)
    }

    @Test("The set of project-scoped methods has the session and folder calls, not folders/add")
    func generatedSet() {
        #expect(Capability.projectScoped.contains("agents/prompt"))
        #expect(Capability.projectScoped.contains("agents/list"))
        #expect(!Capability.projectScoped.contains("folders/add"))
        #expect(!Capability.projectScoped.contains("folders/setProject"))
        #expect(!Capability.projectScoped.contains("presence/report"))
    }

    @Test("A connection watches its windows' projects, each once, in order; none is every project")
    func watched() {
        #expect(ProjectScope.watched(["site", nil, "shop", "", "site"]) == ["shop", "site"])
        #expect(ProjectScope.watched([nil, ""]) == nil)
        #expect(ProjectScope.watched([String?]()) == nil)
    }

    @Test("A catch-up only when a project is heard that was not")
    func missed() {
        #expect(!ProjectScope.missed(before: nil, now: ["shop"]))
        #expect(!ProjectScope.missed(before: ["shop", "site"], now: ["shop"]))
        #expect(ProjectScope.missed(before: ["shop"], now: ["shop", "site"]))
        #expect(ProjectScope.missed(before: ["shop"], now: nil))
        #expect(!ProjectScope.missed(before: nil, now: nil))
    }

    @Test("presence/report says its projects, and leaves them out when it watches every one")
    func presence() throws {
        let some = try JSONSerialization.jsonObject(with: JSONEncoder().encode(
            DaemonAPI.PresenceReport(watching: nil, active: true, projects: ["shop"]))) as? [String: Any]
        #expect(some?["projects"] as? [String] == ["shop"])
        let every = try JSONSerialization.jsonObject(with: JSONEncoder().encode(
            DaemonAPI.PresenceReport(watching: nil, active: true))) as? [String: Any]
        #expect(every?["projects"] == nil)
    }
}
