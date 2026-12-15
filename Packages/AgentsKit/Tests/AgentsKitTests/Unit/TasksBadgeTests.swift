import Foundation
import Testing
@testable import AgentsKitCore

/// The badge on the Mac's Tasks tab (#9094): shown for a plan the person has not seen in the
/// pane, with the steps left; gone once it is seen.
@Suite("The Tasks tab's badge")
struct TasksBadgeTests {
    private func agent(_ plans: [Plan]) -> Agent {
        var agent = Agent(id: UUID(), runtimeID: "claude", cwd: URL(filePath: "/tmp"), title: "x", state: .running)
        agent.plans = plans
        return agent
    }

    @Test func aPlanNotSeenShowsTheStepsLeft() {
        let plan = Plan(entries: [PlanEntry(content: "a", status: .completed), PlanEntry(content: "b", status: .inProgress),
                                  PlanEntry(content: "c")])
        #expect(agent([plan]).tasksBadge(seen: nil) == "2")
        #expect(agent([plan]).tasksBadge(seen: plan) == nil)
    }

    @Test func aChangedPlanShowsAgainAndADonePlanHasACheck() {
        let at = Date()
        let before = Plan(entries: [PlanEntry(content: "a", status: .inProgress)], at: at)
        let after = Plan(entries: [PlanEntry(content: "a", status: .completed)], at: at)
        #expect(agent([after]).tasksBadge(seen: before) == "✓")
    }

    @Test func noPlanNoBadge() {
        #expect(agent([]).tasksBadge(seen: nil) == nil)
        let dropped = Plan(entries: [PlanEntry(content: "a")], state: .withdrawn)
        #expect(agent([dropped]).tasksBadge(seen: nil) == nil)
    }
}
