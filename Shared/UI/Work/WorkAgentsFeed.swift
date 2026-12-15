import AgentsKitCore
import SwiftUI

/// Hands a Work page's state this app's sessions each time they change (#9469), and draws nothing. The page's own
/// `body` does not read them, so a session's change draws again only what the state says changed.
struct WorkAgentsFeed: View {
    let model: any WorkModel
    let set: ([Agent]) -> Void

    var body: some View {
        Color.clear
            .accessibilityHidden(true)
            .onChange(of: model.workAgents, initial: true) { _, agents in set(agents) }
    }
}
