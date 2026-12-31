import AgentsKitCore
import AppKit
import SwiftUI

/// The guided AWS EC2 set-up's sheet (#7802, epic #7792 W2–W5): Connect, then Choose a
/// machine, then Set up, in one sheet. Add a Provider ▸ AWS EC2 Instances opens it at Connect;
/// Reconnect… and Use a Role… on the card open it at Connect for that provider; New Machine…
/// on a guided AWS provider opens it at Choose a machine.
struct AWSSetupSheet: View {
    enum Start {
        case connect(reconnecting: DaemonAPI.ProviderSummary?)
        case choose(ProviderID)
    }

    let control: ControlSettingsModel
    @State var step: Start
    var back: (() -> Void)?
    /// Use an Access Key…: the manual form, for an account that does not permit roles.
    var manual: (() -> Void)?
    var close: () -> Void

    var body: some View {
        switch step {
        case .connect(let reconnecting):
            AWSConnect(control: control, reconnecting: reconnecting, back: back, manual: manual, cancel: close) { added in
                if let added { step = .choose(added) } else { close() }
            }
        case .choose(let id):
            AWSNewMachine(control: control, provider: id, close: close) { step = .connect(reconnecting: $0) }
        }
    }
}

/// Step 1, Connect (W2, W2b, W2c): the machine that keeps the connection first, because its
/// source (instance profile or IAM user) decides the trust policy; then the account, region and
/// tag. Continue reserves the attempt (no AWS call) and shows the admin's IAM steps; Check Role
/// has the carrier take the role and check it, and a pass commits the provider. The window
/// never keeps a credential: an IAM user's key goes once to the carrier and its fields clear.
struct AWSConnect: View {
    typealias Words = AWSSetupWords
    let control: ControlSettingsModel
    /// The provider to connect again, or the manual one to convert in place.
    var reconnecting: DaemonAPI.ProviderSummary?
    var back: (() -> Void)?
    var manual: (() -> Void)?
    var cancel: () -> Void
    /// Connected: the provider committed.
    var done: (ProviderID?) -> Void

    @State private var carrier: MachineRef?
    @State private var account = ""
    @State private var regions: [String] = []
    @State private var region = "us-east-1"
    @State private var tagKey = Words.defaultTag
    @State private var tagValue = ""
    @State private var sshUser = Words.defaultUser
    @State private var attempt: DaemonAPI.ProviderAWSAttempt?
    @State private var roleArn = ""
    @State private var accessKeyID = ""
    @State private var secretAccessKey = ""
    @State private var usesManual = false
    @State private var working = false
    @State private var checking = false
    @State private var failure: String?

    var body: some View {
        PaperSheet(title: reconnecting == nil ? "Add AWS EC2 Instances" : "Connect \(reconnecting?.name ?? "AWS") with a Role",
                   note: .failure(ifAny: failure), busy: working) {
            header
            Form {
                Section {
                    if asksKeeper { keeper }
                    scopeFields
                }
                if let attempt {
                    if attempt.needsSourceKey {
                        Section { userKeySection(attempt) }
                    } else {
                        Section { handoff(attempt) }
                    }
                    if checking || attempt.checks?.isEmpty == false || attempt.reason != nil {
                        Section("Check") { checkSection(attempt) }
                    }
                } else if reconnecting == nil, manual != nil {
                    Section { manualSection }
                }
            }
            .formStyle(.grouped)
            .frame(minHeight: 360, idealHeight: 620)
        } actions: {
            Button("Cancel") { cancel() }.keyboardShortcut(.cancelAction).buttonStyle(.paper)
            primary
        } link: {
            if let back, attempt == nil { Button("Back") { back() }.buttonStyle(.paper).disabled(working) }
            if attempt != nil { Button("Change…") { change() }.paperLink().disabled(working) }
        }
        .frame(width: Paper.SheetWidth.regular)
        .task { await begin() }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 10) {
            // Decorative: the kind's name is beside it.
            Image(icon: AddProviderSheet.Kind.aws.symbol).glyph(size: 17).foregroundStyle(.secondary)
                .frame(width: 24).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(AddProviderSheet.Kind.aws.title).fontWeight(.semibold)
                Text(Words.intro).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text("Step 1 of 3 · \(Words.steps[0])").appText(.fine).foregroundStyle(.secondary)
            }
            Spacer()
            Link("How it works", destination: AddProviderSheet.Kind.aws.docs).appText(.supporting)
        }
    }

    // MARK: The carrier and the scope

    private var keeper: some View {
        CarrierKeeper(control: control, carrier: $carrier, title: Words.keeps, help: Words.keepsHelp,
                      disabled: working || attempt != nil) {
            SheetNote(tone: .attention, text: Words.noMachine, reservesSpace: false)
        }
    }

    @ViewBuilder
    private var scopeFields: some View {
        let locked = working || attempt != nil
        LabeledContent(Words.account) {
            VStack(alignment: .leading, spacing: 3) {
                TextField(Words.account, text: $account, prompt: Text(verbatim: Words.accountPrompt)).labelsHidden()
                Text(Words.accountHelp).appText(.fine).foregroundStyle(.secondary)
            }
        }
        .disabled(locked)
        LabeledContent(Words.region) {
            if regions.isEmpty {
                TextField(Words.region, text: $region).labelsHidden()
            } else {
                Picker(Words.region, selection: $region) {
                    ForEach(regions, id: \.self) { Text(verbatim: $0).tag($0) }
                }
                .labelsHidden()
            }
        }
        .disabled(locked)
        LabeledContent(Words.tagKey) {
            VStack(alignment: .leading, spacing: 3) {
                HStack {
                    TextField(Words.tagKey, text: $tagKey).labelsHidden()
                    Text(verbatim: "=").foregroundStyle(.secondary)
                    TextField(Words.tagValue, text: $tagValue, prompt: Text(Words.tagValuePrompt)).labelsHidden()
                        .accessibilityLabel(Words.tagValue)
                }
                Text(Words.tagHelp).appText(.fine).foregroundStyle(.secondary)
            }
        }
        .disabled(locked)
        LabeledContent(Words.sshUser) { TextField(Words.sshUser, text: $sshUser).labelsHidden() }
            .disabled(locked)
    }

    // MARK: W2b the admin hand-off

    @ViewBuilder
    private func handoff(_ attempt: DaemonAPI.ProviderAWSAttempt) -> some View {
        let steps = attempt.instructions
        VStack(alignment: .leading, spacing: 6) {
            SheetNote(tone: .attention, text: Words.adminTitle(attempt), reservesSpace: false)
            Text(Words.sourceLine(attempt)).appText(.supporting).fixedSize(horizontal: false, vertical: true)
            if attempt.sourceKeyGiven == true {
                Text(Words.keyKept(attempt.machineName)).appText(.fine).foregroundStyle(.secondary)
            }
        }
        codeLine(Words.roleName, steps.roleName)
        codeLine(Words.externalID, attempt.externalId)
        if let principal = attempt.sourcePrincipal { codeLine(Words.trustedEntity, principal) }
        if let trust = steps.trustPolicy { codeBlock(Words.trustPolicy, trust) }
        codeBlock(Words.permissionsPolicy, steps.permissionsPolicy)
        codeBlock(Words.sourcePolicy, steps.sourcePolicy, help: Words.sourcePolicyHelp)
        HStack {
            if let console = URL(string: steps.consoleUrl) { Link(Words.openConsole, destination: console) }
            Spacer()
            Button(Words.copyAll) { copy(Words.adminSteps(attempt)) }.buttonStyle(.paper)
        }
        LabeledContent(Words.roleARN) {
            VStack(alignment: .leading, spacing: 3) {
                TextField(Words.roleARN, text: $roleArn, prompt: Text(verbatim: Words.roleARNPrompt)).labelsHidden()
                    .disabled(working)
                    .onSubmit { check() }
                Text(Words.roleARNHelp).appText(.fine).foregroundStyle(.secondary)
            }
        }
        TimelineView(.periodic(from: .now, by: 30)) { context in
            Text(Words.expiresLine(attempt, now: context.date)).appText(.fine).foregroundStyle(.secondary)
        }
    }

    /// W2b, a carrier outside AWS: the IAM user's key, once.
    @ViewBuilder
    private func userKeySection(_ attempt: DaemonAPI.ProviderAWSAttempt) -> some View {
        Text(Words.userKeyLead(attempt.machineName)).fixedSize(horizontal: false, vertical: true)
        codeBlock(Words.sourcePolicy, attempt.instructions.sourcePolicy, help: Words.sourcePolicyHelp)
        TextField(Words.accessKeyID, text: $accessKeyID).accessibilityLabel(Words.accessKeyID)
        SecureField(Words.secretAccessKey, text: $secretAccessKey).accessibilityLabel(Words.secretAccessKey)
    }

    @ViewBuilder
    private func checkSection(_ attempt: DaemonAPI.ProviderAWSAttempt) -> some View {
        if checking {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text(Words.checking(attempt.machineName)).foregroundStyle(.secondary)
            }
        }
        ForEach(attempt.checks ?? [], id: \.name) { each in
            let state: DaemonAPI.MachineSetupStep.State = each.state == "passed" ? .done : each.state == "failed" ? .failed : .waiting
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(icon: MachineSetupSection<EmptyView>.symbol(state))
                    .foregroundStyle(MachineSetupSection<EmptyView>.tint(state).style(or: .secondary))
                    .frame(width: 18)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(Words.checkName(each.name))
                    Text(Words.checkLine(each)).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            .accessibilityElement(children: .combine)
        }
        if !checking, let reason = attempt.reason {
            SheetNote(tone: .failure, text: Words.refusal(reason: reason, problem: attempt.problem, attempt: attempt).text,
                      reservesSpace: false)
        }
    }

    private var manualSection: some View {
        DisclosureGroup(isExpanded: $usesManual) {
            VStack(alignment: .leading, spacing: 6) {
                Text(Words.manualLead).appText(.supporting).fixedSize(horizontal: false, vertical: true)
                Button(Words.useAccessKey) { manual?() }.buttonStyle(.paper)
            }
        } label: {
            Button(Words.manualInstead) { usesManual.toggle() }.paperLink()
        }
    }

    private func codeLine(_ title: String, _ value: String) -> some View {
        LabeledContent(title) {
            HStack(alignment: .firstTextBaseline) {
                Text(verbatim: value).appText(.code).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 4)
                Button(Words.copy) { copy(value) }.buttonStyle(.paper).accessibilityLabel("\(Words.copy) \(title)")
            }
        }
    }

    private func codeBlock(_ title: String, _ value: String, help: String? = nil) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(title)
                Spacer()
                Button(Words.copy) { copy(value) }.buttonStyle(.paper).accessibilityLabel("\(Words.copy) \(title)")
            }
            Text(verbatim: value).appText(.code).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            if let help { Text(help).appText(.fine).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
        }
    }

    // MARK: The foot's primary

    @ViewBuilder
    private var primary: some View {
        if let attempt {
            let fix = attempt.reason.map { Words.refusal(reason: $0, problem: attempt.problem, attempt: attempt).fix }
            if fix == .startAgain || attempt.state == "expired" || attempt.state == "cancelled" {
                Button(Words.startAgain) { start() }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction).disabled(working)
            } else if attempt.needsSourceKey {
                Button(Words.giveKey) { giveKey() }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(working || trimmed(accessKeyID).isEmpty || secretAccessKey.isEmpty)
                    .paperBusy(working, verb: "Giving…")
            } else {
                Button(attempt.checks?.isEmpty == false ? Words.checkAgain : Words.check) { check() }
                    .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                    .disabled(working || trimmed(roleArn).isEmpty)
                    .paperBusy(checking, verb: "Checking…")
            }
        } else {
            Button(Words.continueToRole) { start() }
                .buttonStyle(.paperProminent).keyboardShortcut(.defaultAction)
                .disabled(working || Words.accountID(account) == nil || trimmed(region).isEmpty || trimmed(tagKey).isEmpty || noCarrier)
                .paperBusy(working, verb: "Starting…")
        }
    }

    private var noCarrier: Bool { keeperMachine == nil }

    /// On Reconnect, only when its carrier is offline (#10585): then it moves to the one chosen.
    private var asksKeeper: Bool { ProviderCarrier.asksKeeper(reconnecting, choices: control.carriers) }

    /// The machine it connects on: its carrier while that is online, else the one chosen.
    private var keeperMachine: MachineRef? { ProviderCarrier.keeper(reconnecting, chosen: carrier, choices: control.carriers) }

    // MARK: Calls

    private func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }

    private func begin() async {
        carrier = ProviderCarrier.start(reconnecting, choices: control.carriers)
        if let aws = reconnecting?.aws {
            account = aws.account
            region = aws.region
            tagKey = aws.tagKey
            tagValue = aws.tagValue ?? ""
            sshUser = aws.sshUser ?? Words.defaultUser
            roleArn = aws.roleArn
        }
        regions = await control.awsRegions()
        if !regions.isEmpty, !regions.contains(region) { region = regions.contains("us-east-1") ? "us-east-1" : regions[0] }
    }

    /// Continue (or Start Again): reserve the attempt and show the admin's steps. The same scope
    /// gets the same pending attempt back, so closing the sheet and coming back loses nothing.
    private func start() {
        guard let id = Words.accountID(account) else { return }
        working = true
        failure = nil
        Task {
            defer { working = false }
            let value = trimmed(tagValue)
            let request = DaemonAPI.ProviderAWSConnectStart(
                machine: keeperMachine, id: reconnecting?.id, account: id, region: trimmed(region),
                tagKey: trimmed(tagKey), tagValue: value.isEmpty ? nil : value,
                sshUser: trimmed(sshUser).isEmpty ? nil : trimmed(sshUser),
                name: reconnecting == nil ? Words.providerName(account: id, region: trimmed(region)) : nil)
            switch await control.awsConnectStart(request) {
            case .success(let now):
                attempt = now
                if roleArn.isEmpty, let given = now.roleArn { roleArn = given }
            case .failure(let refusal): failure = refusal.words
            }
        }
    }

    /// Change…: fence the attempt, and edit the scope again.
    private func change() {
        guard let attempt else { return }
        working = true
        Task {
            defer { working = false }
            await control.awsConnectCancel(DaemonAPI.ProviderAWSConnectCancel(attempt: attempt.attempt, expectedRevision: attempt.revision))
            self.attempt = nil
            failure = nil
        }
    }

    private func giveKey() {
        guard let attempt else { return }
        let key = DaemonAPI.ProviderAWSSourceKey(accessKeyId: trimmed(accessKeyID), secretAccessKey: secretAccessKey)
        accessKeyID = ""
        secretAccessKey = ""
        send(DaemonAPI.ProviderAWSConnectCheck(attempt: attempt.attempt, expectedRevision: attempt.revision, sourceKey: key))
    }

    private func check() {
        guard let attempt, !trimmed(roleArn).isEmpty else { return }
        send(DaemonAPI.ProviderAWSConnectCheck(attempt: attempt.attempt, expectedRevision: attempt.revision,
                                               roleArn: trimmed(roleArn)))
    }

    private func send(_ request: DaemonAPI.ProviderAWSConnectCheck) {
        working = true
        checking = request.roleArn != nil
        failure = nil
        Task {
            defer {
                working = false
                checking = false
            }
            switch await control.awsConnectCheck(request) {
            case .success(let now):
                attempt = now
                if now.state == "validated" { done(now.provider?.id ?? reconnecting?.id) }
            case .failure(let refusal):
                let said = Words.refusal(reason: refusal.reason, problem: refusal.words, attempt: attempt)
                failure = said.text
                if said.fix == .startAgain { attempt?.reason = refusal.reason }
            }
        }
    }
}
