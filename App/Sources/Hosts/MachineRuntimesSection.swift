import AgentsKitCore
import SwiftUI

/// The runtimes installed on a machine (#3629), as a section of its page: one line each, its
/// version and, where the machine says, signed in. Only the installed ones (#3743): Status ▸ Runtimes
/// lists every runtime. **Update** when the app carries a newer copy, on This Mac, whose daemon
/// installs from the app (048), and on a server (#4174, as the Remote's #4035). **Install** on the
/// ones This Mac can install, closed under Not installed: this page is where This Mac installs one
/// after start-up. A server installs its runtimes when it is set up, and refuses a new install
/// from a client. **Sign In…** on This Mac opens the runtime's sign-in sheet; on a server's Claude
/// or Codex, the machine's own sign-in, a link to open here, in a window of its own (#5203; #4698, as the web's #3349 and the
/// Remote's #4035). The machine's grey line for a sign-in opens its page here, and Sign In….
/// Accounts and allowances are the person's, not the machine's: they stay in Status.
/// The web page draws the same in Web/src/views/MachinePage.tsx.
struct MachineRuntimesSection: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    let host: MachineRef

    /// The runtime whose sign-in sheet is open.
    @State private var signingIn: String?

    private var runtimes: [RuntimeStatus] { model.runtimes(on: host).filter(\.isInstalled) }
    /// What This Mac can install, closed until the person opens it.
    private var installable: [RuntimeStatus] {
        host == .mac ? model.runtimes(on: host).filter { !$0.isInstalled && $0.offersInstall } : []
    }

    var body: some View {
        Section {
            if runtimes.isEmpty {
                Text("None installed here yet.").foregroundStyle(.secondary)
            }
            ForEach(runtimes) { status in row(status) }
            if !installable.isEmpty {
                DisclosureGroup("Not installed (\(installable.count))") {
                    ForEach(installable) { status in row(status) }
                }
            }
            Button("Every runtime, your accounts and allowances, in Settings") { model.showRuntimes(); openSettings() }
                .paperLink()
                .appText(.supporting)
        } header: {
            // The runtimes are the machine's, so the same in every window (#8584): read once, here.
            HStack(spacing: Paper.Space.s) {
                Text("Runtimes")
                Text(MachinePageWords.sameInEveryWindow).appText(.fine).foregroundStyle(Paper.tertiary)
            }
            .help("What agents can start on here")
            .accessibilityElement(children: .combine)
        }
        .sheet(isPresented: Binding(get: { signingIn != nil }, set: { if !$0 { signingIn = nil } })) {
            if let signingIn {
                RuntimeAccountView(runtimeID: signingIn)
                    .paperSheet()
            }
        }
    }

    /// A server's sign-in opens in a window of its own, not a sheet (#5203): it waits on the
    /// browser, and the person works on in this window meanwhile.
    private func signInOnServer(_ runtime: Runtime) {
        openWindow(id: ServerSignInScene.id, value: ServerSignInKey(host: host, runtime: runtime))
    }

    private func row(_ status: RuntimeStatus) -> some View {
        LabeledContent {
            HStack(spacing: 6) { actions(status) }
        } label: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(status.runtime.name)
                Text(status.machineLine).appText(.supporting).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }

    @ViewBuilder
    private func actions(_ status: RuntimeStatus) -> some View {
        if host == .mac {
            if case .needsSignIn = status.availability {
                Button("Sign In…") { signingIn = status.id }
                    .controlSize(.small)
            }
            if status.offersInstall || status.outdated {
                Button(status.outdated ? "Update" : "Install") {
                    Task { await model.installRuntime(status.id) }
                }
                .controlSize(.small)
            }
        } else {
            if model.offersServerSignIn(status, on: host) {
                Button("Sign In…") { signInOnServer(status.runtime) }
                    .controlSize(.small)
            }
            if status.outdated, status.runtime.install != nil, !status.availability.isInstalling {
                Button("Update") { Task { await model.installRuntime(status.id, on: host) } }
                    .controlSize(.small)
            }
        }
    }
}
