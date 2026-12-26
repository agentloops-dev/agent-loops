import Testing
@testable import AgentsKitCore

/// Work in the new main window (#10012, #10013): the tabs Issues, Pull requests, Releases and
/// Deploys, and Find in the toolbar on every list. Next went with Autopilot (#10647).
struct MainWindowWorkTests {
    @Test func theTabsAreIssuesPullRequestsReleasesAndDeploys() {
        #expect(MainWindowWork.tabs.map(MainWindowWork.tabTitle) == ["Issues", "Pull requests", "Releases", "Deploys"])
    }

    @Test func aPlaceIsUnderItsKindsTabOrNone() {
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .issue, ref: "github:issue:o/r#1")) == .issue)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)) == .pr)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .release, ref: "v1.0.0")) == .release)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .deploy)) == .deploy)
    }

    @Test func findIsInTheToolbarOnEveryList() {
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .issue)))
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .pr)))
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .release)))
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .deploy)))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .release, ref: "v1.0.0")))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .issue, ref: "github:issue:o/r#1")))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)))
        #expect(MainWindowWork.findPrompt(.issue) == "Find issues")
        #expect(MainWindowWork.findPrompt(.pr) == "Find pull requests")
        #expect(MainWindowWork.findPrompt(.release) == "Find releases")
        #expect(MainWindowWork.findPrompt(.deploy) == "Find deploys")
    }
}
