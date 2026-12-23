import Foundation
import Testing
@testable import AgentsKitCore

/// The quiet session row shows one icon for its linked pull requests.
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

    private func pull(_ id: Int, _ state: String, draft: Bool? = nil) -> DaemonAPI.ForgeItem {
        DaemonAPI.ForgeItem(node: .init(kind: "pr", ref: "github:pull:acme/shop#\(id)"), title: "Pull \(id)",
                            state: state, labels: [], updatedAt: .distantPast, draft: draft)
    }

    @Test func noPullRequestRefHasNoIcon() {
        let issue = agent([ref("issue", 1)])
        #expect(SessionPulls.refs(of: issue).isEmpty)
        #expect(SessionPulls.turn(issue) == nil)
        #expect(SessionPulls.mark([], items: [:]) == nil)
    }

    @Test func openTakesPrecedenceOverDraftAndMerged() {
        let firstOpen = ref("pullRequest", 12)
        let mergedRef = ref("pullRequest", 13)
        let draftRef = ref("pullRequest", 14)
        let secondOpen = ref("pullRequest", 15)
        let closed = ref("pullRequest", 16)
        let refs = [firstOpen, mergedRef, draftRef, secondOpen, closed]
        let items = [
            firstOpen.key: pull(12, "open"),
            mergedRef.key: pull(13, "merged"),
            draftRef.key: pull(14, "open", draft: true),
            secondOpen.key: pull(15, "open"),
            closed.key: pull(16, "closed", draft: true),
        ]
        let mark = SessionPulls.mark(refs, items: items)
        #expect(mark?.state == .open)
        #expect(mark?.words == "Open pull requests PR #12, PR #15. Draft pull request PR #14. Merged pull request PR #13")
        #expect(SessionPulls.toRead(refs, kept: items) == [firstOpen, draftRef, secondOpen])

        let draft = SessionPulls.mark([mergedRef, draftRef, closed], items: items)
        #expect(draft?.state == .draft)
        #expect(draft?.words == "Draft pull request PR #14. Merged pull request PR #13")

        let merged = SessionPulls.mark([mergedRef, closed], items: items)
        #expect(merged?.state == .merged)
        #expect(merged?.words == "Merged pull request PR #13")
        #expect(SessionPulls.mark([closed], items: items) == nil)
    }

    @Test func greenOnlyWhenItCanMerge() {
        func ready(_ id: Int, checks: String? = nil, review: String? = nil, mergeable: String? = "mergeable") -> DaemonAPI.ForgeItem {
            DaemonAPI.ForgeItem(node: .init(kind: "pr", ref: "github:pull:acme/shop#\(id)"), title: "Pull \(id)",
                                state: "open", labels: [], updatedAt: .distantPast,
                                checks: checks, review: review, mergeable: mergeable)
        }
        let r = ref("pullRequest", 20)
        func state(_ item: DaemonAPI.ForgeItem) -> SessionPulls.State? { SessionPulls.mark([r], items: [r.key: item])?.state }
        #expect(state(ready(20)) == .ready)
        #expect(state(ready(20, checks: "passing", review: "approved")) == .ready)
        #expect(state(ready(20, checks: "none")) == .ready)
        #expect(state(ready(20, checks: "running")) == .open)
        #expect(state(ready(20, checks: "failing")) == .open)
        #expect(state(ready(20, review: "review_required")) == .open)
        #expect(state(ready(20, review: "changes_requested")) == .open)
        #expect(state(ready(20, mergeable: "conflicting")) == .open)
        #expect(state(ready(20, mergeable: "unknown")) == .open)
        #expect(state(ready(20, mergeable: nil)) == .open)
        #expect(SessionPulls.mark([r], items: [r.key: ready(20)])?.words == "Ready to merge pull request PR #20")
        let o = ref("pullRequest", 21)
        let both = SessionPulls.mark([o, r], items: [r.key: ready(20), o.key: ready(21, checks: "running")])
        #expect(both?.state == .ready)
        #expect(both?.words == "Ready to merge pull request PR #20. Open pull request PR #21")
    }

    @Test func anUnreadPullRequestIsRead() {
        let refs = [ref("pullRequest", 12)]
        #expect(SessionPulls.toRead(refs, kept: [:]) == refs)
        #expect(SessionPulls.mark(refs, items: [:]) == nil)
    }

    @Test func aStateChangeReadsAgain() {
        let refs = [ref("pullRequest", 12)]
        #expect(SessionPulls.turn(agent(refs)) != SessionPulls.turn(agent(refs, state: .finished)))
    }
}
