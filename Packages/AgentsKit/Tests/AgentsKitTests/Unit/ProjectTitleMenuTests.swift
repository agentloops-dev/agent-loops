import Foundation
import Testing
@testable import AgentsKitCore

/// The Remote's project title menu (#9241, #10258): no All Projects.
struct ProjectTitleMenuTests {
    @Test func theMenuReadsAsTheGateDrewIt() {
        #expect(ProjectTitleMenu.projectSettings == "Project Settings…")
        #expect(ProjectTitleMenu.openInNewWindow == "Open in New Window")
        #expect(ProjectTitleMenu.label(project: "Harbor") == "Project: Harbor")
        #expect(ProjectTitleMenu.hint == "Shows the projects to pick from and Project Settings")
    }
}
