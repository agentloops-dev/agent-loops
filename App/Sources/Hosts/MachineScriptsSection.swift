import AgentsKitCore
import SwiftUI

/// Approval and rerun controls for setup.sh, under Your set-up.
struct MachineScriptsSection: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let row: DaemonAPI.ControlMachine

    @State private var scripts: DaemonAPI.SetupScripts?
    @State private var readAt: Date?
    @State private var failure: String?
    @State private var sending: DaemonAPI.SetupScript?

    private var sender: String { model.hosts.label(.mac) }
    private var step: DaemonAPI.MachineSetupStep? { MachineScriptWords.step(row.setup) }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let failure, scripts == nil {
                Text(failure).foregroundStyle(.secondary)
            }
            setupRow
            if let readAt {
                LastUpdateText(read: readAt)
            }
        }
        .task(id: host) { await read() }
        .onChange(of: step?.state) { Task { await read() } }
        .sheet(item: $sending) { script in
            SendSetupSheet(host: host, machine: row.name, sender: sender, script: script) {
                sending = nil
                Task { await read() }
            }
            .paperSheet()
        }
    }

    @ViewBuilder
    private var setupRow: some View {
        let script = scripts?.script("setup")
        let pending = model.setupSends.pending[host]
        let standing = MachineScriptWords.standing(step: step, script: script)
        if let pending, pending.ended == nil {
            rowView(name: "setup.sh", note: pending.note, noteTint: .attention,
                    line: "Sends when \(pending.waitsFor) is back. \(row.name) keeps the one it has.") {
                Button("Cancel Send") { model.setupSends.cancel(host) }
            }
        } else if step == nil || step?.state == .done || step?.state == .failed {
            let problem = MachineScriptWords.machineProblemLine(script, machine: row.name, ran: step?.hash != nil)
            rowView(name: "setup.sh", note: pending?.note ?? (problem == nil ? MachineScriptWords.note(standing, sender: sender) : nil),
                    noteTint: .warning,
                    line: pending?.ended ?? problem ?? MachineScriptWords.line(standing, step: step, machine: row.name, sender: sender)) {
                if let script, script.present, script.text != nil,
                   step == nil || step?.state == .failed && step?.hash != script.hash || standing == .changed {
                    Button("Send Set-up…") { sending = script }
                        .modifier(MainButton(isMain: MachineScriptWords.sendIsMain(standing)))
                        .help("Send \(sender)’s setup.sh to \(row.name), and run it there")
                }
                if step?.hash != nil, MachineScriptWords.canRunAgain(standing) {
                    Button("Re-run") { Task { await model.runSetupAgain(host) } }
                        .help("Run the setup.sh that \(row.name) has again. It must be safe to run again.")
                }
            }
        }
    }

    private func rowView(name: String, note: String?, noteTint: StateTint = .warning, line: String,
                         @ViewBuilder buttons: () -> some View) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 0) {
                    Text(name)
                    if let note { Text(" · \(note)").foregroundStyle(noteTint.style(or: .secondary)) }
                }
                Text(line).appText(.fine).foregroundStyle(.secondary).lineLimit(3)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            buttons()
        }
    }

    private func read() async {
        do {
            scripts = try await model.readSetupScripts()
            readAt = Date()
            failure = nil
        } catch let error as JSONRPCError {
            failure = error.message
        } catch {
            failure = "\(sender)’s scripts cannot be read now: \(error.localizedDescription)"
        }
    }
}

/// The main button of a row, drawn as the one to press.
private struct MainButton: ViewModifier {
    let isMain: Bool
    func body(content: Content) -> some View {
        if isMain { content.buttonStyle(.paperProminent) } else { content }
    }
}

/// Send Set-up… (#7155, gate 2 board *send setup*): the change since the text approved last, and
/// Approve and Send, which signs an approval of this text for this machine only with this Mac's
/// lock key and sends it.
struct SendSetupSheet: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef
    let machine: String
    let sender: String
    let script: DaemonAPI.SetupScript
    let done: () -> Void

    @State private var working = false
    @State private var problem: String?

    var body: some View {
        PaperSheet(title: "Send setup.sh to \(machine)", note: .failure(ifAny: problem), busy: working) {
            LabeledContent("From", value: sender)
            ScriptDiffView(script: script)
            Text("It runs on \(machine) now, as your user, and is approved for \(machine) only. Scripts are not secret: do not put a token in one.")
                .appText(.fine).foregroundStyle(.secondary)
        } actions: {
            Button("Cancel", role: .cancel, action: done).keyboardShortcut(.cancelAction).buttonStyle(.paper)
                .disabled(working)
            Button(problem == nil ? "Approve and Send" : "Try Again") {
                working = true
                Task {
                    problem = await model.sendSetup(host, script: script)
                    working = false
                    if problem == nil { done() }
                }
            }
            .keyboardShortcut(.defaultAction)
            .buttonStyle(.paperProminent)
            .paperBusy(working, verb: "Sending…")
        }
        .frame(width: Paper.SheetWidth.regular)
    }
}
