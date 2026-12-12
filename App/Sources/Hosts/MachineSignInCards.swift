import AgentsKitCore
import SwiftUI

/// The cards under step 7 of a machine's set-up (#5361, board 2 note 4): for each runtime that no
/// key signed in, its own sign-in. A code and the link to its page; Claude's page also gives a
/// code to paste back. The step itself says **Waiting for you**.
struct MachineSignInCards: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef

    var body: some View {
        let step = model.hosts.controlRows[host]?.setup?.steps.first { $0.id == "signIn" }
        if step?.state == .running || step?.state == .needsYou {
            let driver = model.machineSignIn
            let cards = driver.cards[host] ?? []
            ForEach(cards) { card in
                MachineSignInCard(host: host, card: card)
            }
            if let problem = driver.listProblems[host] {
                recovery("Could not load runtimes. \(problem)")
            } else if step?.state == .needsYou && cards.isEmpty {
                recovery("The machine has no runtime ready to sign in.")
            }
        }
    }

    private func recovery(_ problem: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(problem).appText(.fine).foregroundStyle(.secondary)
            Button("Refresh Runtimes") {
                Task { await model.machineSignIn.refresh(host, model: model) }
            }
            .buttonStyle(.paper)
            .disabled(model.machineSignIn.refreshing.contains(host))
        }
    }
}

private struct MachineSignInCard: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let card: MachineSignInDriver.Card

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Sign in to \(card.runtimeName)").fontWeight(.medium)
            if let note = card.note {
                Text(note).appText(.fine).foregroundStyle(.secondary)
            }
            if let step = card.step {
                SignInLinkRow(step: step).id(step.signInID)
                if let userCode = step.separateUserCode {
                    Text(RuntimeSignInWords.typeCode).appText(.fine)
                    HStack {
                        Text(userCode).appText(.code).textSelection(.enabled)
                        Button(RuntimeSignInWords.copyCode) { Clipboard.copy(userCode) }
                            .buttonStyle(.paper)
                    }
                }
                if step.wantsCode {
                    Text(RuntimeSignInWords.pasteCode)
                    PastedCodeField(busy: card.busy) { code in
                        Task {
                            await model.machineSignIn.finish(card.runtimeID, on: host, code: code,
                                                             signInID: step.signInID, model: model)
                        }
                    }
                }
                HStack(spacing: 8) {
                    Button("Done") {
                        Task {
                            await model.machineSignIn.finish(card.runtimeID, on: host, code: nil,
                                                             signInID: step.signInID, model: model)
                        }
                    }
                    .buttonStyle(.paperProminent)
                    .disabled(card.busy || step.wantsCode)
                    if step.canRequestNewCode {
                        Button(RuntimeSignInWords.newCode) {
                            Task { await model.machineSignIn.restart(card.runtimeID, on: host, model: model) }
                        }
                        .buttonStyle(.paper)
                        .disabled(card.busy)
                    }
                    if card.busy { ProgressView().controlSize(.small) }
                }
            } else if card.busy {
                ProgressView().controlSize(.small)
            } else if MachineSignInDriver.clientSignIn.contains(card.runtimeID) {
                Button("Retry") { Task { await model.machineSignIn.restart(card.runtimeID, on: host, model: model) } }
                    .buttonStyle(.paper)
            }
            if let problem = card.problem {
                Text(problem).foregroundStyle(StateTint.failure.style(or: .primary))
            }
        }
        .padding(.vertical, 4)
    }
}
