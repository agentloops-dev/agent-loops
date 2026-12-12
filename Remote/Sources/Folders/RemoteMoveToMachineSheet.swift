import AgentsKitCore
import SwiftUI

/// Move to Machine… (#4037), from a row's long press or the chat's ···, as the window's sheet
/// (#3790): the machine, from the Machines group (#4034), and the folder there. Its host stops
/// the turn if one runs, sends the branch with its uncommitted changes, and the session goes on
/// there with this conversation.
struct RemoteMoveToMachineSheet: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let agent: Agent

    @State private var machine: MachineRef?
    @State private var folder = ""
    @State private var moving = false
    @State private var problem: String?

    private var targets: [MachineRef] { model.moveTargets(for: agent) ?? [] }
    private var allowed: Set<MachineRef> { Set(targets) }

    /// The sheet's note (#4737): it failed, or it is moving.
    private var note: PaperSheetNote? {
        if let problem { return .failure(problem) }
        return moving ? PaperSheetNote(tone: .neutral, text: MoveToMachineWords.moving) : nil
    }

    var body: some View {
        // A PaperSheet (#9234): Cancel top left, Move top right, the note at the foot.
        PaperSheet(title: MoveToMachineWords.barTitle, note: note, busy: moving, size: .form,
                   primary: PaperSheetPrimary(title: "Move", busyVerb: MoveToMachineWords.moving,
                                              isEnabled: machine != nil, action: { Task { await move() } })) {
            Form {
                if targets.isEmpty {
                    Section {
                        Text(MoveToMachineWords.noTargets).foregroundStyle(Paper.secondary)
                    }
                } else {
                    Section {
                        // The one machine picker (#5622, the Mac's #5621) over the machines it can go to.
                        RemoteMachinePickerRow(label: "Machine", value: machine, keep: { allowed.contains($0.id) },
                                               disabled: moving) { picked in
                            if let picked { machine = picked }
                        }
                    } header: {
                        Text(MoveToMachineWords.title(agent.title)).textCase(nil)
                    }
                    Section {
                        TextField(MoveToMachineWords.folderPlaceholder, text: $folder)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .accessibilityLabel(MoveToMachineWords.folderLabel)
                    } header: {
                        Text(MoveToMachineWords.folderLabel)
                    } footer: {
                        VStack(alignment: .leading, spacing: Paper.Space.s) {
                            Text(MoveToMachineWords.folderHelp)
                            Text(MoveToMachineWords.whatGoes(stops: model.canStop(agent)))
                        }
                    }
                }
            }
            .paperForm()
        }
        .onAppear { machine = machine ?? targets.first }
    }

    private func move() async {
        guard let machine else { return }
        problem = nil
        moving = true
        do {
            try await model.moveToMachine(agent, machine: machine, folder: folder)
            dismiss()
        } catch {
            moving = false
            problem = model.moveProblem(error)
        }
    }
}

/// Move to Machine… (#4037): in a row's long press, and the chat's ···, where the session's
/// host can move it.
struct MoveToMachineButton: View {
    @Environment(RemoteModel.self) private var model
    let agent: Agent
    var present: (@escaping () -> Void) -> Void = { $0() }

    var body: some View {
        if model.moveTargets(for: agent) != nil {
            Button(MoveToMachineWords.menu, icon: MoveToMachineWords.symbol) {
                present { model.movingToMachine = agent }
            }
                .disabled(model.acting(agent.id) != nil)
        }
    }
}
