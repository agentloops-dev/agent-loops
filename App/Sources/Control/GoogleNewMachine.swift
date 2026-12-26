import AgentsKitCore
import AppKit
import SwiftUI

/// Steps 2 and 3 of the guided Google Compute Engine set-up (#7800; specs/7796-gce-guided-setup
/// W-G2, W-G3, W-G4). Choose a machine: the project (the connection's projects, 50 to a page,
/// or a typed ID; a change is providers/update), its check with each admin action, then the
/// zone, the machine type with its cost from the build's table, and the name. Make VM is
/// providers/create, whose requestId the carrier keeps, so a retry makes no second VM (#9933).
/// Set up follows the machine set-up the control plane runs (#9934): the VM, the port 22 check,
/// the install and the join; Re-run sends the same name and zone again, on the same VM.
struct GoogleNewMachine: View {
    typealias Words = GoogleSetupWords
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let control: ControlSettingsModel
    let provider: ProviderID
    var close: () -> Void
    /// Reconnect…: Connect again for this provider.
    var reconnect: (DaemonAPI.ProviderSummary) -> Void

    /// What Make VM sent: Re-run sends it again.
    struct Made: Equatable {
        var name: String
        var zone: String
        var options: [String: JSONValue]
    }

    enum Phase: Equatable {
        case choose
        case setUp(Made)
    }

    @State private var phase: Phase = .choose
    @State private var check: DaemonAPI.ProviderGoogleCheck?
    @State private var checking = false
    @State private var checkFailure: String?
    @State private var checkReason: String?
    @State private var projects: [DaemonAPI.ProviderGoogleProject] = []
    @State private var projectsCursor: String?
    @State private var projectsMore = false
    @State private var projectsRead = false
    @State private var typing = false
    @State private var typedProject = ""
    @State private var options: DaemonAPI.ProviderOptions?
    @State private var optionsFailure: String?
    @State private var zone = ""
    @State private var machineType = ""
    @State private var name = ""
    @State private var image = ""
    @State private var disk = ""
    @State private var moreOptions = false
    @State private var sending = false
    @State private var sendFailure: String?

    private var summary: DaemonAPI.ProviderSummary? { control.providers.first { $0.id == provider } }
    private var credential: DaemonAPI.ProviderCredential? { summary?.credential }
    private var fields: [String: JSONValue] { options?.schema["properties"]?.objectValue ?? [:] }
    private func field(_ key: String) -> [String: JSONValue]? { fields[key]?.objectValue }
    private func choices(_ key: String) -> [String] { field(key)?["enum"]?.arrayValue?.compactMap(\.stringValue) ?? [] }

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
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.compute.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(summary?.name ?? AddProviderSheet.Kind.compute.title).fontWeight(.semibold)
                Text(Words.connectedAs(credential)).appText(.supporting).foregroundStyle(.secondary)
                Text(step > 2 ? "Done" : "Step \(step + 1) of 3 · \(Words.steps[step])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            if let summary, control.isAdmin {
                Button(Words.reconnect) { reconnect(summary) }.paperLink()
            }
        }
    }

    // MARK: W-G2 Choose a project and a machine

    private var chooseSheet: some View {
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(1)
            Form {
                projectSection
                if Words.usable(check) {
                    machineSection
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 340, idealHeight: 560)
        } actions: {
            Button("Cancel") { close() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(Words.make) { make() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(!canMake)
                .paperBusy(sending, verb: Words.starting)
        } link: {
            if Words.usable(check), check?.createProven == false {
                Text(Words.createUnproven).appText(.fine).foregroundStyle(.secondary)
            }
        }
        .task { await begin() }
    }

    @ViewBuilder
    private var projectSection: some View {
        Section {
            projectPicker
            if checking {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text(Words.checking).foregroundStyle(.secondary)
                }
            } else if let checkFailure {
                SheetNote(tone: .failure, text: checkFailure, reservesSpace: false)
                HStack {
                    if Words.needsReconnect(checkReason), let summary {
                        Button(Words.reconnect) { reconnect(summary) }.buttonStyle(.paper)
                    }
                    Button(Words.tryAgain) { Task { await readCheck() } }.buttonStyle(.paper)
                }
            } else if let check {
                if Words.usable(check) {
                    Text(Words.checkLine(check)).appText(.supporting).foregroundStyle(.secondary)
                } else {
                    adminAction(check)
                }
            }
        }
    }

    @ViewBuilder
    private var projectPicker: some View {
        let current = check?.project ?? ""
        if typing || (projectsRead && projects.isEmpty) {
            LabeledContent(Words.projectPicker) {
                VStack(alignment: .leading, spacing: 3) {
                    HStack {
                        TextField(Words.typeProject, text: $typedProject, prompt: Text(verbatim: current)).labelsHidden()
                            .onSubmit { useTyped() }
                        Button(Words.changeProject) { useTyped() }.buttonStyle(.paper)
                            .disabled(sending || Words.projectID(typedProject) == nil || Words.projectID(typedProject) == current)
                    }
                    if projectsRead, projects.isEmpty { Text(Words.noProjects).appText(.fine).foregroundStyle(.secondary) }
                }
            }
        } else {
            LabeledContent(Words.projectPicker) {
                VStack(alignment: .leading, spacing: 3) {
                    Picker(Words.projectPicker, selection: Binding(get: { current }, set: { change(to: $0) })) {
                        if !projects.contains(where: { $0.id == current }), !current.isEmpty {
                            Text(verbatim: current).tag(current)
                        }
                        ForEach(projects) { Text(verbatim: Words.projectTitle($0)).tag($0.id) }
                    }
                    .labelsHidden()
                    .disabled(sending || checking)
                    HStack(spacing: 12) {
                        if projectsCursor != nil {
                            Button("Show more projects") { Task { await readProjects(more: true) } }.paperLink()
                        }
                        Button(Words.typeProject) { typing = true }.paperLink()
                    }
                    if projectsMore { Text(Words.morePast200).appText(.fine).foregroundStyle(.secondary) }
                }
            }
        }
    }

    /// W-G3: what an admin or the person must do, with the console page and the message to copy.
    @ViewBuilder
    private func adminAction(_ check: DaemonAPI.ProviderGoogleCheck) -> some View {
        SheetNote(tone: .attention, text: Words.problem(check), reservesSpace: false)
        if let action = check.action, !action.isEmpty {
            Text(action).appText(.supporting).fixedSize(horizontal: false, vertical: true)
        }
        HStack {
            if let page = check.page.flatMap(URL.init(string:)) {
                Link(Words.pageButton(check), destination: page)
            }
            Spacer()
            if Words.needsReconnect(check.state), let summary {
                Button(Words.reconnect) { reconnect(summary) }.buttonStyle(.paper)
            } else {
                if check.state == "permission_denied" || check.state == "api_disabled" || check.state == "billing_disabled" {
                    Button(Words.copyForAdmin) { copy(Words.adminMessage(check, account: credential?.account)) }.buttonStyle(.paper)
                }
                Button(Words.checkAgain) { Task { await readCheck() } }.buttonStyle(.paper)
            }
        }
    }

    @ViewBuilder
    private var machineSection: some View {
        Section {
            if let optionsFailure {
                SheetNote(tone: .failure, text: optionsFailure, reservesSpace: false)
                Button(Words.tryAgain) { Task { await readOptions() } }.buttonStyle(.paper)
            } else if options == nil {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("Reading the zones and machine types…").foregroundStyle(.secondary)
                }
                WorkPlaceholderRows(count: 2)
            } else {
                let zones = choices("zone")
                LabeledContent(Words.zone) {
                    if zones.isEmpty {
                        TextField(Words.zone, text: $zone).labelsHidden()
                    } else {
                        Picker(Words.zone, selection: $zone) {
                            ForEach(zones, id: \.self) { Text(verbatim: Words.title($0, in: field("zone"))).tag($0) }
                        }
                        .labelsHidden()
                    }
                }
                let types = choices("machineType").filter { Words.offered($0, zone: zone, in: field("machineType")) }
                LabeledContent(Words.machine) {
                    if types.isEmpty {
                        TextField(Words.machine, text: $machineType).labelsHidden()
                    } else {
                        Picker(Words.machine, selection: $machineType) {
                            ForEach(types, id: \.self) { Text(verbatim: Words.machineTitle($0, in: field("machineType"))).tag($0) }
                        }
                        .labelsHidden()
                    }
                }
                LabeledContent(Words.name) { TextField(Words.name, text: $name).labelsHidden() }
                DisclosureGroup(Words.moreOptions, isExpanded: $moreOptions) {
                    LabeledContent(Words.image) { TextField(Words.image, text: $image).labelsHidden() }
                    LabeledContent(Words.disk) { TextField(Words.disk, text: $disk).labelsHidden() }
                }
                Text(Words.costLine(machineType, in: field("machineType")))
                    .appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
        .disabled(sending)
        .onChange(of: zone) { _, now in
            // A type that is not in the new zone gives way to the first that is.
            let types = choices("machineType").filter { Words.offered($0, zone: now, in: field("machineType")) }
            if !types.isEmpty, !types.contains(machineType) { machineType = types[0] }
        }
    }

    private var canMake: Bool {
        !sending && Words.usable(check) && options != nil && Words.vmName(name) != nil
            && Words.zoneName(zone) != nil && !machineType.trimmingCharacters(in: .whitespaces).isEmpty
    }

    // MARK: W-G4 Set up

    /// The provider's row for the VM: the set-up shows on it while it joins.
    private func workspace(_ made: Made) -> DaemonAPI.MachineInfo? {
        summary?.workspaces.first { $0.id == made.name || $0.name == made.name }
    }

    private func joined(_ made: Made) -> DaemonAPI.ControlMachine? {
        guard let row = workspace(made) else { return nil }
        if let host = row.host { return control.hosts.first { $0.id == host } }
        return row.setupId.flatMap { id in control.hosts.first { $0.id.rawValue == id } }
    }

    private func setup(_ made: Made) -> DaemonAPI.MachineSetup? {
        joined(made)?.setup ?? workspace(made)?.setup
    }

    @ViewBuilder
    private func setUpSheet(_ made: Made) -> some View {
        let steps = setup(made)
        let ready = steps.map(MachineSetupWords.isReady) ?? false
        let failed = steps.flatMap(MachineSetupWords.failedStep) != nil || workspace(made)?.state == "failed"
        let firewall = steps?.steps.lazy.compactMap { Words.firewallCommand(MachineSetupWords.line($0)) }.first
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(ready ? 3 : 2)
            if ready {
                SheetNote(tone: .success, text: Words.ready(made.name), reservesSpace: false)
                Text(Words.readyLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else if let reason = workspace(made)?.reason, failed {
                SheetNote(tone: .failure, text: reason, reservesSpace: false)
            }
            if let steps, !ready {
                Form {
                    Section("Set-up") {
                        ForEach(steps.steps) { step in
                            TimelineView(.periodic(from: .now, by: 1)) { context in SetupStepRow(step: step, now: context.date) }
                        }
                    }
                    if let firewall {
                        Section {
                            HStack(alignment: .firstTextBaseline) {
                                Text(verbatim: firewall).appText(.code).textSelection(.enabled)
                                    .fixedSize(horizontal: false, vertical: true)
                                Spacer(minLength: 4)
                                Button(Words.copy) { copy(firewall) }.buttonStyle(.paper)
                            }
                        }
                    }
                }
                .formStyle(.grouped)
                .frame(minHeight: 260)
                Text(failed ? Words.failedNote(made.name) : Words.closeNote)
                    .appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else if steps == nil, !failed {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(Words.starting).foregroundStyle(.secondary)
                }
            }
        } actions: {
            if ready {
                Button(Words.done) { close() }.buttonStyle(.paper)
                if let host = joined(made)?.id {
                    Button(Words.showMachine) { show(host) }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                }
            } else if failed {
                Button(Words.close) { close() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
                Button(Words.rerun) { send(made) }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(sending).paperBusy(sending, verb: Words.starting)
            } else {
                Button(Words.close) { close() }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
            }
        } link: {
            if ready {
                Button(Words.addAnother) { again() }.buttonStyle(.paper)
            } else if let project = check?.project, let page = Words.vmPage(project: project, zone: made.zone, name: made.name) {
                Link(Words.openVM, destination: page)
            }
        }
        .task(id: made.name) { await follow(made) }
    }

    // MARK: Calls

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    private func show(_ host: MachineRef) {
        model.machinePage = host
        model.bringMainWindowForward(opening: openWindow)
        close()
    }

    private func begin() async {
        if options == nil, let cached = control.googleOptionsCache[provider] { take(cached) }
        resume()
        async let projectsRead: Void = readProjects(more: false)
        await readCheck()
        await projectsRead
    }

    /// A set-up of this provider that has not ended: Set up shows it again (after Close).
    private func resume() {
        guard case .choose = phase,
              let open = summary?.workspaces.first(where: { $0.joining == true && $0.setup != nil }) else { return }
        phase = .setUp(Made(name: open.name, zone: "", options: [:]))
    }

    private func readCheck() async {
        checking = true
        defer { checking = false }
        switch await control.googleRead(provider, read: "check") {
        case .success(let read):
            checkFailure = nil
            checkReason = nil
            check = read.check
            if Words.usable(read.check) { await readOptions() }
        case .failure(let refusal):
            checkFailure = refusal.words
            checkReason = refusal.reason
        }
    }

    private func readProjects(more: Bool) async {
        let cursor = more ? projectsCursor : nil
        if more, cursor == nil { return }
        guard case .success(let page) = await control.googleRead(provider, read: "projects", cursor: cursor) else {
            // The picker still takes a typed ID (spec §4).
            projectsRead = true
            return
        }
        let fresh = page.projects ?? []
        projects = more ? projects + fresh.filter { new in !projects.contains { $0.id == new.id } } : fresh
        projectsCursor = page.nextCursor
        projectsMore = page.more == true
        projectsRead = true
    }

    private func readOptions() async {
        switch await control.googleOptions(provider) {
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
        func start(_ key: String) -> String {
            values[key]?.stringValue ?? field(key)?["default"]?.stringValue ?? choices(key).first ?? ""
        }
        if zone.isEmpty || !choices("zone").isEmpty && !choices("zone").contains(zone) { zone = start("zone") }
        if machineType.isEmpty { machineType = start("machineType") }
        if image.isEmpty { image = start("image") }
        if disk.isEmpty { disk = start("diskSizeGb") }
        if name.isEmpty { name = Words.nextName(summary?.workspaces.map(\.name) ?? []) }
    }

    private func useTyped() {
        guard let id = Words.projectID(typedProject) else { return }
        change(to: id)
    }

    /// Another project: providers/update with the provider's way and the zone chosen; its label stays.
    private func change(to project: String) {
        guard let summary, let check, project != check.project else { return }
        let way = credential.flatMap { Words.Way(rawValue: $0.method) } ?? .serviceAccountKey
        let renamed = summary.name == Words.providerName(project: check.project) ? Words.providerName(project: project) : summary.name
        let request = DaemonAPI.ProviderAdd(id: provider, name: renamed, kind: .commands,
                                            commands: Words.commands(project: project, zone: Words.zoneName(zone) ?? Words.defaultZone,
                                                                     way: way))
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            switch await control.googleSave(request) {
            case .success:
                typing = false
                typedProject = ""
                options = nil
                zone = ""
                machineType = ""
                await readCheck()
            case .failure(let refusal):
                sendFailure = Words.refusal(reason: refusal.reason, words: refusal.words)
            }
        }
    }

    private func make() {
        guard let vm = Words.vmName(name), let zone = Words.zoneName(zone) else { return }
        var values: [String: JSONValue] = ["zone": .string(zone), "machineType": .string(machineType)]
        let image = image.trimmingCharacters(in: .whitespaces)
        if !image.isEmpty { values["image"] = .string(image) }
        let disk = disk.trimmingCharacters(in: .whitespaces)
        if !disk.isEmpty { values["diskSizeGb"] = .string(disk) }
        send(Made(name: vm, zone: zone, options: values))
    }

    /// Make VM, or Re-run: the same name and zone is the same VM (#9933, #9934).
    private func send(_ made: Made) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let request = DaemonAPI.ProviderCreate(id: provider, name: made.name, options: made.options.isEmpty ? nil : .object(made.options))
            switch await control.googleCreate(request) {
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

    /// Make Another VM: Choose a machine again, with the next name.
    private func again() {
        sendFailure = nil
        name = ""
        phase = .choose
        if let options { take(options) }
    }

    /// While Set up shows: the machines and the providers every 3 s, until it is ready.
    private func follow(_ made: Made) async {
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(3))
            guard case .setUp(let now) = phase, now.name == made.name, !Task.isCancelled else { return }
            await control.refresh()
            if let steps = setup(made), MachineSetupWords.isReady(steps) { return }
        }
    }
}
