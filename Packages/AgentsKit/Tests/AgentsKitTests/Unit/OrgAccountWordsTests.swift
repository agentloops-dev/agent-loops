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
}
