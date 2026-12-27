import AgentsKitCore
import SwiftUI

/// Settings ▸ Agents ▸ Spending: what today has cost (#838). Spending limits and budgets were
/// removed (#10654): the app shows what was spent and stops nothing for it.
///
/// Read only but for the Multiplier's baseline (#3991): nothing on this page starts, stops
/// or changes an agent.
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

            MultiplierBaselineSection()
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

/// Settings ▸ Cost ▸ Multiplier (#3991): what the Multiplier counts against, kept by this
/// Mac's host in the person's preferences, which counts with it and tells the page at once.
private struct MultiplierBaselineSection: View {
    @Environment(AppModel.self) private var model
    @State private var prsPerWeek = DisplayPreference.multiplierPRsPerWeekDefault
    @State private var line = ""

    /// The baseline as the host last said it, or the 2025 figure.
    private var baseline: DaemonAPI.MultiplierBaseline {
        model.work.multiplier?.baseline
            ?? .init(prsPerWeek: DisplayPreference.multiplierPRsPerWeekDefault, hoursPerWeek: 40, source: "DX 2025")
    }

    var body: some View {
        Section {
            TextField("PRs a week", value: $prsPerWeek, format: .number.precision(.fractionLength(0...1)))
                .monospacedDigit()
                .onSubmit(save)
            TextField("Line under the numbers", text: $line,
                      prompt: Text(DaemonAPI.MultiplierBaseline(prsPerWeek: prsPerWeek, hoursPerWeek: 40,
                                                                 source: baseline.source).defaultLine))
                .onSubmit(save)
            Button("Reset to the 2025 figure") {
                prsPerWeek = DisplayPreference.multiplierPRsPerWeekDefault
                line = ""
                save()
            }
            .disabled(baseline.prsPerWeek == DisplayPreference.multiplierPRsPerWeekDefault && baseline.line == nil
                      && prsPerWeek == DisplayPreference.multiplierPRsPerWeekDefault && line.isEmpty)
        } header: {
            Text("Multiplier")
        } footer: {
            Text("The Multiplier is the PRs your agents merged in the last 7 days over these PRs a week, "
                 + "from 0.1 to 100. An empty line shows the default.")
        }
        .paperListRow()
        .onAppear(perform: load)
        .onChange(of: baseline) { load() }
        .onDisappear(perform: save)
    }

    private func load() {
        prsPerWeek = baseline.prsPerWeek
        line = baseline.line ?? ""
    }

    /// Send what changed; the default figure and an empty line take their keys away.
    private func save() {
        let range = DisplayPreference.multiplierPRsPerWeekRange
        let prs = min(max((prsPerWeek * 10).rounded() / 10, range.lowerBound), range.upperBound)
        prsPerWeek = prs
        let text = line.trimmingCharacters(in: .whitespacesAndNewlines)
        guard prs != baseline.prsPerWeek || (text.isEmpty ? nil : text) != baseline.line else { return }
        model.displayMirror.set([
            DisplayPreference.multiplierPRsPerWeek: prs == DisplayPreference.multiplierPRsPerWeekDefault ? .null : .double(prs),
            DisplayPreference.multiplierLine: text.isEmpty ? .null : .string(text),
        ])
    }
}
