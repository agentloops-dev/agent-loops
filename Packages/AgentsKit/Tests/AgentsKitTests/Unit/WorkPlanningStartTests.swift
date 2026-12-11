import Foundation
import Testing
@testable import AgentsKitCore

/// A new goal or lane from the Goals and Lanes pages (#9101): its words, its prompt and the
/// folder of the project the page shows.
@Suite("Work planning start")
struct WorkPlanningStartTests {
    let project = WorkList.Project(id: "project:1", name: "Agent Loops", folders: [
        WorkList.folderKey(host: .mac, path: "/Users/alex/Agents"),
        WorkList.folderKey(host: MachineRef(rawValue: "studio"), path: "/Users/alex/Builds/Agents"),
    ])

    @Test func theButtonSaysNewGoalOrNewLane() {
        #expect(WorkPlanningStart.title(.goals) == "New goal")
        #expect(WorkPlanningStart.title(.lanes) == "New lane")
    }

    @Test func theEmptyPageSaysWhatItShowsAndHowToStart() {
        #expect(WorkPlanningStart.emptyTitle(.goals) == "No goals")
        #expect(WorkPlanningStart.emptyTitle(.lanes) == "No lanes")
        #expect(WorkPlanningStart.emptyLine(.goals).contains("this project’s work"))
        #expect(WorkPlanningStart.emptyLine(.lanes).contains("this project’s issues"))
    }

    @Test func aGoalPromptHasTheFormatAnAgentWrites() {
        let prompt = WorkPlanningStart.prompt(.goals)
        #expect(prompt.contains("docs/goals/"))
        #expect(prompt.contains("type: goal"))
        #expect(prompt.contains("ref: <lowercase-slug>"))
        #expect(prompt.contains("## Intended outcome"))
        #expect(prompt.contains("## Success criteria"))
        #expect(prompt.contains("Ask me for the title"))
        #expect(!prompt.contains("query:"))
    }

    @Test func aLanePromptHasTheFormatAnAgentWrites() {
        let prompt = WorkPlanningStart.prompt(.lanes)
        #expect(prompt.contains("docs/lanes/"))
        #expect(prompt.contains("type: lane"))
        #expect(prompt.contains("forge: github"))
        #expect(prompt.contains("query: '<repo:OWNER/REPO is:issue is:open ...>'"))
        #expect(prompt.contains("order: forge-next"))
        #expect(prompt.contains("## Rationale"))
        #expect(prompt.contains("label:\"lane:<ref>\""))
        #expect(prompt.contains("Ask me for the title"))
    }

    @Test func theFolderIsOnTheFirstMachineThatHasOne() {
        #expect(WorkPlanningStart.folder(in: project, hosts: [.mac])?.stored == "mac|/Users/alex/Agents")
        #expect(WorkPlanningStart.folder(in: project, hosts: [MachineRef(rawValue: "studio")])?.stored ==
            "studio|/Users/alex/Builds/Agents")
        // The first machine in the order the page reads them wins.
        #expect(WorkPlanningStart.folder(in: project, hosts: [MachineRef(rawValue: "studio"), .mac])?.host ==
            MachineRef(rawValue: "studio"))
    }

    @Test func theFolderIsTheMachinesFirstPath() {
        let many = WorkList.Project(id: "project:2", name: "Agent Loops", folders: [
            WorkList.folderKey(host: .mac, path: "/Users/alex/Two"),
            WorkList.folderKey(host: .mac, path: "/Users/alex/One"),
        ])
        #expect(WorkPlanningStart.folder(in: many, hosts: [.mac])?.folder.path == "/Users/alex/One")
    }

    @Test func aProjectWithNoFolderHereHasNoFolder() {
        #expect(WorkPlanningStart.folder(in: WorkList.Project(id: "p", name: "P", folders: []), hosts: [.mac]) == nil)
        #expect(WorkPlanningStart.folder(in: project, hosts: [MachineRef(rawValue: "laptop")]) == nil)
    }
}
