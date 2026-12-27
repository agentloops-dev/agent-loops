import Foundation
import Testing
@testable import AgentsKitCore

/// Connectors in the new main window (#10014): one row per connector across projects, its
/// projects in the Project column, Sign in again when it needs one.
struct MainWindowConnectorsTests {
    private let harborFolder = FolderKey(folder: URL(filePath: "/Users/someone/harbor"))
    private let lightFolder = FolderKey(host: MachineRef(rawValue: "devbox"), folder: URL(filePath: "/srv/lighthouse"))

    private func server(_ name: String, _ check: DaemonAPI.MCPCheckState = .answered) -> DaemonAPI.MCPServerHealth {
        DaemonAPI.MCPServerHealth(name: name, folder: "/x", transport: .http, check: check)
    }

    private func projects(harborEnded: DaemonAPI.Connection? = nil) -> [MainWindowConnectors.Project] {
        [MainWindowConnectors.Project(key: .project("p-harbor"), name: "Harbor", folder: harborFolder,
                                      servers: [server("notion"), server("github", .answered)], ended: harborEnded),
         MainWindowConnectors.Project(key: .project("p-light"), name: "Lighthouse", folder: lightFolder,
                                      servers: [server("github", .failed), server("sentry", .signIn)])]
    }

    @Test func allProjectsHasOneRowPerConnectorWithEveryProjectThatUsesIt() throws {
        let rows = MainWindowConnectors.rows(projects(), filter: nil)
        #expect(rows.map(\.name) == ["github", "notion", "sentry"])
        let github = try #require(rows.first)
        #expect(github.projects == ["Harbor", "Lighthouse"])
        #expect(github.folders == [harborFolder, lightFolder])
        // The worst of its copies.
        #expect(github.state == "Does not work")
        #expect(github.kind == "http")
    }

    @Test func aProjectFilterKeepsThatProjectsConnectorsOnly() {
        let rows = MainWindowConnectors.rows(projects(), filter: .project("p-harbor"))
        #expect(rows.map(\.name) == ["github", "notion"])
        #expect(rows.allSatisfy { $0.projects == ["Harbor"] })
        #expect(rows.first { $0.name == "github" }?.state == "Works")
    }

    @Test func stateSaysSignInAgainWhenOneNeedsIt() {
        let rows = MainWindowConnectors.rows(projects(), filter: nil)
        #expect(rows.first { $0.name == "sentry" }?.state == MainWindowConnectors.signInAgain)
    }

    @Test func anEndedConnectionMarksTheConnectorNamedForIt() {
        let ended = DaemonAPI.Connection(provider: .github, state: .signInAgain, connectedAt: Date(timeIntervalSince1970: 1))
        let rows = MainWindowConnectors.rows(projects(harborEnded: ended), filter: nil)
        #expect(rows.first { $0.name == "github" }?.state == MainWindowConnectors.signInAgain)
        #expect(rows.first { $0.name == "notion" }?.state == "Works")
    }

    @Test func everyProjectTheFilterShowsHasAPageAlsoWithNoConnectors() {
        let empty = MainWindowConnectors.Project(key: .project("p-new"), name: "New", folder: harborFolder, servers: [])
        #expect(MainWindowConnectors.rows([empty], filter: nil).isEmpty)
        #expect(MainWindowConnectors.pages([empty], filter: nil).map(\.name) == ["New"])
        #expect(MainWindowConnectors.pages(projects(), filter: nil).map(\.name) == ["Harbor", "Lighthouse"])
        #expect(MainWindowConnectors.pages(projects(), filter: .project("p-light")).map(\.folder) == [lightFolder])
    }
}
