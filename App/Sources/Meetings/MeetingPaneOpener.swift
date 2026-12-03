import AgentsKitCore
import SwiftUI

/// Opening a meeting's session shows its notes (#8016): the sidebar opens on the Meeting
/// pane, which has the action items and the notes. Only when the session is opened, or when
/// its meeting first arrives: after that, the person's choice of pane or a closed sidebar holds.
struct OpensMeetingPane: ViewModifier {
    @Environment(AppModel.self) private var model
    @AppStorage(FeatureFlag.meetingMode.key, store: WindowDefaults.store) private var meetingModeOn = false
    let agentID: UUID?
    let frame: SidebarFrame

    /// The session on screen while it has a meeting and the flag is on.
    private var meetingAgent: UUID? {
        guard meetingModeOn, let agentID, model.meetings.meeting(for: agentID) != nil else { return nil }
        return agentID
    }

    func body(content: Content) -> some View {
        content.onChange(of: meetingAgent, initial: true) { _, id in
            guard id != nil else { return }
            frame.pane = .meeting
            if !frame.isOpen { frame.open() }
        }
    }
}

extension View {
    /// Opens `frame` on the Meeting pane when `agentID` is a meeting's session (#8016).
    func opensMeetingPane(for agentID: UUID?, in frame: SidebarFrame) -> some View {
        modifier(OpensMeetingPane(agentID: agentID, frame: frame))
    }
}
