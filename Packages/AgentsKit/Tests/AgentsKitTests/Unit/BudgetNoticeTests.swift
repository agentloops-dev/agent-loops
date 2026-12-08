import Foundation
import Testing
@testable import AgentsKitCore

/// A project's budget on every client (#5523): cost/state carries the budgets at a warning or
/// reached; the prompt bar names the Stop budget that refuses a session's turn, and New Session
/// the one for the chosen project. `Web/test/limits.test.mjs` checks the same rules on the web.
@Suite("Budget notices")
struct BudgetNoticeTests {
    @Test func theBudgetsCoverTheirProjectsAndTheStoppingOneIsNamed() throws {
        let cost = try JSONDecoder().decode(DaemonAPI.CostState.self, from: Data(#"""
        {"limits":{},"today":{},"day":"2026-12-05","tokensToday":0,"budgets":[
         {"budget":"project:shop:month","state":"warning","percent":82,"words":"w","line":"82%","until":0,"projects":["shop"]},
         {"budget":"centre:p:day","state":"reached","percent":120,"words":"Stopped. Its holder is Bea.","line":"used","until":0,
          "stopped":true,"holder":"Bea","projects":["docs"],"noProject":true},
         {"budget":"org:month","state":"warning","percent":90,"words":"o","line":"90%","until":0,"all":true}]}
        """#.utf8))
        #expect(cost.budgets.count == 3)
        #expect(cost.budgetStopping(project: "shop") == nil)
        #expect(cost.budgetStopping(project: "docs")?.holder == "Bea")
        #expect(cost.budgetStopping(project: nil)?.budget == "centre:p:day")
        // New Session: the most used, a stop first.
        #expect(cost.budgetNotice(project: "shop")?.budget == "org:month")
        #expect(cost.budgetNotice(project: "docs")?.budget == "centre:p:day")
        // A host before #5523 sends none.
        let old = try JSONDecoder().decode(DaemonAPI.CostState.self, from: Data(#"{"limits":{},"today":{},"day":"2026-12-05"}"#.utf8))
        #expect(old.budgets.isEmpty && old.budgetNotice(project: "shop") == nil)
    }
}
