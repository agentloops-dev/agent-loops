import AgentsKitCore
import SwiftUI

/// The sessions on this machine in the project in view.
struct RemoteMachineSessionsSection: View {
    @Environment(RemoteModel.self) private var model
    let host: MachineRef
    let folders: Set<FolderKey>
    private static let shown = 5
    @State private var expanded: Set<MachineSessions.Group> = []

    var body: some View {
        let sessions = MachineSessions(model.work.agents.filter {
            $0.host == host && folders.contains(FolderKey(host: host, folder: $0.folderPath))
        })
        Section {
            if sessions.total == 0 {
                Text("No project sessions on \(model.machineName(host)).").foregroundStyle(Paper.secondary)
            }
            ForEach(MachineSessions.Group.allCases, id: \.self) { group in
                let agents = sessions.agents(group)
                if !agents.isEmpty {
                    Text(group.rawValue).appText(.fine).foregroundStyle(Paper.secondary)
                    let more = expanded.contains(group) ? 0 : max(0, agents.count - Self.shown)
                    ForEach(agents.prefix(agents.count - more)) { agent in
                        Button { model.open(agent.id) } label: { line(agent) }
                            .paperRowButton()
                    }
                    if more > 0 {
                        Button("Show \(more) more") { expanded.insert(group) }
                    }
                }
            }
        } header: {
            HStack {
                Text("Sessions")
                Spacer()
                Text(sessions.header).monospacedDigit()
            }
        }
    }

    private func line(_ agent: Agent) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Circle().fill(Self.tint(agent)).frame(width: 7, height: 7).accessibilityHidden(true)
            Text(agent.title ?? "Untitled").lineLimit(1)
            Text(RuntimeCatalog.runtime(id: agent.runtimeID)?.name ?? agent.runtimeID)
                .appText(.fine).foregroundStyle(Paper.secondary).lineLimit(1)
            Spacer(minLength: 8)
            Text(ActivityWords.lastActivity(of: agent).formatted(.relative(presentation: .named)))
                .appText(.fine).foregroundStyle(Paper.secondary).monospacedDigit()
        }
        .contentShape(Rectangle())
    }

    private static func tint(_ agent: Agent) -> AnyShapeStyle {
        switch MachineSessions.Group(agent.group()) {
        case .working: AnyShapeStyle(Paper.accent)
        case .waiting: StateTint.attention.style(or: .secondary)
        default: AnyShapeStyle(Color.secondary)
        }
    }
}
