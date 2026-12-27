import Testing
@testable import AgentsKitCore

/// Work in the new main window (#10012, #10013): the tabs Issues and Pull requests, and Find in the
/// toolbar on every list. Next went with Autopilot (#10647); Releases and Deploys were removed (#10661).
struct MainWindowWorkTests {
    @Test func theTabsAreIssuesAndPullRequests() {
        #expect(MainWindowWork.tabs.map(MainWindowWork.tabTitle) == ["Issues", "Pull requests"])
    }

    /// A place saved by an older build on Releases or Deploys opens Issues (#10661).
    @Test func aRemovedListOpensIssues() {
        #expect(WorkList.Kind(rawValue: "release") == .issue)
        #expect(WorkList.Kind(rawValue: "deploy") == .issue)
        #expect(WorkWindowKey(kind: "release", ref: "github:alexec/Agents/release/v1.0.0").place == nil)
        #expect(WorkWindowKey(kind: "deploy", ref: "").place == WorkPlace(kind: .issue))
    }

    @Test func aPlaceIsUnderItsKindsTabOrNone() {
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .issue, ref: "github:issue:o/r#1")) == .issue)
        #expect(MainWindowWork.tab(of: WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)) == .pr)
    }

    @Test func findIsInTheToolbarOnEveryList() {
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .issue)))
        #expect(MainWindowWork.findsInToolbar(WorkPlace(kind: .pr)))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .issue, ref: "github:issue:o/r#1")))
        #expect(!MainWindowWork.findsInToolbar(WorkPlace(kind: .pr, ref: "github:pr:o/r#2", files: true)))
        #expect(MainWindowWork.findPrompt(.issue) == "Find issues")
        #expect(MainWindowWork.findPrompt(.pr) == "Find pull requests")
    }
}
