import AgentsKitCore
import SwiftUI

/// How full an agent's context is, and what it has cost.
///
/// The ring uses the reported context size. The cost uses the session total or
/// the latest reported price. A token figure stands in when the runtime gives no price.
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
                    .foregroundStyle(.secondary)
                    .help(costHelp)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var costHelp: String {
        agent.costIsUnmeasured ? "This runtime reports tokens but no price" : "What this agent has cost so far"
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
    private var cost: String? {
        if agent.costIsUnmeasured { return agent.tokenFigure }
        let latest = agent.usage?.cost ?? agent.lastTurnUsage?.cost
        guard let spent = Cost.total(of: agent.costToDate) ?? latest.map({ $0.amount.money(in: $0.currency) })
        else { return nil }
        // On an org account the figure is the runtime's list price, and says so (#999).
        return agent.priced(spent)
    }

    private func helpText(_ usage: Usage) -> String {
        let tokens = "\(usage.used.formatted()) of \(usage.size.formatted()) tokens"
        return usage.isCloseToFull ? "Context nearly full — \(tokens)" : tokens
    }
}
