import Foundation
import Testing
@testable import AgentsKitCore

/// A user workflow says it is retired (#2759) on its page and in its row's help,
/// wherever the row is, in the words the web page says too.
@Suite("A user workflow says it is retired")
struct WorkflowScopeSentenceTests {
    private let workflow = Workflow(workflowID: "tidy", folder: URL(filePath: "/tmp/work/app"), name: "Tidy",
                                    triggers: [], prompt: "Tidy up")

    @Test func aUserWorkflowSaysItIsRetiredAndAFoldersOwnSaysNothing() {
        let own = WorkflowSummary(workflow: workflow)
        #expect(own.scopeSentence == nil)
        #expect(own.rowHelp == workflow.summary)
        let user = WorkflowSummary(workflow: workflow, scope: "user")
        #expect(user.scopeSentence == "Retired: a user workflow never runs. Make it in the project's .agents/workflows")
        #expect(user.rowHelp == "\(workflow.summary)\nRetired: a user workflow never runs. Make it in the project's .agents/workflows")
        let off = WorkflowSummary(workflow: workflow, scope: "user", isEnabled: false)
        #expect(off.rowHelp == "Turned off. \(workflow.summary)\nRetired: a user workflow never runs. Make it in the project's .agents/workflows")
    }

    /// A ready-made copy says it was updated, on its row too, or that a newer version is
    /// available (#4071), from what the daemon sends.
    @Test func aReadyMadeCopySaysItsNewerVersion() throws {
        var s = WorkflowSummary(workflow: workflow, scope: "user")
        s.readyMadeUpdatedAt = Date()
        s.newerReadyMade = "It asks."
        let back = try JSONDecoder().decode(WorkflowSummary.self, from: JSONEncoder().encode(s))
        #expect(back.newerReadyMade == "It asks.")
        let updated = try #require(back.readyMadeUpdatedSentence)
        #expect(updated.hasPrefix("Updated to the new ready-made version on "))
        #expect(back.rowHelp == "\(workflow.summary)\nRetired: a user workflow never runs. Make it in the project's .agents/workflows\n\(updated)")
    }
}
