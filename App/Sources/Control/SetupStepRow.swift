import AgentsKitCore
import SwiftUI

/// One step of a guided set-up's Set up list (#7801, #7802): its state, name, line and time.
struct SetupStepRow: View {
    let step: DaemonAPI.MachineSetupStep
    let now: Date

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            let warned = MachineSetupWords.isWarned(step)
            Image(icon: warned ? MachineSetupSection<EmptyView>.warningSymbol : MachineSetupSection<EmptyView>.symbol(step.state))
                .foregroundStyle((warned ? StateTint.warning : MachineSetupSection<EmptyView>.tint(step.state)).style(or: .secondary))
                .frame(width: 18)
                .accessibilityLabel(MachineSetupSection<EmptyView>.stateWords(step.state))
            VStack(alignment: .leading, spacing: 2) {
                Text(MachineSetupWords.name(step))
                Text(MachineSetupWords.line(step, now: now))
                    .appText(.fine)
                    .foregroundStyle(step.state == .failed ? StateTint.failure.style(or: .primary) : AnyShapeStyle(.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            if let time = MachineSetupWords.time(step, now: now) {
                Text(time).monospacedDigit().foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }
}
