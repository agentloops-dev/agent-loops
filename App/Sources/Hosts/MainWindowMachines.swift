import AgentsKitCore
import SwiftUI

/// Machines across the projects in the new main window, in the Mail layout (#10402): a list of
/// machines beside the picked machine's page.
struct MainWindowMachines: View {
    /// Whether a machine needs the person: set-up failed, or a need card (an ask to join, a sign-in, a low disk).
    static func needsYou(_ model: AppModel, _ host: MachineRef) -> Bool {
        model.need(of: host) != nil || model.machineShownStatus(host).kind == .failed
    }

    @Environment(AppModel.self) private var model
    /// The toolbar's project filter (#10009): nil shows every machine.
    let filter: ProjectWindowKey?
    @Binding var find: String
    @Binding var machine: MachineRef?
    @State private var addControl: ControlSettingsModel?

    var body: some View {
        MainWindowMachineList(filter: filter, find: $find, machine: $machine)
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
    /// The active project filter: nil shows every machine.
    let filter: ProjectWindowKey?
    @Binding var find: String
    @Binding var machine: MachineRef?

    @State private var otherMachines: [DaemonAPI.ControlMachine] = []
    @State private var problem: String?
    @State private var retry = 0
    @Environment(\.mailRefreshes) private var refreshes

    private var known: [DaemonAPI.ControlMachine] { model.controlPlaneHosts ?? [] }

    var body: some View {
        let knownIDs = Set(known.map(\.id))
        let hasMore = (model.controlPlaneMachineTotal ?? 0) > known.count
        let groups = model.allProjectGroups
        let filterName = filter.flatMap { model.projectWindowName($0) }
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let listed = ControlPlaneMachine.listed(known + (hasMore ? otherMachines.filter { !knownIDs.contains($0.id) } : []))
        let shown = rows(listed, filter: filter, groups: groups, query: query)
        MailListPage(rows: shown,
                     problem: problem.map { "Could not read machines. \($0)" },
                     isReading: model.controlPlaneHosts == nil,
                     emptyTitle: query.isEmpty ? (filterName.map { "No machines in \($0)" } ?? "No machines") : "No machines match",
                     emptyLine: query.isEmpty ? "Add a machine with +." : "Clear the search.",
                     selection: $machine) { host in
            MachineDestination(host: host)
        }
        // A machine that the find or the filter leaves out is let go.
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

    private func rows(_ machines: [DaemonAPI.ControlMachine], filter: ProjectWindowKey?,
                      groups: [SidebarProjects.Group], query: String) -> [MailListRow<MachineRef>] {
        var projects: [MachineRef: Set<String>] = [:]
        for group in groups {
            guard let name = model.projectWindowName(ProjectWindowKey(group.main)) else { continue }
            for folder in group.folders {
                projects[folder.key.host, default: []].insert(name)
            }
        }
        return MachineListChoice.newestFirst(machines.filter { AllProjectsFilter.includes($0.id, filter: filter, in: groups) }).compactMap { machine in
            let host = machine.id
            let status = model.machineShownStatus(host)
            let needsYou = MainWindowMachines.needsYou(model, host)
            let name = host == .mac ? "This Mac" : machine.name
            let os = MachineListChoice.osTitle(machine.os ?? "unknown")
            let place = [os, machine.arch, machine.provider.map(MachineListChoice.providerTitle) ?? machine.workspace?.providerName]
                .compactMap { $0 }.joined(separator: " · ")
            let counts = model.work.sessionCounts(on: host)
            let count = (projects[host] ?? []).count
            let usual = "\(counts.working) working · \(count) \(count == 1 ? "project" : "projects")"
            // A warm pool's machine says its pool instead of its work (#10625).
            let problem = machine.warmPool != nil || status.kind == .failed || status.kind == .stuck ? status.text : nil
            guard query.isEmpty || [name, place].contains(where: { $0.localizedStandardContains(query) }) else { return nil }
            return MailListRow(id: host, dot: needsYou ? .warning : nil, name: name,
                               trailing: MachineListChoice.stateWords(machine), line2: place, preview: problem ?? usual)
        }
    }
}
