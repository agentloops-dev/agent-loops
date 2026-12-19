import Foundation
import Testing
@testable import AgentsKitCore

/// A quiet session row's pull request icon (#9943, flag `dot-rows`): one icon while a pull
/// request work ref is open, none for no pull request or a closed or merged one.
@Suite("Session pull requests")
struct SessionPullsTests {
    private func ref(_ kind: String, _ id: Int) -> SessionRefInput {
        SessionRefInput(key: SessionRefKey(provider: "github", instance: "github.com", scopeKind: "repository",
                                           scopeID: "acme/shop", itemKind: kind, itemID: String(id)))
    }

    private func agent(_ refs: [SessionRefInput], state: AgentState = .running) -> Agent {
        var agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/work"), state: state)
        agent.worksOn = refs.map { SessionWorkRef(ref: $0, owner: .agent, addedAt: .distantPast) }
        return agent
    }

    private func pull(_ id: Int, _ state: String) -> DaemonAPI.ForgeItem {
        DaemonAPI.ForgeItem(node: .init(kind: "pr", ref: "github:pull:acme/shop#\(id)"), title: "Pull \(id)",
                            state: state, labels: [], updatedAt: .distantPast)
    }

    @Test func noPullRequestRefHasNoIcon() {
        let issue = agent([ref("issue", 1)])
        #expect(SessionPulls.refs(of: issue).isEmpty)
        #expect(SessionPulls.turn(issue) == nil)
        #expect(SessionPulls.words([]) == nil)
    }

    @Test func aClosedOrMergedPullRequestHasNoIcon() {
        let refs = [ref("pullRequest", 2), ref("pullRequest", 3)]
        let items = [refs[0].key: pull(2, "closed"), refs[1].key: pull(3, "merged")]
        #expect(SessionPulls.open(refs, items: items).isEmpty)
        // Neither is read again: a closed one does not open on its own.
        #expect(SessionPulls.toRead(refs, kept: items).isEmpty)
    }

    @Test func oneOpenPullRequestSaysIt() {
        let refs = SessionPulls.refs(of: agent([ref("issue", 1), ref("pullRequest", 12)]))
        let open = SessionPulls.open(refs, items: [refs[0].key: pull(12, "open")])
        #expect(open == refs)
        #expect(SessionPulls.words(open) == "Open pull request PR #12")
    }

    @Test func manyOpenPullRequestsShowOneIcon() {
        let refs = [ref("pullRequest", 12), ref("pullRequest", 13), ref("pullRequest", 14)]
        let items = [refs[0].key: pull(12, "open"), refs[1].key: pull(13, "merged"), refs[2].key: pull(14, "open")]
        let open = SessionPulls.open(refs, items: items)
        #expect(open.map(\.key.itemID) == ["12", "14"])
        #expect(SessionPulls.words(open) == "Open pull requests PR #12, PR #14")
    }

    @Test func anUnreadOrOpenPullRequestIsReadAgain() {
        let refs = [ref("pullRequest", 12), ref("pullRequest", 13)]
        #expect(SessionPulls.toRead(refs, kept: [refs[0].key: pull(12, "open")]) == refs)
        // A ref with no item yet is not shown until it is read.
        #expect(SessionPulls.open(refs, items: [:]).isEmpty)
    }

    @Test func aStateChangeReadsAgain() {
        let refs = [ref("pullRequest", 12)]
        #expect(SessionPulls.turn(agent(refs)) != SessionPulls.turn(agent(refs, state: .finished)))
    }
}
