import AgentsKitCore
import AppKit
import SwiftUI

/// The sheets of a machine group (#7972, the gate 2 wireframes of #7594). Each has a title, a
/// form, a note for a refusal, and Cancel with the action, as the other sheets of Settings.
private struct MachineGroupSheetFrame<Content: View>: View {
    let title: String
    let action: String
    var role: ButtonRole?
    let enabled: Bool
    let working: Bool
    let problem: String?
    let cancel: () -> Void
    let run: () -> Void
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(title).appText(.title).fontWeight(.semibold)
            content
            HStack {
                SheetNote(text: problem)
                Spacer()
                if working { ProgressView().controlSize(.small) }
                Button("Cancel", action: cancel)
                    .buttonStyle(.paper)
                    .keyboardShortcut(.cancelAction)
                if role == .destructive {
                    // Return never removes: the destructive action is pressed on purpose.
                    Button(action, role: role, action: run)
                        .buttonStyle(.paper)
                        .tinted(.failure)
                        .disabled(!enabled || working)
                } else {
                    Button(action, role: role, action: run)
                        .buttonStyle(.paperProminent)
                        .keyboardShortcut(.defaultAction)
                        .disabled(!enabled || working)
                }
            }
        }
        .padding(28)
        .frame(width: 520)
    }
}

/// The environment picker, with no default: the person picks one (data model §1).
private struct EnvironmentPicker: View {
    @Binding var environment: DaemonAPI.MachineEnvironment?

    var body: some View {
        Picker("Environment", selection: $environment) {
            Text(MachineGroupWords.choose).tag(DaemonAPI.MachineEnvironment?.none)
            ForEach(DaemonAPI.MachineEnvironment.allCases, id: \.self) { environment in
                Text(MachineGroupWords.title(environment)).tag(Optional(environment))
            }
        }
    }
}

/// Discover Groups… (board "Discover · Required environment"): the provider's autoscale pools,
/// read live, a pool, its environment (required) and a name. A registered pool can't be picked.
struct RegisterMachineGroupSheet: View {
    let groups: MachineGroupsModel
    let provider: DaemonAPI.ProviderSummary
    /// The new group's ID, or nil on Cancel.
    let done: (String?) -> Void

    @State private var discovery: DaemonAPI.MachineGroupDiscovery?
    @State private var readAt: Date?
    @State private var pool: String?
    @State private var environment: DaemonAPI.MachineEnvironment?
    @State private var name = ""
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        MachineGroupSheetFrame(title: "Register a machine group", action: "Register Group",
                               enabled: pool != nil && environment != nil && MachineGroupWords.nameProblem(name) == nil,
                               working: working, problem: problem, cancel: { done(nil) }, run: register) {
            HStack(spacing: 8) {
                Text("Autoscale pools from \(provider.name).").appText(.supporting)
                if let readAt { LastUpdateText(read: readAt) }
            }
            if let discovery {
                Form {
                    Picker("Pool", selection: $pool) {
                        Text("Choose a pool").tag(String?.none)
                        ForEach(discovery.groups, id: \.id) { pool in
                            Text(MachineGroupWords.poolChoice(pool)).tag(Optional(pool.id))
                                .selectionDisabled(pool.registered)
                        }
                    }
                    EnvironmentPicker(environment: $environment)
                    TextField("Name (optional)", text: $name,
                              prompt: Text(discovery.groups.first { $0.id == pool }?.name ?? "The pool’s name"))
                }
                .formStyle(.grouped)
                .disabled(working)
                if discovery.groups.isEmpty {
                    Text("\(provider.name) lists no autoscale pools.").appText(.supporting).foregroundStyle(.secondary)
                }
                if let more = MachineGroupWords.discoveryMore(discovery.more) {
                    Text(more).appText(.fine).foregroundStyle(.secondary)
                }
                Text(MachineGroupWords.registerNote).appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            } else if problem == nil {
                ProgressView().controlSize(.small)
            }
        }
        .task { await read() }
    }

    private func read() async {
        switch await groups.discover(provider.id) {
        case .success(let found):
            discovery = found
            readAt = Date()
            problem = nil
        case .failure(let refusal):
            problem = refusal.message
        }
    }

    private func register() {
        guard let pool, let environment else { return }
        working = true
        Task {
            let trimmed = name.trimmingCharacters(in: .whitespaces)
            let result = await groups.register(.init(provider: provider.id, providerGroup: pool, environment: environment,
                                                     name: trimmed.isEmpty ? nil : trimmed))
            working = false
            switch result {
            case .success(let id): done(id)
            case .failure(let refusal): problem = refusal.message
            }
        }
    }
}

/// Approve Install… (board "Install · Owner approval"): the ssh user and port, whether new
/// members get it too, and what the approval covers. The owner's approval is each member's.
struct ApproveMachineGroupInstallSheet: View {
    let groups: MachineGroupsModel
    let group: DaemonAPI.MachineGroupFields
    let provider: String
    let carrier: String
    /// The carrying machine's ssh public key, which the pool template must let in (#8093).
    let publicKey: String?
    let members: Int
    let close: () -> Void

    @State private var user = ""
    @State private var port = ""
    @State private var newMembers = true
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        MachineGroupSheetFrame(title: MachineGroupWords.approvalTitle(), action: "Approve Install",
                               enabled: MachineGroupWords.sshProblem(user: user, port: port) == nil,
                               working: working, problem: problem, cancel: close, run: approve) {
            Text(MachineGroupWords.approvalHeader(group, provider: provider)).fontWeight(.semibold)
            Text(MachineGroupWords.approvalCount(members)).appText(.supporting)
            Form {
                TextField("SSH user", text: $user, prompt: Text("loops"))
                TextField("SSH port (optional)", text: $port, prompt: Text("22"))
                Toggle("Install on new members", isOn: $newMembers)
                    .toggleStyle(.switch)
                    .accessibilityLabel("Install on new members")
            }
            .formStyle(.grouped)
            .disabled(working)
            if !user.isEmpty || !port.isEmpty, let why = MachineGroupWords.sshProblem(user: user, port: port) {
                FieldNote(text: why)
            }
            Text(MachineGroupWords.approvalNote(carrier: carrier, user: user, environment: group.environment))
                .appText(.supporting).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let publicKey, !publicKey.isEmpty {
                Text(MachineGroupWords.keyNote(carrier: carrier))
                    .appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text(publicKey).appText(.fine).monospaced()
                        .lineLimit(2).truncationMode(.middle)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button(MachineGroupWords.copyPublicKey) { copy(publicKey) }
                        .buttonStyle(.paper).appText(.fine)
                }
            } else {
                Text(MachineGroupWords.keyMissingNote(carrier: carrier))
                    .appText(.supporting).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func copy(_ key: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(key, forType: .string)
    }

    private func approve() {
        working = true
        Task {
            problem = await groups.approveInstall(group.id, user: user.trimmingCharacters(in: .whitespaces),
                                                  port: Int(port.trimmingCharacters(in: .whitespaces)), newMembers: newMembers)
            working = false
            if problem == nil { close() }
        }
    }
}

/// Environment… (boards "Environment · Session impact" and "Failed optimistic update"): a new
/// environment for the group and all its machines. When sessions run there, the control plane
/// says how many, and the sheet asks again before they stop. A group that changed since it was
/// read is put back, and its page says so.
struct ChangeMachineGroupEnvironmentSheet: View {
    let groups: MachineGroupsModel
    let group: DaemonAPI.MachineGroupFields
    let close: () -> Void

    @State private var environment: DaemonAPI.MachineEnvironment?
    @State private var running: Int?
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        MachineGroupSheetFrame(title: running == nil ? "Change environment" : "Change environment?",
                               action: "Change Environment",
                               enabled: environment != nil && environment != group.environment,
                               working: working, problem: problem, cancel: close, run: change) {
            Form { EnvironmentPicker(environment: $environment) }
                .formStyle(.grouped)
                .disabled(working)
                .onChange(of: environment) { running = nil }
            Text(MachineGroupWords.environmentNow(group.environment)).appText(.supporting)
            if let running {
                PaneBanner(tone: .attention, MachineGroupWords.runningStop(running),
                           detail: MachineGroupWords.allowedLine())
            }
            Text("Allowed environments come from the effective session policy.")
                .appText(.supporting).foregroundStyle(.secondary)
        }
        .onAppear { environment = group.environment }
    }

    private func change() {
        guard let environment else { return }
        working = true
        Task {
            let outcome = await groups.setEnvironment(group.id, to: environment, confirm: running != nil)
            working = false
            switch outcome {
            case .changed, .conflict: close()
            case .running(let count): running = count
            case .refused(let why): problem = why
            }
        }
    }
}

/// Remove Group… (board "Group · Remove"): Agent Loops stops listing the group; its machines
/// stay, with their environment, unless the person removes them too.
struct RemoveMachineGroupSheet: View {
    let groups: MachineGroupsModel
    let group: DaemonAPI.MachineGroupFields
    let provider: String
    let machines: Int
    /// Whether the group was removed.
    let done: (Bool) -> Void

    @State private var removeMachines = false
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        MachineGroupSheetFrame(title: MachineGroupWords.removeTitle(group.name), action: "Remove Group", role: .destructive,
                               enabled: true, working: working, problem: problem, cancel: { done(false) }, run: remove) {
            Text(MachineGroupWords.removeNote(machines: machines, environment: group.environment))
                .fixedSize(horizontal: false, vertical: true)
            if machines > 0 {
                Toggle(MachineGroupWords.removeMachines(machines), isOn: $removeMachines)
                    .toggleStyle(.switch)
                    .accessibilityLabel(MachineGroupWords.removeMachines(machines))
            }
            Text(MachineGroupWords.removeProvider(provider)).appText(.supporting).foregroundStyle(.secondary)
        }
    }

    private func remove() {
        working = true
        Task {
            problem = await groups.remove(group.id, removeMachines: removeMachines)
            working = false
            if problem == nil { done(true) }
        }
    }
}

/// View Scaling History… (board "Group · Scaling history"): the pool's events, read live from
/// the provider when the sheet opens, a page at a time.
struct MachineGroupHistorySheet: View {
    let groups: MachineGroupsModel
    let group: DaemonAPI.MachineGroupFields
    let provider: String
    let close: () -> Void

    @State private var events: [DaemonAPI.MachineGroupHistoryEvent] = []
    @State private var next: String?
    @State private var read = false
    @State private var problem: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Scaling history").appText(.title).fontWeight(.semibold)
            Text("\(provider) · \(MachineGroupWords.historyNote)").appText(.supporting).foregroundStyle(.secondary)
            ScrollView {
                ControlCard {
                    if events.isEmpty {
                        Text(read ? "\(provider) has no scaling events for this pool." : "Loading…")
                            .appText(.supporting).foregroundStyle(.secondary)
                            .padding(16)
                    }
                    ForEach(Array(events.enumerated()), id: \.offset) { index, event in
                        if index > 0 { Divider() }
                        ControlRow(dot: .none, title: MachineGroupWords.historyTitle(event),
                                   detail: "\(event.at.formatted(date: .abbreviated, time: .shortened)) · \(MachineGroupWords.providerState(event.state))") {
                            EmptyView()
                        }
                    }
                }
            }
            .frame(maxHeight: 360)
            HStack {
                SheetNote(text: problem)
                Spacer()
                if next != nil {
                    Button("Show More") { Task { await load(next) } }.buttonStyle(.paper)
                }
                Button("Done", action: close)
                    .buttonStyle(.paperProminent)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(28)
        .frame(width: 520)
        .task { await load(nil) }
    }

    private func load(_ cursor: String?) async {
        switch await groups.history(group.id, cursor: cursor) {
        case .success(let page):
            events += page.events
            next = page.next
            problem = nil
        case .failure(let refusal):
            problem = refusal.message
        }
        read = true
    }
}

/// Link… on a possible match (board "Member · Confirm a possible match"): a machine with the
/// member's name joins the group, with no install. Never done without this question.
struct LinkMachineGroupMemberSheet: View {
    let groups: MachineGroupsModel
    let group: DaemonAPI.MachineGroupFields
    let member: DaemonAPI.MachineGroupMember
    let matches: [DaemonAPI.ControlMachine]
    let provider: String
    let close: () -> Void

    @State private var machine: MachineRef?
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        MachineGroupSheetFrame(title: MachineGroupWords.linkTitle(), action: "Link Machine", enabled: machine != nil,
                               working: working, problem: problem, cancel: close, run: link) {
            Text(MachineGroupWords.linkNote(member: member.name, provider: provider))
                .fixedSize(horizontal: false, vertical: true)
            Form {
                Picker("Machine", selection: $machine) {
                    ForEach(matches, id: \.id) { host in
                        Text([host.name, member.address].compactMap { $0 }.joined(separator: " · ")).tag(Optional(host.id))
                    }
                }
            }
            .formStyle(.grouped)
            Text(MachineGroupWords.linkAfter(group: group.name, environment: group.environment))
                .appText(.supporting).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .onAppear { machine = matches.first?.id }
    }

    private func link() {
        guard let machine else { return }
        working = true
        Task {
            problem = await groups.link(group.id, member: member.providerID, machine: machine)
            working = false
            if problem == nil { close() }
        }
    }
}
