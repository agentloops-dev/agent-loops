import AgentsKitCore
import SwiftUI

/// A rule of the policy stopped this agent (#2957, FR-025, frame E), on the record as a Line
/// (#5036): **Stopped by a policy**, the rule, and one link to where it can be changed (your
/// layer, a folder's, or Organisation Policy). It opens to the layer that decides, its value,
/// and why.
struct PolicyStopCard: View {
    let refusal: DaemonAPI.PolicyRefusal
    let entryID: UUID
    @Environment(\.chatActions) private var actions

    private var action: PolicyLayersWords.StopAction { PolicyLayersWords.stopAction(refusal) }

    var body: some View {
        RecordLine(head: PolicyLayersWords.stopTitle,
                   detail: refusal.rule.map(PolicyLayersWords.ruleTitle),
                   action: actions.openPolicy.map { open in
                       StripButton(title: PolicyLayersWords.stopActionTitle(action)) { open(action) }
                   },
                   openHelp: ("Show why", "Hide why")) {
            VStack(alignment: .leading, spacing: 4) {
                if let line = PolicyLayersWords.stopLine(refusal) {
                    Label(line, icon: "lock.fill")
                        .appText(.fine).foregroundStyle(.secondary)
                }
                Text(refusal.words)
                    .appText(.reading)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}
