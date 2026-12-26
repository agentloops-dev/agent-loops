import Foundation
import Testing
@testable import AgentsKitCore

/// A runtime's `reach` rule as the window and the Remote say it (#999, T029).
@Suite("Org account words")
struct OrgAccountWordsTests {
    @Test func aReachRuleSaysTheWaysAllowed() {
        #expect(OrgAccountWords.reachWords(["gateway", "orgKey"]) == "Org key or gateway only")
        #expect(OrgAccountWords.reachWords(["signIn"]) == "Own sign-in only")
        #expect(OrgAccountWords.reachWords(["orgKey"]) == "Org key only")
        #expect(OrgAccountWords.reachWords(["signIn", "orgKey", "gateway"]) == "Any way")
    }

    @Test func thePolicyPaneSaysEachRuntimesWays() {
        let policy = DaemonAPI.OrgPolicy(version: 1, issued: .now, changedBy: .init(user: "u"),
                                         runtimes: ["claude": .init(reach: ["orgKey", "gateway"]), "codex": .init()],
                                         notices: .init(antigravityTerms: "accepted"))
        let words = Dictionary(uniqueKeysWithValues: OrgPolicyWords.rules(policy).map { ($0.title, $0.words) })
        #expect(words["Claude reaches the model by"] == "Org key or gateway only")
        #expect(words["Codex reaches the model by"] == nil)
        #expect(words["Antigravity’s terms"] == "Reviewed by your organisation")
    }

    @Test func everyRuntimeNamedOnlyForItsWaysSaysEveryRuntime() {
        var runtimes: [String: DaemonAPI.PolicyRuntimeRule] = [:]
        for id in OrgPolicyWords.runtimeNames.keys { runtimes[id] = .init() }
        runtimes["claude"] = .init(reach: ["signIn"])
        let policy = DaemonAPI.OrgPolicy(version: 1, issued: .now, changedBy: .init(user: "u"), runtimes: runtimes)
        #expect(OrgPolicyWords.rules(policy).first?.words == "Every runtime")
    }

    @Test func aRefusedSignInNamesTheRuntime() {
        #expect(OrgAccountWords.signInRefused(runtime: "claude") == "Your organisation does not allow Claude to reach the model this way.")
    }
}
