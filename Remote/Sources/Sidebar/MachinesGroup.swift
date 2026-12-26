import AgentsKitCore
import SwiftUI

/// New Machine's items in the + menu (#9261): New
/// Machine opens its sheet on the default provider (#4634), with the options used last; New
/// Machine on ▸ picks another when there are two or more providers (#3979). Adding a provider
/// needs its token, so that stays on the Mac and the web page: with none, there are no items.
struct NewMachineItems: View {
    @Environment(RemoteModel.self) private var model

    var body: some View {
        let providers = model.machineProviders
        if let chosen = providers.first(where: { $0.default == true }) ?? providers.first {
            if providers.count > 1 {
                Button("Add Machine (\(chosen.name))…", icon: "plus") { model.newMachine() }
                Menu("Add Machine On") {
                    ForEach(providers) { provider in
                        if provider.id == chosen.id {
                            Button(provider.name, icon: "checkmark") { model.newMachine(on: provider.id) }
                        } else {
                            Button(provider.name) { model.newMachine(on: provider.id) }
                        }
                    }
                }
            } else {
                Button("Add Machine…", icon: "plus") { model.newMachine() }
            }
        }
    }
}

/// A machine's row under Machines (#4034), as the window's (#3973) and the web page's (#3974):
/// the icon says its kind and its state (#4113), its name, and under it, in grey, the most
/// urgent thing it needs (#3764). Its sessions do not roll up into it. Swipes and the long
/// press start, stop, delete or remove it; a tap opens its page.
struct RemoteMachineRow: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let host: MachineRef
    @State private var deleting = false
    /// What Delete loses: the worktrees on it with work not pushed (#3979), asked as it opens.
    @State private var deleteWork: DaemonAPI.StartedMachinePreview?
    @State private var askingWork = false
    @State private var removing = false
    /// Stop, asked first while agents work there, with who they are.
    @State private var stoppingNames: [String] = []
    /// The machines pinned to the sidebar's group (#5286).
    @AppStorage(MachinePins.key) private var machinePins = ""
    /// Quiet rows (#9838): the list sets it; the row is the name and its dot.
    @Environment(\.paperRowDots) private var dotRows

    var body: some View {
        let name = model.machineName(host)
        let row = model.machineRow(host)
        let status = MachineSetupWords.status(row?.setup, online: !model.machineOffline(host), warmPool: row?.warmPool)
        let words = status.kind == .online
            ? model.need(of: host).map { MachineNeedWords.line($0, name: name, row: row) }
            : status.text
        let actions = MachineRowActions.of(row, isThisMac: host == .mac)
        let dot = status.dot(online: MachineDot.of(row, online: true, starting: model.hostsBeingStarted.contains(host)))
        // Offline is `cloud-off` and words in tertiary, never a red icon (#9236).
        let offline = OfflineRowWords.machineRow(status)
        Group {
            if dotRows {
                // The icon says its kind, the word at the right says its state (#10371, redesign #10358).
                let sessions = model.work.agents.filter { $0.host == host }.count
                let line = ControlPlaneMachine.controlOnly(row) ? ControlPlaneMachine.rowLine
                    : status.kind == .online
                    ? (words ?? (sessions == 0 ? "No sessions" : sessions == 1 ? "1 session" : "\(sessions) sessions"))
                    : nil
                RemoteItemRow(name, icon: host == .mac ? "desktopcomputer" : "server.rack", detail: line,
                              state: Self.state(status, needsYou: model.need(of: host) != nil || model.diskWarns(host)))
            } else {
                fullRow(name: name, words: words, offline: offline, dot: dot, row: row)
            }
        }
        .accessibilityHint("Opens \(name)’s page: its CPU, memory, disks and runtimes")
        .swipeActions(edge: .leading) {
            if actions.start {
                Button("Start", icon: "play") { Task { await model.startHost(host) } }.tint(Paper.accent)
            } else if actions.stop {
                Button("Stop", icon: "stop") { Task { await stop() } }.tint(Paper.accent)
            }
        }
        // A full swipe never deletes: Delete and Remove ask first.
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if actions.delete {
                Button("Delete", icon: "trash") { askDelete() }.tint(StateTint.failure.color)
            } else if actions.remove {
                Button("Remove", icon: "minus.circle") { removing = true }.tint(Paper.edge)
            }
        }
        .contextMenu {
            Button("Open", icon: "arrow.up.forward.app") { model.sidebarItem = .machine(host) }
            // Pinned: after This Mac in the group, also past seven machines (#5286).
            if host != .mac {
                let pinned = MachinePins.pinned(machinePins).contains(host)
                Button(MachinePins.menuTitle(pinned: pinned), icon: pinned ? "pin.slash" : "pin") {
                    if let next = MachinePins.toggled(host, in: machinePins) {
                        machinePins = next
                    } else {
                        model.report(MachinePins.fullWords)
                    }
                }
            }
            if actions.start {
                Button("Start", icon: "play") { Task { await model.startHost(host) } }
            } else if actions.stop {
                Button("Stop", icon: "stop") { Task { await stop() } }
            }
            if actions.delete {
                Divider()
                Button("Delete \(name)…", icon: "trash", role: .destructive) { askDelete() }
            } else if actions.remove {
                Divider()
                Button("Remove \(name)…", icon: "minus.circle") { removing = true }
            }
        }
        .heldAlert("Delete \(name)?", isPresented: $deleting) {
            Button("Delete", role: .destructive) { Task { await model.deleteMachine(host) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            if let row {
                Text(MachineRowActions.deleteMessage(row, sessions: model.work.agents.filter { $0.host == host }.count,
                                                     preview: deleteWork, asking: askingWork))
            }
        }
        .heldAlert("Remove \(name)?", isPresented: $removing) {
            Button("Remove", role: .destructive) { Task { await model.removeMachine(host) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("It stops connecting, and every window and device stops seeing it. Its agents are left running where they are.")
        }
        .heldAlert("Stop \(name)?", isPresented: Binding(get: { !stoppingNames.isEmpty },
                                                         set: { if !$0 { stoppingNames = [] } })) {
            Button("Stop") { Task { _ = await model.stopHost(host, confirmed: true) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("\(ListFormatter.localizedString(byJoining: stoppingNames)) \(stoppingNames.count == 1 ? "is" : "are") working there. Stopping the machine stops them.")
        }
    }

    /// The state's word and tint at the right of the row.
    private static func state(_ status: MachineSetupWords.Status, needsYou: Bool) -> (words: String, tone: RemoteItemTone) {
        switch status.kind {
        case .online: needsYou ? ("Needs you", .attention) : ("Online", .ok)
        case .offline: ("Offline", .quiet)
        case .failed: (status.text, .failure)
        case .stuck: (status.text, .attention)
        case .settingUp: (status.text, .working)
        case .pooled: (status.text, .ok)
        }
    }

    /// The row without quiet rows: the icon says its kind and state, the name, the line under it.
    private func fullRow(name: String, words: String?, offline: (icon: String, words: String)?, dot: MachineDot,
                         row: DaemonAPI.ControlMachine?) -> some View {
        let status = MachineSetupWords.status(row?.setup, online: !model.machineOffline(host), warmPool: row?.warmPool)
        return HStack(alignment: .firstTextBaseline, spacing: 8) {
            if let offline {
                Image(icon: offline.icon)
                    .foregroundStyle(Paper.tertiary)
                    .frame(width: 20)
                    .accessibilityHidden(true)
            } else {
                MachineIconView(symbol: MachineIcon.symbol(isThisMac: host == .mac, row: row),
                                icon: MachineIcon.of(dot, diskLow: model.diskWarns(host), capacity: model.capacityLevel(host)))
                    .frame(width: 20)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(name).lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 1)
                    .foregroundStyle(offline == nil ? AnyShapeStyle(.primary) : AnyShapeStyle(Paper.secondary))
                if let words {
                    Text(words)
                        .appText(.fine)
                        .foregroundStyle(offline == nil ? Paper.secondary : Paper.tertiary)
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 3)
                }
            }
            Spacer(minLength: 0)
        }
        .appText(.supporting)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(name)
        .accessibilityValue(words ?? status.text)
    }

    /// Stop asks only when sessions run there: the control plane says who.
    private func stop() async {
        if let names = await model.stopHost(host) { stoppingNames = names }
    }

    /// Delete asks at once, and the machine is asked meanwhile which worktrees have work not pushed.
    private func askDelete() {
        deleteWork = nil
        askingWork = true
        deleting = true
        Task {
            deleteWork = await model.deletePreview(host)
            askingWork = false
        }
    }
}

/// A machine New Machine made that has not joined yet (#4612), as the window's
/// `MakingMachineRow` and the web page's (#4610): an amber, pulsing cloud and *Making…* while
/// the control plane waits for it; red with the reason once it gave up, when the long press
/// and a swipe left offer Delete, asked first. Nil while providers/create has not answered:
/// a row at once, named once the provider names it. A machine of the person's that never
/// joined (#4978) is grey and *Not joined*: a tap or a swipe right joins it, the line says how
/// it goes, and Delete deletes it.
struct RemoteMakingMachineRow: View {
    @Environment(RemoteModel.self) private var model
    let making: MachineMaking?
    @State private var deleting = false
    /// Quiet rows (#9838): the list sets it.
    @Environment(\.paperRowDots) private var dotRows

    var body: some View {
        let joined = making.flatMap { model.machineJoins[$0.id] }
        let name = making?.name ?? "New machine"
        let line = making?.line(joined) ?? "Making…"
        let failed = making?.failed(joined) ?? false
        let canDelete = making?.canDelete(joined) ?? false
        let hint = joined?.isJoining == true ? nil : making?.joinHint
        Group {
            if dotRows {
                // Quiet rows (#9838): the name and a dot, red once it failed, grey while it never
                // joined, else blue while it is made.
                PaperRow(name, detail: line,
                         dot: failed ? .failed : making?.joinable == true && joined == nil ? .idle : .working) {
                    MachineIconView(symbol: "cloud", icon: making?.icon(joined) ?? .busy)
                } trailing: {
                    EmptyView()
                }
            } else {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    MachineIconView(symbol: "cloud", icon: making?.icon(joined) ?? .busy)
                        .frame(width: 20)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(name).lineLimit(1)
                            .foregroundStyle(making?.joinable == true && joined == nil ? AnyShapeStyle(Paper.secondary) : AnyShapeStyle(.primary))
                        Text(line)
                            .appText(.fine)
                            .foregroundStyle(failed ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(Paper.secondary))
                            .lineLimit(3)
                    }
                    Spacer(minLength: 0)
                }
                .appText(.supporting)
            }
        }
        .contentShape(Rectangle())
        // A tap on one that never joined joins it (#4978).
        .onTapGesture { join(trust: nil) }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(name)
        .accessibilityValue(line)
        .accessibilityHint(hint ?? "")
        .accessibilityAddTraits(hint != nil ? .isButton : [])
        .accessibilityAction { join(trust: nil) }
        .accessibilityActions {
            if canDelete { Button("Delete") { deleting = true } }
        }
        // A swipe to the right joins it, as a tap does.
        .swipeActions(edge: .leading) {
            if hint != nil {
                Button(failed ? "Join Again" : "Join", icon: "arrow.right.circle") { join(trust: nil) }.tint(Paper.accent)
            }
        }
        // A full swipe never deletes: Delete asks first.
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if canDelete {
                Button("Delete", icon: "trash") { deleting = true }.tint(StateTint.failure.color)
            }
        }
        .contextMenu {
            if hint != nil {
                Button(failed ? "Join \(name) Again" : "Join \(name)", icon: "arrow.right.circle") { join(trust: nil) }
            }
            if canDelete {
                Button("Delete \(name)…", icon: "trash", role: .destructive) { deleting = true }
            }
        }
        .heldAlert("Trust \(name)’s host key?",
                   isPresented: Binding(get: { joined?.fingerprint != nil },
                                        set: { if !$0, let making, joined?.fingerprint != nil { model.cancelJoin(making) } })) {
            Button("Trust and Join") { join(trust: joined?.fingerprint) }
            Button("Cancel", role: .cancel) { if let making { model.cancelJoin(making) } }
        } message: {
            Text("The control plane has not seen this key before: \(joined?.fingerprint ?? ""). Join only if it is \(name)’s.")
        }
        .heldAlert("Delete \(name)?", isPresented: $deleting) {
            Button("Delete", role: .destructive) {
                if let making { Task { await model.deleteWorkspace(making.provider, workspace: making.workspace) } }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(making?.deleteMessage ?? "")
        }
    }

    private func join(trust: String?) {
        guard let making, making.canJoin else { return }
        Task { await model.joinMachine(making, trust: trust) }
    }
}
