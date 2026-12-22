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
        let refs = [12, 13, 14, 15, 16].map { ref("pullRequest", $0) }
        let items = [
            refs[0].key: pull(12, "open"),
            refs[1].key: pull(13, "merged"),
            refs[2].key: pull(14, "open", draft: true),
            refs[3].key: pull(15, "open"),
            refs[4].key: pull(16, "closed", draft: true),
        ]
        let mark = SessionPulls.mark(refs, items: items)
        #expect(mark?.state == .open)
        #expect(mark?.words == "Open pull requests PR #12, PR #15. Draft pull request PR #14. Merged pull request PR #13")
        #expect(SessionPulls.toRead(refs, kept: items) == [refs[0], refs[2], refs[3]])

        let draft = SessionPulls.mark([refs[1], refs[2], refs[4]], items: items)
        #expect(draft?.state == .draft)
        #expect(draft?.words == "Draft pull request PR #14. Merged pull request PR #13")

        let merged = SessionPulls.mark([refs[1], refs[4]], items: items)
        #expect(merged?.state == .merged)
        #expect(merged?.words == "Merged pull request PR #13")
        #expect(SessionPulls.mark([refs[4]], items: items) == nil)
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
