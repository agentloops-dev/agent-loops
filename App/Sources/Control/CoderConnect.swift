import AgentsKitCore
import AppKit
import AuthenticationServices
import SwiftUI

/// The guided Coder set-up's sheet (#7801, epic #7791 W2–W5):
/// Connect, then Choose a machine, then Set up, in one sheet. Add a Provider ▸ Coder Workspaces
/// opens it at Connect; Reconnect… on the card opens it at Connect for that provider; New
/// Machine… on a guided Coder provider opens it at Choose a machine.
struct CoderSetupSheet: View {
    enum Start {
        case connect(reconnecting: DaemonAPI.ProviderSummary?)
        case choose(ProviderID)
    }

    let control: ControlSettingsModel
    @State var step: Start
    var back: (() -> Void)?
    var close: () -> Void

    var body: some View {
        switch step {
        case .connect(let reconnecting):
            CoderConnect(control: control, reconnecting: reconnecting, back: back, cancel: close) { added in
                if let added { step = .choose(added) } else { close() }
            }
        case .choose(let id):
            CoderNewMachine(control: control, provider: id, close: close) { step = .connect(reconnecting: $0) }
        }
    }
}

/// Step 1, Connect (W2, W2b, W2c–W2f): the deployment, the machine that keeps the connection,
/// then the ways in that its discovery found: Sign In with Coder (OAuth on the carrier, #9829),
/// a scoped token made with the Coder CLI, a session token (the compatibility option, its rights
/// said first), or the Coder CLI on the carrier. The window never keeps a credential: a token
/// goes once to the carrier (providers/stage) and the OAuth code goes to it (oauthFinish).
struct CoderConnect: View {
    typealias Words = CoderSetupWords
    @Environment(\.webAuthenticationSession) private var session
    let control: ControlSettingsModel
    var reconnecting: DaemonAPI.ProviderSummary?
    var back: (() -> Void)?
    var cancel: () -> Void
    /// Connected: the provider added or connected again.
    var done: (ProviderID?) -> Void

    enum Check: Equatable {
        case none
        case checking
        case checked(DaemonAPI.ProviderDiscovered)
        case failed(String)
    }

    enum SignIn: Equatable {
        case ready
        case starting
        case waiting(DaemonAPI.ProviderOAuthStarted)
        case finishing
        case refused(text: String, fix: CoderSetupWords.Fix)
    }

    enum Manual: Hashable { case token, session, cli }

    @State private var deployment = ""
    @State private var carrier: MachineRef?
    @State private var check: Check = .none
    @State private var signIn: SignIn = .ready
    @State private var manual: Manual?
    @State private var create = false
    @State private var usesApp = false
    @State private var clientID = ""
    @State private var clientSecret = ""
    @State private var token = ""
    @State private var understood = false
    @State private var working: Task<Void, Never>?

    var body: some View {
        PaperSheet(title: reconnecting == nil ? "Add Coder Workspaces" : "Reconnect \(reconnecting?.name ?? "Coder")",
                   note: .failure(ifAny: manualRefusal), busy: busy) {
            header
            Form {
                Section { deploymentField }
                if asksKeeper { Section { keeper } }
                if case .checked(let found) = check {
                    Section { signInSection(found) }
                    Section { manualSections(found) }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 360, idealHeight: 600)
        } actions: {
            Button("Cancel") { stop(); cancel() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            primary
        } link: {
            if let back { Button(Words.back) { stop(); back() }.buttonStyle(.paper).disabled(busy) }
        }
        .frame(width: Paper.SheetWidth.regular)
        .task {
            carrier = ProviderCarrier.start(reconnecting, choices: control.carriers)
            if let coder = reconnecting?.coder {
                deployment = coder.deployment
                create = coder.canCreate
                discover()
            }
        }
        .onDisappear { stop() }
    }

    /// A manual way's refusal shows above the foot, by its button; Sign In's shows in its place.
    private var manualRefusal: String? {
        guard manual != nil, case .refused(let text, _) = signIn else { return nil }
        return text
    }

    private var busy: Bool {
        if check == .checking { return true }
        switch signIn {
        case .starting, .finishing: return true
        default: return false
        }
    }

    private var carrierName: String {
        let id = keeperMachine
        return control.hosts.first { $0.id == id }?.name ?? reconnecting?.machineName ?? "this machine"
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.coder.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(AddProviderSheet.Kind.coder.title).fontWeight(.semibold)
                Text(Words.intro).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Step 1 of 3 · \(Words.steps[0])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Link("How it works", destination: AddProviderSheet.Kind.coder.docs).appText(.supporting)
        }
    }

    // MARK: The deployment and the carrier

    @ViewBuilder
    private var deploymentField: some View {
        LabeledContent(Words.deployment) {
            VStack(alignment: .leading, spacing: 3) {
                TextField(Words.deployment, text: $deployment, prompt: Text(Words.deploymentPrompt))
                    .labelsHidden()
                    .disabled(reconnecting != nil || busy)
                    .onSubmit { discover() }
                    .onChange(of: deployment) { _, _ in if reconnecting == nil, check != .checking { check = .none } }
                switch check {
                case .none:
                    EmptyView()
                case .checking:
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text(Words.checking(machine: carrierName, deployment: deployment)).appText(.fine).foregroundStyle(.secondary)
                    }
                case .checked(let found):
                    Text(Words.checked(found)).appText(.fine).foregroundStyle(.secondary)
                case .failed(let words):
                    FieldNote(tone: .failure, text: words)
                }
            }
        }
    }

    /// Keeps the connection (W2): a picker, one machine's name, or Add a machine first.
    private var keeper: some View {
        CarrierKeeper(control: control, carrier: $carrier, title: Words.keeps, help: Words.keepsHelp,
                      disabled: busy || signInRunning) {
            SheetNote(tone: .attention, text: Words.noMachine, reservesSpace: false)
        }
        .onChange(of: carrier) { _, _ in if case .checked = check { discover() } }
    }

    private var signInRunning: Bool {
        if case .waiting = signIn { return true }
        return false
    }

    // MARK: Sign In with Coder (W2, W2b, W2c)

    @ViewBuilder
    private func signInSection(_ found: DaemonAPI.ProviderDiscovered) -> some View {
        let oauth = found.method("oauth")
        Toggle(Words.makeToo, isOn: $create)
            .toggleStyle(.switch)
            // A switch in a grouped Form has no AX title of its own (#10562); its label Text has none to stack on.
            .accessibilityLabel(Words.makeToo)
            .disabled(busy || signInRunning)
            .onChange(of: create) { _, _ in discover() }
        if oauth?.available == true {
            switch signIn {
            case .ready, .starting:
                signInButton
                Text(create ? Words.consentCreate : Words.consent).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                oauthAppFields
            case .waiting(let started):
                HStack(alignment: .top, spacing: 8) {
                    ProgressView().controlSize(.small)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(Words.waiting(found.deployment))
                        Text(Words.waitingHelp).appText(.supporting).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                if let scopes = oauth?.scopes {
                    Text(Words.asksFor(scopes)).appText(.fine).foregroundStyle(.secondary).textSelection(.enabled)
                }
                Text("\(Words.keeps): \(started.machineName ?? carrierName)").appText(.fine).foregroundStyle(.secondary)
                HStack {
                    Button(Words.openAgain) { open(started) }.buttonStyle(.paper)
                    Button("Cancel") { stop(); signIn = .ready }.buttonStyle(.paper)
                }
            case .finishing:
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(Words.waiting(found.deployment))
                }
            case .refused(let text, let fix):
                if manual == nil { SheetNote(tone: .failure, text: text, reservesSpace: false) }
                switch fix {
                case .signIn:
                    signInButton
                    // A deployment with no dynamic client registration asks for an admin's app.
                    oauthAppFields
                case .checkAgain: Button(Words.checkAgain) { discover() }.buttonStyle(.paper)
                case .token: Button(Words.useToken) { manual = .token }.buttonStyle(.paper)
                }
            }
        } else {
            adminHandoff(oauth, found: found)
        }
    }

    /// W2b: the client ID and secret of an OAuth app an admin registered.
    private var oauthAppFields: some View {
        DisclosureGroup(isExpanded: $usesApp) {
            VStack(alignment: .leading, spacing: 6) {
                TextField(Words.clientID, text: $clientID)
                    .accessibilityLabel(Words.clientID)
                SecureField(Words.clientSecret, text: $clientSecret)
                    .accessibilityLabel(Words.clientSecret)
                Text(Words.clientHelp).appText(.fine).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } label: {
            Button(Words.oauthApp) { usesApp.toggle() }.paperLink()
        }
    }

    private var signInButton: some View {
        HStack {
            Spacer()
            Button(Words.signIn) { connect() }
                .buttonStyle(.paperProminent)
                .disabled(busy || noCarrier)
                .help(noCarrier ? Words.signInOff : "")
            Spacer()
        }
    }

    /// W2c: the deployment has no sign-in for Dragon Rider; an admin turns it on.
    @ViewBuilder
    private func adminHandoff(_ oauth: DaemonAPI.ProviderConnectMethod?, found: DaemonAPI.ProviderDiscovered) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            SheetNote(tone: .attention, text: Words.adminTitle(found.deployment), reservesSpace: false)
            Text(Words.adminIntro).appText(.supporting)
            Text(Words.adminSteps(oauth, deployment: found.deployment))
                .appText(.fine).foregroundStyle(.secondary).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            if let reason = oauth?.reason {
                Text(reason).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Button(Words.copySteps) { copy(Words.adminSteps(oauth, deployment: found.deployment)) }.buttonStyle(.paper)
                Button(Words.checkAgain) { discover() }.buttonStyle(.paper)
                if let page = oauth?.page.flatMap(URL.init(string:)) {
                    Link("OAuth apps in Coder", destination: page).appText(.supporting)
                }
            }
            Text(Words.adminAfter).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    // MARK: The manual ways (W2d, W2e, W2f), least rights first

    @ViewBuilder
    private func manualSections(_ found: DaemonAPI.ProviderDiscovered) -> some View {
        disclosure(Words.tokenInstead, .token) { tokenFallback(found) }
        disclosure(Words.sessionInstead, .session) { sessionFallback(found) }
        if reconnecting == nil || reconnecting?.coder?.method == "cli" {
            disclosure(Words.cliInstead, .cli) { cliFallback(found) }
        }
    }

    /// One way at a time is open. Its label is a button too, so the words open it as the
    /// triangle does (and a walk can press it).
    private func disclosure(_ title: String, _ way: Manual, @ViewBuilder content: () -> some View) -> some View {
        let open = Binding(get: { manual == way }, set: { manual = $0 ? way : (manual == way ? nil : manual) })
        let body = content()
        return DisclosureGroup(isExpanded: open) { body } label: {
            Button(title) { open.wrappedValue.toggle() }.paperLink()
        }
    }

    @ViewBuilder
    private func tokenFallback(_ found: DaemonAPI.ProviderDiscovered) -> some View {
        let method = found.method("token")
        let command = Words.tokenCommand(method, deployment: found.deployment, create: create)
        VStack(alignment: .leading, spacing: 6) {
            Text(Words.tokenLead).fixedSize(horizontal: false, vertical: true)
            Text((method?.scopes ?? (create ? Words.createScopes : Words.operateScopes)).joined(separator: " · "))
                .appText(.code).textSelection(.enabled)
            if method?.available == false, let reason = method?.reason {
                FieldNote(tone: .warning, text: reason)
            }
            Text(Words.tokenRun).appText(.supporting).foregroundStyle(.secondary)
            codeLine(command)
            SecureField(Words.tokenField, text: $token, prompt: Text(Words.required))
                .accessibilityLabel(Words.tokenField)
            Text(Words.tokenHelp(carrierName)).appText(.fine).foregroundStyle(.secondary)
        }
    }

    @ViewBuilder
    private func sessionFallback(_ found: DaemonAPI.ProviderDiscovered) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            SheetNote(tone: .warning, text: Words.sessionWarning(found.deployment), reservesSpace: false)
            SecureField(Words.sessionField, text: $token, prompt: Text(Words.required))
                .accessibilityLabel(Words.sessionField)
            Text(Words.sessionHelp).appText(.fine).foregroundStyle(.secondary)
            if let page = found.method("session")?.page.flatMap(URL.init(string:)) {
                Link("Tokens in Coder", destination: page).appText(.supporting)
            }
            Toggle(Words.sessionUnderstood, isOn: $understood)
                .toggleStyle(.switch)
                .accessibilityLabel(Words.sessionUnderstood)
        }
    }

    @ViewBuilder
    private func cliFallback(_ found: DaemonAPI.ProviderDiscovered) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(Words.cliLead(carrierName)).fixedSize(horizontal: false, vertical: true)
            Text(Words.cliRun(carrierName)).appText(.supporting).foregroundStyle(.secondary)
            codeLine(Words.cliCommand(found.deployment))
        }
    }

    private func codeLine(_ command: String) -> some View {
        HStack(alignment: .top) {
            Text(command).appText(.code).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 4)
            Button(Words.copy) { copy(command) }.buttonStyle(.paper)
        }
        .accessibilityElement(children: .contain)
    }

    // MARK: The foot's primary

    @ViewBuilder
    private var primary: some View {
        switch check {
        case .checked:
            switch manual {
            case .token:
                Button(Words.connectWithToken) { stage("token") }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(busy || trimmed(token).isEmpty || noCarrier)
            case .session:
                Button(Words.connectWithSession) { stage("session") }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(busy || trimmed(token).isEmpty || !understood || noCarrier)
            case .cli:
                Button(Words.useCLI) { stage("cli") }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(busy || noCarrier)
            case nil:
                EmptyView()
            }
        default:
            Button(check == .none ? Words.check : Words.checkAgain) { discover() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(busy || trimmed(deployment).isEmpty || noCarrier)
                .paperBusy(check == .checking, verb: "Checking…")
        }
    }

    private var noCarrier: Bool { keeperMachine == nil }

    /// On Reconnect, only when its carrier is offline (#10585): then it moves to the one chosen.
    private var asksKeeper: Bool { ProviderCarrier.asksKeeper(reconnecting, choices: control.carriers) }

    /// The machine it connects on: its carrier while that is online, else the one chosen.
    private var keeperMachine: MachineRef? { ProviderCarrier.keeper(reconnecting, chosen: carrier, choices: control.carriers) }

    // MARK: Calls

    private func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func stop() {
        working?.cancel()
        working = nil
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    private func discover() {
        guard !trimmed(deployment).isEmpty else { return }
        stop()
        check = .checking
        signIn = .ready
        working = Task {
            let request = DaemonAPI.ProviderDiscover(deployment: trimmed(deployment), create: create ? true : nil,
                                                     machine: keeperMachine)
            let answer = await control.coderDiscover(request)
            guard !Task.isCancelled else { return }
            switch answer {
            case .success(let found): check = .checked(found)
            case .failure(let refusal): check = .failed(refusal.words)
            }
        }
    }

    private func connect() {
        stop()
        signIn = .starting
        working = Task {
            let app = usesApp && !trimmed(clientID).isEmpty
            let request = DaemonAPI.ProviderOAuthStart(
                preset: Words.preset, machine: keeperMachine, id: reconnecting?.id,
                deployment: trimmed(deployment), clientId: app ? trimmed(clientID) : nil,
                clientSecret: app && !trimmed(clientSecret).isEmpty ? trimmed(clientSecret) : nil, create: create ? true : nil)
            switch await control.oauthStart(request) {
            case .failure(let refusal): refuse(refusal)
            case .success(let started):
                clientSecret = ""
                signIn = .waiting(started)
                await authenticate(started)
            }
        }
    }

    /// Open Coder Again: the same consent page, in a new authentication session.
    private func open(_ started: DaemonAPI.ProviderOAuthStarted) {
        stop()
        working = Task { await authenticate(started) }
    }

    private func authenticate(_ started: DaemonAPI.ProviderOAuthStarted) async {
        guard let address = URL(string: started.url) else {
            signIn = .refused(text: "Coder gave no address to open. Sign in again.", fix: .signIn)
            return
        }
        let callback: URL
        do {
            callback = try await session.authenticate(
                using: address, callback: .customScheme(DaemonAPI.ConnectionSignInCompleteRequest.callbackScheme),
                preferredBrowserSession: nil, additionalHeaderFields: [:])
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            if !Task.isCancelled { signIn = .ready }
            return
        } catch {
            if !Task.isCancelled { signIn = .refused(text: error.localizedDescription, fix: .signIn) }
            return
        }
        guard !Task.isCancelled else { return }
        guard let answer = DaemonAPI.ProviderOAuthFinish(callback: callback) else {
            signIn = .refused(text: "Coder came back with no answer. Sign in again.", fix: .signIn)
            return
        }
        signIn = .finishing
        switch await control.oauthFinish(answer) {
        case .failure(let refusal): refuse(refusal)
        case .success(let summary): done(summary.id)
        }
    }

    private func refuse(_ refusal: ControlSettingsModel.OAuthRefusal) {
        let said = Words.refusal(reason: refusal.reason, words: refusal.words, deployment: trimmed(deployment))
        signIn = .refused(text: said.text, fix: said.fix)
    }

    /// A scoped token, a session token or the carrier's own Coder CLI: providers/stage, then add.
    private func stage(_ method: String) {
        stop()
        signIn = .finishing
        let secret = method == "cli" ? nil : trimmed(token)
        token = ""
        working = Task {
            let request = DaemonAPI.ProviderStage(deployment: trimmed(deployment), method: method, token: secret,
                                                  create: create ? true : nil, machine: keeperMachine,
                                                  id: reconnecting?.id)
            let answer = await control.coderConnect(request, name: reconnecting?.name ?? Words.providerName(trimmed(deployment)))
            guard !Task.isCancelled else { return }
            switch answer {
            case .failure(let refusal): refuse(refusal)
            case .success(let id): done(id)
            }
        }
    }
}
