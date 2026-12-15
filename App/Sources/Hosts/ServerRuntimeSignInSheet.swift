import AgentsKitCore
import SwiftUI

/// Sign In… on a server's Claude, Codex or Grok (#4698, #7716), as the web page's RuntimeSignInDialog (#3349)
/// and the Remote's RuntimeSignInSheet (#4035): the machine has no browser, so the runtime's own
/// sign-in runs there and gives a link to open here. Claude's page then gives a code to paste
/// back; Codex and Grok give a code to type on the page. An API key is the other way in for
/// Claude and Codex. An xAI key is XAI_API_KEY in Secrets.
///
/// In a window of its own, not a sheet (#5203): a sign-in waits on the person's browser for
/// minutes, and a sheet held the whole main window until it was done. The window stays open
/// while the person works in the others.
struct ServerRuntimeSignInSheet: View {
    @Environment(AppModel.self) private var model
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

    private var ready: Bool {
        byKey ? !key.trimmed.isEmpty : step?.wantsCode == false
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(RuntimeSignInWords.title(runtime.name, machine: model.hosts.label(host)))
                .appText(.reading).fontWeight(.semibold)
                .padding([.horizontal, .top], 20)
            Form {
                content
            }
            .paperForm()
            Divider()
            HStack {
                if RuntimeSignInWords.offersKey(runtime.id) {
                    Button(byKey ? RuntimeSignInWords.useAccount : RuntimeSignInWords.useKey) { switchWay() }
                        .disabled(busy || starting)
                        .buttonStyle(.paper)
                }
                Spacer()
                Button("Cancel") { leave() }
                    .keyboardShortcut(.cancelAction)
                    .buttonStyle(.paper)
                if !byKey, step?.canRequestNewCode == true {
                    Button(RuntimeSignInWords.newCode) { Task { await start() } }
                        .buttonStyle(.paper)
                        .disabled(busy)
                }
                Button(busy ? RuntimeSignInWords.signingIn
                       : byKey || step?.wantsCode == true ? RuntimeSignInWords.signIn : RuntimeSignInWords.done) {
                    Task { await finish() }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(!ready || busy)
                .buttonStyle(.paperProminent)
            }
            .padding(16)
        }
        .frame(width: 460)
        .fixedSize(horizontal: false, vertical: true)
        .navigationTitle(RuntimeSignInWords.title(runtime.name, machine: model.hosts.label(host)))
        .task { await start() }
        // Closed by its close button, Cancel or ⌘W: a sign-in left waiting is stopped.
        .onDisappear {
            closed = true
            cancelStep()
        }
    }

    @ViewBuilder
    private var content: some View {
        if byKey {
            Section {
                // The label is the placeholder, as on the Remote, so the field is named for VoiceOver.
                SecureField(RuntimeSignInWords.keyLabel, text: $key, prompt: Text(RuntimeSignInWords.keyLabel))
                    .labelsHidden()
            } footer: {
                Text(RuntimeSignInWords.keyNote(runtime.id)).appText(.fine).foregroundStyle(.secondary)
            }
        } else if let step {
            Section {
                SignInLinkRow(step: step)
                    .id(step.signInID)
            }
            if let userCode = step.separateUserCode {
                Section {
                    LabeledContent(RuntimeSignInWords.codeLabel) {
                        HStack {
                            Text(userCode).monospaced().textSelection(.enabled)
                            Button(copied ? RuntimeSignInWords.copied : RuntimeSignInWords.copyCode) { copy(userCode) }
                                .controlSize(.small)
                        }
                    }
                } header: {
                    Text(RuntimeSignInWords.typeCode)
                } footer: {
                    if let note = RuntimeSignInWords.deviceNote(runtime.id) {
                        Text(note).appText(.fine).foregroundStyle(.secondary)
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
                    ProgressView().controlSize(.small)
                    Text(RuntimeSignInWords.asking(runtime.name)).foregroundStyle(.secondary)
                }
            }
        }
        if let problem {
            Section {
                SheetNote(text: problem, reservesSpace: false)
                if !byKey && step == nil {
                    Button("Retry") { Task { await start() } }
                }
            }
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

/// What a server runtime's sign-in window is opened by (#5203): one window per machine and
/// runtime, so a second Sign In… brings the open one forward.
struct ServerSignInKey: Hashable, Codable {
    var host: MachineRef
    var runtime: Runtime
}

/// The scene id (`AgentsApp`).
enum ServerSignInScene {
    static let id = "server-sign-in"
}

/// The window's view: the sign-in, and its own close (the window's close button is Cancel).
struct ServerSignInWindow: View {
    let key: ServerSignInKey?

    var body: some View {
        Group {
            if let key {
                ServerRuntimeSignInSheet(host: key.host, runtime: key.runtime)
            }
        }
        .paperGround()
    }
}

extension AppModel {
    /// Sign In… on a server's Claude or Codex (#4698), as the Remote's and the web page's: the
    /// machine runs the runtime's own sign-in and gives the link to open here.
    func runtimeSignInStart(_ runtimeID: String, on host: MachineRef) async throws -> DaemonAPI.RuntimeSignInStep {
        try await client(for: host).call(DaemonAPI.Method.runtimesSignInStart, DaemonAPI.RuntimeRequest(runtimeID: runtimeID),
                                         returning: DaemonAPI.RuntimeSignInStep.self)
    }

    /// The end of that sign-in: the code Claude's page gave, nothing for Codex, or cancel.
    func runtimeSignInFinish(_ finish: DaemonAPI.RuntimeSignInFinish, on host: MachineRef) async throws {
        _ = try await client(for: host).call(DaemonAPI.Method.runtimesSignInFinish, finish, returning: RuntimeStatus.self)
        await refreshServerRuntimes(host)
    }

    /// An API key for the runtime, kept on the machine.
    func runtimeSignInKey(_ runtimeID: String, key: String, on host: MachineRef) async throws {
        _ = try await client(for: host).call(DaemonAPI.Method.runtimesSignInKey,
                                             DaemonAPI.RuntimeSignInKey(runtimeID: runtimeID, key: key),
                                             returning: RuntimeStatus.self)
        await refreshServerRuntimes(host)
    }

    /// Whether Sign In… is offered for a runtime on a server: Claude, Codex or Grok, not signed in, on
    /// a machine that signs in from a client (#3349, #7716). This Mac's daemon refuses it.
    func offersServerSignIn(_ status: RuntimeStatus, on host: MachineRef) -> Bool {
        host != .mac && status.signIn != nil && status.needsSignIn && self.host(host, has: Capability.runtimesSignIn1)
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
