import AgentsKitCore
import SwiftUI

/// Steps 2 and 3 of the guided Coder set-up (#7801, epic #7791 W3, W4, W5): Choose a machine
/// shows two ways at the top (#10565), the person's workspaces or the templates Coder lets them
/// use (only when its authcheck says so), from the cached page at once while it reads again. Use or Make Workspace
/// sends providers/create with one operation ID that a Re-run sends again, so a retry never
/// makes a second workspace (#9830). Set up then follows the machine set-up the control plane
/// runs over coder ssh (#9831): Create machine, Install Agents with its SSH check first, Join.
struct CoderNewMachine: View {
    typealias Words = CoderSetupWords
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let control: ControlSettingsModel
    let provider: ProviderID
    var close: () -> Void
    /// Reconnect with More Rights…: Connect again for this provider.
    var reconnect: (DaemonAPI.ProviderSummary) -> Void

    enum Pick: Hashable {
        case workspace(String)
        case template(String)
    }

    /// The two ways at the top of Choose a machine (#10565).
    enum Way: Hashable {
        case workspace
        case template
    }

    enum Phase: Equatable {
        case choose
        case setUp(DaemonAPI.CoderOperation)
    }

    @State private var options: DaemonAPI.ProviderOptions?
    @State private var workspaces: [DaemonAPI.CoderWorkspace] = []
    @State private var reading = false
    @State private var readFailure: String?
    /// The carrier's reason for the failed read: a refused key offers Reconnect (W6).
    @State private var readReason: String?
    @State private var pick: Pick?
    /// Nil until the first page shows: then firstWay, until the person picks one.
    @State private var way: Way?
    @State private var inputs: DaemonAPI.CoderTemplateInputs?
    @State private var readingInputs = false
    @State private var values: [String: String] = [:]
    @State private var name = ""
    @State private var phase: Phase = .choose
    @State private var operation = Words.newOperation()
    @State private var sending = false
    @State private var sendFailure: String?
    @State private var cancelling = false
    /// The projects the machine pulls after Your set-up, as every New Machine asks (#7625).
    @State private var projectList: Result<MachineProjectList, NewMachineRefusal>?
    @State private var readingProjects = false
    @State private var selectedProjects: Set<String> = []

    private var summary: DaemonAPI.ProviderSummary? { control.providers.first { $0.id == provider } }
    private var coder: DaemonAPI.ProviderCoder? { summary?.coder }
    /// Coder refused the key: the read failed with a reason that only connecting again fixes.
    private var keyRefused: Bool {
        readFailure != nil && readReason != nil && Words.refusal(reason: readReason, words: readFailure ?? "", deployment: deployment).fix != .checkAgain
    }
    private var deployment: String { coder?.deployment ?? "" }
    private var found: DaemonAPI.CoderOptions? { options?.coder }

    var body: some View {
        Group {
            switch phase {
            case .choose: chooseSheet
            case .setUp(let op): setUpSheet(op)
            }
        }
        .frame(width: Paper.SheetWidth.regular)
    }

    private func header(_ step: Int) -> some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.coder.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(summary?.name ?? AddProviderSheet.Kind.coder.title).fontWeight(.semibold)
                Text(Words.intro).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text(step > 2 ? "Done" : "Step \(step + 1) of 3 · \(Words.steps[step])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
        }
    }

    // MARK: W3 Choose a machine

    private var chooseSheet: some View {
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(1)
            if let coder, !keyRefused {
                Text(Words.connected(coder)).appText(.supporting).foregroundStyle(.secondary)
            }
            Form {
                if let readFailure {
                    Section {
                        SheetNote(tone: .failure, text: Words.failedRead(deployment, words: readFailure), reservesSpace: false)
                        HStack {
                            if keyRefused, let summary {
                                Button(Words.reconnect) { reconnect(summary) }.buttonStyle(.paper)
                            }
                            Button(Words.tryAgain) { Task { await read() } }.buttonStyle(.paper)
                        }
                    }
                }
                if let found {
                    Section {
                        Picker("Choose", selection: wayBinding) {
                            Text(Words.wayWorkspace).tag(Way.workspace)
                            Text(Words.wayTemplate).tag(Way.template)
                        }
                        .pickerStyle(.segmented).labelsHidden()
                    }
                    if shownWay == .workspace { workspaceSection(found) } else { templateSection(found) }
                    MachineProjectsSection(
                        list: projectList, selection: $selectedProjects, reading: readingProjects,
                        note: "The machine pulls the selected projects after Your set-up. Git uses the settings from setup.sh.",
                        allowsSearch: true)
                } else if readFailure == nil {
                    Section(Words.yourWorkspaces) {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text(Words.reading(deployment)).foregroundStyle(.secondary)
                        }
                        WorkPlaceholderRows(count: 2)
                    }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 320, idealHeight: 520)
        } actions: {
            Button("Cancel") { close() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            choosePrimary
        } link: {
            EmptyView()
        }
        .task { await read() }
        .task { await readProjects() }
    }

    private var shownWay: Way { way ?? Self.firstWay(workspaces, canMake: found?.create.allowed ?? false) }

    /// Your Workspaces first, unless there is none and the person may make one.
    private static func firstWay(_ list: [DaemonAPI.CoderWorkspace], canMake: Bool) -> Way {
        list.isEmpty && canMake ? .template : .workspace
    }

    /// A change of way keeps the pick of that way: the first workspace, or no template yet.
    private var wayBinding: Binding<Way> {
        Binding(get: { shownWay }, set: { next in
            way = next
            switch (next, pick) {
            case (.workspace, .workspace?), (.template, .template?): break
            case (.workspace, _): pick = workspaces.first.map { .workspace($0.id) }
            case (.template, _): pick = nil
            }
        })
    }

    private func readProjects() async {
        readingProjects = true
        let result = await model.newMachineChoices.loadProjects()
        readingProjects = false
        projectList = result
    }

    /// The selected projects that can be pulled: those with a git remote.
    private var projectsToPull: [String] {
        guard case .success(let list) = projectList else { return [] }
        let eligible = Set(list.projects.compactMap { project in project.repository.flatMap { GitRemote($0.url) }.map { _ in project.id } })
        return selectedProjects.intersection(eligible).sorted()
    }

    @ViewBuilder
    private func workspaceSection(_ found: DaemonAPI.CoderOptions) -> some View {
        Section {
            if workspaces.isEmpty, found.create.allowed {
                Text(Words.noWorkspaces).appText(.supporting).foregroundStyle(.secondary)
            }
            if workspaces.isEmpty, !found.create.allowed {
                Text(Words.empty(deployment)).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if let page = URL(string: deployment + "/workspaces") { Link(Words.openCoder, destination: page) }
                    Button(Words.checkAgain) { Task { await read() } }.buttonStyle(.paper)
                }
            }
            ForEach(workspaces) { workspace in
                choiceRow(workspace.name, detail: Words.workspaceLine(workspace),
                          icon: Words.isRunning(workspace) ? "circle.fill" : "circle",
                          tint: Words.isRunning(workspace) ? StateTint.vouched.color : nil, pick: .workspace(workspace.id))
            }
            if found.nextCursor != nil {
                Button(Words.more) { Task { await more() } }.paperLink().disabled(reading)
            }
        } header: {
            HStack {
                Text(Words.yourWorkspaces)
                Spacer()
                if reading { ProgressView().controlSize(.mini) }
                LastUpdateText(read: found.fetchedAt)
            }
        }
    }

    @ViewBuilder
    private func templateSection(_ found: DaemonAPI.CoderOptions) -> some View {
        Section(Words.fromTemplate) {
            if let why = Words.noCreate(found.create) {
                Text(why).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if let summary, found.create.reason == "no_permission" {
                        Button(Words.reconnectMoreRights) { reconnect(summary) }.buttonStyle(.paper)
                    }
                    Button(Words.copySteps) { copy(Words.adminSteps(nil, deployment: deployment)) }.buttonStyle(.paper)
                }
            } else {
                ForEach(found.templates ?? []) { template in
                    choiceRow(Words.templateName(template), detail: template.description, icon: "plus",
                              tint: nil, pick: .template(template.id))
                }
                if case .template(let id)? = pick { templateForm(found, template: id) }
            }
        }
    }

    private func choiceRow(_ title: String, detail: String?, icon: String, tint: Color?, pick each: Pick) -> some View {
        Button {
            pick = each
            if case .template(let id) = each { Task { await readInputs(id) } }
        } label: {
            PaperRow(title, detail: detail, icon: icon, tint: tint, time: nil)
                .paperRowSelected(pick == each)
        }
        .paperRowButton()
        .accessibilityAddTraits(pick == each ? [.isButton, .isSelected] : .isButton)
    }

    /// W3 template: its inputs, the reserved name and the quota; or, for an input the wizard
    /// cannot fill, the way to make it in Coder.
    @ViewBuilder
    private func templateForm(_ found: DaemonAPI.CoderOptions, template id: String) -> some View {
        let template = found.templates?.first { $0.id == id }
        let title = template.map(Words.templateName) ?? id
        if readingInputs || inputs?.templateId != id {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text(Words.reading(deployment)).foregroundStyle(.secondary)
            }
        } else if let inputs {
            if let why = Words.inCoderOnly(inputs, template: title) {
                Text(why).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if let page = inputs.openInCoder.flatMap(URL.init(string:)) {
                        Link(Words.openInCoder(title), destination: page)
                    }
                    Button(Words.checkAgain) { Task { await read() } }.buttonStyle(.paper)
                }
                Text(Words.comesBack).appText(.fine).foregroundStyle(.secondary)
            } else {
                LabeledContent(Words.name) {
                    VStack(alignment: .leading, spacing: 3) {
                        TextField(Words.name, text: $name, prompt: Text(options?.name ?? "agents")).labelsHidden()
                        Text(Words.nameHelp).appText(.fine).foregroundStyle(.secondary)
                    }
                }
                ForEach(inputs.parameters.filter(\.supported)) { parameter in parameterField(parameter) }
                let quota = Words.quota(found.create)
                if quota.over {
                    SheetNote(tone: .attention, text: quota.text, reservesSpace: false)
                } else {
                    Text(quota.text).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if quota.over { Text(Words.quotaOff).appText(.fine).foregroundStyle(.secondary) }
            }
        }
    }

    @ViewBuilder
    private func parameterField(_ parameter: DaemonAPI.CoderParameter) -> some View {
        let label = parameter.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? parameter.name
        let binding = Binding(get: { values[parameter.name] ?? parameter.defaultValue ?? "" },
                              set: { values[parameter.name] = $0 })
        LabeledContent(label) {
            VStack(alignment: .leading, spacing: 3) {
                if let choices = parameter.options, !choices.isEmpty {
                    Picker(label, selection: binding) {
                        ForEach(choices, id: \.value) { Text($0.name).tag($0.value) }
                    }
                    .labelsHidden()
                } else if parameter.type == "bool" {
                    Toggle(label, isOn: Binding(get: { binding.wrappedValue == "true" }, set: { binding.wrappedValue = $0 ? "true" : "false" }))
                        .labelsHidden().toggleStyle(.switch)
                } else {
                    TextField(label, text: binding, prompt: Text(parameter.required ? Words.required : "")).labelsHidden()
                }
                if let about = parameter.description, !about.isEmpty {
                    Text(about).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    @ViewBuilder
    private var choosePrimary: some View {
        switch pick {
        case .workspace(let id):
            let chosen = workspaces.first { $0.id == id }
            Button(Words.use(chosen?.name)) { send(.existing(id), name: chosen?.name ?? "") }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(sending || projectsToPull.isEmpty)
                .paperBusy(sending, verb: Words.starting)
        case .template(let id):
            Button(Words.makeWorkspace) { make(id) }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(sending || !canMake(id) || projectsToPull.isEmpty)
                .paperBusy(sending, verb: Words.starting)
        case nil:
            Button(Words.use(nil)) {}.buttonStyle(.paperProminent).disabled(true)
        }
    }

    private func canMake(_ template: String) -> Bool {
        guard let found, found.create.allowed, !Words.quota(found.create).over,
              let inputs, inputs.templateId == template, Words.inCoderOnly(inputs, template: "") == nil else { return false }
        return inputs.parameters.filter { $0.required && $0.supported }
            .allSatisfy { !(values[$0.name] ?? $0.defaultValue ?? "").isEmpty }
    }

    // MARK: W4 Set up, W5 Done

    /// The machine set-up of the operation: on the provider's workspace while it joins, then on
    /// the machine once it has.
    private func setup(_ op: DaemonAPI.CoderOperation) -> DaemonAPI.MachineSetup? {
        if let id = op.setupId, let host = control.hosts.first(where: { $0.id.rawValue == id }), let setup = host.setup {
            return setup
        }
        guard let workspace = op.workspaceId else { return nil }
        return summary?.workspaces.first { $0.id == workspace }?.setup
    }

    private func joined(_ op: DaemonAPI.CoderOperation) -> DaemonAPI.ControlMachine? {
        guard let id = op.setupId else { return nil }
        return control.hosts.first { $0.id.rawValue == id }
    }

    @ViewBuilder
    private func setUpSheet(_ op: DaemonAPI.CoderOperation) -> some View {
        let steps = setup(op)
        let ready = steps.map(MachineSetupWords.isReady) ?? false
        let failed = steps.flatMap(MachineSetupWords.failedStep)
        let stopped = Words.stopped(op)
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(ready ? 3 : 2)
            if ready {
                SheetNote(tone: .success, text: Words.ready(op.name), reservesSpace: false)
                Text(Words.readyLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else if let stopped {
                if op.state == "cancelled" || op.state == "abandoned" {
                    Text(stopped).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                } else {
                    SheetNote(tone: .failure, text: stopped, reservesSpace: false)
                }
            } else if Words.isLooking(op), op.workspaceId == nil {
                HStack(alignment: .top, spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(op.state == "unknown" ? Words.looking(op.name, deployment: deployment) : Words.starting)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if op.state == "unknown" { Text(Words.rerunOff(op.name)).appText(.fine).foregroundStyle(.secondary) }
            }
            if let steps, !ready {
                Form {
                    Section("Set-up") {
                        ForEach(steps.steps) { step in
                            // A stopped set-up runs no step: a step the workspace still says runs shows as waiting (#9893).
                            let shown = stopped != nil && step.state == .running ? Self.halted(step) : step
                            TimelineView(.periodic(from: .now, by: 1)) { context in stepRow(shown, now: context.date) }
                        }
                    }
                }
                .formStyle(.grouped)
                .frame(minHeight: 280)
                if failed != nil {
                    Text(Words.rerunNote(op.name, made: Words.made(op))).appText(.fine).foregroundStyle(.secondary)
                } else if stopped == nil {
                    Text(Words.closeNote).appText(.fine).foregroundStyle(.secondary)
                }
            }
        } actions: {
            if ready {
                Button(Words.done) { close() }.buttonStyle(.paper)
                if let host = joined(op)?.id {
                    Button(Words.showMachine) {
                        model.machinePage = host
                        model.bringMainWindowForward(opening: openWindow)
                        close()
                    }
                        .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                }
            } else if failed != nil || op.state == "failed" {
                Button(Words.close) { close() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
                Button(Words.rerun) { rerun(op) }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(sending).paperBusy(sending, verb: Words.starting)
            } else {
                Button(Words.close) { close() }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
            }
        } link: {
            if ready {
                Button(Words.addAnother) { again() }.buttonStyle(.paper)
            } else if stopped == nil, failed == nil {
                Button(Words.cancelSetup) { cancelling = true }.paperLink().disabled(sending)
            } else if let page = Words.workspacePage(deployment, owner: coder?.username, name: op.name) {
                Link(Words.openInCoder(op.name), destination: page)
            }
        }
        .task(id: op.id) { await follow() }
        .heldAlert(Words.cancelTitle(op.name), isPresented: $cancelling) {
            if Words.isLooking(op), op.workspaceId == nil {
                Button("Stop Looking", role: .destructive) { cancel(op, abandon: true) }
            } else {
                Button(Words.stopAndKeep(op.name)) { cancel(op, abandon: false) }
            }
            Button(Words.continueSetup, role: .cancel) {}
            if Words.made(op), let page = Words.workspacePage(deployment, owner: coder?.username, name: op.name) {
                Button(Words.deleteInCoder(op.name)) { NSWorkspace.shared.open(page) }
            }
        } message: {
            Text(Words.cancelMessage(op.name, deployment: deployment, made: Words.made(op)))
        }
    }

    private static func halted(_ step: DaemonAPI.MachineSetupStep) -> DaemonAPI.MachineSetupStep {
        var step = step
        step.state = .waiting
        return step
    }

    private func stepRow(_ step: DaemonAPI.MachineSetupStep, now: Date) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            let warned = MachineSetupWords.isWarned(step)
            Image(icon: warned ? MachineSetupSection<EmptyView>.warningSymbol : MachineSetupSection<EmptyView>.symbol(step.state))
                .foregroundStyle((warned ? StateTint.warning : MachineSetupSection<EmptyView>.tint(step.state)).style(or: .secondary))
                .frame(width: 18)
                .accessibilityLabel(MachineSetupSection<EmptyView>.stateWords(step.state))
            VStack(alignment: .leading, spacing: 2) {
                Text(MachineSetupWords.name(step))
                Text(MachineSetupWords.line(step, now: now))
                    .appText(.fine)
                    .foregroundStyle(step.state == .failed ? StateTint.failure.style(or: .primary) : AnyShapeStyle(.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            if let time = MachineSetupWords.time(step, now: now) {
                Text(time).monospacedDigit().foregroundStyle(.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    // MARK: Calls

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    /// The first page: the cached one at once, then Coder's, read again on the carrier.
    private func read() async {
        if options == nil, let cached = control.coderOptionsCache[provider] { show(cached) }
        reading = true
        defer { reading = false }
        switch await control.coderOptions(DaemonAPI.ProviderRequest(id: provider)) {
        case .success(let fresh):
            readFailure = nil
            readReason = nil
            show(fresh)
            if case .template(let id)? = pick { await readInputs(id) }
        case .failure(let refusal):
            readFailure = refusal.words
            readReason = refusal.reason
        }
    }

    private func show(_ fresh: DaemonAPI.ProviderOptions) {
        options = fresh
        workspaces = fresh.coder?.workspaces ?? []
        if case .workspace(let id)? = pick, !workspaces.contains(where: { $0.id == id }) { pick = nil }
        if way == nil { way = Self.firstWay(workspaces, canMake: fresh.coder?.create.allowed ?? false) }
        if pick == nil, way == .workspace, let first = workspaces.first { pick = .workspace(first.id) }
        // A set-up of this provider that has not ended: Set up shows it again.
        if case .choose = phase, let open = fresh.coder?.operations?.first(where: { Self.runs($0) }) {
            operation = open.id
            phase = .setUp(open)
        }
    }

    private static func runs(_ op: DaemonAPI.CoderOperation) -> Bool {
        Words.isLooking(op) && op.cancelRequested != true && Date().timeIntervalSince(op.updatedAt) < 6 * 3600
    }

    private func more() async {
        guard let cursor = found?.nextCursor else { return }
        reading = true
        defer { reading = false }
        if case .success(let page) = await control.coderOptions(DaemonAPI.ProviderRequest(id: provider, cursor: cursor)),
           let coder = page.coder {
            workspaces += coder.workspaces.filter { new in !workspaces.contains { $0.id == new.id } }
            options?.coder?.nextCursor = coder.nextCursor
        }
    }

    private func readInputs(_ template: String) async {
        guard inputs?.templateId != template else { return }
        readingInputs = true
        defer { readingInputs = false }
        let request = DaemonAPI.ProviderRequest(id: provider, organization: found?.organization, template: template)
        if case .success(let page) = await control.coderOptions(request) {
            inputs = page.coder?.template
            values = [:]
        }
    }

    private func make(_ template: String) {
        let chosen = found?.templates?.first { $0.id == template }
        let parameters = (inputs?.parameters ?? []).filter(\.supported).compactMap { parameter -> DaemonAPI.CoderParameterValue? in
            guard let value = values[parameter.name] ?? parameter.defaultValue, !value.isEmpty else { return nil }
            return DaemonAPI.CoderParameterValue(name: parameter.name, value: value)
        }
        let choice = DaemonAPI.CoderChoice(choice: "template", organizationId: chosen?.organizationId, templateId: template,
                                           templateVersionId: inputs?.versionId, parameters: parameters.isEmpty ? nil : parameters)
        let typed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        send(choice, name: typed.isEmpty ? options?.name ?? "agents" : typed)
    }

    private func send(_ choice: DaemonAPI.CoderChoice, name: String) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let request = DaemonAPI.ProviderCreate(id: provider, name: name, projects: projectsToPull, operation: operation, coder: choice)
            switch await control.coderCreate(request) {
            case .success(let made):
                phase = .setUp(made.operation ?? DaemonAPI.CoderOperation(id: operation, provider: provider, choice: choice.choice,
                                                                          name: made.workspace.name, state: "selected"))
            case .failure(let refusal):
                sendFailure = refusal.words
            }
        }
    }

    /// Re-run (#9831): providers/create with the same operation: the same workspace, a new set-up.
    private func rerun(_ op: DaemonAPI.CoderOperation) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let choice = DaemonAPI.CoderChoice(choice: op.choice, workspaceId: op.choice == "existing" ? op.workspaceId : nil,
                                               organizationId: op.organizationId, templateId: op.templateId,
                                               templateVersionId: op.templateVersionId)
            let request = DaemonAPI.ProviderCreate(id: provider, name: op.name, projects: projectsToPull, operation: op.id, coder: choice)
            switch await control.coderCreate(request) {
            case .success(let made): if let now = made.operation { phase = .setUp(now) }
            case .failure(let refusal): sendFailure = refusal.words
            }
        }
    }

    private func cancel(_ op: DaemonAPI.CoderOperation, abandon: Bool) {
        sending = true
        Task {
            defer { sending = false }
            switch await control.coderCancel(DaemonAPI.CoderCancel(operation: op.id, abandon: abandon ? true : nil)) {
            case .success(let now): phase = .setUp(now)
            case .failure(let refusal): sendFailure = refusal.words
            }
        }
    }

    /// Add Another Workspace: Choose a machine again, with a new operation.
    private func again() {
        operation = Words.newOperation()
        pick = nil
        way = nil
        inputs = nil
        name = ""
        sendFailure = nil
        phase = .choose
    }

    /// While Set up shows: the machines and the providers every 3 s, and the operation while its
    /// create's outcome is not known.
    private func follow() async {
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(3))
            guard case .setUp(let op) = phase, !Task.isCancelled else { return }
            await control.refresh()
            if Words.isLooking(op) || op.workspaceId == nil || op.setupId == nil,
               case .success(let fresh) = await control.coderOptions(DaemonAPI.ProviderRequest(id: provider)),
               let now = fresh.coder?.operations?.first(where: { $0.id == op.id }), case .setUp = phase {
                phase = .setUp(now)
            }
            if let steps = setup(op), MachineSetupWords.isReady(steps) { return }
        }
    }
}
