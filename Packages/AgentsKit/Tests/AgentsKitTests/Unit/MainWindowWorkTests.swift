import Testing
@testable import AgentsKitCore

/// Work in the new main window (#10012): the tabs Next, Issues and Pull requests, and Find in the
/// toolbar on the two lists only.
struct MainWindowWorkTests {
    @Test func theTabsAreNextIssuesAndPullRequests() {
        #expect(MainWindowWork.tabs.map(MainWindowWork.tabTitle) == ["Next", "Issues", "Pull requests"])
    }

    @Test func aPlaceIsUnderItsKindsTabOrNone() {
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .issue, ref: "github:issue:o/r#1")) == .issue)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)) == .pr)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .next)) == .next)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .release, ref: "v1.0.0")) == nil)
    }

    @Test func findIsInTheToolbarOnTheIssueAndPullRequestListsOnly() {
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .issue)))
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .pr)))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .next)))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .issue, ref: "github:issue:o/r#1")))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)))
        #expect(MainWindowWork.findPrompt(.issue) == "Find issues")
        #expect(MainWindowWork.findPrompt(.pr) == "Find pull requests")
    }
}
