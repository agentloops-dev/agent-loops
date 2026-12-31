import AgentsKitCore
import AppKit
import SwiftUI

/// The guided GitHub Codespaces set-up's sheet (#7789; the #7786 data model, the #7788
/// wireframes W2–W5): Connect, then Choose a machine (the repository, the machine type and the
/// name), then Set up, in one sheet. Add a Provider ▸ GitHub Codespaces opens it at Connect;
/// Reconnect… on the card opens it at Connect for that provider; New Machine… on a guided
/// Codespaces provider opens it at Choose a machine.
struct CodespacesSetupSheet: View {
    enum Start {
        case connect(reconnecting: DaemonAPI.ProviderSummary?)
        case choose(ProviderID)
    }

    let control: ControlSettingsModel
    @State var step: Start
    var back: (() -> Void)?
    /// Use a Token or the GitHub CLI…: the manual form (W2d, W2e), for an organization that
    /// does not allow GitHub Apps.
    var manual: (() -> Void)?
    var close: () -> Void

    var body: some View {
        switch step {
        case .connect(let reconnecting):
            CodespacesConnect(control: control, reconnecting: reconnecting, back: back, manual: manual, cancel: close) { added in
                if let added { step = .choose(added) } else { close() }
            }
        case .choose(let id):
            CodespacesNewMachine(control: control, provider: id, close: close) { step = .connect(reconnecting: $0) }
        }
    }
}

/// Step 1, Connect (W2): the machine that keeps the connection, then GitHub's device flow. The
/// carrier asks GitHub for a code and keeps the device code; the sheet shows the code with
/// Copy Code and Open GitHub, and asks providers/oauthFinish again while it answers pending.
/// A connection with no installation of the App (not_installed, #9738) stops at the install
/// hand-off (W2c), whose Check Again reads the repositories.
struct CodespacesConnect: View {
    typealias Words = CodespacesSetupWords
    let control: ControlSettingsModel
    /// The provider to connect again, on the machine that has it.
    var reconnecting: DaemonAPI.ProviderSummary?
    var back: (() -> Void)?
    var manual: (() -> Void)?
    var cancel: () -> Void
    /// Connected and installed: the provider added or connected again.
    var done: (ProviderID?) -> Void

    @State private var carrier: MachineRef?
    @State private var working = false
    /// The code GitHub gave, while the sheet waits for the person to type it.
    @State private var waiting: DaemonAPI.ProviderOAuthStarted?
    @State private var signIn: Task<Void, Never>?
    @State private var failure: String?
    /// Connected with no installation of the App (W2c): the provider, and its login.
    @State private var installing: DaemonAPI.ProviderSummary?
    @State private var checking = false

    var body: some View {
        PaperSheet(title: reconnecting == nil ? "Add GitHub Codespaces" : "Reconnect \(reconnecting?.name ?? "GitHub")",
                   note: .failure(ifAny: failure), busy: working || checking) {
            header
            Form {
                if let installing {
                    Section { handOff(installing) }
                } else {
                    Section {
                        Text(Words.connectLine).fixedSize(horizontal: false, vertical: true)
                        Text(Words.asksFor).appText(.supporting).foregroundStyle(.secondary)
                    }
                    Section {
                        if asksKeeper {
                            CarrierKeeper(control: control, carrier: $carrier, title: Words.keeps, help: Words.keepsHelp,
                                          disabled: working) {
                                VStack(alignment: .leading, spacing: 3) {
                                    SheetNote(tone: .attention, text: Words.noMachine, reservesSpace: false)
                                    Text(Words.noMachineHelp).appText(.fine).foregroundStyle(.secondary)
                                }
                            }
                        } else {
                            LabeledContent(Words.keeps) { Text(reconnecting?.machineName ?? "Its machine") }
                        }
                    }
                    if let waiting { Section { codeSection(waiting) } }
                    if reconnecting == nil, manual != nil, waiting == nil { Section { manualSection } }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 300, idealHeight: 440)
        } actions: {
            Button("Cancel") { stop(); cancel() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            if let installing {
                Button(Words.checkAgain) { checkAgain(installing.id) }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(checking)
                    .paperBusy(checking, verb: "Checking…")
            } else {
                Button(Words.connect) { connect() }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(working || noCarrier)
                    .paperBusy(working, verb: Words.waiting)
            }
        } link: {
            if let back { Button("Back") { stop(); back() }.buttonStyle(.paper).disabled(working) }
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { carrier = ProviderCarrier.start(reconnecting, choices: control.carriers) }
        .onDisappear { stop() }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.codespaces.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(AddProviderSheet.Kind.codespaces.title).fontWeight(.semibold)
                Text(Words.intro).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Step 1 of 3 · \(Words.steps[0])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Link("How it works", destination: AddProviderSheet.Kind.codespaces.docs).appText(.supporting)
        }
    }

    /// W2b: the code, the button that copies it and opens GitHub's page, and the wait.
    private func codeSection(_ started: DaemonAPI.ProviderOAuthStarted) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(Words.typeCode)
            if let code = Words.code(started) {
                Text(verbatim: code).appText(.title).monospaced().fontWeight(.semibold)
                    .textSelection(.enabled)
            }
            Button(Words.copyAndOpen) { copyAndOpen(started) }.buttonStyle(.paperProminent)
            HStack(alignment: .top, spacing: 8) {
                ProgressView().controlSize(.small)
                VStack(alignment: .leading, spacing: 2) {
                    Text(Words.waiting)
                    TimelineView(.periodic(from: .now, by: 30)) { context in
                        Text(Words.waitingHelp(expiresAt: started.expiresAt, now: context.date))
                            .appText(.supporting).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private var manualSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(Words.otherWayLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            Button(Words.otherWay) { stop(); manual?() }.buttonStyle(.paper).disabled(working)
        }
    }

    /// W2c: authorized, not installed. Install on GitHub, the link to send an owner, Check Again.
    @ViewBuilder
    private func handOff(_ provider: DaemonAPI.ProviderSummary) -> some View {
        Text(Words.signedIn(provider.credential)).appText(.supporting).foregroundStyle(.secondary)
        SheetNote(tone: .attention, text: Words.notInstalledTitle, reservesSpace: false)
        Text(Words.notInstalledLine).fixedSize(horizontal: false, vertical: true)
        Text(Words.notInstalledOrg).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        HStack {
            Link(Words.installOnGitHub, destination: Words.installPage)
            Spacer()
            Button(Words.copyLink) { copy(Words.installPage.absoluteString) }.buttonStyle(.paper)
        }
    }

    // MARK: Calls

    private var noCarrier: Bool { keeperMachine == nil }

    /// On Reconnect, only when its carrier is offline (#10585): then it moves to the one chosen.
    private var asksKeeper: Bool { ProviderCarrier.asksKeeper(reconnecting, choices: control.carriers) }

    /// The machine it connects on: its carrier while that is online, else the one chosen.
    private var keeperMachine: MachineRef? { ProviderCarrier.keeper(reconnecting, chosen: carrier, choices: control.carriers) }

    private func stop() {
        signIn?.cancel()
        signIn = nil
        waiting = nil
        working = false
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    private func copyAndOpen(_ started: DaemonAPI.ProviderOAuthStarted) {
        if let code = Words.code(started) { copy(code) }
        if let page = URL(string: started.url) { NSWorkspace.shared.open(page) }
    }

    /// Connect GitHub…: a new code each time; the one before is dropped (the data model's
    /// "Connect is idempotent").
    private func connect() {
        stop()
        failure = nil
        working = true
        let request = DaemonAPI.ProviderOAuthStart(preset: Words.preset, machine: keeperMachine,
                                                   id: reconnecting?.id, flow: Words.flow)
        signIn = Task {
            switch await control.oauthStart(request) {
            case .failure(let refusal):
                working = false
                failure = Words.refusal(reason: refusal.reason, words: refusal.words) ?? refusal.words
            case .success(let started):
                waiting = started
                await finish(started)
            }
        }
    }

    /// providers/oauthFinish with the state alone, again while it answers pending, until the
    /// code ends or the person closes the sheet.
    private func finish(_ started: DaemonAPI.ProviderOAuthStarted) async {
        let answer = DaemonAPI.ProviderOAuthFinish(state: started.state, name: reconnecting == nil ? Words.providerName : nil)
        while !Task.isCancelled {
            switch await control.oauthFinish(answer) {
            case .success(let summary):
                guard !Task.isCancelled else { return }
                working = false
                waiting = nil
                if summary.credential?.state == "not_installed" {
                    installing = summary
                } else {
                    done(summary.id)
                }
                return
            case .failure(let refusal):
                guard !Task.isCancelled else { return }
                if refusal.reason == "pending", !Words.ended(started) {
                    try? await Task.sleep(for: .seconds(Words.pause(started)))
                    continue
                }
                working = false
                waiting = nil
                let reason = refusal.reason == "pending" ? "expired" : refusal.reason
                failure = Words.refusal(reason: reason, words: refusal.words) ?? refusal.words
                return
            }
        }
    }

    /// Check Again (W2c): a good read of the repositories means the App is installed now.
    private func checkAgain(_ provider: ProviderID) {
        checking = true
        failure = nil
        Task {
            defer { checking = false }
            switch await control.codespacesOptions(provider) {
            case .success:
                await control.refresh()
                done(provider)
            case .failure(let refusal):
                failure = Words.isNotInstalled(refusal.words) ? Words.stillNotInstalled : refusal.words
            }
        }
    }
}
