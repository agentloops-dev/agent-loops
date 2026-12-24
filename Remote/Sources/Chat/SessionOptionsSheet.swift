import AgentsKitCore
import SwiftUI

/// A session's model, permission mode and sandbox, in a sheet from the ··· menu (#10369). They were pills under
/// the prompt; the redesign (#10358, problem 13) leaves the prompt with Attach, Voice, Dictate and Send only.
struct SessionOptionsSheet: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let agent: Agent

    @ViewBuilder var content: some View {
        let shown: [ConfigOption] = if case .controls(let options) = model.controlsState(for: agent) { options } else { [] }
        let ownModel = shown.filter { !$0.isAboutPermission }
        let ownLevel = shown.filter(\.isAboutPermission)
        PromptPillRow {
            levelChoice(.model, own: ownModel)
            levelChoice(.permission, own: ownLevel)
            if ClientPermissionSettings.supports(agent.runtimeID) {
                ClientPermissionCapsule(runtimeID: agent.runtimeID, own: agent.clientPermission,
                                        settings: model.clientPermissions.mode(for: agent.runtimeID)) { mode in
                    Task { await model.setAgentClientPermission(agent.id, mode) }
                }
            }
            SandboxCapsule(runtimeID: agent.runtimeID,
                           override: agent.sandboxOverride,
                           runtimeDefault: model.sandboxSettings.choice(for: agent.runtimeID),
                           codexMode: agent.startOptions.values["mode"]?.stringValue,
                           effective: agent.effectiveSandbox,
                           isWorking: agent.state == .running,
                           setBy: model.sandboxSettings.setBy) { choice in
                Task { await model.setAgentSandbox(agent.id, choice) }
            }
        }
    }

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                content
                OptionsNote(state: model.controlsState(for: agent))
                Spacer(minLength: 0)
            }
            .padding(Paper.Space.page)
            .remotePageTitle("Model and options")
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) { Button("Done") { dismiss() } }
            }
        }
        .presentationDetents([.medium])
        .paperSheet()
    }

    /// A Model or Permission mode pill (#2658), as the Mac's.
    private func levelPill(_ field: AutoField, own: [ConfigOption]) -> some View {
        LevelPill(field: field,
                  chosen: field == .model ? agent.levels?.model?.rawValue : agent.levels?.permission?.rawValue,
                  runtimeName: PromptWords.runtimeName(agent.runtimeID),
                  owner: agent.id.uuidString,
                  cell: { model.autoMappings.cell(agent.runtimeID, field, $0) },
                  own: own, binding: binding(for:)) { level in
            Task { await model.setAgentLevel(agent.id, field, level) }
        }
        .equatable()
    }

    @ViewBuilder
    private func levelChoice(_ field: AutoField, own: [ConfigOption]) -> some View {
        let hasMapping = LevelWords.levels(field).contains { model.autoMappings.cell(agent.runtimeID, field, $0)?.native != nil }
        if !own.isEmpty || hasMapping {
            levelPill(field, own: own).disabled(model.isStale(agent))
        } else {
            StartChip(title: LevelWords.field(field), chevron: false)
                .accessibilityLabel("\(LevelWords.field(field)), unavailable")
        }
    }

    private func binding(for option: ConfigOption) -> Binding<JSONValue?> {
        Binding(
            get: { model.chosenOption(option.id, for: agent, advertised: option) },
            set: { value in
                guard let value else { return }
                model.setOption(agentID: agent.id, optionID: option.id, value: value)
            })
    }
}
