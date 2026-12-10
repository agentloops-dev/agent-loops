import AgentsKitCore
import SwiftUI

/// The agent's plan as it is now (#9094, behind `chat-sharpened`): its task list, moved out of
/// the chat's Now card. The title row says "2 of 5 done", then every step with its state's icon
/// and word, a done step dimmed. It follows the agent live. The transcript keeps a one-line
/// record each time the plan changed, which opens to the steps as they were then.
struct TasksPane: View {
    let agent: Agent
    let state: AgentPaneState
    /// Whether the pane is on screen, so the plan it shows counts as seen.
    let isVisible: Bool

    private var plan: Plan? { agent.planInForce }

    var body: some View {
        VStack(spacing: 0) {
            InspectorTitleRow(SidebarPane.tasks.title, count: plan.map(ChatLines.planDone))
            if let plan {
                ScrollView {
                    PlanSteps(plan: plan, whole: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, Paper.Space.m)
                        .padding(.bottom, Paper.Space.m)
                }
            } else {
                ContentUnavailableView(InspectorWords.noPlan, icon: SidebarPane.tasks.symbol,
                                       description: Text(InspectorWords.noPlanDetail))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .onChange(of: plan, initial: true) { markSeen() }
        .onChange(of: isVisible) { markSeen() }
    }

    private func markSeen() {
        if isVisible { state.seenPlan = plan }
    }
}
