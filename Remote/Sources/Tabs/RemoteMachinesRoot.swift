import AgentsKitCore
import SwiftUI

/// Machines in the project in view, with the person's other machines behind a disclosure.
struct RemoteMachinesRoot: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.inPadPage) private var inPadPage

    var body: some View {
        let project = model.shownProject
        RemoteMachinesList(project: project, isPadColumn: inPadPage)
            .id(project)
    }
}

private struct RemoteMachinesList: View {
    @Environment(RemoteModel.self) private var model
    let project: ProjectWindowKey?
    let isPadColumn: Bool
    @State private var showsOthers = false
    @State private var readID: UUID?
    private var reading: Bool { readID != nil }
    @State private var failed = false
    @State private var readAt: Date?
    @State private var find = ""

    var body: some View {
        let query = find.trimmingCharacters(in: .whitespacesAndNewlines)
        let cards = model.people.open().map(RemoteNeedsYouCard.join)
        let groups = model.projectMachineGroups
        let match: (MachineRef) -> Bool = { query.isEmpty || model.machineName($0).localizedStandardContains(query) }
        let hosts = groups.project.filter(match)

        List {
            if !cards.isEmpty {
                Section("Needs you") {
                    RemoteNeedsYouCards(cards: cards, places: [:], showsAll: isPadColumn)
                }
            }
            if failed, !model.isStale {
                failure
            }
            if hosts.isEmpty, !query.isEmpty, !groups.project.isEmpty {
                Text("No machines match.").appText(.supporting).foregroundStyle(Paper.tertiary)
                    .listRowBackground(Color.clear)
            } else if hosts.isEmpty, readAt == nil, !failed {
                RemoteLoadingRows(count: 3).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
            } else if hosts.isEmpty, !failed || readAt != nil {
                empty
            } else if !hosts.isEmpty {
                Section("This project") { rows(hosts) }
            }
            if !groups.others.isEmpty || !model.machinesMaking.isEmpty || model.machinesBeingMade > 0 {
                Section {
                    DisclosureGroup(isExpanded: $showsOthers) {
                        rows(groups.others.filter(match))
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
        .searchable(text: $find, prompt: "Find machines")
        .phoneList()
        .remotePageTitle(PhoneTabs.Tab.machines.title)
        .projectTitleMenu()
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
        RemoteErrorBanner(title: "Could not read machines",
                          sentence: readAt.map { "Last update \($0.formatted(.relative(presentation: .named)))." },
                          retry: retry)
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
    }

    private var empty: some View {
        let name = model.shownProjectName
        return RemoteEmptyState(
            icon: PhoneTabs.Tab.machines.icon,
            title: name.map { "No machines in \($0)" } ?? "No machines in this project",
            sentence: "A machine runs this project’s agents.",
            action: model.machineProviders.isEmpty ? nil : ("Add Machine…", { model.newMachine() })
        )
        .frame(minHeight: 320)
        .listRowBackground(Color.clear)
        .listRowSeparator(.hidden)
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
