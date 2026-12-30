import AgentsKitCore
import SwiftUI

/// Settings ▸ Agents ▸ Spending: what today has cost (#838). Spending limits and budgets were
/// removed (#10654): the app shows what was spent and stops nothing for it.
///
/// Read only: nothing on this page starts, stops or changes an agent.
struct CostSettingsView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Form {
            Section {
                if let state = model.costState { today(state) }
                // The ledger set aside as unreadable (#171).
                if let note = model.costState?.note {
                    Label(note, icon: "exclamationmark.triangle")
                        .foregroundStyle(.secondary)
                }
            } header: {
                Text("Today")
            }
            .paperListRow()

            Section {
                Label("Only Claude reports a price. Codex, OpenCode and Copilot report "
                      + "tokens. Cursor, Antigravity and Grok report neither, so while an agent "
                      + "on one is running the day's totals are a floor rather than a fact.",
                      icon: "questionmark.circle")
                    .foregroundStyle(.secondary)
            }
            .paperListRow()
        }
        .paperForm()
        .task { await model.refreshCostState() }
    }

    // MARK: What today has cost

    @ViewBuilder
    private func today(_ state: DaemonAPI.CostState) -> some View {
        LabeledContent("Today") {
            VStack(alignment: .trailing, spacing: 2) {
                // Nothing spent shows nothing, not a zero: they are different facts.
                Text(Cost.total(of: state.today) ?? "Nothing yet")
                    .monospacedDigit()
                if state.tokensToday > 0 {
                    Text("\(state.tokensToday.formatted()) tokens")
                        .appText(.fine)
                        .monospacedDigit()
                        .foregroundStyle(.secondary)
                }
            }
        }
    }
}
