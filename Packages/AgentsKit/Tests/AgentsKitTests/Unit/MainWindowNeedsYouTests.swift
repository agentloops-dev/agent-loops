import Foundation
import Testing
@testable import AgentsKitCore

/// The Needs you page in the new main window (#10430): one flat list, oldest first, and the count of
/// each kind for the detail column with nothing picked.
struct MainWindowNeedsYouTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func row(_ id: String, _ kind: MainWindowNeedsYou.Kind, age: TimeInterval?) -> MainWindowNeedsYou.Row {
        .init(id: id, kind: kind, title: id, line2: "", preview: "", since: age.map { now.addingTimeInterval(-$0) })
    }

    @Test func oldestAskIsFirstAndOneWithNoTimeIsLast() {
        let rows = MainWindowNeedsYou.ordered([row("new", .machines, age: 60), row("none", .secrets, age: nil),
                                               row("old", .signIns, age: 7_200)])
        #expect(rows.map(\.id) == ["old", "new", "none"])
    }

    @Test func anAskListedTwiceShowsOnce() {
        let rows = MainWindowNeedsYou.ordered([row("a", .machines, age: 5), row("a", .machines, age: 5)])
        #expect(rows.count == 1)
    }

    @Test func countsCoverEveryKindWithZeroForNone() {
        let counts = MainWindowNeedsYou.counts([row("a", .machines, age: 1), row("b", .machines, age: 2),
                                                row("c", .agentQuestions, age: 3)])
        #expect(counts.map(\.kind) == MainWindowNeedsYou.Kind.allCases)
        #expect(counts.first { $0.kind == .machines }?.count == 2)
        #expect(counts.first { $0.kind == .agentQuestions }?.count == 1)
        #expect(counts.first { $0.kind == .connectors }?.count == .zero)
    }

    @Test func theSidebarRowHidesWhileNothingWaits() {
        #expect(MainWindowNeedsYou.badge([]) == nil)
        #expect(MainWindowNeedsYou.badge([row("a", .secrets, age: 1)]) == 1)
    }

    @Test func wordsAgreeWithTheCount() {
        #expect(MainWindowNeedsYou.countLine(0) == "Nothing waits")
        #expect(MainWindowNeedsYou.countLine(1) == "1 ask")
        #expect(MainWindowNeedsYou.countLine(6) == "6 asks")
        #expect(MainWindowNeedsYou.headline(1) == "1 needs you")
        #expect(MainWindowNeedsYou.headline(6) == "6 need you")
    }

    // MARK: Expired needs (#10478)

    @Test func aCodeThatRanOutIsNotShownAndALiveOneIs() {
        let expired = MainWindowNeedsYou.Row(id: "e", kind: .signIns, title: "", line2: "", preview: "",
                                             since: now.addingTimeInterval(-700), ends: now.addingTimeInterval(-100))
        let live = MainWindowNeedsYou.Row(id: "l", kind: .signIns, title: "", line2: "", preview: "",
                                          since: now.addingTimeInterval(-60), ends: now.addingTimeInterval(540))
        #expect(!MainWindowNeedsYou.answerable(expired, now: now))
        #expect(MainWindowNeedsYou.answerable(live, now: now))
    }

    @Test func anAskFromNovemberIsOldDataAndOneFromYesterdayIsNot() {
        let day: TimeInterval = 24 * 3600
        #expect(!MainWindowNeedsYou.answerable(row("old", .approvals, age: 45 * day), now: now))
        #expect(MainWindowNeedsYou.answerable(row("new", .approvals, age: day), now: now))
        #expect(MainWindowNeedsYou.answerable(row("none", .secrets, age: nil), now: now))
    }

    @Test func onlyASessionThatIsStillThereCanTakeAnAnswer() {
        #expect(MainWindowNeedsYou.canAnswer(askerState: .waitingOnUser))
        #expect(MainWindowNeedsYou.canAnswer(askerState: .running))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: .archived))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: .stopped))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: nil))
    }
}
