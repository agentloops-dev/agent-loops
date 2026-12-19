import AgentsKitCore
import SwiftUI

/// A machine that asks to join the control plane with no code (#994, spec 736 FR-017),
/// waiting for this person's approval: its name, who it is to belong to, the code it
/// shows, and Approve / Deny. At the top of the sidebar on the Mac and the Remote, so it
/// is seen without opening Settings; the web page's is `Web/src/views/JoinRequest.tsx`.
struct JoinRequestCard: View {
    let request: DaemonAPI.JoinRequest
    /// This person's user id, so a machine for them says "as you".
    let you: String?
    /// Answered from here and not decided yet.
    let isAnswering: Bool
    let answer: (_ approve: Bool) -> Void

    var body: some View {
        // An Ask (#5031, #8611): the machine and whom it joins as, its platform under it,
        // Deny on the left, Approve last.
        AskCard(icon: "desktopcomputer", title: PeopleWords.joinTitle(request, you: you),
                asker: PeopleWords.platform(request.platform), size: .sidebar) {
            // The code once, in the code face, as the machine prints it.
            Text("Check that the machine shows \(Text(request.code).monospaced().fontWeight(.semibold)).")
                .appText(.supporting)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                // One element, so the label does not stack on the selectable Text's (#1724).
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(PeopleWords.joinCode(request))
        } decline: {
            AskDecline("Deny") { answer(false) }
                .disabled(isAnswering)
        } buttons: {
            if isAnswering { ProgressView().controlSize(.small) }
            Button("Approve") { answer(true) }
                .buttonStyle(.paperProminent)
                .disabled(isAnswering)
        }
        .reviewingFromRow("Check Code and Approve…")
        .accessibilityLabel(PeopleWords.joinTitle(request, you: you))
    }
}
