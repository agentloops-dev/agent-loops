import AgentsKitCore
import AppKit
import SwiftUI

/// Steps 2 and 3 of the guided GitHub Codespaces set-up (#7789; the #7788 wireframes W3–W5).
/// Choose a machine: the repository (the installation's, from providers/options, #9740), the
/// machine type that the repository's policy permits with its price from GitHub's list
/// prices, who pays (billable_owner), the name and the idle timeout. Make Codespace is
/// providers/create, whose carrier finds a codespace by its display name before each try, so a
/// retry makes no second codespace. Set up follows the machine set-up the control plane runs:
/// the codespace, the install over gh codespace ssh and the join; Re-run sends the same name again.
struct CodespacesNewMachine: View {
    typealias Words = CodespacesSetupWords
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let control: ControlSettingsModel
    let provider: ProviderID
    var close: () -> Void
    /// Reconnect…: Connect again for this provider.
    var reconnect: (DaemonAPI.ProviderSummary) -> Void

    /// What Make Codespace sent: Re-run sends it again.
    struct Made: Equatable {
        var name: String
        var options: [String: JSONValue]
    }

    enum Phase: Equatable {
        case choose
        case setUp(Made)
    }

    @State private var phase: Phase = .choose
    @State private var options: DaemonAPI.ProviderOptions?
    @State private var optionsFailure: String?
    @State private var reading = false
    @State private var repository = ""
    @State private var machine = ""
    @State private var name = ""
    @State private var idle: Int?
    @State private var moreOptions = false
    @State private var sending = false
    @State private var sendFailure: String?

    private var tracker: GuidedSetUpTracker { GuidedSetUpTracker(control: control, provider: provider) }
    private var summary: DaemonAPI.ProviderSummary? { tracker.summary }
    private var credential: DaemonAPI.ProviderCredential? { summary?.credential }
    private func field(_ key: String) -> [String: JSONValue]? { options?.field(key) }
    private var repositories: [String] { Words.repositories(field("repository")) }
    private var machines: [String] { Words.machines(for: repository, repositories: repositories, in: field("machine")) }
    private var payer: String? { Words.payer(for: repository, repositories: repositories, in: field("repository")) }
    private var refused: String? { Words.refused(for: repository, repositories: repositories, in: field("repository")) }

    var body: some View {
        Group {
            switch phase {
            case .choose: chooseSheet
            case .setUp(let made): setUpSheet(made)
            }
        }
        .frame(width: Paper.SheetWidth.regular)
    }

    private func header(_ step: Int) -> some View {
        GuidedSetUpHeader(kind: .codespaces, title: summary?.name, connected: Words.connectedAs(credential), step: step,
                          steps: Words.steps, reconnect: summary.flatMap { found in control.isAdmin ? { reconnect(found) } : nil })
    }

    // MARK: W3 Choose a machine

    private var chooseSheet: some View {
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(1)
            Form { machineSection }
                .formStyle(.grouped)
                .frame(minHeight: 320, idealHeight: 500)
        } actions: {
            Button("Cancel") { close() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(Words.make) { make() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(!canMake)
                .paperBusy(sending, verb: Words.starting)
        } link: {
            Link(Words.installOnGitHub, destination: Words.installPage).appText(.supporting)
        }
        .task { await begin() }
    }

    @ViewBuilder
    private var machineSection: some View {
        Section(Words.lead) {
            if let optionsFailure {
                SheetNote(tone: .failure, text: optionsFailure, reservesSpace: false)
                HStack {
                    if Words.isNotInstalled(optionsFailure) || credential?.state == "not_installed" {
                        Link(Words.installOnGitHub, destination: Words.installPage)
                    }
                    Spacer()
                    if credential.map({ $0.state == "disconnected" }) == true, let summary {
                        Button(Words.reconnect) { reconnect(summary) }.buttonStyle(.paper)
                    }
                    Button(Words.tryAgain) { Task { await readOptions() } }.buttonStyle(.paper).disabled(reading)
                }
            } else if options == nil {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text(Words.reading).foregroundStyle(.secondary)
                }
                WorkPlaceholderRows(count: 3)
            } else {
                repositoryRow
                machineRow
                LabeledContent(Words.name) { TextField(Words.name, text: $name).labelsHidden() }
                let idles = Words.idleChoices(field("idleTimeout"))
                if !idles.isEmpty {
                    DisclosureGroup(Words.moreOptions, isExpanded: $moreOptions) {
                        LabeledContent(Words.idle) {
                            Picker(Words.idle, selection: Binding(get: { idle ?? idles[0] }, set: { idle = $0 })) {
                                ForEach(idles, id: \.self) { Text(verbatim: Words.idleTitle($0)).tag($0) }
                            }
                            .labelsHidden()
                        }
                    }
                }
                if let refused {
                    SheetNote(tone: .failure, text: refused, reservesSpace: false)
                } else {
                    Text(machines.isEmpty ? Words.defaultMachineLine
                         : Words.costLine(name: Words.displayName(name) ?? "it", machine: machine, payer: payer,
                                          idleMinutes: idle ?? idles.first, in: field("machine")))
                        .appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .disabled(sending)
        .onChange(of: repository) { _, _ in
            // Another repository: its own machine types, or GitHub's default when they are not read.
            if !machines.contains(machine) { machine = machines.first ?? "" }
        }
    }

    private var repositoryRow: some View {
        LabeledContent(Words.repository) {
            VStack(alignment: .leading, spacing: 3) {
                if repositories.isEmpty {
                    TextField(Words.repository, text: $repository, prompt: Text(verbatim: "owner/name")).labelsHidden()
                } else {
                    Picker(Words.repository, selection: $repository) {
                        ForEach(repositories, id: \.self) { Text(verbatim: $0).tag($0) }
                    }
                    .labelsHidden()
                }
                if let payer { Text("Paid by \(payer)").appText(.fine).foregroundStyle(.secondary) }
                Text(Words.notListed).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var machineRow: some View {
        LabeledContent(Words.machine) {
            if machines.isEmpty {
                Text(Words.githubDefault).foregroundStyle(.secondary)
            } else {
                Picker(Words.machine, selection: $machine) {
                    ForEach(machines, id: \.self) { Text(verbatim: Words.machineTitle($0, in: field("machine"))).tag($0) }
                }
                .labelsHidden()
            }
        }
    }

    private var canMake: Bool {
        guard !sending, options != nil, refused == nil, Words.displayName(name) != nil else { return false }
        let repo = repository.trimmingCharacters(in: .whitespaces)
        return repo.contains("/")
    }

    // MARK: W4–W5 Set up

    private func setUpSheet(_ made: Made) -> some View {
        let state = tracker.state(made.name)
        return PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(state.ready ? 3 : 2)
            GuidedSetUpProgress(state: state, readyTitle: Words.ready(made.name), readyLine: Words.readyLine,
                                note: state.failed ? Words.failedNote(made.name) : Words.closeNote, starting: Words.starting) {
                EmptyView()
            }
        } actions: {
            GuidedSetUpActions(state: state, sending: sending, starting: Words.starting, close: close, show: show) { send(made) }
        } link: {
            if state.ready {
                Button(Words.addAnother) { again() }.buttonStyle(.paper)
            } else {
                Link(Words.openGitHub, destination: Words.codespacesPage)
            }
        }
        .task(id: made.name) {
            await tracker.follow(made.name) {
                if case .setUp(let now) = phase { return now.name == made.name }
                return false
            }
        }
    }

    // MARK: Calls

    private func show(_ host: MachineRef) {
        model.machinePage = host
        model.bringMainWindowForward(opening: openWindow)
        close()
    }

    private func begin() async {
        if options == nil, let cached = control.codespacesOptionsCache[provider] { take(cached) }
        resume()
        await readOptions()
    }

    /// A set-up of this provider that has not ended: Set up shows it again (after Close).
    private func resume() {
        guard case .choose = phase, let open = tracker.open else { return }
        phase = .setUp(Made(name: open.name, options: [:]))
    }

    private func readOptions() async {
        reading = true
        defer { reading = false }
        switch await control.codespacesOptions(provider) {
        case .success(let fresh):
            optionsFailure = nil
            take(fresh)
        case .failure(let refusal):
            optionsFailure = refusal.words
        }
    }

    /// The options' starting values, over what the person has not chosen yet.
    private func take(_ fresh: DaemonAPI.ProviderOptions) {
        options = fresh
        let values = fresh.values?.objectValue ?? [:]
        let listed = Words.repositories(field("repository"))
        if repository.isEmpty || !listed.isEmpty && !listed.contains(repository) {
            repository = values["repository"]?.stringValue.flatMap { listed.contains($0) ? $0 : nil }
                ?? field("repository")?["default"]?.stringValue ?? listed.first ?? ""
        }
        let types = machines
        if !types.contains(machine) {
            machine = values["machine"]?.stringValue.flatMap { types.contains($0) ? $0 : nil }
                ?? field("machine")?["default"]?.stringValue ?? types.first ?? ""
        }
        if idle == nil { idle = values["idleTimeout"]?.intValue }
        if name.isEmpty { name = Words.nextName(summary?.workspaces.map(\.name) ?? []) }
    }

    private func make() {
        guard let display = Words.displayName(name) else { return }
        let repo = repository.trimmingCharacters(in: .whitespaces)
        let chosen = machines.contains(machine) ? machine : ""
        let idles = Words.idleChoices(field("idleTimeout"))
        send(Made(name: display, options: Words.values(repository: repo, machine: chosen, idleMinutes: idle ?? idles.first)))
    }

    /// Make Codespace, or Re-run: the same name is the same codespace (#9740).
    private func send(_ made: Made) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let request = DaemonAPI.ProviderCreate(id: provider, name: made.name, options: made.options.isEmpty ? nil : .object(made.options))
            switch await control.codespacesCreate(request) {
            case .success(let created):
                if created.workspace.state == "failed", case .choose = phase {
                    sendFailure = created.workspace.reason ?? "\(made.name) could not be made."
                } else {
                    phase = .setUp(made)
                }
            case .failure(let refusal):
                sendFailure = refusal.words
            }
        }
    }

    /// Add Another Codespace: Choose a machine again, with the next name.
    private func again() {
        sendFailure = nil
        name = ""
        phase = .choose
        if let options { take(options) }
    }
}
