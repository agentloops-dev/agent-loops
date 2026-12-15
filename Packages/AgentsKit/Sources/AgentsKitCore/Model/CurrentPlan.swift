import Foundation

/// The plan in force, as the strip at the head of every client's chat says it (#341).
///
/// The Remote's `CurrentPlanStrip` worked these out for itself; with the window and the
/// page drawing the strip too, they are said once here. The page has its own copy in
/// `Web/src/model/currentPlan.ts`, held to `Fixtures/web/plan/strip.json`.
extension Agent {
    /// The last plan the agent put forward that it has not dropped. A dropped plan is kept
    /// on the record and shown in the transcript where it happened, but it is not what the
    /// agent is doing now, so it is not at the head of the chat.
    public var planInForce: Plan? {
        plans.last { $0.state == .current && !$0.entries.isEmpty }
    }
}

extension Plan {
    /// The step being worked, because that is the one thing worth a line of the screen;
    /// how far along, because that is the other. No plan has a title.
    public var stripSummary: String {
        let done = entries.filter { $0.status == .completed }.count
        let progress = "\(done) of \(entries.count) done"
        guard let doing = entries.first(where: { $0.status == .inProgress }) else {
            return "Plan — \(progress)"
        }
        return "\(doing.content) — \(progress)"
    }

    /// The card's own words (#776): the step being worked, or "Plan" between steps.
    /// `stripSummary` stays the line read aloud, which says both halves at once.
    public var stripStep: String {
        entries.first(where: { $0.status == .inProgress })?.content ?? "Plan"
    }

    /// The Remote Now card passes the task count to its trailing label.
    public var taskCount: String { "Tasks \(stripDone) of \(entries.count)" }

    /// How many steps are done, for the count and the bar under it.
    public var stripDone: Int {
        entries.filter { $0.status == .completed }.count
    }
}

extension Agent {
    /// The badge on the Mac's Tasks tab (#9094): the steps left of a plan in force that the
    /// person has not seen in the pane yet (`seen`), or a check mark when all of its steps are
    /// done. Nil when there is nothing new to see.
    public func tasksBadge(seen: Plan?) -> String? {
        guard let plan = planInForce, plan != seen else { return nil }
        let left = plan.entries.count - plan.stripDone
        return left > 0 ? "\(left)" : "✓"
    }
}
