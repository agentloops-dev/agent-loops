import AgentsKitCore
import Foundation
import Testing
@testable import Agents

/// New Machine's Projects to pull lists the last three used projects first (#8554). Made-up projects only.
@Suite("Machine project recent order")
struct MachineProjectRecentTests {
    private func project(_ id: String, git: Bool = true) throws -> DaemonAPI.Project {
        let repository = git ? #","repository":{"url":"https://github.com/o/\#(id).git","branch":"main"}"# : ""
        let json = #"{"id":"\#(id)","name":"\#(id)","owner":"o","mayChange":true,"folders":[{"machine":"m","folder":"file:///w/\#(id)","name":"\#(id)"}]"# + repository + "}"
        return try JSONDecoder().decode(DaemonAPI.Project.self, from: Data(json.utf8))
    }

    @Test func newestThreePullableProjectsFirst() throws {
        let projects = try ["a", "b", "c", "d", "e"].map { try project($0, git: $0 != "b") }
        func at(_ day: Double) -> Date { Date(timeIntervalSince1970: day * 86_400) }
        let sessions: [(folder: URL, createdAt: Date)] = [
            (URL(fileURLWithPath: "/w/a"), at(1)), (URL(fileURLWithPath: "/w/a"), at(9)),
            (URL(fileURLWithPath: "/w/b"), at(20)), (URL(fileURLWithPath: "/w/c"), at(5)),
            (URL(fileURLWithPath: "/w/d"), at(7)), (URL(fileURLWithPath: "/w/e"), at(2)),
            (URL(fileURLWithPath: "/elsewhere"), at(30)),
        ]
        #expect(MachineProjectList.recentIDs(projects: projects, sessions: sessions) == ["a", "d", "c"])
        #expect(MachineProjectList.recentIDs(projects: projects, sessions: []).isEmpty)
    }
}
