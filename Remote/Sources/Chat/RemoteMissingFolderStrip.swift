import AgentsKitCore
import SwiftUI

/// The folder's strip (#5034, second of the session's strips; #119): that the folder has gone,
/// which folder, and the ways on, as the Mac's strip has them.
struct RemoteMissingFolderStrip: View {
    @Environment(RemoteModel.self) private var model
    let agent: Agent

    @MainActor
    static func isShown(_ agent: Agent, model: RemoteModel) -> Bool {
        agent.state != .archived && (agent.missingFolder != nil || model.folderGone?.agentID == agent.id)
    }

    var body: some View {
        let refused = model.folderGone.flatMap { $0.agentID == agent.id ? $0 : nil }
        let path = MissingFolderWords.shortPath(agent.cwd, home: "")
        PaneBanner(tone: .attention, symbol: "folder.badge.questionmark", line: MissingFolderWords.label,
              detail: refused == nil ? path : path + " · " + MissingFolderWords.typedIsKept,
              primary: StripButton(title: MissingFolderWords.continueInFolder) {
                  Task {
                      await model.continueInFolder(agent.id, text: refused?.text ?? "", attachments: refused?.attachments ?? [])
                  }
              },
              second: StripButton(title: MissingFolderWords.archive) {
                  Task { await model.archive(agent.id) }
              },
              more: agent.mayRecreateWorktree
                  ? [StripButton(title: MissingFolderWords.recreateWorktree) { Task { await model.recreateWorktree(agent.id) } }]
                  : [])
    }
}
