import AgentsKitCore
import SwiftUI

/// One connector on a Connectors page (#753), the connector row of the approved Status pages (#8588, #9290): a health
/// icon, the name and its kind, the health line, and one action. "Needs a secret" is yellow, because it waits for the
/// person. The five levels it reaches (#1428) are its help tag. The words are `MCPHealthWords`, as the web page has
/// them.
struct MCPHealthRow: View {
    let server: DaemonAPI.MCPServerHealth
    /// Whether it is a project's connector, for the action's help tag.
    var inFolder = false
    /// Does the row's one action; nil draws none.
    var act: ((MCPHealthWords.Action) -> Void)?

    var body: some View {
        let mark = MCPHealthWords.mark(server)
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            MCPHealthMark(mark: mark)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(server.name).appText(.reading).fontWeight(.semibold)
                    Text(MCPHealthWords.kind(server)).appText(.fine).foregroundStyle(.tertiary)
                }
                Text(MCPHealthWords.healthLine(server))
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
            .help(MCPHealthWords.levelsSentence(server.levels))
            Spacer(minLength: 8)
            if let act, let action = MCPHealthWords.action(server) {
                Button(action.title) { act(action) }
                    .buttonStyle(.paper)
                    .appText(.fine)
                    .help(action.help(folder: inFolder))
            }
        }
    }
}

/// The connector row's health icon: green when it works, orange when it does not, yellow when it waits for the
/// person, a turning ring while it is checked, and a dashed circle when it is not started.
struct MCPHealthMark: View {
    let mark: MCPHealthWords.Mark

    var body: some View {
        Group {
            if let icon = MCPHealthWords.icon(mark) {
                Image(icon: icon).foregroundStyle(tint.style(or: .secondary))
            } else {
                ProgressView().controlSize(.mini)
            }
        }
        .frame(width: 16)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(MCPHealthWords.markLabel(mark))
    }

    private var tint: StateTint {
        switch mark {
        case .ok: .vouched
        case .warning: .warning
        case .needsYou: .attention
        case .checking, .quiet: .none
        }
    }
}
