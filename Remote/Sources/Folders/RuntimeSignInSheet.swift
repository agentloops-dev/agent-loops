import AgentsKitCore
import SwiftUI

/// Sign In… on a server's Claude, Codex or Grok (#4035, #7716), as the web page's RuntimeSignInDialog
/// (#3349): the machine has no browser, so the runtime's own sign-in runs there and gives a
/// link to open here. Claude's page then gives a code to paste back; Codex and Grok give a code to
/// type on the page. An API key is the other way in for Claude and Codex. An xAI key is XAI_API_KEY in Secrets.
///
/// Not modal (#5203): it is shown at the root (`RuntimeSignInAsk`), stays while the person
/// goes to other pages, and at its medium height leaves the page under it working.
struct RuntimeSignInSheet: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let host: MachineRef
    let runtime: Runtime

    @State private var step: DaemonAPI.RuntimeSignInStep?
    @State private var byKey = false
    @State private var key = ""
    @State private var busy = false
    @State private var starting = false
    @State private var closed = false
    @State private var problem: String?
    @State private var copied = false

    private var machine: String { model.machineName(host) }
    private var ready: Bool {
        byKey ? !key.trimmed.isEmpty : step?.wantsCode == false
    }

    var body: some View {
        NavigationStack {
            Form {
                if byKey {
                    Section {
                        SecureField(RuntimeSignInWords.keyLabel, text: $key)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } footer: {
                        Text(RuntimeSignInWords.keyNote(runtime.id))
                    }
                } else if let step {
                    Section(RuntimeSignInWords.openLink) {
                        SignInLinkRow(url: step.url)
                            .id(step.signInID)
                    }
                    if let userCode = step.userCode {
                        Section {
                            LabeledContent(RuntimeSignInWords.codeLabel) {
                                Text(userCode).monospaced().textSelection(.enabled)
                            }
                            Button(copied ? RuntimeSignInWords.copied : "Copy") { copy(userCode) }
                        } header: {
                            Text(RuntimeSignInWords.typeCode)
                        } footer: {
                            if let note = RuntimeSignInWords.deviceNote(runtime.id) {
                                Text(note)
                            }
                        }
                    } else if step.wantsCode {
                        Section(RuntimeSignInWords.pasteCode) {
                            PastedCodeField(busy: busy) { code in
                                Task { await finish(code: code, signInID: step.signInID) }
                            }
                        }
                    }
                } else if problem == nil {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView()
                            Text(RuntimeSignInWords.asking(runtime.name)).foregroundStyle(Paper.secondary)
                        }
                    }
                }
                if let step, step.userCode != nil || step.wantsCode {
                    Section {
                        Button(RuntimeSignInWords.newCode) { Task { await start() } }
                    }
                }
                if let problem {
                    Section {
                        Text(problem).foregroundStyle(StateTint.failure.style(or: .secondary))
                        if !byKey && step == nil {
                            Button("Try Again") { Task { await start() } }
                        }
                    }
                }
                if RuntimeSignInWords.offersKey(runtime.id) {
                    Section {
                        Button(byKey ? RuntimeSignInWords.useAccount : RuntimeSignInWords.useKey) { switchWay() }
                            .disabled(busy || starting)
                    }
                }
            }
            .navigationTitle(RuntimeSignInWords.title(runtime.name, machine: machine))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { leave() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? RuntimeSignInWords.signingIn
                           : byKey || step?.wantsCode == true ? RuntimeSignInWords.signIn : RuntimeSignInWords.done) {
                        Task { await finish() }
                    }
                    .disabled(!ready || busy)
                }
            }
        }
        .interactiveDismissDisabled(busy)
        .task { await start() }
        // Closed by Cancel or a swipe down: a sign-in left waiting is stopped.
        .onDisappear {
            closed = true
            cancelStep()
        }
    }

    private func start() async {
        guard !starting, !closed, !byKey else { return }
        starting = true
        let previous = step
        step = nil
        busy = false
        copied = false
        problem = nil
        defer { starting = false }
        if let previous { await cancel(previous) }
        guard !closed else { return }
        do {
            let next = try await model.runtimeSignInStart(runtime.id, on: host)
            if closed || Task.isCancelled {
                await cancel(next)
                return
            }
            step = next
        } catch {
            if !closed { problem = Self.words(error) }
        }
    }

    /// A sign-in left waiting is stopped on the machine.
    private func cancelStep() {
        guard let step else { return }
        Task { await cancel(step) }
    }

    private func cancel(_ step: DaemonAPI.RuntimeSignInStep) async {
        try? await model.runtimeSignInFinish(.init(signInID: step.signInID, cancel: true), on: host)
    }

    private func leave() {
        dismiss()
    }

    private func switchWay() {
        cancelStep()
        step = nil
        problem = nil
        byKey.toggle()
        if !byKey { Task { await start() } }
    }

    private func finish(code: String? = nil, signInID: String? = nil) async {
        guard !busy, !starting, !closed else { return }
        if let signInID {
            guard !byKey, step?.signInID == signInID, step?.wantsCode == true else { return }
        } else {
            guard ready else { return }
        }
        busy = true
        problem = nil
        let finishing = step
        defer {
            if !starting, step?.signInID == finishing?.signInID { busy = false }
        }
        do {
            if byKey {
                try await model.runtimeSignInKey(runtime.id, key: key.trimmed, on: host)
            } else if let step {
                try await model.runtimeSignInFinish(.init(signInID: step.signInID, code: code),
                                                    on: host)
            }
            guard !closed, !starting, step?.signInID == finishing?.signInID else { return }
            step = nil
            busy = false
            dismiss()
        } catch {
            guard !closed, !starting, step?.signInID == finishing?.signInID else { return }
            if code != nil {
                busy = false
                problem = RuntimeSignInWords.codeFailed
                cancelStep()
                step = nil
            } else {
                problem = Self.words(error)
            }
        }
    }

    private func copy(_ text: String) {
        Clipboard.copy(text)
        copied = true
    }

    private static func words(_ error: any Error) -> String {
        (error as? JSONRPCError)?.message ?? error.localizedDescription
    }
}

/// What the root's sign-in sheet is for (#5203): a runtime on a machine.
struct RuntimeSignInTarget: Identifiable, Hashable {
    var host: MachineRef
    var runtime: Runtime
    var id: String { "\(host.rawValue)/\(runtime.id)" }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
