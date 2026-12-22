import AgentsKitCore
import SwiftUI

/// How full an agent's context is, and what it has cost.
///
/// The ring uses the reported context size. The cost uses the session total or
/// the latest reported price. A token figure can stand in when a token limit applies.
struct ContextMeter: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    var body: some View {
        HStack(spacing: 6) {
            if let usage = agent.usage, let fraction = usage.fraction {
                meter(usage, fraction)
                    .help(helpText(usage))
            }
            if let cost {
                Text(cost)
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle((isCloseToItsLimit ? StateTint.failure : .none)
                                        .style(or: .secondary))
                    .help(costHelp)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// The agent's own ceiling, or the app-wide one when it has none.
    private var limits: CostLimits { model.costLimits }

    /// What is left before it stops, when there is a limit to be left of.
    private var headroom: Decimal? { agent.costHeadroom(under: limits) }

    /// Approaching a limit, on `Usage.closeToFull` rather than a threshold of its own.
    private var isCloseToItsLimit: Bool {
        if agent.isCloseToTokenLimit(under: limits) { return true }
        guard let ceiling = agent.ceiling(under: limits), ceiling.amount > 0,
              !agent.costIsUnmeasured else { return false }
        let spent = agent.costToDate[ceiling.currency] ?? 0
        return (spent / ceiling.amount) >= Decimal(Usage.closeToFull)
    }

    private var costHelp: String {
        if let none = agent.noLimitApplies { return none }
        if agent.costIsUnmeasured {
            // Tokens and no price (#838): only the token limit holds it.
            guard let left = agent.tokenHeadroom(under: limits) else {
                return "This runtime reports tokens but no price. Set a token limit to hold it."
            }
            return agent.isAtCostLimit(under: limits)
                ? PromptWords.atItsCostLimit
                : "This runtime reports tokens but no price — \(left.formatted()) tokens left of its limit"
        }
        guard let ceiling = agent.ceiling(under: limits), let headroom else {
            return "What this agent has cost so far"
        }
        let left = headroom.money(in: ceiling.currency)
        return agent.isAtCostLimit(under: limits)
            ? PromptWords.atItsCostLimit
            : "What this agent has cost so far — \(left) left of its limit"
    }

    /// A ring that fills as the window does, going round from the top, and turns red
    /// as it nears full. The ring alone: a percentage beside it said the same thing
    /// twice, and the exact numbers are a hover away.
    private func meter(_ usage: Usage, _ fraction: Double) -> some View {
        ZStack {
            Circle()
                .stroke(Paper.rule, lineWidth: 2)
            Circle()
                .trim(from: 0, to: fraction)
                .stroke((usage.isCloseToFull ? StateTint.failure : .none).style(or: .secondary),
                        style: StrokeStyle(lineWidth: 2, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .frame(width: 12, height: 12)
        .animation(ResponseMotion.response, value: fraction)
        .accessibilityLabel(helpText(usage))
    }

    /// The session's running total, per currency: two currencies are two numbers
    /// rather than one nobody could check.
    ///
    private var cost: String? {
        if agent.costIsUnmeasured { return agent.tokenFigure(under: limits) }
        let latest = agent.usage?.cost ?? agent.lastTurnUsage?.cost
        guard let spent = Cost.total(of: agent.costToDate) ?? latest.map({ $0.amount.money(in: $0.currency) })
        else { return nil }
        // On an org account the figure is the runtime's list price, and says so (#999).
        guard let ceiling = agent.ceiling(under: limits) else { return agent.priced(spent) }
        return agent.priced("\(spent) of \(ceiling.amount.formatted(.currency(code: ceiling.currency)))")
    }

    private func helpText(_ usage: Usage) -> String {
        let tokens = "\(usage.used.formatted()) of \(usage.size.formatted()) tokens"
        return usage.isCloseToFull ? "Context nearly full — \(tokens)" : tokens
    }
}
