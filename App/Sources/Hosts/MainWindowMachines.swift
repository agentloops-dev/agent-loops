import AgentsKitCore
import SwiftUI

/// Machines across the projects in the new main window.
struct MainWindowMachines: View {
    @Environment(AppModel.self) private var model
    @Binding var find: String
    @Binding var machine: MachineRef?
    @State private var addControl: ControlSettingsModel?

    var body: some View {
        if let machine {
            MachineDestination(host: machine)
                .toolbar {
                    ToolbarItem(placement: .navigation) {
                        Button("Back to Machines", systemImage: "chevron.left") { self.machine = nil }
                            .paperToolbarButton()
                            .help("Back to Machines")
                    }
                    .paperToolbarBackground()
                }
        } else {
            MainWindowMachineList(find: $find, open: { machine = $0 }, add: addMachine)
                .sheet(isPresented: Binding(get: { addControl != nil }, set: { if !$0 { addControl = nil } })) {
                    if let addControl {
                        AddMachineSheet(control: addControl)
                            .task { await addControl.start() }
                            .onDisappear { addControl.stop() }
                            .paperSheet()
                    }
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
    let open: (MachineRef) -> Void
    let add: () -> Void

    @State private var otherMachines: [DaemonAPI.ControlMachine] = []
    @State private var problem: String?
    @State private var retry = 0

    private var known: [DaemonAPI.ControlMachine] { model.controlPlaneHosts ?? [] }

    var body: some View {
        let knownIDs = Set(known.map(\.id))
        let hasMore = (model.controlPlaneMachineTotal ?? 0) > known.count
        VStack(spacing: 0) {
            if let problem {
                PaneBanner(tone: .failure, "Could not read machines.", detail: problem) {
                    Button(WorkLook.tryAgain) { retry += 1 }
                }
            }
            PaperListPage(title: "Machines", findPrompt: "Find machines", addTitle: "Add Machine…",
                          emptyMessage: "No machines.", noMatchesMessage: "No machines match.",
                          rows: rows(known + (hasMore ? otherMachines.filter { !knownIDs.contains($0.id) } : [])),
                          find: $find, open: open, add: ControlConfig.endpoint == nil ? nil : add)
        }
        .task(id: OverflowKey(ids: knownIDs, total: model.controlPlaneMachineTotal, retry: retry)) {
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

    private func rows(_ machines: [DaemonAPI.ControlMachine]) -> [PaperListPageRow<MachineRef>] {
        var projects: [MachineRef: Set<String>] = [:]
        for group in model.allProjectGroups {
            guard let name = model.projectWindowName(ProjectWindowKey(group.main)) else { continue }
            for folder in group.folders {
                projects[folder.key.host, default: []].insert(name)
            }
        }
        return machines.map { machine in
            let host = machine.id
            let os = MachineListChoice.osTitle(machine.os ?? "unknown")
            let provider = machine.provider.map(MachineListChoice.providerTitle) ?? machine.workspace?.providerName
            let kind = provider.map { "\(os) · \($0)" } ?? os
            return PaperListPageRow(id: host, name: host == .mac ? "This Mac" : machine.name,
                                    kind: kind, state: MachineListChoice.stateWords(machine),
                                    projects: (projects[host] ?? []).sorted { $0.localizedStandardCompare($1) == .orderedAscending })
        }
        .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }
}
