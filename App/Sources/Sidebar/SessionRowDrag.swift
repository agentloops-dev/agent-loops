import AgentsKitCore
import SwiftUI

extension View {
    /// A session row that drags onto the top of the rail's list to pin it (#8583). Agents set
    /// a session's parent; a person does not (#10092).
    func sessionRowDrag(_ agent: Agent) -> some View {
        modifier(SessionRowDragModifier(agent: agent))
    }

    /// A tooltip only when there is something to say.
    @ViewBuilder
    func help(ifAny text: String?) -> some View {
        if let text { help(text) } else { self }
    }
}

private struct SessionRowDragModifier: ViewModifier {
    @Environment(AppModel.self) private var model
    let agent: Agent

    func body(content: Content) -> some View {
        content
            // The dragged rows fade in place while the drag lasts.
            .opacity(model.sessionDrag?.subtree.contains(agent.id) == true ? 0.38 : 1)
            .onDrag {
                guard agent.state != .archived else { return NSItemProvider() }
                model.beginSessionDrag(agent)
                return NSItemProvider(object: agent.id.uuidString as NSString)
            } preview: {
                // Drawn as the drag starts, before `sessionDrag` is set: counted in the ghost's
                // own body, so the row's body reads no other session (#8946).
                SessionDragGhost(title: SessionParents.title(agent)) { [model, id = agent.id, host = agent.host] in
                    model.parentIndex(on: host).descendants(of: id).count { $0.state != .archived }
                }
            }
    }
}

/// The dragged row under the pointer: its title, and "+2" for the sessions that go with it.
private struct SessionDragGhost: View {
    let title: String
    /// The live sessions it takes with it: counted only when the ghost is drawn.
    let counted: () -> Int

    var body: some View {
        let carried = counted()
        HStack(spacing: 6) {
            Text(title).lineLimit(1)
            if carried > 0 {
                Text("+\(carried)")
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 6)
                    .overlay(Capsule().strokeBorder(Paper.rule))
            }
        }
        .appText(.supporting)
        .padding(.horizontal, 10)
        .padding(.vertical, 5)
        .paperRaised(in: .rect(cornerRadius: Paper.Radius.card))
    }
}

/// The label of the drop under the pointer, at the foot of the sidebar while a row is
/// dragged: what the drop does (#8583).
struct SessionDropTipView: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        if let tip = model.dropTip {
            Text(tip)
                .fixedSize(horizontal: false, vertical: true)
                .appText(.fine)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .paperRaised(in: .rect(cornerRadius: Paper.Radius.card))
                .padding(8)
                .allowsHitTesting(false)
                .transition(.opacity)
        }
    }
}
