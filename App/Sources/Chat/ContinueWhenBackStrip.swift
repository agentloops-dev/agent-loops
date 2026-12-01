import AgentsKitCore
import SwiftUI

/// The allowance's strip (#5034, fourth of the session's strips; #1859): once the chat is
/// waiting to continue, when it continues and a Cancel. While it is only stopped, the two
/// buttons sit under the line in the conversation (#5919), and this strip is not shown.
struct ContinueWhenBackStrip: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    @MainActor
    static func isShown(_ agent: Agent, model: AppModel) -> Bool {
        ContinueWhenBackWords.replacement(agent) != nil || agent.state != .archived && agent.continueWhenBack != nil
            && model.host(agent.host, has: Capability.chatContinueWhenBack1)
    }

    var body: some View {
        // Grey: the chat carries on by itself.
        if let replacement = ContinueWhenBackWords.replacement(agent, known: { model.work.agent($0) != nil }) {
            PaneBanner(tone: agent.allowanceHandoff?.status == .review ? .attention : .neutral,
                       symbol: ContinueWhenBackWords.symbol, line: replacement.line,
                       second: replacement.link.map { id in
                           StripButton(title: replacement.title) {
                               Task {
                                   if model.work.agent(id) == nil { await model.loadWholeAgent(id, on: agent.host) }
                                   model.openAgent(id)
                               }
                           }
                       })
        } else if let line = ContinueWhenBackWords.line(agent) {
            PaneBanner(tone: .neutral, symbol: ContinueWhenBackWords.symbol, line: line,
                  second: StripButton(title: ContinueWhenBackWords.cancel,
                                      help: "This chat no longer carries on by itself") {
                      Task { await model.cancelContinue(agent.id) }
                  })
        }
    }
}
