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

    /// A GitHub item stays while the sweep still sees it open, at any age (#10727).
    @Test func aForgeRequestAskedFortyDaysAgoAndSeenNowIsListed() {
        let day: TimeInterval = 24 * 3600
        let seen = MainWindowNeedsYou.Row(id: "forge", kind: .agentQuestions, title: "", line2: "", preview: "",
                                          since: now.addingTimeInterval(-40 * day), seenAt: now.addingTimeInterval(-300))
        #expect(MainWindowNeedsYou.answerable(seen, now: now))
    }

    @Test func aForgeRequestTheSweepLastSawTwoHoursAgoIsNot() {
        let gone = MainWindowNeedsYou.Row(id: "forge", kind: .agentQuestions, title: "", line2: "", preview: "",
                                          since: now.addingTimeInterval(-3600), seenAt: now.addingTimeInterval(-2 * 3600))
        #expect(!MainWindowNeedsYou.answerable(gone, now: now))
    }

    @Test func aRequestReadsTheSweepsSeenAtFromTheWire() throws {
        let json = #"{"id":"6F1C2D3E-4A5B-4C6D-8E9F-0A1B2C3D4E5F","kind":"step","source":"forge","state":"open","title":"t","#
            + #""detail":{},"folder":"file:///tmp/f","waiters":[],"askedAt":784468800,"#
            + #""forge":{"provider":"github","repo":"o/r","item":"issue","number":1,"url":"https://github.com/o/r/issues/1","#
            + #""label":"needs-human","checklist":[],"seenAt":788000000}}"#
        let request = try JSONValue.parse(Data(json.utf8)).decode(NeedRequest.self)
        #expect(request.forge?.seenAt == Date(timeIntervalSinceReferenceDate: 788_000_000))
    }

    @Test func onlyASessionThatIsStillThereCanTakeAnAnswer() {
        #expect(MainWindowNeedsYou.canAnswer(askerState: .waitingOnUser))
        #expect(MainWindowNeedsYou.canAnswer(askerState: .running))
        #expect(MainWindowNeedsYou.canAnswer(askerState: .finished))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: .archived))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: .stopped))
        #expect(!MainWindowNeedsYou.canAnswer(askerState: nil))
    }
}

/// A session that ended its turn to wait for a secret's use still has its ask listed (#10624);
/// an archived or stopped one does not.
@MainActor
struct MainWindowNeedsYouRequestTests {
    private let folder = URL(filePath: "/tmp/work/api")

    private func session(_ state: AgentState) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: folder, title: "Live setup", state: state)
        if state == .finished { agent.endedReason = .endTurn }
        return agent
    }

    private func secretUse(askedBy: UUID?) throws -> NeedRequest {
        NeedRequest(id: UUID(), kind: .approve, source: "secretUse", title: "Fill GITHUB_PASSKEY on github.com",
                    detail: try JSONValue.parse(Data(#"{"secretUse":{"name":"GITHUB_PASSKEY","use":"fill","place":"github.com"}}"#.utf8)),
                    folder: folder, askedBy: askedBy, askedAt: Date(timeIntervalSince1970: 10))
    }

    @Test func aSecretUseFromAFinishedSessionIsListed() throws {
        let work = AgentsModel()
        let finished = session(.finished)
        work.replaceAgents([finished])
        #expect(MainWindowNeedsYou.lists(try secretUse(askedBy: finished.id), in: work))
    }

    @Test func aSecretUseFromAnArchivedOrStoppedSessionIsNot() throws {
        let work = AgentsModel()
        let archived = session(.archived)
        var stopped = session(.stopped)
        stopped.endedReason = .cancelled
        work.replaceAgents([archived, stopped])
        #expect(!MainWindowNeedsYou.lists(try secretUse(askedBy: archived.id), in: work))
        #expect(!MainWindowNeedsYou.lists(try secretUse(askedBy: stopped.id), in: work))
    }

    @Test func aRequestWithNoKnownSessionIsListed() throws {
        let work = AgentsModel()
        #expect(MainWindowNeedsYou.lists(try secretUse(askedBy: nil), in: work))
    }
}
