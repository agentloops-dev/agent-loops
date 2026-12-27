import Foundation
import Testing
@testable import AgentsKitCore

/// **Reaches the Model By** and **Continue in New** (#999): the runtime's default account,
/// and why a session must move. Org routes are removed (#10658).
@Suite("Reaches the Model By")
struct OrgAccountMemberWordsTests {
    private let now = Date(timeIntervalSince1970: 1_790_000_000)

    @Test func theDefaultIsTheAccountThatSaysSo() {
        let list = [
            AccountProfile(id: "w1", runtimeID: "claude", name: "Work", reach: .signIn(folder: "/a")),
            AccountProfile(id: "w2", runtimeID: "claude", name: "Home", reach: .signIn(folder: "/b"), signedIn: true, isDefault: true),
        ]
        #expect(list.defaultAccount("claude")?.id == "w2")
        #expect(list.defaultAccount("codex") == nil)
        #expect(list.added(to: "claude").map(\.id) == ["w1", "w2"])
    }

    @Test func aSessionWhoseAccountIsGoneOrRefusedIsToldToMove() {
        let refused = DaemonAPI.PolicySetBy(rule: "runtimes.claude.reach", words: "Your organisation does not allow Claude to reach the model this way.")
        let list = [
            AccountProfile(id: "w1", runtimeID: "claude", name: "Work", reach: .signIn(folder: "/a"), setBy: refused),
            AccountProfile(id: "w2", runtimeID: "claude", name: "Home", reach: .signIn(folder: "/b"), signedIn: true, isDefault: true),
        ]
        let policy = DaemonAPI.OrgPolicy(version: 1, issued: now, changedBy: .init(user: "u"),
                                         runtimes: ["claude": DaemonAPI.PolicyRuntimeRule(reach: ["orgKey", "gateway"])])
        let choices = AccountChoices(runtimeID: "claude", profiles: list, policy: policy)
        #expect(choices.moveReason(accountID: "w1", loaded: true) == refused.words)
        #expect(choices.moveReason(accountID: nil, loaded: true) == OrgAccountWords.signInRefused(runtime: "claude"))
        #expect(choices.moveReason(accountID: "org:gone", loaded: true) == OrgAccountWords.routeRemoved)
        #expect(choices.moveReason(accountID: "w2", loaded: true) == nil)
        #expect(choices.moveReason(accountID: "org:gone", loaded: false) == nil)
        // The picker: nil is the default, the own sign-in is "default" while an account is the default.
        #expect(choices.name(nil) == "Home" && choices.ownChoice == "default" && choices.sent("default") == "default")
        #expect(choices.sent("nope") == nil && choices.account(for: "default") == nil)
        #expect(AccountChoices(runtimeID: "codex", profiles: list).ownChoice == nil)
    }
}
