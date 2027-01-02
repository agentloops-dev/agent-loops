import AgentsKitCore
import SwiftUI

/// Machines across the projects in the new main window, in the Mail layout (#10402): a list of
/// machines beside the picked machine's page. It lists every machine, whatever the toolbar's
/// project filter (#10619).
struct MainWindowMachines: View {
    /// Whether a machine needs the person: set-up failed, or a need card (an ask to join, a sign-in, a low disk).
    static func needsYou(_ model: AppModel, _ host: MachineRef) -> Bool {
        model.need(of: host) != nil || model.machineShownStatus(host).kind == .failed
    }

    @Environment(AppModel.self) private var model
    @Binding var find: String
    @Binding var machine: MachineRef?
    @State private var addControl: ControlSettingsModel?

    var body: some View {
        MainWindowMachineList(find: $find, machine: $machine)
            .toolbar {
                ToolbarItem {
                    TextField("Find machines", text: $find).mailFindField()
                }
                .paperToolbarBackground()
                ToolbarItem {
                    Button { addMachine() } label: {
                        Label { Text("Add Machine…") } icon: { Image(toolbarIcon: "plus") }
                    }
                    .paperToolbarButton()
                    .help(Text("Add Machine…"))
                    .disabled(ControlConfig.endpoint == nil)
                }
                .paperToolbarBackground()
            }
            .sheet(isPresented: Binding(get: { addControl != nil }, set: { if !$0 { addControl = nil } })) {
                if let addControl {
                    AddMachineSheet(control: addControl)
                        .task { await addControl.start() }
                        .onDisappear { addControl.stop() }
                        .paperSheet()
                }
            }
    }

    private func addMachine() {
        guard let endpoint = ControlConfig.endpoint else { return }
        addControl = ControlSettingsModel(endpoint: endpoint)
    }
}

private struct MainWindowMachineList: View {
    @Environment(AppModel.self) private var model
    @Binding var find: String
    @Binding var machine: MachineRef?

    @State private var otherMachines: [DaemonAPI.ControlMachine] = []
    @State private var problem: String?
    @State private var retry = 0
    @Environment(\.mailRefreshes) private var refreshes
    /// The right-click menu's questions (#10714): Delete…, Remove…, and Stop while sessions work there.
    @State private var deleting: DaemonAPI.ControlMachine?
    /// What Delete loses: the worktrees on it with work not pushed (#3979), asked as it opens.
    @State private var deleteWork: DaemonAPI.StartedMachinePreview?
    @State private var askingWork = false
    @State private var removing: DaemonAPI.ControlMachine?
    @State private var stopping: Stopping?

    private struct Stopping {
        let machine: DaemonAPI.ControlMachine
        let names: [String]
    }

    private var known: [DaemonAPI.ControlMachine] { model.controlPlaneHosts ?? [] }

    var body: some View {
        let knownIDs = Set(known.map(\.id))
        let hasMore = (model.controlPlaneMachineTotal ?? 0) > known.count
        let groups = model.allProjectGroups
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let listed = MachineListChoice.machinesPage(known + (hasMore ? otherMachines.filter { !knownIDs.contains($0.id) } : []))
        let shown = rows(listed, groups: groups, query: query)
        MailListPage(rows: shown,
                     problem: problem.map { "Could not read machines. \($0)" },
                     isReading: model.controlPlaneHosts == nil,
                     emptyTitle: query.isEmpty ? "No machines" : "No machines match",
                     emptyLine: query.isEmpty ? "Add a machine with +." : "Clear the search.",
                     selection: $machine,
                     menu: { host in
                         // A row with nothing to offer (This Mac, a pool's machine) has no menu.
                         guard let row = listed.first(where: { $0.id == host }) else { return nil }
                         let actions = MachineRowActions.of(row, isThisMac: host == .mac)
                         guard actions.start || actions.stop || actions.delete || actions.remove else { return nil }
                         return AnyView(menu(row))
                     }) { host in
            MachineDestination(host: host)
        }
        .heldAlert("Delete \(deleting?.name ?? "")?", isPresented: present($deleting), presenting: deleting) { row in
            Button("Delete", role: .destructive) { Task { await model.deleteMachine(row.id) } }
            Button("Cancel", role: .cancel) {}
        } message: { row in
            Text(MachineRowActions.deleteMessage(row, sessions: sessions(on: row.id), preview: deleteWork, asking: askingWork))
        }
        .heldAlert("Remove \(removing?.name ?? "")?", isPresented: present($removing), presenting: removing) { row in
            Button("Remove", role: .destructive) { Task { await model.removeMachine(row.id) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("It stops connecting, and every window and device stops seeing it. Its agents are left running where they are.")
        }
        .heldAlert("Stop \(stopping?.machine.name ?? "")?", isPresented: present($stopping), presenting: stopping) { stop in
            Button("Stop") { Task { _ = await model.stopHost(stop.machine.id, confirmed: true) } }
            Button("Cancel", role: .cancel) {}
        } message: { stop in
            Text("\(ListFormatter.localizedString(byJoining: stop.names)) \(stop.names.count == 1 ? "is" : "are") working there. Stopping the machine stops them.")
        }
        // A machine that the find leaves out is let go. The project filter leaves none out (#10619).
        .onChange(of: shown.map(\.id)) { _, ids in
            if let picked = machine, !ids.contains(picked) { machine = nil }
        }
        .task(id: OverflowKey(ids: knownIDs, total: model.controlPlaneMachineTotal, retry: retry, refreshes: refreshes)) {
            if hasMore {
                await readOtherMachines(excluding: knownIDs)
            } else {
                otherMachines = []
                problem = nil
            }
        }
    }

    /// A machine's right-click menu (#10714), as the Remote's long press: what `MachineRowActions` allows.
    @ViewBuilder
    private func menu(_ row: DaemonAPI.ControlMachine) -> some View {
        let actions = MachineRowActions.of(row, isThisMac: row.id == .mac)
        if actions.start {
            Button("Start", icon: "play") { Task { await model.startHost(row.id) } }
                .disabled(model.hostsBeingStarted.contains(row.id))
        } else if actions.stop {
            Button("Stop", icon: "stop") {
                Task {
                    // Stop asks only when sessions run there: the control plane says who.
                    if let names = await model.stopHost(row.id) { stopping = Stopping(machine: row, names: names) }
                }
            }
        }
        if actions.delete {
            Divider()
            Button("Delete \(row.name)…", icon: "trash", role: .destructive) { askDelete(row) }
        } else if actions.remove {
            Divider()
            Button("Remove \(row.name)…", icon: "minus.circle") { removing = row }
        }
    }

    /// Delete asks at once, and the machine is asked meanwhile which worktrees have work not pushed.
    private func askDelete(_ row: DaemonAPI.ControlMachine) {
        deleteWork = nil
        askingWork = true
        deleting = row
        Task {
            deleteWork = await model.deletePreview(row.id)
            askingWork = false
        }
    }

    private func sessions(on host: MachineRef) -> Int {
        model.work.agents.filter { $0.host == host }.count
    }

    private func present<T>(_ value: Binding<T?>) -> Binding<Bool> {
        Binding(get: { value.wrappedValue != nil }, set: { if !$0 { value.wrappedValue = nil } })
    }

    private struct OverflowKey: Equatable {
        let ids: Set<MachineRef>
        let total: Int?
        let retry: Int
        let refreshes: Int
    }

    /// The window keeps the first page live. Read the whole list when machines fall outside it.
    private func readOtherMachines(excluding knownIDs: Set<MachineRef>) async {
        guard let control = model.controlRequests else { return }
        do {
            var cursor: String?
            var extra: [MachineRef: DaemonAPI.ControlMachine] = [:]
            repeat {
                let page = try await control.call(DaemonAPI.Method.hostsList,
                                                  DaemonAPI.MachineListQuery(limit: 200, cursor: cursor),
                                                  returning: DaemonAPI.MachineList.self)
                try Task.checkCancellation()
                for machine in page.machines where !knownIDs.contains(machine.id) {
                    extra[machine.id] = machine
                }
                cursor = page.next
            } while cursor != nil
            otherMachines = Array(extra.values)
            problem = nil
        } catch let error as JSONRPCError {
            if !Task.isCancelled { problem = HostProblem.controlRefusal(error) }
        } catch {
            if !Task.isCancelled { problem = "The control plane cannot be reached." }
        }
    }

    private func rows(_ machines: [DaemonAPI.ControlMachine],
                      groups: [SidebarProjects.Group], query: String) -> [MailListRow<MachineRef>] {
        var projects: [MachineRef: Set<String>] = [:]
        for group in groups {
            guard let name = model.projectWindowName(ProjectWindowKey(group.main)) else { continue }
            for folder in group.folders {
                projects[folder.key.host, default: []].insert(name)
            }
        }
        return machines.compactMap { machine in
            let host = machine.id
            let status = model.machineShownStatus(host)
            let needsYou = MainWindowMachines.needsYou(model, host)
            let controlOnly = ControlPlaneMachine.controlOnly(machine)
            let name = host == .mac ? "This Mac" : controlOnly ? ControlPlaneMachine.title(machine, among: machines) : machine.name
            let os = MachineListChoice.osTitle(machine.os ?? "unknown")
            let place = [os, machine.arch, machine.provider.map(MachineListChoice.providerTitle) ?? machine.workspace?.providerName]
                .compactMap { $0 }.joined(separator: " · ")
            let counts = model.work.sessionCounts(on: host)
            let count = (projects[host] ?? []).count
            let usual = "\(counts.working) working · \(count) \(count == 1 ? "project" : "projects")"
            // A warm pool's machine says its pool instead of its work (#10625).
            let problem = machine.warmPool != nil || status.kind == .failed || status.kind == .stuck ? status.text : nil
            let preview = controlOnly ? ControlPlaneMachine.rowLine : problem ?? usual
            guard query.isEmpty || [name, place].contains(where: { $0.localizedStandardContains(query) }) else { return nil }
            return MailListRow(id: host, dot: needsYou ? .warning : nil, name: name,
                               trailing: ControlPlaneMachine.stateWords(machine, controlAway: model.controlPlaneAway), line2: place, preview: preview)
        }
    }
}
