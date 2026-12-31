import AgentsKitCore
import AppKit
import AuthenticationServices
import SwiftUI

/// The guided Google Compute Engine set-up's sheet (#7800; specs/7796-gce-guided-setup W-G1–W-G4):
/// Connect, then Choose a machine (the project, the zone and the machine type), then Set up, in
/// one sheet. Add a Provider ▸ Google Compute Engine VMs opens it at Connect; Reconnect… on the
/// card opens it at Connect for that provider; New Machine… on a guided Google provider opens it
/// at Choose a machine.
struct GoogleSetupSheet: View {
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
            GoogleConnect(control: control, reconnecting: reconnecting, back: back, cancel: close) { added in
                if let added { step = .choose(added) } else { close() }
            }
        case .choose(let id):
            GoogleNewMachine(control: control, provider: id, close: close) { step = .connect(reconnecting: $0) }
        }
    }
}

/// Step 1, Connect (W-G1): the machine that keeps the connection first, because it decides
/// whether its own identity is a way (attached); then the project and the zone; then one way:
/// this machine's identity, Google sign-in (with the unverified-app warning, Alex 2026-12-05),
/// or under Use another way a credential configuration file or a service account key. A key
/// or a file goes once to the carrier, and the window forgets it.
struct GoogleConnect: View {
    typealias Words = GoogleSetupWords
    @Environment(\.webAuthenticationSession) private var session
    let control: ControlSettingsModel
    /// The provider to connect again, on the machine that has it.
    var reconnecting: DaemonAPI.ProviderSummary?
    var back: (() -> Void)?
    var cancel: () -> Void
    /// Connected: the provider added or connected again.
    var done: (ProviderID?) -> Void

    @State private var carrier: MachineRef?
    @State private var found: DaemonAPI.ProviderDiscovered?
    @State private var discovering = false
    @State private var way: Words.Way = .oauth
    @State private var otherWays = false
    @State private var project = ""
    @State private var zone = Words.defaultZone
    /// The chosen file's text and what it names; the window drops it once it is sent.
    @State private var file: (text: String, account: String)?
    @State private var choosingFile = false
    @State private var working = false
    @State private var waiting: DaemonAPI.ProviderOAuthStarted?
    @State private var signIn: Task<Void, Never>?
    @State private var failure: String?
    /// The provider of that project on that carrier (spec §6): Use It opens it.
    @State private var existing: ProviderID?

    var body: some View {
        PaperSheet(title: reconnecting == nil ? "Add Google Compute Engine VMs" : "Reconnect \(reconnecting?.name ?? "Google")",
                   note: .failure(ifAny: failure), busy: working) {
            header
            Form {
                Section {
                    if asksKeeper { keeper }
                    if reconnecting == nil { scopeFields }
                }
                Section { wayPicker }
                if waiting != nil { Section { waitingSection } }
                if let existing {
                    Section {
                        HStack {
                            Spacer()
                            Button(Words.useIt) { done(existing) }.buttonStyle(.paper)
                        }
                    }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 340, idealHeight: 520)
        } actions: {
            Button("Cancel") { stop(); cancel() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(way == .oauth ? Words.Way.oauth.title : Words.connect) { connect() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(!ready)
                .paperBusy(working, verb: "Connecting…")
        } link: {
            if let back { Button("Back") { stop(); back() }.buttonStyle(.paper).disabled(working) }
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { await begin() }
        .onChange(of: carrier) { _, _ in Task { await discover() } }
        .onDisappear { stop() }
        .fileImporter(isPresented: $choosingFile, allowedContentTypes: [.json]) { result in
            if case .success(let url) = result { read(url) }
        }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.compute.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(AddProviderSheet.Kind.compute.title).fontWeight(.semibold)
                Text(Words.intro).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Step 1 of 3 · \(Words.steps[0])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Link("How it works", destination: AddProviderSheet.Kind.compute.docs).appText(.supporting)
        }
    }

    private var keeper: some View {
        CarrierKeeper(control: control, carrier: $carrier, title: Words.keeps, help: Words.keepsHelp, disabled: working) {
            SheetNote(tone: .attention, text: Words.noMachine, reservesSpace: false)
        }
    }

    @ViewBuilder
    private var scopeFields: some View {
        LabeledContent(Words.project) {
            VStack(alignment: .leading, spacing: 3) {
                TextField(Words.project, text: $project, prompt: Text(verbatim: Words.projectPrompt)).labelsHidden()
                Text(Words.projectHelp).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
        .disabled(working)
        LabeledContent(Words.zone) {
            VStack(alignment: .leading, spacing: 3) {
                TextField(Words.zone, text: $zone).labelsHidden()
                Text(Words.zoneHelp).appText(.fine).foregroundStyle(.secondary)
            }
        }
        .disabled(working)
    }

    // MARK: The ways

    /// The ways to show: Reconnect offers the provider's own way only, since its commands stay.
    private var ways: [Words.Way] {
        if let method = reconnecting?.credential?.method, let known = Words.Way(rawValue: method) { return [known] }
        return Words.ways(found)
    }

    @ViewBuilder
    private var wayPicker: some View {
        if discovering {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Asking \(found?.machineName ?? "the machine") how it can connect…").foregroundStyle(.secondary)
            }
        }
        if ways.contains(.attached), let attached = found?.method(Words.Way.attached.rawValue) {
            wayRow(.attached) {
                Text(attached.available ? Words.attachedLine(attached, machine: found?.machineName) : attached.reason ?? "")
                    .appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            .disabled(!attached.available)
        }
        if ways.contains(.oauth) {
            wayRow(.oauth) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(Words.oauthLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    Text(Words.unverified).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        if reconnecting == nil {
            DisclosureGroup(Words.anotherWay, isExpanded: $otherWays) { fileWays }
                .disabled(working)
        } else {
            fileWays
        }
    }

    @ViewBuilder
    private var fileWays: some View {
        if ways.contains(.federation) {
            wayRow(.federation) { fileLine(Words.configLine, button: Words.chooseConfig, for: .federation) }
        }
        if ways.contains(.serviceAccountKey) {
            wayRow(.serviceAccountKey) {
                VStack(alignment: .leading, spacing: 3) {
                    fileLine(Words.keyLine, button: Words.chooseKey, for: .serviceAccountKey)
                    Text(Words.keyRole).appText(.fine).foregroundStyle(.secondary)
                }
            }
        }
    }

    private func wayRow<Detail: View>(_ each: Words.Way, @ViewBuilder detail: () -> Detail) -> some View {
        Button { choose(each) } label: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(icon: way == each ? "largecircle.fill.circle" : "circle").accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(each.title)
                    detail()
                }
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .paperRowButton()
        .accessibilityAddTraits(way == each ? .isSelected : [])
    }

    private func fileLine(_ line: String, button: String, for each: Words.Way) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(line).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if way == each {
                HStack {
                    Text(file?.account ?? Words.none).foregroundStyle(.secondary)
                    Button(button) { choosingFile = true }.buttonStyle(.paper)
                }
            }
        }
    }

    private var waitingSection: some View {
        HStack(alignment: .top, spacing: 8) {
            ProgressView().controlSize(.small)
            VStack(alignment: .leading, spacing: 4) {
                Text(Words.waiting)
                Text(Words.waitingHelp).appText(.supporting).foregroundStyle(.secondary)
                if let waiting { Button(Words.openAgain) { open(waiting) }.paperLink() }
            }
        }
    }

    // MARK: Calls

    private var noCarrier: Bool { keeperMachine == nil }

    /// On Reconnect, only when its carrier is offline (#10585): then it moves to the one chosen.
    private var asksKeeper: Bool { ProviderCarrier.asksKeeper(reconnecting, choices: control.carriers) }

    /// The machine it connects on: its carrier while that is online, else the one chosen.
    private var keeperMachine: MachineRef? { ProviderCarrier.keeper(reconnecting, chosen: carrier, choices: control.carriers) }

    private var ready: Bool {
        guard !working, !noCarrier else { return false }
        if reconnecting == nil, Words.projectID(project) == nil || Words.zoneName(zone) == nil { return false }
        switch way {
        case .federation, .serviceAccountKey: return file != nil
        case .attached: return found?.method(Words.Way.attached.rawValue)?.available == true
        case .oauth: return true
        }
    }

    private func choose(_ each: Words.Way) {
        guard each != way else { return }
        way = each
        file = nil
        failure = nil
        existing = nil
        if each == .federation || each == .serviceAccountKey { otherWays = true }
    }

    private func begin() async {
        carrier = ProviderCarrier.start(reconnecting, choices: control.carriers)
        if let method = reconnecting?.credential?.method, let known = Words.Way(rawValue: method) { way = known }
        await discover()
    }

    /// The carrier says whether it is a Compute Engine VM with an identity (spec §2).
    private func discover() async {
        guard let machine = keeperMachine else { return }
        discovering = true
        defer { discovering = false }
        switch await control.googleDiscover(machine) {
        case .success(let ways):
            found = ways
            if reconnecting == nil {
                way = Words.firstWay(ways)
                if project.isEmpty, let suggested = ways.method(Words.Way.attached.rawValue)?.project { project = suggested }
            }
        case .failure:
            // An older carrier: no attached way; sign-in, the file and the key are refused there in words.
            found = nil
        }
    }

    /// A key or a credential configuration file, read once: only its account shows.
    private func read(_ url: URL) {
        let opened = url.startAccessingSecurityScopedResource()
        defer { if opened { url.stopAccessingSecurityScopedResource() } }
        guard let data = try? Data(contentsOf: url) else { return }
        if way == .serviceAccountKey {
            guard let key = Words.keyFile(data) else {
                failure = Words.notKey
                return
            }
            file = (String(decoding: data, as: UTF8.self), key.account)
            if project.isEmpty, let given = key.project { project = given }
        } else {
            guard let audience = Words.configFile(data) else {
                failure = Words.notConfig
                return
            }
            file = (String(decoding: data, as: UTF8.self), audience)
        }
        failure = nil
    }

    private func connect() {
        failure = nil
        existing = nil
        if way == .oauth {
            signInWithGoogle()
            return
        }
        working = true
        let id = Words.projectID(project) ?? ""
        var secrets: [String: String]?
        switch way {
        case .serviceAccountKey: secrets = file.map { [Words.keySecret: $0.text] }
        case .federation: secrets = file.map { [Words.configSecret: $0.text] }
        default: secrets = nil
        }
        let request: DaemonAPI.ProviderAdd
        if let reconnecting {
            // Reconnect keeps the provider's own commands: only the way and its secret change.
            request = DaemonAPI.ProviderAdd(id: reconnecting.id, name: reconnecting.name, kind: .commands,
                                            commands: nil, machine: keeperMachine, secrets: secrets)
        } else {
            request = DaemonAPI.ProviderAdd(name: Words.providerName(project: id), kind: .commands,
                                            commands: Words.commands(project: id, zone: Words.zoneName(zone) ?? zone, way: way),
                                            machine: carrier, secrets: secrets)
        }
        file = nil
        Task {
            defer { working = false }
            switch await control.googleSave(request) {
            case .success(let added): done(added ?? reconnecting?.id)
            case .failure(let refusal): refuse(refusal)
            }
        }
    }

    private func refuse(_ refusal: ControlSettingsModel.OAuthRefusal) {
        failure = Words.refusal(reason: refusal.reason, words: refusal.words)
        if refusal.reason == "exists" {
            let id = Words.projectID(project)
            existing = control.providers.first {
                $0.preset == Words.preset && $0.machine == carrier && ($0.name == id.map(Words.providerName) || id == nil)
            }?.id ?? control.providers.first { $0.preset == Words.preset && $0.machine == carrier }?.id
        }
    }

    // MARK: Google sign-in (as DigitalOcean's, #6074)

    private func stop() {
        signIn?.cancel()
        signIn = nil
        waiting = nil
    }

    private func signInWithGoogle() {
        stop()
        working = true
        let id = Words.projectID(project) ?? ""
        let request = DaemonAPI.ProviderOAuthStart(
            preset: Words.preset, machine: keeperMachine, id: reconnecting?.id,
            commands: reconnecting == nil ? Words.commands(project: id, zone: Words.zoneName(zone) ?? zone, way: .oauth) : nil)
        signIn = Task {
            switch await control.oauthStart(request) {
            case .failure(let refusal):
                working = false
                refuse(refusal)
            case .success(let started):
                waiting = started
                await authenticate(started)
            }
        }
    }

    private func open(_ started: DaemonAPI.ProviderOAuthStarted) {
        signIn?.cancel()
        signIn = Task { await authenticate(started) }
    }

    private func authenticate(_ started: DaemonAPI.ProviderOAuthStarted) async {
        defer { if !Task.isCancelled { working = false; waiting = nil } }
        guard let address = URL(string: started.url) else {
            failure = "Google gave no address to open. Connect again."
            return
        }
        let callback: URL
        do {
            callback = try await session.authenticate(
                using: address, callback: .customScheme(DaemonAPI.ConnectionSignInCompleteRequest.callbackScheme),
                preferredBrowserSession: nil, additionalHeaderFields: [:])
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return
        } catch {
            if !Task.isCancelled { failure = error.localizedDescription }
            return
        }
        guard !Task.isCancelled else { return }
        guard var answer = DaemonAPI.ProviderOAuthFinish(callback: callback) else {
            failure = "Google came back with no answer. Connect again."
            return
        }
        if reconnecting == nil, let id = Words.projectID(project) { answer.name = Words.providerName(project: id) }
        switch await control.oauthFinish(answer) {
        case .failure(let refusal): refuse(refusal)
        case .success(let summary): done(summary.id)
        }
    }
}
