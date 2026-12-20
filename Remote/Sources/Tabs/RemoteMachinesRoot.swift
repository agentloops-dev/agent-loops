import AgentsKitCore
import SwiftUI

/// Machines in the project in view, with the person's other machines behind a disclosure.
struct RemoteMachinesRoot: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.openPlace) private var openPlace
    var allProjects = false

    var body: some View {
        let project = allProjects ? nil : model.shownProject
        RemoteMachinesList(project: project, allProjects: allProjects, isPadColumn: openPlace != nil)
            .id(project)
    }
}

private struct RemoteMachinesList: View {
    @Environment(RemoteModel.self) private var model
    let project: ProjectWindowKey?
    let allProjects: Bool
    let isPadColumn: Bool
    @State private var showsOthers = false
    @State private var readID: UUID?
    private var reading: Bool { readID != nil }
    @State private var failed = false
    @State private var readAt: Date?

    var body: some View {
        let cards = model.people.open().map(RemoteNeedsYouCard.join)
        let groups = model.projectMachineGroups
        let hosts = allProjects ? model.machines : groups.project

        List {
            if !cards.isEmpty {
                Section("Needs you") {
                    RemoteNeedsYouCards(cards: cards, places: [:], showsAll: isPadColumn)
                }
            }
            if failed, !model.isStale {
                failure
            }
            if hosts.isEmpty, readAt == nil, !failed {
                PageFirstLoad(.rows, reading: "Reading machines…")
            } else if hosts.isEmpty, !failed || readAt != nil {
                empty
            } else if !hosts.isEmpty {
                Section(allProjects ? "Machines" : "This project") { rows(hosts) }
            }
            if allProjects {
                makingRows
            } else if !groups.others.isEmpty || !model.machinesMaking.isEmpty || model.machinesBeingMade > 0 {
                Section {
                    DisclosureGroup(isExpanded: $showsOthers) {
                        rows(groups.others)
                        makingRows
                    } label: {
                        PaperRow("Other machines",
                                 detail: showsOthers || groups.others.isEmpty ? nil :
                                     MachinesSectionList.folded(groups.others.map(model.machineName)),
                                 time: nil) { EmptyView() }
                    }
                }
            }
            if reading, readAt != nil || !hosts.isEmpty {
                PageUpdating()
            } else if let readAt, !failed, !model.isStale {
                LastUpdateText(read: readAt)
            }
        }
        .remoteQuietRows()
        .phoneRoot(PhoneTabs.Tab.machines.title)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    NewMachineItems()
                    if model.machineProviders.isEmpty {
                        Text("Set up a machine provider on the Mac or web.")
                    }
                } label: {
                    Label("Machine actions", icon: "plus")
                }
            }
        }
        .task(id: [model.machineRowsLive, model.isConnected]) {
            if model.machineRowsLive || model.isConnected { await refresh() }
        }
        .refreshable { await refresh() }
        .onChange(of: model.machinesBeingMade) { before, after in
            if after > before { showsOthers = true }
        }
    }

    private var failure: some View {
        Group {
            if let readAt {
                ChartReadFailureBanner(read: readAt, message: "Could not read machines", retry: retry)
            } else {
                PaneBanner(tone: .failure, "Could not read machines.") {
                    Button("Try Again", action: retry)
                }
            }
        }
        .listRowInsets(EdgeInsets())
        .listRowBackground(Color.clear)
    }

    private var empty: some View {
        let name = model.shownProjectName
        return PageEmpty(
            allProjects ? "No machines" : name.map { "No machines in \($0)" } ?? "No machines in this project",
            icon: PhoneTabs.Tab.machines.icon,
            line: allProjects ? "Add a machine to run agents on it." : "Add a machine to run this project’s agents on it."
        ) {
            if !model.machineProviders.isEmpty {
                Button("Add Machine…") { model.newMachine() }
            }
        }
        .listRowBackground(Color.clear)
    }

    private func rows(_ hosts: [MachineRef]) -> some View {
        ForEach(hosts, id: \.self) { host in
            PlaceLink(place: .page(.machine(host))) { RemoteMachineRow(host: host) }
        }
    }

    @ViewBuilder private var makingRows: some View {
        ForEach(0..<model.machinesBeingMade, id: \.self) { _ in
            RemoteMakingMachineRow(making: nil)
        }
        ForEach(model.machinesMaking) { making in
            RemoteMakingMachineRow(making: making)
        }
    }

    private func retry() {
        Task {
            model.tryAgainNow()
            await refresh()
        }
    }

    private func refresh() async {
        let id = UUID()
        readID = id
        defer { if readID == id { readID = nil } }
        do {
            try await model.refreshMachines(for: project)
            guard readID == id else { return }
            readAt = .now
            failed = false
            if model.failedMachinesProject == project { model.failedMachinesProject = nil }
        } catch {
            guard !Task.isCancelled, readID == id else { return }
            failed = true
            if project == model.shownProject { model.failedMachinesProject = project }
        }
    }
}
