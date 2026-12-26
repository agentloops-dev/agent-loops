import AgentsKitCore
import SwiftUI

/// Steps 2 and 3 of the guided AWS EC2 set-up (#7802, epic #7792 W3, W4, W5): Choose a machine
/// lists the existing instances with the provider's tag, 50 to a page, from the cached page at
/// once while the carrier reads again (#9951). Rows it cannot use show why. A stopped instance
/// shows its cost before Start and Set Up. Set Up sends machines/install with the instance,
/// and then follows the set-up the control plane runs from the carrier (#9952): Start, the SSH
/// check and install, Join. An instance that is already a machine is linked, with its trust.
struct AWSNewMachine: View {
    typealias Words = AWSSetupWords
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    let control: ControlSettingsModel
    let provider: ProviderID
    var close: () -> Void
    /// Reconnect…: Connect again for this provider.
    var reconnect: (DaemonAPI.ProviderSummary) -> Void

    enum Phase: Equatable {
        case choose
        /// The set-up's operation ID (the machine it makes) and its instance.
        case setUp(String, DaemonAPI.ProviderAWSInstance)
        case linked(DaemonAPI.ProviderAWSInstance)
    }

    @State private var page: DaemonAPI.ProviderAWSInstances?
    @State private var instances: [DaemonAPI.ProviderAWSInstance] = []
    @State private var reading = false
    @State private var readFailure: String?
    @State private var readReason: String?
    @State private var pick: String?
    @State private var phase: Phase = .choose
    @State private var sending = false
    @State private var sendFailure: String?
    @State private var cancelling = false
    /// The SSH host key to verify before a link goes on (#3379).
    @State private var linkTrust: String?

    private var summary: DaemonAPI.ProviderSummary? { control.providers.first { $0.id == provider } }
    private var aws: DaemonAPI.ProviderAWS? { summary?.aws }
    private var picked: DaemonAPI.ProviderAWSInstance? { instances.first { $0.instanceId == pick } }

    var body: some View {
        Group {
            switch phase {
            case .choose: chooseSheet
            case .setUp(let operation, let instance): setUpSheet(operation, instance)
            case .linked(let instance): linkedSheet(instance)
            }
        }
        .frame(width: Paper.SheetWidth.regular)
    }

    private func header(_ step: Int) -> some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.aws.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(summary?.name ?? AddProviderSheet.Kind.aws.title).fontWeight(.semibold)
                if let aws { Text(Words.accountLine(aws)).appText(.supporting).foregroundStyle(.secondary) }
                Text(step > 2 ? "Done" : "Step \(step + 1) of 3 · \(Words.steps[step])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
        }
    }

    // MARK: W3 Choose a machine

    private var chooseSheet: some View {
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(1)
            Form {
                if let readFailure {
                    Section {
                        SheetNote(tone: .failure, text: readFailure, reservesSpace: false)
                        HStack {
                            if Words.needsReconnect(readReason), let summary {
                                Button(Words.reconnect) { reconnect(summary) }.buttonStyle(.paper)
                            }
                            Button(Words.tryAgain) { Task { await read() } }.buttonStyle(.paper)
                        }
                    }
                }
                if let page {
                    instanceSection(page)
                    if let picked { pickedSection(picked) }
                } else if readFailure == nil {
                    Section(Words.yourInstances) {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text(Words.reading(aws)).foregroundStyle(.secondary)
                        }
                        WorkPlaceholderRows(count: 2)
                    }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 320, idealHeight: 520)
        } actions: {
            Button("Cancel") { close() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            Button(Words.primary(picked)) { choose() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(sending || picked == nil)
                .paperBusy(sending, verb: "Starting…")
        } link: {
            Text(Words.makesNone).appText(.fine).foregroundStyle(.secondary)
        }
        .task { await read() }
    }

    @ViewBuilder
    private func instanceSection(_ page: DaemonAPI.ProviderAWSInstances) -> some View {
        Section {
            if instances.isEmpty, let aws {
                Text(Words.empty(aws)).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if let console = URL(string: "https://\(aws.region).console.aws.amazon.com/ec2/home?region=\(aws.region)#Instances:") {
                        Link(Words.openEC2, destination: console)
                    }
                    Button(Words.checkAgain) { Task { await read() } }.buttonStyle(.paper)
                }
            }
            ForEach(instances) { instance in row(instance) }
            if page.limited == true {
                SheetNote(tone: .attention, text: Words.limited, reservesSpace: false)
            } else if page.nextCursor != nil {
                Button(Words.more) { Task { await more() } }.paperLink().disabled(reading)
            }
        } header: {
            HStack {
                Text(Words.yourInstances)
                Spacer()
                if reading { ProgressView().controlSize(.mini) }
                LastUpdateText(read: page.fetchedAt)
            }
        }
    }

    private func row(_ instance: DaemonAPI.ProviderAWSInstance) -> some View {
        let usable = Words.unusable(instance) == nil
        let running = instance.state == "running"
        return Button { pick = instance.instanceId } label: {
            PaperRow(Words.title(instance), detail: Words.instanceLine(instance),
                     icon: instance.eligibility == "linked" ? "checkmark.circle" : running ? "circle.fill" : "circle",
                     tint: running ? StateTint.vouched.color : nil, time: nil)
                .paperRowSelected(pick == instance.instanceId)
        }
        .paperRowButton()
        .disabled(!usable || sending)
        .accessibilityAddTraits(pick == instance.instanceId ? [.isButton, .isSelected] : .isButton)
    }

    /// The chosen row: Link's line, or the cost before Start (W3).
    @ViewBuilder
    private func pickedSection(_ instance: DaemonAPI.ProviderAWSInstance) -> some View {
        if instance.eligibility == "enrolled" {
            Section { Text(Words.linkLine(instance)).appText(.supporting).fixedSize(horizontal: false, vertical: true) }
        } else if instance.state == "stopped", let aws {
            Section {
                SheetNote(tone: .attention, text: Words.startNote(instance), reservesSpace: false)
                Text(Words.cost(instance, account: aws.account)).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                Link("EC2 prices", destination: Words.pricesPage).appText(.supporting)
            }
        }
        if let linkTrust {
            Section {
                SheetNote(tone: .attention, text: Words.trustTitle(Words.title(instance)), reservesSpace: false)
                Text(Words.trustLine(linkTrust)).appText(.supporting).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: W4 Set up, W5 Done

    /// The set-up of the operation: on the provider's pending row while it joins, then on the
    /// machine once it has.
    private func setup(_ operation: String) -> DaemonAPI.MachineSetup? {
        if let host = control.hosts.first(where: { $0.id.rawValue == operation }), let setup = host.setup { return setup }
        return summary?.workspaces.first { $0.setupId == operation }?.setup
    }

    private func joined(_ operation: String) -> DaemonAPI.ControlMachine? {
        control.hosts.first { $0.id.rawValue == operation }
    }

    private func request(_ instance: DaemonAPI.ProviderAWSInstance, start: Bool) -> DaemonAPI.MachineAWSSetupRequest {
        DaemonAPI.MachineAWSSetupRequest(provider: provider, instanceId: instance.instanceId,
                                         generation: aws?.generation ?? page?.generation ?? 1, start: start ? true : nil)
    }

    @ViewBuilder
    private func setUpSheet(_ operation: String, _ instance: DaemonAPI.ProviderAWSInstance) -> some View {
        let steps = setup(operation)
        let ready = steps.map(MachineSetupWords.isReady) ?? false
        let failed = steps.flatMap(MachineSetupWords.failedStep) != nil || steps?.aws?.start?.state == .failed
        let cancelled = steps?.aws?.cancelled == true
        let fingerprint = steps?.aws?.needsTrust
        let name = Words.title(instance)
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(ready ? 3 : 2)
            if ready {
                SheetNote(tone: .success, text: Words.ready(name), reservesSpace: false)
                Text(Words.readyLine).appText(.supporting).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } else if cancelled {
                Text(Words.cancelled(name)).appText(.supporting).fixedSize(horizontal: false, vertical: true)
            } else if let fingerprint {
                SheetNote(tone: .attention, text: Words.trustTitle(name), reservesSpace: false)
                Text(Words.trustLine(fingerprint)).appText(.supporting).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let steps, !ready {
                Form {
                    Section("Set-up") {
                        if let start = steps.aws?.start {
                            startRow(start)
                        }
                        ForEach(steps.steps) { step in
                            TimelineView(.periodic(from: .now, by: 1)) { context in SetupStepRow(step: step, now: context.date) }
                        }
                    }
                }
                .formStyle(.grouped)
                .frame(minHeight: 260)
                if failed {
                    Text(Words.failedNote(name)).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                } else if !cancelled {
                    Text(Words.closeNote).appText(.fine).foregroundStyle(.secondary)
                }
            } else if steps == nil {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Starting…").foregroundStyle(.secondary)
                }
            }
        } actions: {
            if ready {
                Button(Words.done) { close() }.buttonStyle(.paper)
                if let host = joined(operation)?.id {
                    Button(Words.showMachine) { show(host) }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                }
            } else if let fingerprint, !cancelled {
                Button(Words.close) { close() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
                Button(Words.trust) { retry(operation, instance, trust: fingerprint) }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(sending).paperBusy(sending, verb: "Going on…")
            } else if failed || cancelled {
                Button(Words.close) { close() }.buttonStyle(.paper).keyboardShortcut(.cancelAction)
                Button(Words.rerun) { retry(operation, instance, trust: nil) }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(sending).paperBusy(sending, verb: "Starting…")
            } else {
                Button(Words.close) { close() }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
            }
        } link: {
            if ready {
                Button(Words.addAnother) { again() }.buttonStyle(.paper)
            } else if !cancelled, !failed {
                Button(Words.cancelSetup) { cancelling = true }.paperLink().disabled(sending)
            } else if let aws, let page = Words.instancePage(region: aws.region, instance: instance.instanceId) {
                Link(Words.openEC2, destination: page)
            }
        }
        .task(id: operation) { await follow(operation) }
        .heldAlert(Words.cancelTitle(name), isPresented: $cancelling) {
            let running = steps?.aws?.start?.state == .done || instance.state == "running"
            Button(running ? Words.keepRunning : Words.keepAsIs, role: .destructive) { cancel(operation, instance) }
            Button(Words.continueSetup, role: .cancel) {}
        } message: {
            Text(Words.cancelMessage(name, running: steps?.aws?.start?.state == .done || instance.state == "running"))
        }
    }

    private func linkedSheet(_ instance: DaemonAPI.ProviderAWSInstance) -> some View {
        PaperSheet(title: "New machine", note: .failure(ifAny: sendFailure), busy: sending) {
            header(3)
            SheetNote(tone: .success, text: Words.ready(instance.machineName ?? Words.title(instance)), reservesSpace: false)
            Text(Words.linked).appText(.supporting).foregroundStyle(.secondary)
        } actions: {
            Button(Words.done) { close() }.buttonStyle(.paper)
            if let host = instance.machine {
                Button(Words.showMachine) { show(host) }.buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
            }
        } link: {
            Button(Words.addAnother) { again() }.buttonStyle(.paper)
        }
    }

    private func startRow(_ start: DaemonAPI.MachineAWSSetupStart) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(icon: MachineSetupSection<EmptyView>.symbol(start.state))
                .foregroundStyle(MachineSetupSection<EmptyView>.tint(start.state).style(or: .secondary))
                .frame(width: 18)
                .accessibilityLabel(MachineSetupSection<EmptyView>.stateWords(start.state))
            VStack(alignment: .leading, spacing: 2) {
                Text(Words.startStep)
                Text(Words.startLine(start)).appText(.fine)
                    .foregroundStyle(start.state == .failed ? StateTint.failure.style(or: .primary) : AnyShapeStyle(.secondary))
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
        }
        .accessibilityElement(children: .combine)
    }

    // MARK: Calls

    private func show(_ host: MachineRef) {
        model.machinePage = host
        model.bringMainWindowForward(opening: openWindow)
        close()
    }

    /// The first page: the cached one at once, then the carrier's.
    private func read() async {
        if page == nil, let cached = control.awsInstancesCache[provider] { show(cached) }
        reading = true
        defer { reading = false }
        switch await control.awsInstances(DaemonAPI.ProviderAWSInstancesRequest(id: provider)) {
        case .success(let fresh):
            if let problem = Words.pageProblem(fresh, machine: summary?.machineName) {
                readFailure = problem
                readReason = fresh.reason
                if page == nil { page = fresh }
            } else {
                readFailure = nil
                readReason = nil
                show(fresh)
            }
        case .failure(let refusal):
            readFailure = refusal.words
            readReason = refusal.reason
        }
        resume()
    }

    private func show(_ fresh: DaemonAPI.ProviderAWSInstances) {
        // A page of an older connection is dropped (#9951).
        if let current = page, current.reason == nil, fresh.generation < current.generation { return }
        page = fresh
        instances = fresh.instances
        if let pick, !instances.contains(where: { $0.instanceId == pick && Words.unusable($0) == nil }) { self.pick = nil }
        if pick == nil { pick = instances.first { Words.unusable($0) == nil }?.instanceId }
    }

    /// A set-up of this provider that has not ended: Set up shows it again (W6 "after Close").
    private func resume() {
        guard case .choose = phase,
              let open = summary?.workspaces.first(where: { $0.setupId != nil && $0.joining == true }),
              let operation = open.setupId else { return }
        let instance = instances.first { $0.instanceId == open.id }
            ?? DaemonAPI.ProviderAWSInstance(instanceId: open.id, state: "running", eligibility: "eligible")
        phase = .setUp(operation, instance)
    }

    private func more() async {
        guard let cursor = page?.nextCursor else { return }
        reading = true
        defer { reading = false }
        if case .success(let next) = await control.awsInstances(DaemonAPI.ProviderAWSInstancesRequest(id: provider, cursor: cursor)),
           next.reason == nil {
            instances += next.instances.filter { new in !instances.contains { $0.instanceId == new.instanceId } }
            page?.nextCursor = next.nextCursor
            page?.limited = next.limited
        }
    }

    private func choose() {
        guard let instance = picked else { return }
        if instance.eligibility == "enrolled" { link(instance) } else { install(instance) }
    }

    private func install(_ instance: DaemonAPI.ProviderAWSInstance) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let ask = DaemonAPI.MachineAWSInstall(aws: request(instance, start: instance.state == "stopped"))
            switch await control.awsInstall(ask) {
            case .success(let made):
                if let host = made.host { phase = .setUp(host.rawValue, instance) }
            case .failure(let refusal):
                sendFailure = refusal.words
            }
        }
    }

    /// Link (W3, W4): an instance that is already one of the person's machines keeps its trust.
    private func link(_ instance: DaemonAPI.ProviderAWSInstance) {
        guard let host = instance.machine else { return }
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let fingerprint = await control.link(host, to: provider, workspace: instance.instanceId, startWhenUsed: true,
                                                 trust: linkTrust)
            if let fingerprint {
                linkTrust = fingerprint
            } else if let problem = control.problem {
                sendFailure = problem
            } else {
                linkTrust = nil
                phase = .linked(instance)
            }
        }
    }

    /// Re-run, or Trust and Go On: the same operation, from where it stopped.
    private func retry(_ operation: String, _ instance: DaemonAPI.ProviderAWSInstance, trust: String?) {
        sending = true
        sendFailure = nil
        Task {
            defer { sending = false }
            let ask = DaemonAPI.MachineSetupRetryRequest(setupId: operation,
                                                         aws: request(instance, start: instance.state == "stopped"), trust: trust)
            if case .failure(let refusal) = await control.awsRetry(ask) { sendFailure = refusal.words }
        }
    }

    private func cancel(_ operation: String, _ instance: DaemonAPI.ProviderAWSInstance) {
        sending = true
        Task {
            defer { sending = false }
            let ask = DaemonAPI.MachineCancelSetup(setupId: operation, aws: request(instance, start: false))
            if case .failure(let refusal) = await control.awsCancelSetup(ask) { sendFailure = refusal.words }
        }
    }

    /// Set Up Another Instance: Choose a machine again.
    private func again() {
        pick = nil
        sendFailure = nil
        linkTrust = nil
        phase = .choose
        Task { await read() }
    }

    /// While Set up shows: the machines and the providers every 3 s, until it is ready.
    private func follow(_ operation: String) async {
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(3))
            guard case .setUp(let now, _) = phase, now == operation, !Task.isCancelled else { return }
            await control.refresh()
            if let steps = setup(operation), MachineSetupWords.isReady(steps) { return }
        }
    }
}
